package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

// brewPrefix makes a Homebrew folder with a cask folder for each version, and
// its bin link to the last one. Paths are without links, as LastingPath gives them.
func brewPrefix(t *testing.T, versions ...string) string {
	t.Helper()
	prefix, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(prefix, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, v := range versions {
		editPut(t, caskBinary(prefix, v), "#!/bin/sh\n[ \"$1\" = version ] && echo 'raptorpack "+v+"' && exit\necho "+v+" \"$*\"\n", 0o755)
	}
	brewLink(t, prefix, versions[len(versions)-1])
	return prefix
}

func caskBinary(prefix, version string) string {
	return filepath.Join(prefix, "Caskroom", "raptorpack", version, "raptorpack")
}

func brewLink(t *testing.T, prefix, version string) {
	t.Helper()
	link := filepath.Join(prefix, "bin", "raptorpack")
	_ = os.Remove(link)
	if err := os.Symlink(caskBinary(prefix, version), link); err != nil {
		t.Fatal(err)
	}
}

func TestLastingPathOutsideHomebrew(t *testing.T) {
	testenv.Isolate(t)
	dir := t.TempDir()
	plain := filepath.Join(dir, "raptorpack")
	editPut(t, plain, "x", 0o755)
	link := filepath.Join(dir, "rp")
	if err := os.Symlink(plain, link); err != nil {
		t.Fatal(err)
	}
	// A folder named like Homebrew's, but without its bin link.
	lone := filepath.Join(dir, "Caskroom", "raptorpack", "2.0.0", "raptorpack")
	editPut(t, lone, "x", 0o755)
	for _, path := range []string{"/opt/my tools/raptorpack", plain, link, lone} {
		if got := LastingPath(path); got != path {
			t.Errorf("LastingPath(%q) = %q", path, got)
		}
	}
}

func TestLastingPathUnderHomebrew(t *testing.T) {
	testenv.Isolate(t)
	prefix := brewPrefix(t, "2.0.0")
	want := filepath.Join(prefix, "bin", "raptorpack")
	for _, path := range []string{caskBinary(prefix, "2.0.0"), want} {
		if got := LastingPath(path); got != want {
			t.Errorf("LastingPath(%q) = %q, want %q", path, got, want)
		}
	}

	// A bin link to another raptorpack doesn't make the cask's lasting.
	other := filepath.Join(t.TempDir(), "raptorpack")
	editPut(t, other, "x", 0o755)
	if err := os.Remove(want); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, want); err != nil {
		t.Fatal(err)
	}
	if got := LastingPath(caskBinary(prefix, "2.0.0")); got != caskBinary(prefix, "2.0.0") {
		t.Errorf("with a foreign link: %q", got)
	}
}

// The items name the bin link, so an upgrade leaves them current, and Codex
// needn't trust its hooks again.
func TestItemsKeepTheirPathAfterAnUpgrade(t *testing.T) {
	h := newItemHome(t)
	hookStub(t, "codex", "codex-cli 0.177.4", "0")
	hookStub(t, "claude", "2.1.69 (Claude Code)", "0")
	hookStub(t, "pi", "0.62.0", "0")
	prefix := brewPrefix(t, "2.0.0", "2.1.0")
	brewLink(t, prefix, "2.0.0")
	link := filepath.Join(prefix, "bin", "raptorpack")

	ids := []string{"hooks-codex", "rex-plugin", "statusline-claude", "hooks-pi"}
	for _, id := range ids {
		h.hookApply(id, caskBinary(prefix, "2.0.0"))
	}
	for _, path := range []string{
		filepath.Join(h.Home, ".codex", "hooks.json"), h.init,
		filepath.Join(h.Home, ".claude", "settings.json"), filepath.Join(h.Home, ".pi", "agent", "extensions", "raptorpack.ts"),
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), link) || strings.Contains(string(data), "2.0.0") {
			t.Errorf("%s doesn't name only %s:\n%s", path, link, data)
		}
	}

	brewLink(t, prefix, "2.1.0")
	if err := os.RemoveAll(filepath.Dir(caskBinary(prefix, "2.0.0"))); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		h.hookState(id, caskBinary(prefix, "2.1.0"), Current, "")
	}
}
