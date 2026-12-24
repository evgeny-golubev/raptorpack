package setup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	oldBinary   = "#!/bin/sh\necho old \"$*\"\n"
	newBinary   = "#!/bin/sh\n" + says210 + "echo new \"$*\"\n"
	failsBinary = "#!/bin/sh\n" + says210 + "exit 3\n"
	says210     = "[ \"$1\" = version ] && echo 'raptorpack 2.1.0' && exit\n"
)

// releaseServer serves release 2.1.0 with newBinary, as GitHub does. broken
// changes what it serves: "checksum", "cut", "no archive", "no raptorpack",
// "fails" (a binary whose refresh fails), or a binary that is "not a program",
// "another version" or "hangs".
type releaseServer struct {
	archives atomic.Int32 // downloads of the archive
}

func newReleaseServer(t *testing.T, broken string) *releaseServer {
	t.Helper()
	testenv.Home(t)
	binary := newBinary
	switch broken {
	case "no raptorpack":
		binary = ""
	case "fails":
		binary = failsBinary
	case "not a program":
		binary = "raptorpack\n"
	case "another version":
		binary = "#!/bin/sh\necho raptorpack 2.0.9\n"
	case "hangs":
		binary = "#!/bin/sh\nexec sleep 30\n"
		was := versionTimeout
		versionTimeout = 100 * time.Millisecond
		t.Cleanup(func() { versionTimeout = was })
	}
	archive := releaseArchive(t, binary)
	name := fmt.Sprintf("raptorpack_2.1.0_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	sum := sha256.Sum256(archive)
	if broken == "checksum" {
		sum = sha256.Sum256([]byte("another"))
	}
	sums := "0123  raptorpack_2.1.0_linux_other.tar.gz\n"
	if broken != "no archive" {
		sums += hex.EncodeToString(sum[:]) + "  " + name + "\n"
	}

	if broken == "too long" {
		sums += strings.Repeat("\n", maxChecksums)
	}

	s := &releaseServer{}
	mux := http.NewServeMux()
	mux.HandleFunc("/latest/download/checksums.txt", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(sums))
	})
	mux.HandleFunc("/download/v2.1.0/"+name, func(w http.ResponseWriter, _ *http.Request) {
		s.archives.Add(1)
		if broken == "cut" {
			w.Header().Set("Content-Length", fmt.Sprint(len(archive)))
			_, _ = w.Write(archive[:len(archive)/2])
			return
		}
		_, _ = w.Write(archive)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	was := releases
	releases = srv.URL
	t.Cleanup(func() { releases = was })
	return s
}

// releaseArchive has no raptorpack when binary is empty.
func releaseArchive(t *testing.T, binary string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	files := []struct{ name, data string }{{"README.md", "read me"}}
	if binary != "" {
		files = append(files, struct{ name, data string }{"raptorpack", binary})
	}
	for _, f := range files {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o755, Size: int64(len(f.data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(f.data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// oldInstall is raptorpack 2.0.0 in a folder of its own.
func oldInstall(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "raptorpack")
	editPut(t, binary, oldBinary, 0o755)
	return binary
}

func update(binary, version string, check bool) (string, error) {
	return updateWith(binary, UpdateOptions{Check: check, Yes: true, Version: version})
}

func updateWith(binary string, o UpdateOptions) (string, error) {
	p, err := paths.New()
	if err != nil {
		return "", err
	}
	var out strings.Builder
	err = Update(context.Background(), NewEnv(p, binary), o, strings.NewReader(""), &out, &out)
	return out.String(), err
}

// wantUnchanged also finds a temporary file that was left.
func wantUnchanged(t *testing.T, binary string) {
	t.Helper()
	editWant(t, binary, oldBinary, 0o755)
	editWantNames(t, binary, "raptorpack")
}

func TestUpdateNewer(t *testing.T) {
	s := newReleaseServer(t, "")
	binary := oldInstall(t)
	out, err := update(binary, "2.0.0", false)
	runWant(t, out, err, "Installed RaptorPack 2.1.0.\n", "new update --refresh --yes\n")
	editWant(t, binary, newBinary, 0o755)
	editWantNames(t, binary, "raptorpack")
	if n := s.archives.Load(); n != 1 {
		t.Errorf("%d downloads", n)
	}

	// Without --yes the new binary asks.
	binary = oldInstall(t)
	out, err = updateWith(binary, UpdateOptions{Version: "2.0.0"})
	runWant(t, out, err, "new update --refresh\n")
}

// The new binary's refresh failed, or never ran: update runs it again.
func TestUpdateRefreshFails(t *testing.T) {
	newReleaseServer(t, "fails")
	binary := oldInstall(t)
	out, err := update(binary, "2.0.0", false)
	runWantErr(t, err, "the refresh after the update failed: exit status 3. Correct the error above, then run `raptorpack update` again")
	runWant(t, out, nil, "Installed RaptorPack 2.1.0.\n")
	editWant(t, binary, failsBinary, 0o755)
}

// One update at a time, and the second doesn't look for the latest release
// before the first is done.
func TestUpdateTwice(t *testing.T) {
	s := newReleaseServer(t, "")
	binary := oldInstall(t)
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	lock, err := takeLock(p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	_, err = update(binary, "2.0.0", false)
	runWantErr(t, err, "another setup, update or uninstall is running")
	wantUnchanged(t, binary)
	if n := s.archives.Load(); n != 0 {
		t.Errorf("%d downloads", n)
	}
	out, err := update(binary, "2.0.0", true)
	runWant(t, out, err, "RaptorPack 2.1.0 is out")
}

// Through a link, the file it leads to is replaced, and the link stays.
func TestUpdateThroughALink(t *testing.T) {
	newReleaseServer(t, "")
	binary := oldInstall(t)
	link := filepath.Join(t.TempDir(), "raptorpack")
	if err := os.Symlink(binary, link); err != nil {
		t.Fatal(err)
	}
	out, err := update(link, "2.0.0", false)
	runWant(t, out, err, "new update --refresh --yes\n")
	editWant(t, binary, newBinary, 0o755)
	if target, err := os.Readlink(link); err != nil || target != binary {
		t.Errorf("link: %q, %v", target, err)
	}
}

func TestUpdateSame(t *testing.T) {
	for _, version := range []string{"2.1.0", "2.2.0"} {
		s := newReleaseServer(t, "")
		binary := oldInstall(t)
		out, err := update(binary, version, false)
		runWant(t, out, err, "RaptorPack "+version+" is the latest version.\nold update --refresh --yes\n")
		wantUnchanged(t, binary)
		out, err = update(binary, version, true)
		runWant(t, out, err, "RaptorPack "+version+" is the latest version.\n")
		if strings.Contains(out, "old ") {
			t.Errorf("--check refreshed:\n%s", out)
		}
		if n := s.archives.Load(); n != 0 {
			t.Errorf("%s: %d downloads", version, n)
		}
	}
}

// The refresh gets update's lock as its descriptor 3.
func TestUpdateHandsTheLockOver(t *testing.T) {
	newReleaseServer(t, "")
	binary := oldInstall(t)
	editPut(t, binary, "#!/bin/sh\nfd=$(/usr/bin/stat -L -f %i /dev/fd/3) && [ \"$fd\" = \"$(/usr/bin/stat -f %i \"$HOME\")\" ] && echo handed\n", 0o755)
	out, err := update(binary, "2.1.0", false)
	runWant(t, out, err, "is the latest version.\nhanded\n")
}

func TestUpdateCheck(t *testing.T) {
	s := newReleaseServer(t, "")
	binary := oldInstall(t)
	out, err := update(binary, "2.0.0", true)
	runWant(t, out, err, "RaptorPack 2.1.0 is out, and this one is 2.0.0. Run `raptorpack update` to install it.\n", "/tag/v2.1.0\n")
	wantUnchanged(t, binary)
	if n := s.archives.Load(); n != 0 {
		t.Errorf("%d downloads", n)
	}
}

func TestUpdateFails(t *testing.T) {
	for _, c := range []struct{ name, broken, want string }{
		{"wrong checksum", "checksum", "nothing was changed, since raptorpack_2.1.0_"},
		{"broken download", "cut", "nothing was changed: "},
		{"endless checksums", "too long", "checksums.txt is larger than 1048576 bytes"},
		{"no archive for this Mac", "no archive", "can't find the latest release: checksums.txt names no archive for " + runtime.GOOS},
		{"no raptorpack in the archive", "no raptorpack", ": it has no raptorpack"},
		{"not a program", "not a program", "nothing was changed, since the RaptorPack in raptorpack_2.1.0_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz doesn't run: "},
		{"another version", "another version", `nothing was changed, since the RaptorPack in raptorpack_2.1.0_` + runtime.GOOS + "_" + runtime.GOARCH + `.tar.gz says "raptorpack 2.0.9", not raptorpack 2.1.0`},
		{"hangs", "hangs", "doesn't run: "},
	} {
		t.Run(c.name, func(t *testing.T) {
			newReleaseServer(t, c.broken)
			binary := oldInstall(t)
			out, err := update(binary, "2.0.0", false)
			runWantErr(t, err, c.want)
			if strings.Contains(out, "new ") {
				t.Errorf("the new binary ran:\n%s", out)
			}
			wantUnchanged(t, binary)
		})
	}
}

func TestUpdateWithoutWriteAccess(t *testing.T) {
	s := newReleaseServer(t, "")
	binary := oldInstall(t)
	dir, err := filepath.EvalSymlinks(filepath.Dir(binary))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	_, err = update(binary, "2.0.0", false)
	runWantErr(t, err, "nothing was changed, since update can't write in "+dir)
	wantUnchanged(t, binary)
	if n := s.archives.Load(); n != 0 {
		t.Errorf("%d downloads", n)
	}
}

func TestUpdateWithoutARelease(t *testing.T) {
	newReleaseServer(t, "")
	releases += "/nothing"
	binary := oldInstall(t)
	_, err := update(binary, "2.0.0", true)
	runWantErr(t, err, "can't find the latest release: ")
	wantUnchanged(t, binary)
}

func TestUpdateOwnBuild(t *testing.T) {
	newReleaseServer(t, "")
	binary := oldInstall(t)
	for _, version := range []string{"dev", "2.0.1-SNAPSHOT-abc", "2.1.0-rc1", "2.1.0-beta", "2.1.0-beta.1-SNAPSHOT-abc"} {
		out, err := update(binary, version, false)
		runWantErr(t, err, "this RaptorPack is a build of its own, "+version+", so update leaves it. The latest release is 2.1.0")
		if strings.Contains(out, "old ") {
			t.Errorf("%s refreshed:\n%s", version, out)
		}
		wantUnchanged(t, binary)
	}
}

// brewStub upgrades the cask from one version to another as Homebrew does, or
// without the other, installs nothing.
func brewStub(t *testing.T, prefix, from, to string) {
	t.Helper()
	script := "#!/bin/sh\n[ \"$*\" = \"upgrade raptorpack\" ] || exit 9\necho brew \"$*\"\n"
	if to != "" {
		script += fmt.Sprintf("/bin/ln -sfh '%s' '%s/bin/raptorpack' && /bin/rm -r '%s'\n",
			caskBinary(prefix, to), prefix, filepath.Dir(caskBinary(prefix, from)))
	}
	editPut(t, filepath.Join(prefix, "bin", "brew"), script, 0o755)
}

func TestUpdateHomebrew(t *testing.T) {
	for _, called := range []string{"versioned folder", "bin link"} {
		t.Run(called, func(t *testing.T) {
			s := newReleaseServer(t, "")
			prefix := brewPrefix(t, "2.0.0", "2.1.0")
			brewLink(t, prefix, "2.0.0")
			brewStub(t, prefix, "2.0.0", "2.1.0")
			binary := caskBinary(prefix, "2.0.0")
			if called == "bin link" {
				binary = filepath.Join(prefix, "bin", "raptorpack")
			}
			out, err := update(binary, "2.0.0", false)
			runWant(t, out, err, "brew upgrade raptorpack\nInstalled RaptorPack 2.1.0.\n2.1.0 update --refresh --yes\n")
			if n := s.archives.Load(); n != 0 {
				t.Errorf("%d downloads", n)
			}
		})
	}
}

// Homebrew's list of versions may be behind, and have an older one than the
// latest.
func TestUpdateHomebrewBehind(t *testing.T) {
	newReleaseServer(t, "")
	prefix := brewPrefix(t, "2.0.0", "2.0.5")
	brewLink(t, prefix, "2.0.0")
	brewStub(t, prefix, "2.0.0", "2.0.5")
	out, err := update(caskBinary(prefix, "2.0.0"), "2.0.0", false)
	runWant(t, out, err, "brew upgrade raptorpack\nHomebrew installed RaptorPack 2.0.5, and the latest is 2.1.0. "+
		"Run `brew update`, then `raptorpack update` again.\n2.0.5 update --refresh --yes\n")
	if strings.Contains(out, "Installed") {
		t.Errorf("out:\n%s", out)
	}
}

func TestUpdateHomebrewInstallsABrokenOne(t *testing.T) {
	newReleaseServer(t, "")
	for script, want := range map[string]string{
		"exit 1":              "doesn't run: exit status 1",
		"echo raptorpack dev": "says \"raptorpack dev\", which is no release",
	} {
		prefix := brewPrefix(t, "2.0.0", "2.1.0")
		brewLink(t, prefix, "2.0.0")
		brewStub(t, prefix, "2.0.0", "2.1.0")
		editPut(t, caskBinary(prefix, "2.1.0"), "#!/bin/sh\n"+script+"\n", 0o755)
		out, err := update(caskBinary(prefix, "2.0.0"), "2.0.0", false)
		runWantErr(t, err, "the RaptorPack that brew upgrade installed "+want)
		if strings.Contains(out, "Installed") {
			t.Errorf("out:\n%s", out)
		}
	}
}

func TestUpdateHomebrewFails(t *testing.T) {
	newReleaseServer(t, "")
	prefix := brewPrefix(t, "2.0.0")
	editPut(t, filepath.Join(prefix, "bin", "brew"), "#!/bin/sh\nexit 4\n", 0o755)
	out, err := update(caskBinary(prefix, "2.0.0"), "2.0.0", false)
	runWantErr(t, err, "brew upgrade raptorpack: exit status 4")
	if strings.Contains(out, "Installed") {
		t.Errorf("out:\n%s", out)
	}
}

func TestUpdateHomebrewWithoutANewVersion(t *testing.T) {
	newReleaseServer(t, "")
	prefix := brewPrefix(t, "2.0.0")
	brewStub(t, prefix, "2.0.0", "")
	out, err := update(caskBinary(prefix, "2.0.0"), "2.0.0", false)
	runWantErr(t, err, "brew upgrade raptorpack installed no new version")
	if strings.Contains(out, "Installed") {
		t.Errorf("out:\n%s", out)
	}
}

// noReleases fails the test when update looks for the latest release, which
// during a beta is a 1.x one without raptorpack.
func noReleases(t *testing.T) {
	t.Helper()
	testenv.Home(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("a beta looked up %s", r.URL.Path)
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	was := releases
	releases = srv.URL
	t.Cleanup(func() { releases = was })
}

// A beta updates through Homebrew, to the next beta or to the release.
func TestUpdateBetaHomebrew(t *testing.T) {
	for _, to := range []string{"2.0.0-beta.2", "2.0.0"} {
		t.Run(to, func(t *testing.T) {
			noReleases(t)
			prefix := brewPrefix(t, "2.0.0-beta.1", to)
			brewLink(t, prefix, "2.0.0-beta.1")
			brewStub(t, prefix, "2.0.0-beta.1", to)
			out, err := update(caskBinary(prefix, "2.0.0-beta.1"), "2.0.0-beta.1", false)
			runWant(t, out, err, "brew upgrade raptorpack\nInstalled RaptorPack "+to+".\n"+to+" update --refresh --yes\n")
		})
	}
}

func TestUpdateBetaHomebrewWithoutANewVersion(t *testing.T) {
	noReleases(t)
	prefix := brewPrefix(t, "2.0.0-beta.1")
	brewStub(t, prefix, "2.0.0-beta.1", "")
	out, err := update(caskBinary(prefix, "2.0.0-beta.1"), "2.0.0-beta.1", false)
	runWantErr(t, err, "brew upgrade raptorpack installed no new version")
	if strings.Contains(out, "Installed") || strings.Contains(out, "--refresh") {
		t.Errorf("out:\n%s", out)
	}
}

func TestUpdateBetaWithoutHomebrew(t *testing.T) {
	noReleases(t)
	binary := oldInstall(t)
	out, err := update(binary, "2.0.0-beta.1", false)
	runWantErr(t, err, "RaptorPack 2.0.0-beta.1 is a beta, and a beta updates only through Homebrew, so nothing was changed. "+
		"Install it with `brew install evgeny-golubev/tap/raptorpack`")
	if out != "" {
		t.Errorf("out:\n%s", out)
	}
	wantUnchanged(t, binary)
}

func TestUpdateBetaCheck(t *testing.T) {
	noReleases(t)
	prefix := brewPrefix(t, "2.0.0-beta.1")
	editPut(t, filepath.Join(prefix, "bin", "brew"), "#!/bin/sh\necho brew ran\n", 0o755)
	for _, binary := range []string{caskBinary(prefix, "2.0.0-beta.1"), oldInstall(t)} {
		out, err := update(binary, "2.0.0-beta.1", true)
		if want := "RaptorPack 2.0.0-beta.1 is a beta, and a beta updates only through Homebrew: " +
			"`brew install evgeny-golubev/tap/raptorpack` installs it, and then `raptorpack update` upgrades it.\n"; err != nil || out != want {
			t.Errorf("%s: %v:\n%s", binary, err, out)
		}
	}
}

// refreshHome has hooks and the Rex plugin of an older raptorpack in another
// folder, and Changes turned off.
func refreshHome(t *testing.T) itemHome {
	t.Helper()
	h, _ := newRunHome(t)
	var out strings.Builder
	setVersion(t, "2.4.0")
	o := SetupOptions{Yes: true, Only: []string{"rex-plugin", "hooks-claude", "hooks-codex"}}
	if err := Setup(NewEnv(h.Paths, "/old/raptorpack"), o, strings.NewReader(""), &out); err != nil {
		t.Fatalf("%v:\n%s", err, out.String())
	}
	setVersion(t, "2.5.0")
	h.hookState("hooks-codex", hookBinary, Outdated, "")
	return h
}

func (h itemHome) refresh(answers string, yes, running bool) (out string, replaced int, err error) {
	return h.refreshWith(answers, yes, func() (bool, error) { return running, nil })
}

func (h itemHome) refreshWith(answers string, yes bool, replaceDaemon func() (bool, error)) (out string, replaced int, err error) {
	var b strings.Builder
	replace := func() (bool, error) {
		replaced++
		return replaceDaemon()
	}
	o := RefreshOptions{Yes: yes, ReplaceDaemon: replace}
	err = Refresh(NewEnv(h.Paths, hookBinary), o, strings.NewReader(answers), &b)
	return b.String(), replaced, err
}

func TestRefresh(t *testing.T) {
	h := refreshHome(t)
	editPut(t, h.lua, "-- mine\n", 0o644) // edited
	out, replaced, err := h.refresh("n\n", false, true)
	runWant(t, out, err, "== Claude Code hooks", "== Codex hooks", "Rex plugin was edited",
		"Make the change above all the same", "Installed: Claude Code hooks, Codex hooks.\n",
		"Trust the hooks in Codex", "Replaced the daemon, and Hub agents keep running.\n")
	if strings.Contains(out, "Make these changes?") {
		t.Errorf("it asked about outdated items:\n%s", out)
	}
	if replaced != 1 {
		t.Errorf("ReplaceDaemon ran %d times", replaced)
	}
	h.hookState("hooks-claude", hookBinary, Current, "")
	h.hookState("hooks-codex", hookBinary, Current, "")
	h.hookState("rex-plugin", hookBinary, Edited, "")
	h.hookState("statusline-claude", hookBinary, Unavailable, "")

	out, _, err = h.refresh("y\n", false, true)
	runWant(t, out, err, "Installed: Rex plugin.\n")
	h.hookState("rex-plugin", hookBinary, Current, "")
}

// The lock that update hands over is held until the daemon is replaced, and the
// daemon doesn't get it. Without it, a refresh while another holds the lock
// changes nothing.
func TestRefreshLock(t *testing.T) {
	h := refreshHome(t)
	was := handedLock
	handedLock = -1 // the lock below may get descriptor 3
	t.Cleanup(func() { handedLock = was })
	lock, err := takeLock(h.Paths)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	out, replaced, err := h.refresh("", true, true)
	runWantErr(t, err, "another setup, update or uninstall is running")
	if replaced != 0 || out != "" {
		t.Errorf("ReplaceDaemon ran %d times:\n%s", replaced, out)
	}

	// Run by hand, another file may have the descriptor.
	other, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	handedLock = int(other.Fd())
	_, _, err = h.refresh("", true, true)
	runWantErr(t, err, "another setup, update or uninstall is running")

	fd, err := syscall.Dup(int(lock.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	handedLock = fd
	out, _, err = h.refreshWith("", true, func() (bool, error) {
		if other, err := takeLock(h.Paths); err == nil {
			_ = other.Close()
			t.Error("the lock was free while the daemon was replaced")
		}
		if flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFD, 0); errno != 0 || flags&syscall.FD_CLOEXEC == 0 {
			t.Errorf("a started daemon would get the lock: %d, %v", flags, errno)
		}
		return false, nil
	})
	runWant(t, out, err, "Installed: Rex plugin, Claude Code hooks, Codex hooks.\n")
}

func TestRefreshWithoutADaemon(t *testing.T) {
	h := refreshHome(t)
	editPut(t, h.lua, "-- mine\n", 0o644)
	out, replaced, err := h.refresh("", true, false)
	runWant(t, out, err, "Rex plugin was edited, so it's left alone", "Installed: Claude Code hooks, Codex hooks.\n")
	if replaced != 1 || strings.Contains(out, "Replaced the daemon") {
		t.Errorf("ReplaceDaemon ran %d times:\n%s", replaced, out)
	}

	out, _, err = h.refresh("", true, false)
	runWant(t, out, err, "Rex plugin was edited, so it's left alone", nothingElse)
	wantNone(t, out, "need no change")
	if strings.Contains(out, "Trust the hooks") {
		t.Errorf("Codex needn't trust its hooks again:\n%s", out)
	}
}

func TestRefreshWithADaemonThatDoesntStop(t *testing.T) {
	h := refreshHome(t)
	out, replaced, err := h.refreshWith("", true, func() (bool, error) { return true, errors.New("it doesn't answer") })
	runWantErr(t, err, "the daemon: it doesn't answer")
	runWant(t, out, nil, "Installed: Rex plugin, Claude Code hooks, Codex hooks.\n")
	if replaced != 1 || strings.Contains(out, "Replaced the daemon") {
		t.Errorf("ReplaceDaemon ran %d times:\n%s", replaced, out)
	}
}

// The refresh writes the items, replaces the daemon, and has Rex load the plugin
// last, once.
func TestRefreshOrder(t *testing.T) {
	setVersion(t, "2.4.0")
	h := newReloadHome(t)
	h.installed()
	setVersion(t, "2.5.0")
	replaced := false
	h.rex.BeforeAnswer(configReload, func() {
		if !replaced {
			t.Error("Rex loaded the plugin before the daemon was replaced")
		}
		if lock, err := takeLock(h.Paths); err == nil {
			_ = lock.Close()
			t.Error("the lock was free while Rex loaded the plugin")
		}
	})
	out, _, err := h.refreshWith("", true, func() (bool, error) {
		h.rexState(Current)
		editWant(t, filepath.Join(h.LuaPlugin(), "version.lua"), "return \"2.5.0\"\n", 0o644)
		h.wantCalls()
		replaced = true
		return true, nil
	})
	runWant(t, out, err, "Installed: Rex plugin.\n\nReplaced the daemon, and Hub agents keep running.\n\nRex has read its configuration again.\n")
	h.wantCalls(configReload)

	h.loaded("2.5.0")
	out, _, err = h.refresh("", true, false)
	runWant(t, out, err, "The installed items need no change.\n")
	h.wantCalls()
}

// When the update is stopped and Rex loads the plugin then, it has to find this binary.
func TestSnapBinBeforeTheRefresh(t *testing.T) {
	h := newReloadHome(t)
	h.install20()
	if !crashAt(t, 1, func() error {
		_, _, err := h.refresh("", true, false)
		return err
	}) {
		t.Fatal("the refresh wrote nothing")
	}
	editWant(t, h.SnapBin(), hookBinary, 0o600)
}

func TestRefreshFrom20(t *testing.T) {
	h := newReloadHome(t)
	h.install20()
	out, _, err := h.refresh("", true, true)
	runWant(t, out, err, "Delete "+h.RexPlugin()+"\n", "Installed: Rex plugin.\n", "Replaced the daemon", "Rex has read its configuration again.\n")
	h.rexState(Current)
	editWant(t, h.init, "theirs()\n"+rexBlock, 0o644)
	if _, err := os.Lstat(h.RexPlugin()); !os.IsNotExist(err) {
		t.Errorf("%s: %v", h.RexPlugin(), err)
	}
	h.wantCalls(configReload)
}

// The 2.0 plugin stays, and the text says why. The daemon is replaced.
func TestRefreshKeeps20(t *testing.T) {
	for name, c := range map[string]struct {
		prepare func(h *reloadHome)
		want    string
	}{
		"beside a 1.x line": {func(h *reloadHome) {
			h.putV1()
			h.edit(h.init, "theirs()", "require(\"extensions.rex-flow\")")
		}, "Rex plugin is left alone, since it needs Switch from 1.x (not installed). Run `raptorpack setup --only rex-plugin,switch-from-1x`\n"},
		"an old Rex Server": {func(h *reloadHome) { h.rex.BeRex101() },
			"Rex plugin: can't be changed and stays as it is: Rex Server is older than 1.1, which the Rex plugin needs. Update Rex, then run setup again\n"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newReloadHome(t)
			h.install20()
			c.prepare(h)
			before := h.snapshot()
			out, replaced, err := h.refresh("", true, true)
			runWant(t, out, err, c.want, "Replaced the daemon")
			if replaced != 1 {
				t.Errorf("ReplaceDaemon ran %d times", replaced)
			}
			h.wantSnapshot(before)
			h.wantCalls()
		})
	}
}

func TestRefreshEditedLua(t *testing.T) {
	h := newReloadHome(t)
	h.installOlder()
	h.edit(h.lua, "older", "mine")
	before := h.snapshot()
	out, _, err := h.refresh("", true, true)
	runWant(t, out, err, "Rex plugin was edited, so it's left alone: "+h.lua+" was changed", "Replaced the daemon")
	h.wantSnapshot(before)
	h.wantCalls()

	out, _, err = h.refresh("y\n", false, true)
	runWant(t, out, err, h.lua+" was changed", "Make the change above all the same", "Installed: Rex plugin.\n")
	h.rexState(Current)
	editWant(t, h.lua+backupSuffix, "-- mine\n", 0o644)
	h.wantCalls(configReload)
}

// An item that fails is named with the command that finishes it, and the next
// refresh or setup does. Rex doesn't load a plugin that is only half there.
func TestRefreshFails(t *testing.T) {
	refresh := func(h *reloadHome) (string, error) {
		out, _, err := h.refresh("", true, true)
		return out, err
	}
	for _, c := range []struct {
		name            string
		folder          func(h *reloadHome) string // can't be written from the start of its item on
		notDone, repair string
		atOnce          []string
		again           func(h *reloadHome) (string, error)
		next            []string
	}{
		{"the plugin, then update", func(h *reloadHome) string { return h.LuaPlugin() }, "Not done: Rex plugin, Codex hooks.\n",
			"--only rex-plugin,hooks-codex`", nil, refresh, []string{configReload}},
		{"the plugin, then setup", func(h *reloadHome) string { return h.LuaPlugin() }, "Not done: Rex plugin, Codex hooks.\n",
			"--only rex-plugin,hooks-codex`", nil, func(h *reloadHome) (string, error) {
				return h.setup("", SetupOptions{Yes: true, Only: []string{"rex-plugin", "hooks-codex"}})
			}, []string{configReload}},
		{"another", func(h *reloadHome) string { return filepath.Join(h.Home, ".codex") }, "Not done: Codex hooks.\n",
			"--only hooks-codex`", []string{configReload}, refresh, []string{pluginRestart, configReload}}, // the fake plugin wrote no plugin.loaded
	} {
		t.Run(c.name, func(t *testing.T) {
			setVersion(t, "2.4.0")
			h := newReloadHome(t)
			hookStub(t, "codex", "codex-cli 0.177.4", "0")
			editPut(t, filepath.Join(h.Home, ".codex", "hooks.json"), "{}", 0o644)
			o := SetupOptions{Yes: true, Only: []string{"rex-plugin", "hooks-codex"}}
			var b strings.Builder
			if err := Setup(NewEnv(h.Paths, "/old/raptorpack"), o, strings.NewReader(""), &b); err != nil {
				t.Fatal(err)
			}
			h.wantCalls(configReload)
			h.loaded("2.4.0")
			setVersion(t, "2.5.0")

			mode := func(to os.FileMode) {
				if err := os.Chmod(c.folder(h), to); err != nil {
					t.Error(err)
				}
			}
			before := crashPoint
			t.Cleanup(func() { crashPoint = before })
			crashPoint = func() { mode(0o500) } // after the check of all the items
			out, replaced, err := h.refresh("", true, true)
			crashPoint = before
			mode(0o755)
			runWantErr(t, err, "permission denied")
			runWantErr(t, err, "Correct that, then run `raptorpack setup "+c.repair)
			runWant(t, out, nil, c.notDone, "Replaced the daemon")
			if replaced != 1 {
				t.Errorf("ReplaceDaemon ran %d times", replaced)
			}
			h.wantCalls(c.atOnce...)

			out, err = c.again(h)
			runWant(t, out, err, "Installed: ")
			h.rexState(Current)
			h.hookState("hooks-codex", hookBinary, Current, "")
			h.wantCalls(c.next...)
		})
	}
}

func TestRefreshReloadFails(t *testing.T) {
	h := newReloadHome(t)
	h.install20()
	h.rex.SetPlugins()
	h.rex.FailReload("init.lua:1: theirs is nil")
	out, replaced, err := h.refresh("", true, true)
	runWantErr(t, err, "theirs is nil. Correct that, then run `rex config reload`")
	runWant(t, out, nil, "Installed: Rex plugin.\n", "Replaced the daemon")
	if replaced != 1 {
		t.Errorf("ReplaceDaemon ran %d times", replaced)
	}
	h.wantCalls(configReload)

	h.rex.FailReload("")
	out, _, err = h.refresh("", true, false)
	runWant(t, out, err, "The installed items need no change.\n", "Rex has read its configuration again.\n")
	h.wantCalls(pluginRestart, configReload)
}

// A dev install stays one, also in the command that finishes a failed refresh.
func TestRefreshFailsInADevInstall(t *testing.T) {
	h := newItemHome(t)
	binary, _ := h.devCheckout()
	out, err := h.setupFrom(binary, "", SetupOptions{Yes: true, Only: []string{"rex-plugin"}, Dev: true})
	runWant(t, out, err, "Installed: Rex plugin.")
	editPut(t, h.init, "theirs()\n", 0o644) // without our block
	rex := filepath.Dir(h.init)
	before := crashPoint
	t.Cleanup(func() {
		crashPoint = before
		_ = os.Chmod(rex, 0o755)
	})
	crashPoint = func() { _ = os.Chmod(rex, 0o500) }
	_, _, err = h.refresh("", true, false)
	runWantErr(t, err, "then run `raptorpack setup --dev --only rex-plugin`")
}

func TestUpdateWrongChecksumLeavesTheInstall(t *testing.T) {
	newReleaseServer(t, "checksum")
	setVersion(t, "2.0.0")
	h := newReloadHome(t)
	h.installed()
	h.doctorDaemon("2.0.0", doctorConnected)
	binary := oldInstall(t)
	_, err := update(binary, "2.0.0", false)
	runWantErr(t, err, "doesn't have the checksum in checksums.txt")
	wantUnchanged(t, binary)
	h.rexState(Current)
	editWant(t, filepath.Join(h.LuaPlugin(), "version.lua"), "return \"2.0.0\"\n", 0o644)
	h.wantCalls()
	c, err := wire.Dial(t.Context(), h.Socket(), wire.Hello{Version: "2.0.0"})
	if err != nil {
		t.Fatalf("the daemon: %v", err)
	}
	c.Close()
}
