package raptorpack

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

func TestLuaFiles(t *testing.T) {
	onDisk, err := filepath.Glob("lua/raptorpack/*.lua")
	if err != nil {
		t.Fatal(err)
	}
	got := LuaFiles()
	want := 0
	for _, p := range onDisk {
		name := filepath.Base(p)
		if strings.HasPrefix(name, "test_") {
			continue
		}
		want++
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if embedded, ok := got[name]; !ok || !bytes.Equal(embedded, data) {
			t.Errorf("%s isn't embedded as it is on disk", name)
		}
	}
	if want == 0 || len(got) != want {
		t.Errorf("LuaFiles has %d files, want %d", len(got), want)
	}
}

func TestPluginFilesHasEachPlugin(t *testing.T) {
	got := PluginFiles()
	var market struct {
		Plugins []struct{ Name, Source string }
	}
	if err := json.Unmarshal(got[".claude-plugin/marketplace.json"], &market); err != nil {
		t.Fatal(err)
	}
	if len(market.Plugins) == 0 {
		t.Fatal("marketplace.json names no plugins")
	}
	for _, p := range market.Plugins {
		if manifest := path.Join(p.Source, ".claude-plugin/plugin.json"); got[manifest] == nil {
			t.Errorf("%s: no %s", p.Name, manifest)
		}
	}
}

func TestPluginFilesLeavesOut(t *testing.T) {
	for p := range PluginFiles() {
		name := path.Base(p)
		if name == "test.sh" || name == ".DS_Store" || strings.HasSuffix(name, ".go") || strings.HasSuffix(name, ".tmp") {
			t.Errorf("%s is in PluginFiles", p)
		}
	}
}

func TestPluginFilesAreTracked(t *testing.T) {
	out, err := exec.Command("git", "ls-files", "-z", "--", "plugins", ".claude-plugin").Output()
	if err != nil {
		t.Skipf("no git or no repository: %v", err)
	}
	tracked := map[string]bool{}
	for p := range strings.SplitSeq(string(out), "\x00") {
		tracked[p] = true
	}
	for p := range PluginFiles() {
		if !tracked[p] {
			t.Errorf("git doesn't track %s", p)
		}
	}
}
