package changes

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

var update = flag.Bool("update", false, "write the golden files anew")

var allScopes = []scope{lastTurn, uncommitted, onBranch}

// drawn is the view as the app gets it, through the protocol.
func drawn(t *testing.T, v view, cols int) (plugin.Render, []item) {
	t.Helper()
	sent, items := v.draw(cols)
	line, err := plugin.Encode(sent)
	if err != nil {
		t.Fatal(err)
	}
	m, err := plugin.NewReader(bytes.NewReader(line)).Read()
	if err != nil {
		t.Fatal(err)
	}
	got := m.(plugin.Render)
	if len(got.Rows) != len(sent.Rows) {
		t.Errorf("%d of %d rows arrived", len(got.Rows), len(sent.Rows))
	}
	for _, row := range uiRows(got) {
		width := row.Width()
		framed := strings.ContainsAny(row.String(), "╭│╰")
		if width > cols || framed && width != cols {
			t.Errorf("%d columns in %d: %q", width, cols, row)
		}
	}
	return got, items
}

func uiRows(r plugin.Render) []ui.Row {
	var out []ui.Row
	for _, row := range r.Rows {
		out = append(out, row.UI(ui.ThemeOf(agent.Claude)))
	}
	return out
}

func screen(t *testing.T, v view, cols int) string {
	t.Helper()
	r, _ := drawn(t, v, cols)
	return ui.Plain(uiRows(r))
}

// golden compares the view at 30, 40 and 80 columns with
// testdata/<name>.<columns>.txt.
func golden(t *testing.T, name string, v view) {
	t.Helper()
	for _, cols := range []int{30, 40, 80} {
		file := filepath.Join("testdata", fmt.Sprintf("%s.%d.txt", name, cols))
		got := screen(t, v, cols)
		if *update {
			if err := os.MkdirAll("testdata", 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(file)
		if errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("no %s: run go test ./internal/plugins/changes -run '^%s$' -update, and check the file", file, t.Name())
		} else if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%s:\n%s\nwant:\n%s", file, got, want)
		}
	}
}

func uncommittedView() view {
	s := parseStatus("## feature/x\x00 M a.go\x00R  new.go\x00old.go\x00?? docs/guide/start.md\x00" +
		"MM internal/ui/box.go\x00 D internal/ui/old.go\x00?? internal/cli/cli.go\x00UU go.mod\x00")
	l := s.uncommitted()
	l.scopes, l.scope, l.added, l.removed = allScopes, uncommitted, 128, 7
	return view{listing: l, title: "feature/x"}
}

func branchView(paths ...string) view {
	var rows []row
	for _, p := range paths {
		rows = append(rows, row{path: p, mark: "M", mode: "base"})
	}
	return view{title: "feature/x", tree: true, listing: listing{
		scopes: allScopes, scope: onBranch, groups: groupsOf(group{"Changed", rows}),
		note: "No changes on this branch.", versus: "main",
	}}
}

func find(t *testing.T, items []item, path string) item {
	t.Helper()
	i := slices.IndexFunc(items, func(it item) bool { return it.folder == path || it.row.path == path })
	if i < 0 {
		t.Fatalf("no %q in the items", path)
	}
	return items[i]
}

func TestListGolden(t *testing.T) {
	v := uncommittedView()
	_, items := v.draw(40)
	v.selected = find(t, items, "internal/ui/old.go").id
	golden(t, "list", v)
}

func TestTreeGolden(t *testing.T) {
	v := uncommittedView()
	v.tree = true
	_, items := v.draw(40)
	v.selected = find(t, items, "internal/ui/box.go").id
	golden(t, "tree", v)
}

func TestFoldsGolden(t *testing.T) {
	v := branchView("src/cart/a.ts", "src/cart/b.ts", "src/ui/c.ts", "z.ts", "lib/deep/er/x.ts", "lib/y.ts")
	v.folded = map[string]bool{"src/cart": true, "lib": true, "gone": true}
	_, items := v.draw(40)
	v.selected = find(t, items, "src/cart").id
	golden(t, "folds", v)
}

func TestLongPathGolden(t *testing.T) {
	folder := strings.Repeat("a long folder/", 4)
	v := view{title: "feature/" + strings.Repeat("long-", 20), listing: listing{
		scopes: allScopes, scope: lastTurn, added: 12345, removed: 6789,
		groups: []group{{"Changed", []row{
			{path: folder + awkward, mark: "M", mode: "head", turn: plugin.TurnFile{Cut: true}},
			{path: folder + strings.Repeat("日本語", 30), mark: "A", mode: patchMode},
			{path: "short", mark: "D", mode: "head", turn: plugin.TurnFile{Cut: true}},
			{path: "/tmp/\x1b[31mred", mark: "A", mode: patchMode},
		}}},
	}}
	golden(t, "long_path_list", v)
	v.tree = true
	golden(t, "long_path_tree", v)
}

func TestEmptyGolden(t *testing.T) {
	golden(t, "empty", branchView())
	v := branchView()
	v.problem = "No main or master branch to compare with."
	golden(t, "problem", v)
	v = branchView("src/a.ts")
	v.problem = "git: exit status 128: fatal: bad object HEAD"
	golden(t, "problem_and_rows", v)
	golden(t, "outside_git", view{title: "notes", listing: listing{
		scopes: []scope{lastTurn}, scope: lastTurn, note: "No edits since your last prompt.",
	}})
}

func TestTreeOrder(t *testing.T) {
	for _, c := range []struct {
		name  string
		paths []string
		want  string
	}{
		{
			"folders first", []string{"z.ts", "a.ts", "lib/x.ts", "lib/sub/y.ts", "lib/a.ts", "lib-b/k.ts", "app/m.ts"},
			"app app/m.ts lib lib/sub lib/sub/y.ts lib/a.ts lib/x.ts lib-b lib-b/k.ts a.ts z.ts",
		},
		{"a file that became a folder", []string{"a", "a/b", "c/d"}, "a a/b c c/d a"},
		{"outside the repository", []string{"tmp/x", "/tmp/x", "~/x"}, "/tmp /tmp/x tmp tmp/x ~ ~/x"},
		{"a repository inside", []string{"lib/inner/", "inner/"}, "lib lib/inner/ inner/"},
		{"odd ones", []string{"", "/", "a//b"}, "a a//b  /"},
	} {
		_, items := branchView(c.paths...).draw(40)
		var got []string
		for _, it := range items {
			got = append(got, it.folder+it.row.path)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// styleOf is the style of the first span with the text.
func styleOf(t *testing.T, r plugin.Render, text string) string {
	t.Helper()
	for _, row := range r.Rows {
		for _, s := range row {
			if strings.TrimSpace(s.Text) == text {
				return s.Style
			}
		}
	}
	t.Fatalf("no span %q", text)
	return ""
}

func TestStyles(t *testing.T) {
	v := uncommittedView()
	v.groups[0].rows[0].turn.Cut = true
	r, _ := drawn(t, v, 80)
	for text, want := range map[string]string{
		"feature/x": "accent bold", "+128": "add", "−7": "del", "≣": "dim",
		"Uncommitted": "reverse", "Branch": "dim", "Staged": "accent bold",
		"A": "add bold", "D": "del bold", "R": "accent bold", "U": "error bold", "M": "warn bold",
		"cut": "warn", "internal/ui": "dim",
	} {
		if got := styleOf(t, r, text); got != want {
			t.Errorf("%s is %q, want %q", text, got, want)
		}
	}
	v.tree = true
	if r, _ = drawn(t, v, 80); styleOf(t, r, "≣") != "accent" {
		t.Error("the switch doesn't show that the tree is on")
	}
}

func TestClicks(t *testing.T) {
	for _, cols := range []int{30, 80} {
		for _, tree := range []bool{false, true} {
			v := uncommittedView()
			v.tree = tree
			r, items := drawn(t, v, cols)
			var ids []string
			for _, row := range r.Rows {
				for _, s := range row {
					if s.ID != "" && !slices.Contains(ids, s.ID) {
						ids = append(ids, s.ID)
					}
				}
			}
			want := []string{"tree", "scope:Last Turn", "scope:Uncommitted", "scope:Branch"}
			for _, it := range items {
				want = append(want, it.id)
			}
			if !slices.Equal(ids, want) {
				t.Errorf("%d columns, tree %t:\ngot  %q\nwant %q", cols, tree, ids, want)
			}
		}
	}
}

func TestSelected(t *testing.T) {
	for _, cols := range []int{30, 80} {
		v := branchView("src/a.ts", "src/b.ts", "z.ts")
		_, items := v.draw(cols)
		for _, it := range items {
			v.selected = it.id
			r, _ := drawn(t, v, cols)
			if r.Pinned != 4 {
				t.Errorf("%d pinned rows", r.Pinned)
			}
			if s := r.Selected; s == nil || s[0] != s[1] || !strings.Contains(uiRows(r)[s[0]].String(), "› ") {
				t.Errorf("%d columns: %s%s is selected in %v", cols, it.folder, it.row.path, s)
			}
		}
		v.selected = find(t, items, "src/a.ts").id
		v.folded = map[string]bool{"src": true}
		if r, _ := drawn(t, v, cols); r.Selected != nil {
			t.Errorf("a hidden file is selected in %v", r.Selected)
		}
	}
}

func TestItemIDs(t *testing.T) {
	// The same path twice, and two that JSON would make the same.
	v := branchView("a", "\xff", "\xfe", "b/c")
	v.groups[0].rows = append(v.groups[0].rows, row{path: "a", mark: "A", mode: "untracked"})
	for _, v.tree = range []bool{false, true} {
		_, items := v.draw(40)
		ids := map[string]bool{}
		for _, it := range items {
			ids[it.id] = true
		}
		if len(ids) != len(items) {
			t.Errorf("tree %t: %d IDs for %d items", v.tree, len(ids), len(items))
		}
	}
	u := uncommittedView()
	_, items := u.draw(40)
	u.groups[0].rows = u.groups[0].rows[1:]
	_, later := u.draw(80)
	if find(t, later, "a.go").id != find(t, items, "a.go").id {
		t.Error("an ID changed with the list")
	}
}

func TestManyFiles(t *testing.T) {
	var staged, unstaged []row
	for i := range 3000 {
		path := fmt.Sprintf("%s/%04d %s", strings.Repeat("folder/", 10), i, awkward)
		staged = append(staged, row{path: path, mark: "A", mode: "staged"})
		unstaged = append(unstaged, row{path: path, mark: "M", mode: "unstaged"})
	}
	v := branchView()
	v.groups = []group{{"Staged", staged[:600]}, {"Unstaged", unstaged}}
	for _, v.tree = range []bool{false, true} {
		for _, cols := range []int{30, 300} {
			r, items := drawn(t, v, cols)
			if len(items) != maxItems {
				t.Errorf("%d items", len(items))
			}
			text := ui.Plain(uiRows(r))
			if !strings.Contains(text, "Unstaged 3000") || strings.Count(text, " more") != 1 {
				t.Errorf("tree %t, %d columns: the rest isn't counted", v.tree, cols)
			}
		}
	}
	v.tree, v.groups = false, []group{{"Staged", staged}, {"Unstaged", unstaged[:5]}}
	if text := screen(t, v, 40); !strings.Contains(text, "… 2000 more") || !strings.Contains(text, "… 5 more") {
		t.Error("the rest of both groups isn't counted")
	}
}

func TestAnyWidth(t *testing.T) {
	for cols := range 50 {
		for _, tree := range []bool{false, true} {
			v := uncommittedView()
			v.tree = tree
			drawn(t, v, cols)
			drawn(t, branchView(), cols)
		}
	}
	drawn(t, view{}, 40)
}
