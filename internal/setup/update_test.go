package setup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

const (
	oldBinary = "#!/bin/sh\necho old \"$*\"\n"
	newBinary = "#!/bin/sh\necho new \"$*\"\n"
)

// releaseServer serves release 2.1.0 with newBinary, as GitHub does. broken
// changes what it serves: "checksum" or "cut".
type releaseServer struct {
	archives atomic.Int32 // downloads of the archive
}

func newReleaseServer(t *testing.T, broken string) *releaseServer {
	t.Helper()
	testenv.Isolate(t)
	archive := releaseArchive(t, newBinary)
	name := fmt.Sprintf("raptorpack_2.1.0_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	sum := sha256.Sum256(archive)
	if broken == "checksum" {
		sum = sha256.Sum256([]byte("another"))
	}
	sums := "0123  raptorpack_2.1.0_linux_other.tar.gz\n" + hex.EncodeToString(sum[:]) + "  " + name + "\n"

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

func releaseArchive(t *testing.T, binary string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range []struct{ name, data string }{{"README.md", "read me"}, {"raptorpack", binary}} {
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
	var out strings.Builder
	o := UpdateOptions{Check: check, Yes: true, Binary: binary, Version: version}
	err := Update(context.Background(), o, strings.NewReader(""), &out, &out)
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
	runWant(t, out, err, "Installed raptorpack 2.1.0.\n", "new update --refresh --yes\n")
	editWant(t, binary, newBinary, 0o755)
	editWantNames(t, binary, "raptorpack")
	if n := s.archives.Load(); n != 1 {
		t.Errorf("%d downloads", n)
	}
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
		runWant(t, out, err, "raptorpack "+version+" is the latest version.\n")
		wantUnchanged(t, binary)
		if n := s.archives.Load(); n != 0 {
			t.Errorf("%s: %d downloads", version, n)
		}
	}
}

func TestUpdateCheck(t *testing.T) {
	s := newReleaseServer(t, "")
	binary := oldInstall(t)
	out, err := update(binary, "2.0.0", true)
	runWant(t, out, err, "raptorpack 2.1.0 is out, and this one is 2.0.0. Run `raptorpack update` to install it.\n", "/tag/v2.1.0\n")
	wantUnchanged(t, binary)
	if n := s.archives.Load(); n != 0 {
		t.Errorf("%d downloads", n)
	}
}

func TestUpdateFails(t *testing.T) {
	for _, c := range []struct{ name, broken, want string }{
		{"wrong checksum", "checksum", "nothing was changed, since raptorpack_2.1.0_"},
		{"broken download", "cut", "nothing was changed: "},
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
	_, err := update(binary, "dev", false)
	runWantErr(t, err, "this raptorpack is a build of its own, dev, so update leaves it. The latest release is 2.1.0")
	wantUnchanged(t, binary)
}

// brewStub upgrades the cask from 2.0.0 to 2.1.0 as Homebrew does, or with
// stays, installs nothing.
func brewStub(t *testing.T, prefix string, stays bool) {
	t.Helper()
	script := "#!/bin/sh\n[ \"$*\" = \"upgrade raptorpack\" ] || exit 9\necho brew \"$*\"\n"
	if !stays {
		script += fmt.Sprintf("/bin/ln -sfh '%s' '%s/bin/raptorpack' && /bin/rm -r '%s'\n",
			caskBinary(prefix, "2.1.0"), prefix, filepath.Dir(caskBinary(prefix, "2.0.0")))
	}
	editPut(t, filepath.Join(prefix, "bin", "brew"), script, 0o755)
}

func TestUpdateHomebrew(t *testing.T) {
	for _, called := range []string{"versioned folder", "bin link"} {
		t.Run(called, func(t *testing.T) {
			s := newReleaseServer(t, "")
			prefix := brewPrefix(t, "2.0.0", "2.1.0")
			brewLink(t, prefix, "2.0.0")
			brewStub(t, prefix, false)
			binary := caskBinary(prefix, "2.0.0")
			if called == "bin link" {
				binary = filepath.Join(prefix, "bin", "raptorpack")
			}
			out, err := update(binary, "2.0.0", false)
			runWant(t, out, err, "brew upgrade raptorpack\nInstalled raptorpack 2.1.0.\n2.1.0 update --refresh --yes\n")
			if n := s.archives.Load(); n != 0 {
				t.Errorf("%d downloads", n)
			}
		})
	}
}

func TestUpdateHomebrewWithoutANewVersion(t *testing.T) {
	newReleaseServer(t, "")
	prefix := brewPrefix(t, "2.0.0")
	brewStub(t, prefix, true)
	out, err := update(caskBinary(prefix, "2.0.0"), "2.0.0", false)
	runWantErr(t, err, "brew upgrade raptorpack installed no new version")
	if strings.Contains(out, "Installed") {
		t.Errorf("out:\n%s", out)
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
	var b strings.Builder
	replace := func() (bool, error) {
		replaced++
		return running, nil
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
		"Trust the hooks in Codex", "Replaced the daemon, and Hub agents keep running.", "close them and open them again")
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
