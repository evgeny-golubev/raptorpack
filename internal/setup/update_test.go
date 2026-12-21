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
	testenv.Isolate(t)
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
	runWantErr(t, err, "the installed items weren't refreshed: exit status 3. Run `raptorpack update` again")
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
	prefix := brewPrefix(t, "2.0.0", "2.1.0")
	brewLink(t, prefix, "2.0.0")
	brewStub(t, prefix, "2.0.0", "2.1.0")
	editPut(t, caskBinary(prefix, "2.1.0"), "#!/bin/sh\nexit 1\n", 0o755)
	out, err := update(caskBinary(prefix, "2.0.0"), "2.0.0", false)
	runWantErr(t, err, "the RaptorPack that brew upgrade installed doesn't run: exit status 1")
	if strings.Contains(out, "Installed") {
		t.Errorf("out:\n%s", out)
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
	testenv.Isolate(t)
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
	o := SetupOptions{Yes: true, Only: []string{"rex-plugin", "hooks-claude", "hooks-codex"}}
	if err := Setup(NewEnv(h.Paths, "/old/raptorpack"), o, strings.NewReader(""), &out); err != nil {
		t.Fatalf("%v:\n%s", err, out.String())
	}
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
		"Trust the hooks in Codex", "Replaced the daemon, and Hub agents keep running.", "close them and open them again",
		"Toggle Crabs strips off and on with `raptorpack strip toggle`")
	if strings.Contains(out, "Make these changes?") || strings.Contains(out, "Changes plugin") {
		t.Errorf("it asked about outdated items, or offered a plugin:\n%s", out)
	}
	if replaced != 1 {
		t.Errorf("ReplaceDaemon ran %d times", replaced)
	}
	h.hookState("hooks-claude", hookBinary, Current, "")
	h.hookState("hooks-codex", hookBinary, Current, "")
	h.hookState("rex-plugin", hookBinary, Edited, "")
	h.hookState("plugin-changes", hookBinary, Absent, "")
	h.hookState("statusline-claude", hookBinary, Unavailable, "")

	out, _, err = h.refresh("y\n", false, true)
	runWant(t, out, err, "Installed: Rex plugin.\n", "Run `rex config reload`.")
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
	runWant(t, out, err, "The installed items need no change.\n")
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
