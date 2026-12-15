package setup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	crashInstall = iota
	crashUpdate
	crashReplace // a first install over the user's own whole files
	crashLinks   // the same, and all the user's files are links
)

// crash does the first part of what Apply does, as if raptorpack was killed
// then. It returns false when there are fewer parts than that.
func crash(t *testing.T, it Item, parts int) bool {
	t.Helper()
	p, err := it.Plan()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range p {
		it.record.begin(it.ID, s)
	}
	todo := []func() error{it.record.save}
	for _, s := range p {
		if s.backup {
			todo = append(todo, s.file.fileBackup)
			s.backup = false
		}
		if s.changed {
			todo = append(todo, s.write)
		}
	}
	if parts > len(todo) {
		return false
	}
	for _, do := range todo[:parts] {
		if err := do(); err != nil {
			t.Fatal(err)
		}
	}
	return true
}

func TestCrash(t *testing.T) {
	// Each returns the item as another version has it.
	released := func(h itemHome, version int) []Item {
		return h.crashItems(Items(NewEnv(h.Paths, fmt.Sprintf("/v%d/raptorpack", version))))
	}
	items := map[string]func(h itemHome, version int) []Item{
		"rex-plugin": released, "hooks-claude": released, "hooks-pi": released,
		// An update changes, adds, drops and moves something.
		"test": func(h itemHome, version int) []Item {
			return h.crashItems(withRecord(h.Paths, []Item{{ID: "test", Title: "Test", changes: []change{
				wholeFile(h.lua, fmt.Appendf(nil, "lua %d", version)),
				markedBlock(h.init, "--", fmt.Sprint("load ", version)),
				jsonEntries(h.json, itemHook("Stop", version), itemHook(fmt.Sprint("Only", version), 1)),
				wholeFile(filepath.Join(h.Home, fmt.Sprint("folder", version), "x"), []byte("x")),
			}}}))
		},
	}
	for id, load := range items {
		for kind, name := range []string{"install", "update", "replace", "links"} {
			for parts, more := 1, true; more; parts++ {
				for _, finish := range []bool{true, false} {
					t.Run(fmt.Sprintf("%s/%s/%d/setup=%t", id, name, parts, finish), func(t *testing.T) {
						h, _ := newRunHome(t)
						h.t = t
						hookStub(t, "pi", "0.62.0", "0")
						pi := filepath.Join(h.Home, ".pi", "agent", "extensions", "raptorpack.ts")
						theirs := map[string]string{h.json: runSettings, h.init: "theirs()"}
						if own := map[string]string{"rex-plugin": h.lua, "hooks-pi": pi, "test": h.lua}[id]; kind >= crashReplace && own != "" {
							theirs[own] = "mine"
							editPut(t, own, "mine", 0o644)
						}
						if kind == crashLinks {
							targets := map[string]string{}
							for path, data := range theirs {
								target := filepath.Join(h.Home, "dot", filepath.Base(path))
								targets[target] = data
								editPut(t, target, data, 0o644)
								if err := os.Remove(path); err != nil {
									t.Fatal(err)
								}
								h.link(target, path)
							}
							theirs = targets
						}
						before := h.snapshot()
						only := SetupOptions{Yes: true, Only: []string{id}}
						var out strings.Builder
						if kind == crashUpdate {
							if err := install(load(h, 1), only, strings.NewReader(""), &out); err != nil {
								t.Fatal(err)
							}
						}
						find := func() Item {
							for _, it := range load(h, 2) {
								if it.ID == id {
									return it
								}
							}
							t.Fatal("no item")
							return Item{}
						}
						if more = crash(t, find(), parts); !more {
							return
						}

						if finish {
							err := install(load(h, 2), only, strings.NewReader(""), &out)
							runWant(t, out.String(), err)
							if s, reason := find().State(); s != Current {
								t.Errorf("state %s, %s", s, reason)
							}
							list, err := os.ReadFile(h.Installed())
							if err != nil || strings.Contains(string(list), "Unfinished") || strings.Contains(string(list), "/v1/") {
								t.Errorf("the list isn't clean: %s, %v", list, err)
							}
						}
						for path, data := range theirs {
							now, err := os.ReadFile(path)
							backup, backupErr := os.ReadFile(path + backupSuffix)
							if err != nil || string(now) != data && (backupErr != nil || string(backup) != data) {
								t.Errorf("%s changed, and its backup is %q, %v", path, backup, errors.Join(err, backupErr))
							}
						}
						err := uninstall(load(h, 2), h.Paths, UninstallOptions{Yes: true}, func() error { return nil }, strings.NewReader(""), &out)
						runWant(t, out.String(), err)
						h.wantSnapshot(before)
					})
				}
			}
		}
	}
}

func (h itemHome) crashItems(items []Item, err error) []Item {
	h.t.Helper()
	if err != nil {
		h.t.Fatal(err)
	}
	return items
}
