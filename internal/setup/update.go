package setup

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
)

// releases is where GitHub keeps the release files. Replaced in tests.
var releases = "https://github.com/evgeny-golubev/raptorpack/releases"

const (
	maxChecksums = 1 << 20
	maxArchive   = 256 << 20
)

// RefreshFlag makes `update` refresh the items, in the new binary.
const RefreshFlag = "refresh"

type UpdateOptions struct {
	Check   bool   // only says what's new
	Yes     bool   // passed on to the new binary
	Version string // this one's, without the commit
}

// releaseVersion is a release's, and not a snapshot's or a pre-release's.
var releaseVersion = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

// betaVersion is a beta's. Only Homebrew updates a beta, since GitHub's latest
// release is never a pre-release.
var betaVersion = regexp.MustCompile(`^\d+\.\d+\.\d+-beta\.\d+$`)

const brewInstall = "brew install evgeny-golubev/tap/raptorpack"

// release is the latest one's archive for this Mac.
type release struct {
	version, archive, sum string
}

// Update installs the latest release, with Homebrew when it installed this
// one, and then starts the new binary to refresh the items. The latest one
// refreshes them too: an update may have stopped before that, or Homebrew
// upgraded raptorpack without it. A beta updates with Homebrew only.
func Update(ctx context.Context, env Env, o UpdateOptions, in io.Reader, out, errOut io.Writer) error {
	prefix, brewed := homebrewPrefix(env.Binary)
	beta := betaVersion.MatchString(o.Version)
	switch {
	case beta && o.Check:
		say(out, "RaptorPack %s is a beta, and a beta updates only through Homebrew: `%s` installs it, and then `raptorpack update` upgrades it.\n",
			o.Version, brewInstall)
		return nil
	case beta && !brewed:
		return fmt.Errorf("RaptorPack %s is a beta, and a beta updates only through Homebrew, so nothing was changed. Install it with `%s`",
			o.Version, brewInstall)
	}
	// Taken before the latest release is looked up, so that two updates at once
	// can't install an older one last.
	var lock *os.File
	if !o.Check {
		var err error
		if lock, err = takeLock(env.Paths); err != nil {
			return err
		}
		defer func() { _ = lock.Close() }()
	}
	// Before an upgrade takes the versioned folder away.
	lasting := LastingPath(env.Binary)
	if beta {
		installed, err := brewUpgrade(ctx, prefix, out, errOut)
		if err != nil {
			return err
		}
		say(out, "Installed RaptorPack %s.\n", installed)
		return startRefresh(ctx, lasting, lock, o, in, out, errOut)
	}
	latest, err := latestRelease(ctx)
	if err != nil {
		return fmt.Errorf("can't find the latest release: %w", err)
	}
	if !releaseVersion.MatchString(o.Version) {
		return fmt.Errorf("this RaptorPack is a build of its own, %s, so update leaves it. The latest release is %s", o.Version, latest.version)
	}
	switch {
	case !versionLess(o.Version, latest.version):
		say(out, "RaptorPack %s is the latest version.\n", o.Version)
		if o.Check {
			return nil
		}
	case o.Check:
		say(out, "RaptorPack %s is out, and this one is %s. Run `raptorpack update` to install it.\n%s/tag/v%s\n",
			latest.version, o.Version, releases, latest.version)
		return nil
	default:
		installed := latest.version
		if brewed {
			installed, err = brewUpgrade(ctx, prefix, out, errOut)
		} else {
			err = download(ctx, env.Binary, latest)
		}
		if err != nil {
			return err
		}
		if versionLess(installed, latest.version) {
			say(out, "Homebrew installed RaptorPack %s, and the latest is %s. Run `brew update`, then `raptorpack update` again.\n",
				installed, latest.version)
		} else {
			say(out, "Installed RaptorPack %s.\n", installed)
		}
	}
	return startRefresh(ctx, lasting, lock, o, in, out, errOut)
}

// startRefresh starts the binary that stays to refresh the items, and hands it
// the lock.
func startRefresh(ctx context.Context, lasting string, lock *os.File, o UpdateOptions, in io.Reader, out, errOut io.Writer) error {
	args := []string{"update", "--" + RefreshFlag}
	if o.Yes {
		args = append(args, "--yes")
	}
	cmd := exec.CommandContext(ctx, lasting, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, errOut
	cmd.ExtraFiles = []*os.File{lock} // as handedLock
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("the refresh after the update failed: %w. Correct the error above, then run `raptorpack update` again", err)
	}
	return nil
}

func latestRelease(ctx context.Context) (release, error) {
	sums, err := fetch(ctx, releases+"/latest/download/checksums.txt", maxChecksums)
	if err != nil {
		return release{}, err
	}
	archive := regexp.MustCompile(`^raptorpack_(\d+\.\d+\.\d+)_` + runtime.GOOS + `_` + runtime.GOARCH + `\.tar\.gz$`)
	for line := range strings.Lines(string(sums)) {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		if m := archive.FindStringSubmatch(fields[1]); m != nil {
			return release{version: m[1], archive: fields[1], sum: strings.ToLower(fields[0])}, nil
		}
	}
	return release{}, fmt.Errorf("checksums.txt names no archive for %s %s", runtime.GOOS, runtime.GOARCH)
}

func fetch(ctx context.Context, url string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", url, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", url, limit)
	}
	return data, nil
}

// brewUpgrade returns the version that Homebrew installed, which is older than
// the latest one when Homebrew's list of versions is behind.
func brewUpgrade(ctx context.Context, prefix string, out, errOut io.Writer) (string, error) {
	link := homebrewLink(prefix)
	before, _ := filepath.EvalSymlinks(link)
	cmd := exec.CommandContext(ctx, filepath.Join(prefix, "bin", "brew"), "upgrade", "raptorpack")
	cmd.Stdout, cmd.Stderr = out, errOut
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("brew upgrade raptorpack: %w", err)
	}
	if after, _ := filepath.EvalSymlinks(link); after == before {
		return "", errors.New("brew upgrade raptorpack installed no new version. Run `brew update`, then update again")
	}
	said, err := versionOf(ctx, link)
	if err != nil {
		return "", fmt.Errorf("the RaptorPack that brew upgrade installed %w", err)
	}
	if v, ok := strings.CutPrefix(said, "raptorpack "); ok && (releaseVersion.MatchString(v) || betaVersion.MatchString(v)) {
		return v, nil
	}
	return "", fmt.Errorf("the RaptorPack that brew upgrade installed says %q, which is no release", said)
}

// download puts the new binary beside the old one first, so that the rename
// replaces it in one step.
func download(ctx context.Context, binary string, r release) error {
	real, err := filepath.EvalSymlinks(binary)
	if err != nil {
		return err
	}
	info, err := os.Stat(real)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(real), ".raptorpack-update-*")
	if err != nil {
		return fmt.Errorf("nothing was changed, since update can't write in %s: %w", filepath.Dir(real), err)
	}
	done := false
	defer func() {
		_ = tmp.Close()
		if !done {
			_ = os.Remove(tmp.Name())
		}
	}()

	url := releases + "/download/v" + r.version + "/" + r.archive
	data, err := fetch(ctx, url, maxArchive)
	if err != nil {
		return fmt.Errorf("nothing was changed: %w", err)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != r.sum {
		return fmt.Errorf("nothing was changed, since %s doesn't have the checksum in checksums.txt", r.archive)
	}
	if err := unpack(data, tmp); err != nil {
		return fmt.Errorf("nothing was changed: %s: %w", r.archive, err)
	}
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := runsAs(ctx, tmp.Name(), r.version); err != nil {
		return fmt.Errorf("nothing was changed, since the RaptorPack in %s %w", r.archive, err)
	}
	if err := os.Rename(tmp.Name(), real); err != nil {
		return err
	}
	done = true
	return nil
}

// versionTimeout is how long the new binary may take to say its version.
// Replaced in tests.
var versionTimeout = 10 * time.Second

// runsAs tells whether the binary runs and is the version.
func runsAs(ctx context.Context, binary, version string) error {
	got, err := versionOf(ctx, binary)
	if err == nil && got != "raptorpack "+version {
		err = fmt.Errorf("says %q, not raptorpack %s", got, version)
	}
	return err
}

// versionOf is what the binary says when run as `version`.
func versionOf(ctx context.Context, binary string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "version")
	cmd.WaitDelay = time.Second // a child may keep the output open
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("doesn't run: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// unpack writes the archive's raptorpack to w.
func unpack(archive []byte, w io.Writer) error {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return err
	}
	files := tar.NewReader(gz)
	for {
		h, err := files.Next()
		if errors.Is(err, io.EOF) {
			return errors.New("it has no raptorpack")
		}
		if err != nil {
			return err
		}
		if h.Name == "raptorpack" && h.Typeflag == tar.TypeReg {
			_, err := io.Copy(w, files)
			return err
		}
	}
}

type RefreshOptions struct {
	Yes bool
	// ReplaceDaemon stops a running daemon of another version and starts this
	// binary's, and tells whether it did.
	ReplaceDaemon func() (replaced bool, err error)
}

// handedLock is the descriptor that Update hands its lock over as, so that no
// other update comes between it and the refresh. Replaced in tests.
var handedLock = 3

// refreshLock takes the lock that Update handed over, or else takes it.
func refreshLock(p paths.Paths) (*os.File, error) {
	var fd, home syscall.Stat_t
	if syscall.Fstat(handedLock, &fd) == nil && syscall.Stat(p.Home, &home) == nil &&
		fd.Dev == home.Dev && fd.Ino == home.Ino &&
		syscall.Flock(handedLock, syscall.LOCK_EX|syscall.LOCK_NB) == nil {
		// Else the daemon that the refresh starts would hold the lock.
		syscall.CloseOnExec(handedLock)
		return os.NewFile(uintptr(handedLock), p.Home), nil
	}
	return takeLock(p)
}

// Refresh brings the installed items to this binary's files, replaces the
// daemon, and then has Rex load the new plugin. It asks about edited items, and
// leaves them with Yes. It holds the lock until the end.
func Refresh(env Env, o RefreshOptions, in io.Reader, out io.Writer) error {
	lock, err := refreshLock(env.Paths)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	env.Version = versionOnce(env.Version)
	d := dialog{in: bufio.NewReader(in), out: out, yes: o.Yes, rex: newRexReload(env)}
	done, loadable, err := d.refreshItems(env)
	replaced, daemonErr := o.ReplaceDaemon()
	if daemonErr != nil {
		daemonErr = fmt.Errorf("the daemon: %w", daemonErr)
	} else if replaced {
		d.say("\nReplaced the daemon, and Hub agents keep running.\n")
	}
	err = errors.Join(err, daemonErr)
	if loadable {
		err = errors.Join(err, d.reload(done))
	}
	return err
}

// refreshItems returns the jobs that were done, and whether Rex can load the
// plugin now: not when that is only half there.
func (d dialog) refreshItems(env Env) (done []job, loadable bool, err error) {
	items, err := Items(env)
	if err != nil {
		return nil, false, err
	}
	var chosen []Item
	stays := false
	for _, it := range items {
		if !it.recorded() {
			continue
		}
		if it.claudeIsV3() {
			d.say("\n%s is left alone, since RaptorPack 3's list has it or can't be read. To have this version's, run `%s`.\n", it.Title, setupOnly(it))
			stays = true
			continue
		}
		switch state, _ := it.State(); state {
		case Outdated, Edited:
			chosen = append(chosen, it)
		case Unavailable:
			label, _ := it.label()
			d.say("\n%s: %s\n", it.Title, label)
			stays = true
		}
	}
	count := len(chosen)
	if chosen, err = d.checkNeeds(items, chosen, false); err != nil {
		return nil, false, err
	}
	stays = stays || len(chosen) < count
	jobs, left, err := d.review(chosen)
	if err != nil {
		return nil, false, err
	}
	if len(jobs) == 0 {
		if stays || len(left) > 0 {
			d.say("%s", nothingElse)
		} else {
			d.say("\nThe installed items need no change.\n")
		}
		return nil, true, nil
	}
	if err := check(jobs); err != nil {
		return nil, false, fmt.Errorf("nothing was changed. %w", err)
	}
	written := map[string][]byte{}
	for i, j := range jobs {
		if err := j.apply(written); err != nil {
			d.installed(jobs[:i])
			var left []Item
			for _, j := range jobs[i:] {
				left = append(left, j.item)
			}
			d.say("\nNot done: %s.\n", titles(jobs[i:]))
			loadable = !slices.ContainsFunc(left, func(it Item) bool { return it.ID == idRexPlugin })
			return jobs[:i], loadable, fmt.Errorf("%s: %w. Correct that, then run `%s`", j.item.Title, err, setupOnly(left...))
		}
	}
	d.installed(jobs)
	return jobs, true, nil
}

func say(out io.Writer, format string, args ...any) {
	dialog{out: out}.say(format, args...)
}
