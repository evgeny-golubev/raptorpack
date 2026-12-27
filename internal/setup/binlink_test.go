package setup

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// linkBinary puts a raptorpack outside the home folder, as `make build` does.
func (h itemHome) linkBinary() string {
	h.t.Helper()
	path := filepath.Join(filepath.Dir(h.Home), "build", "raptorpack")
	editPut(h.t, path, "#!/bin/sh\nexit 1\n", 0o755)
	return path
}

func (h itemHome) binLink() string { return filepath.Join(h.Home, ".local", "bin", "raptorpack") }

// loginPath makes this the PATH of the login shell.
func (h itemHome) loginPath(folders ...string) {
	h.t.Helper()
	h.t.Setenv("SHELL", shellStub(h.t, "echo '"+strings.Join(folders, ":")+"'"))
}

func (h itemHome) wantNoBinLink(binary string) {
	h.t.Helper()
	items, err := Items(NewEnv(h.Paths, binary))
	if err != nil {
		h.t.Fatal(err)
	}
	if slices.ContainsFunc(items, func(it Item) bool { return it.ID == "bin-link" }) {
		h.t.Error("a bin-link item")
	}
}

var onlyBinLink = SetupOptions{Yes: true, Only: []string{"bin-link"}}

func TestBinLink(t *testing.T) {
	h := newItemHome(t)
	binary := h.linkBinary()
	before := h.snapshot()
	h.hookState("bin-link", binary, Absent, "")
	out, err := h.setupFrom(binary, "", onlyBinLink)
	runWant(t, out, err, "Create the link "+h.binLink()+" -> "+binary+"\n", "Installed: Command link.",
		"Next steps:\n- Your login shell doesn't look for programs in "+filepath.Dir(h.binLink())+".")
	h.wantLink(h.binLink(), binary)

	// With the folder on the login PATH, or when that is unknown, there is no hint.
	for _, shell := range []string{shellStub(t, "echo /usr/bin:"+filepath.Dir(h.binLink())), ""} {
		t.Setenv("SHELL", shell)
		h.hookState("bin-link", binary, Current, "")
		if note := h.hookItem("bin-link", binary).Note; note != "" {
			t.Errorf("note %q", note)
		}
	}

	// Another binary takes it over.
	newer := brewPrefix(t, "2.5.0")
	out, err = h.setupFrom(caskBinary(newer, "2.5.0"), "", onlyBinLink)
	runWant(t, out, err, "Installed: Command link.")
	h.wantLink(h.binLink(), filepath.Join(newer, "bin", "raptorpack"))
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Command link.")
	h.wantSnapshot(before)
}

func TestBinLinkGone(t *testing.T) {
	h := newItemHome(t)
	binary := h.linkBinary()
	h.hookApply("bin-link", binary)
	if err := os.Remove(h.binLink()); err != nil {
		t.Fatal(err)
	}
	doctorRex(t)
	h.problems(Doctor(t.Context(), NewEnv(h.Paths, binary), doctorVersion),
		[2]string{"Command link: it was installed, but nothing of it is there", "Run `raptorpack setup --only bin-link`."})
}

func TestBinLinkOverACheckout(t *testing.T) {
	h := newLinkedHome(t)
	binary := h.linkBinary()
	h.loginPath(filepath.Dir(h.binLink()))
	theirs, backup := filepath.Join(h.clone, "bin", "raptorpack"), filepath.Join(h.Home, "older")
	editPut(t, theirs, "#!/bin/sh\nexit 1\n", 0o755)
	h.link(theirs, h.binLink())
	h.link(backup, h.binLink()+backupSuffix)
	checkout := h.checkoutSnapshot()

	out, err := h.setupFrom(binary, "", onlyBinLink)
	runWant(t, out, err, "Replace the link "+h.binLink()+" -> "+theirs+" by a link to "+binary+"\n", "Installed: Command link.")
	h.wantLink(h.binLink(), binary)
	h.wantLink(h.binLink()+backupSuffix, backup)

	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Put back the link "+h.binLink()+" -> "+theirs+"\n")
	h.wantLink(h.binLink(), theirs)
	h.wantLink(h.binLink()+backupSuffix, backup)
	h.wantCheckout(checkout)
}

// What leads to this binary already is the user's, and stays.
func TestBinLinkInPlace(t *testing.T) {
	for name, prepare := range map[string]func(h itemHome) (binary string){
		"the binary itself": func(h itemHome) string {
			editPut(h.t, h.binLink(), "#!/bin/sh\nexit 1\n", 0o755)
			return h.binLink()
		},
		"a relative link": func(h itemHome) string {
			binary := h.linkBinary()
			h.link("../../../build/raptorpack", h.binLink())
			return binary
		},
		"called through a relative link": func(h itemHome) string {
			h.linkBinary()
			h.link("../../../build/raptorpack", h.binLink())
			return h.binLink()
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newItemHome(t)
			binary := prepare(h)
			before := h.snapshot()
			for _, folder := range []string{"/usr/bin", filepath.Dir(h.binLink())} {
				h.loginPath(folder)
				h.hookState("bin-link", binary, Current, "")
				out, err := h.setupFrom(binary, "", onlyBinLink)
				runWant(t, out, err, "Nothing to change.")
			}
			out, err := h.uninstall("", UninstallOptions{Yes: true})
			runWant(t, out, err, "No item is installed.")
			h.wantSnapshot(before)
		})
	}
}

func TestBinLinkForeignFile(t *testing.T) {
	h := newItemHome(t)
	binary := h.linkBinary()
	editPut(t, h.binLink(), "mine", 0o755)
	h.loginPath(filepath.Dir(h.binLink()))
	h.hookState("bin-link", binary, Unavailable, h.binLink()+" is there already")
	_, err := h.setupFrom(binary, "", onlyBinLink)
	runWantErr(t, err, "can't be installed: "+h.binLink())
	editWant(t, h.binLink(), "mine", 0o755)
}

func TestBinLinkInALinkedFolder(t *testing.T) {
	h := newItemHome(t)
	binary := h.linkBinary()
	if err := os.MkdirAll(filepath.Join(h.Home, "dotfiles", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	h.link("../dotfiles/bin", filepath.Dir(h.binLink()))
	before := h.snapshot()
	h.hookState("bin-link", binary, Unavailable, "nothing is changed behind a linked folder")
	_, err := h.setupFrom(binary, "", onlyBinLink)
	runWantErr(t, err, "can't be installed: ")
	h.wantSnapshot(before)
}

func TestBinLinkNotNeeded(t *testing.T) {
	h := newItemHome(t)
	prefix := brewPrefix(t, "2.5.0")
	brew, cask := filepath.Join(prefix, "bin"), caskBinary(prefix, "2.5.0")
	other := t.TempDir()
	editPut(t, filepath.Join(other, "raptorpack"), "x", 0o755)
	notAProgram := t.TempDir()
	editPut(t, filepath.Join(notAProgram, "raptorpack"), "x", 0o644)

	// Which one a relative folder has depends on where the shell is.
	t.Chdir(filepath.Dir(other))
	h.loginPath(notAProgram, filepath.Base(other), brew)
	h.wantNoBinLink(cask)
	h.loginPath(notAProgram, brew, other)
	h.wantNoBinLink(cask)
	h.wantNoBinLink(filepath.Join(brew, "raptorpack"))
	h.loginPath(other, brew)
	h.hookState("bin-link", cask, Absent, "")
	t.Setenv("SHELL", shellStub(t, "echo welcome"))
	h.wantNoBinLink(cask)

	// Once made, the link stays the item's.
	h.loginPath(other)
	h.hookApply("bin-link", cask)
	h.loginPath(brew)
	h.hookState("bin-link", cask, Current, "")
}

// The files name the same binary, whichever way setup is called.
func TestBinLinkKeepsThePathOfTheHooks(t *testing.T) {
	prefix := brewPrefix(t, "2.5.0")
	for name, binary := range map[string]string{"a build": "", "a cask": caskBinary(prefix, "2.5.0")} {
		t.Run(name, func(t *testing.T) {
			h := newItemHome(t)
			if binary == "" {
				binary = h.linkBinary()
			}
			hookStub(t, "claude", "2.1.347 (Claude Code)", "0")
			o := SetupOptions{Yes: true, Only: []string{"bin-link", "hooks-claude", "statusline-claude"}}
			out, err := h.setupFrom(binary, "", o)
			runWant(t, out, err, "Installed: ")
			installed := h.snapshot()
			out, err = h.setupFrom(h.binLink(), "", o)
			runWant(t, out, err, "Nothing to change.")
			h.wantSnapshot(installed)
		})
	}
}

// A link of the user's to the command link is no other binary: with it as the
// target, both would lead to each other.
func TestBinLinkBehindAnotherLink(t *testing.T) {
	for name, second := range map[string]func(h itemHome) string{
		"a link": func(h itemHome) string {
			path := filepath.Join(filepath.Dir(h.Home), "bin", "raptorpack")
			h.link(h.binLink(), path)
			return path
		},
		"links with another name, one relative": func(h itemHome) string {
			folder := filepath.Join(filepath.Dir(h.Home), "bin")
			h.link(h.binLink(), filepath.Join(folder, "rp"))
			h.link("rp", filepath.Join(folder, "raptor"))
			return filepath.Join(folder, "raptor")
		},
		"relative links in a linked folder": func(h itemHome) string {
			folder := filepath.Join(filepath.Dir(h.Home), "deep", "er", "bin")
			h.link("../../../home/.local/bin/raptorpack", filepath.Join(folder, "raptorpack"))
			linked := filepath.Join(filepath.Dir(h.Home), "bin")
			h.link(folder, linked)
			return filepath.Join(linked, "raptorpack")
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newItemHome(t)
			binary := h.linkBinary()
			hookStub(t, "claude", "2.1.347 (Claude Code)", "0")
			o := SetupOptions{Yes: true, Only: []string{"bin-link", "hooks-claude"}}
			out, err := h.setupFrom(binary, "", o)
			runWant(t, out, err, "Installed: ")
			path := second(h)
			if _, err := os.Stat(path); err != nil {
				t.Fatal(err)
			}
			installed := h.snapshot()

			out, err = h.setupFrom(path, "", o)
			runWant(t, out, err, "Nothing to change.")
			var refreshed strings.Builder
			replace := func() (bool, error) { return false, nil }
			err = Refresh(NewEnv(h.Paths, path), RefreshOptions{Yes: true, ReplaceDaemon: replace}, strings.NewReader(""), &refreshed)
			runWant(t, refreshed.String(), err, "The installed items need no change.")
			h.wantLink(h.binLink(), binary)
			h.wantSnapshot(installed)
		})
	}
}

// A relative link in a linked folder leads from the real one.
func TestBinLinkRelativeInALinkedFolder(t *testing.T) {
	h := newItemHome(t)
	binary := h.linkBinary()
	dotfiles := filepath.Join(filepath.Dir(h.Home), "dotfiles")
	h.link("../build/raptorpack", filepath.Join(dotfiles, "raptorpack"))
	h.link(dotfiles, filepath.Dir(h.binLink()))
	second := filepath.Join(filepath.Dir(h.Home), "bin", "raptorpack")
	h.link(h.binLink(), second)
	want, err := os.Stat(binary)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{h.binLink(), second} {
		if got := NewEnv(h.Paths, path).bin(); !sameFile(got, want) {
			t.Errorf("from %s the binary is %s, want %s", path, got, binary)
		}
	}
}

func TestNoBinLinkInATrial(t *testing.T) {
	normal, trial := newTrial(t)
	binary := normal.linkBinary()
	trial.hookState("bin-link", binary, Unavailable, notInTrial())
	_, err := trial.setupFrom(binary, "", onlyBinLink)
	runWantErr(t, err, "can't be installed: "+notInTrial())
	if _, err := os.Lstat(trial.binLink()); !os.IsNotExist(err) {
		t.Errorf("a link: %v", err)
	}
}
