package prompts

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/config"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantErr(t *testing.T, err error, part string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), part) {
		t.Errorf("got the error %v, want one with %q", err, part)
	}
}

func TestDatabase(t *testing.T) {
	ctx, folder := t.Context(), filepath.Join(t.TempDir(), "prompts")
	p := New(config.SQLite, folder)
	v, err := p.List(ctx)
	must(t, err)
	if v.Prompts == nil || len(v.Prompts) != 0 {
		t.Errorf("without a database: %#v", v)
	}
	if _, err := os.Stat(folder); err == nil {
		t.Error("a list made the folder")
	}
	must(t, p.Add(ctx, " Review\n it ", "\nLook\x1b[201~ at\r\n  the\x07 diff\n"))
	must(t, p.Add(ctx, "explain", "Объясни"))
	v, due, err := p.Saved(ctx)
	must(t, err)
	want := View{Storage: config.SQLite, Prompts: []Prompt{
		{"2", "explain", "Объясни"}, {"1", "Review it", "Look at\n  the diff"},
	}}
	if due || !reflect.DeepEqual(v, want) {
		t.Errorf("got %v, due %v", v, due)
	}
	must(t, p.Edit(ctx, Prompt{"1", "Review", "All of it"}))
	must(t, p.Delete(ctx, "2"))
	wantErr(t, p.Delete(ctx, "2"), `no prompt "2" any more`)
	wantErr(t, p.Edit(ctx, Prompt{"2", "a", "b"}), "any more")
	v, err = p.List(ctx)
	must(t, err)
	if !reflect.DeepEqual(v.Prompts, []Prompt{{"1", "Review", "All of it"}}) {
		t.Errorf("after the changes: %v", v.Prompts)
	}
	info, err := os.Stat(filepath.Join(folder, databaseFile))
	must(t, err)
	if info.Mode().Perm() != 0o600 {
		t.Errorf("the database has %v", info.Mode())
	}
}

func TestChecked(t *testing.T) {
	p := New(config.SQLite, t.TempDir())
	wantErr(t, p.Add(t.Context(), " \n", "x"), "needs a title")
	wantErr(t, p.Add(t.Context(), "x", " \n "), "needs a text")
	wantErr(t, p.Add(t.Context(), "x", strings.Repeat("x", MaxText)), "at most")
}

func TestFind(t *testing.T) {
	v := View{Prompts: []Prompt{{"1", "2", "a"}, {"2", "Same", "b"}, {"3", "same", "c"}, {"4", "One", "d"}}}
	for name, id := range map[string]string{"2": "2", "one": "4"} {
		if p, err := v.Find(name); err != nil || p.ID != id {
			t.Errorf("%q gave %v, %v", name, p, err)
		}
	}
	_, err := v.Find("SAME")
	wantErr(t, err, "2 prompts have the title")
	_, err = v.Find("none")
	wantErr(t, err, "there is no prompt")
}

// stub runs script in place of osascript, with its arguments, and logs these.
func stub(t *testing.T, script string) (log string) {
	t.Helper()
	dir := t.TempDir()
	log = filepath.Join(dir, "log")
	path := filepath.Join(dir, "osascript")
	must(t, os.WriteFile(path, []byte("#!/bin/sh\ncat >/dev/null\nshift 3\necho \"$*\" >>'"+log+"'\n"+script), 0o755))
	osascript = path
	t.Cleanup(func() { osascript = realOsascript })
	return log
}

func ran(t *testing.T, log string) string {
	t.Helper()
	data, _ := os.ReadFile(log)
	return strings.TrimSpace(string(data))
}

func TestNotes(t *testing.T) {
	ctx, folder := t.Context(), filepath.Join(t.TempDir(), "prompts")
	p := New(config.Notes, folder)
	_, err := New(config.Notes, t.TempDir()).List(ctx)
	wantErr(t, err, "real Notes")

	v, due, err := p.Saved(ctx)
	must(t, err)
	if !v.Loading || !due || v.Storage != config.Notes {
		t.Errorf("before the first refresh: %+v, due %v", v, due)
	}

	log := stub(t, `echo '{"prompts": [{"id": "x-coredata://1", "title": "b", "text": "B"}, {"id": "2", "title": "A", "text": "\u001b[31ma"}]}'`)
	must(t, p.Refresh(ctx, false))
	v, due, err = p.Saved(ctx)
	must(t, err)
	if v.Loading || due || len(v.Prompts) != 2 || v.Prompts[0] != (Prompt{"2", "A", "a"}) {
		t.Errorf("after it: %+v, due %v", v, due)
	}
	must(t, p.Refresh(ctx, false))
	must(t, p.Refresh(ctx, true))
	must(t, p.Add(ctx, "T", "one\ntwo"))
	must(t, p.Edit(ctx, Prompt{"2", "T", "x"}))
	must(t, p.Delete(ctx, "2"))
	if got, want := ran(t, log), "list\nlist --if-running\nlist\nadd T one\ntwo\nedit 2 T x\ndelete 2"; got != want {
		t.Errorf("ran %q, want %q", got, want)
	}

	for _, name := range []string{notesFile, notesLock} {
		old := time.Now().Add(-2 * refreshAge)
		must(t, os.Chtimes(filepath.Join(folder, name), old, old))
	}
	if _, due, _ = p.Saved(ctx); !due {
		t.Error("an old list isn't due")
	}
	stub(t, `echo '{"closed": true}'`)
	must(t, p.Refresh(ctx, false))
	if v, due, _ = p.Saved(ctx); due || len(v.Prompts) != 2 || v.Problem != "" {
		t.Errorf("with Notes closed: %+v, due %v", v, due)
	}
}

func TestNotesProblems(t *testing.T) {
	p := New(config.Notes, t.TempDir())
	stub(t, `echo '{"prompts": [{"id": "1", "title": "b", "text": "B"}]}'`)
	must(t, p.Refresh(t.Context(), true))
	for script, want := range map[string]string{
		`echo '{"error": "no", "access": true}'`: "Privacy & Security > Automation",
		`echo '{"error": "it has attachments"}'`: "it has attachments",
		`echo broken`:                            "unreadable answer",
		`echo "syntax error" >&2; exit 1`:        "syntax error",
	} {
		log := stub(t, script)
		wantErr(t, p.Refresh(t.Context(), false), want)
		v, _, err := p.Saved(t.Context())
		must(t, err)
		if !strings.Contains(v.Problem, want) || len(v.Prompts) != 1 {
			t.Errorf("%s: saved %+v", script, v)
		}
		wantErr(t, p.Refresh(t.Context(), false), want)
		if !strings.HasSuffix(ran(t, log), "\nlist") {
			t.Errorf("after a problem it ran %q, which can leave Notes closed", ran(t, log))
		}
		wantErr(t, p.Add(t.Context(), "a", "b"), want)
	}
	stub(t, `echo '{"prompts": []}'`)
	must(t, p.Refresh(t.Context(), false))
	if v, _, _ := p.Saved(t.Context()); v.Problem != "" || len(v.Prompts) != 0 {
		t.Errorf("after a good one: %+v", v)
	}
}

func TestNotesOneAtATime(t *testing.T) {
	folder := t.TempDir()
	p := New(config.Notes, folder)
	log := stub(t, `echo '{"prompts": []}'`)
	lock, err := notes{folder}.tryLock()
	must(t, err)
	must(t, p.Refresh(t.Context(), true))
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	wantErr(t, p.Add(ctx, "a", "b"), "no answer")
	if got := ran(t, log); got != "" {
		t.Errorf("beside another script it ran %q", got)
	}
	must(t, lock.Close())
	must(t, p.Add(t.Context(), "a", "b"))

	stub(t, "exec sleep 5")
	ctx, cancel = context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	wantErr(t, p.Add(ctx, "a", "b"), "no answer")
}

// fakeNotes stands in for the Notes app. Its bodies are read back as Notes does it: a line
// for each div.
const fakeNotes = `
const asked = [];
const text = (body) => body.split("</div>").slice(0, -1).map((s) => s.replace(/<br>|<[^>]+>/g, "")
  .replace(/&nbsp;/g, "\u00a0").replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&amp;/g, "&")).join("\n");
function collection(list) {
  const all = () => list;
  all.push = (one) => { one.key = one.key || "new" + list.length; list.push(one); };
  all.whose = (by) => () => list.filter((one) => one.name === by.name);
  all.id = () => list.map((one) => one.key);
  all.passwordProtected = () => list.map((one) => !!one.locked);
  all.byId = (id) => {
    const one = list.find((n) => n.key === id);
    return { key: id, plaintext: () => one.plain !== undefined ? one.plain : text(one.body),
      attachments: { length: one.files || 0 }, set body(value) { delete one.plain; one.body = value; } };
  };
  return all;
}
const make = (key, plain, more) => Object.assign({ key: key, plain: plain }, more);
const inFolder = [make("n1", "\n Review \n\nLook\u2028at \ufffcit\n"), make("n2", "Only a title"), make("n3", "secret", { locked: true }),
  make("n4", "Pic\nx", { files: 1 }), make("n5", "")];
const folders = START;
const app = {
  running: () => false,
  defaultAccount: { folders: collection(folders) }, folders: collection(folders),
  Folder: (p) => ({ name: p.name, notes: collection([]) }), Note: (p) => ({ body: p.body }),
  delete: (one) => { const all = folders[folders.length - 1].notes(); all.splice(all.findIndex((n) => n.key === one.key), 1); },
};
function run(argv) { return JSON.stringify(JSON.parse(argv[0]).map((args) => JSON.parse(main(app, args)))); }
`

// The later run replaces the script's own, so no test reaches Notes.
func runNotesScript(t *testing.T, start string, calls ...[]string) (answers []map[string]any) {
	t.Helper()
	args, _ := json.Marshal(calls)
	cmd := exec.Command(realOsascript, "-l", "JavaScript", "-", string(args))
	cmd.Stdin = strings.NewReader(strings.Replace(notesScript, "return main(Application(\"Notes\"), argv);", "", 1) +
		strings.Replace(fakeNotes, "START", start, 1))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	must(t, json.Unmarshal(out, &answers))
	return answers
}

func TestNotesScript(t *testing.T) {
	if _, err := os.Stat(realOsascript); err != nil {
		t.Skip("no osascript")
	}
	text := "a  <b> &\n\n  two\n\tthree"
	got := runNotesScript(t, `[{ name: "Prompts", notes: collection(inFolder) }]`,
		[]string{"list", "--if-running"}, []string{"list"}, []string{"edit", "n1", "R&D", text}, []string{"edit", "n4", "a", "b"},
		[]string{"delete", "n9"}, []string{"delete", "n2"})
	if got[0]["closed"] != true {
		t.Errorf("with Notes closed: %v", got[0])
	}
	prompt := func(id, title, text string) any { return map[string]any{"id": id, "title": title, "text": text} }
	review, only, pic := prompt("n1", "Review", "Look\nat it"), prompt("n2", "Only a title", "Only a title"), prompt("n4", "Pic", "x")
	if want := []any{review, only, pic}; !reflect.DeepEqual(got[1]["prompts"], want) {
		t.Errorf("list gave %v, want %v", got[1], want)
	}
	edited := prompt("n1", "R&D", "a  <b> &\n\n  two\n    three")
	if want := []any{edited, only, pic}; !reflect.DeepEqual(got[2]["prompts"], want) {
		t.Errorf("edit gave %v, want %v", got[2], want)
	}
	if !strings.Contains(got[3]["error"].(string), "attachments") || !strings.Contains(got[4]["error"].(string), "isn't in the folder") {
		t.Errorf("refusals: %v, %v", got[3], got[4])
	}
	if want := []any{edited, pic}; !reflect.DeepEqual(got[5]["prompts"], want) {
		t.Errorf("delete gave %v, want %v", got[5], want)
	}

	got = runNotesScript(t, `[]`, []string{"list"}, []string{"add", "T", "x"})
	if want := []any{prompt("new0", "T", "x")}; !reflect.DeepEqual(got[1]["prompts"], want) {
		t.Errorf("a new folder gave %v, want %v", got, want)
	}
}
