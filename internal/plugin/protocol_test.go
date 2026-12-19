package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

func read(t *testing.T, line string) Message {
	t.Helper()
	m, err := NewReader(strings.NewReader(line)).Read()
	if err != nil {
		t.Fatalf("%.200s: %v", line, err)
	}
	return m
}

func TestMessages(t *testing.T) {
	testenv.Isolate(t)
	seen := map[string]bool{}
	for _, tt := range []struct {
		m    Message
		line string
	}{
		{Init{1, "claude", 40, 50, "/data"}, `{"type":"init","protocol":1,"theme":"claude","cols":40,"rows":50,"data_dir":"/data"}`},
		{
			Context{"claude", "/repo/sub", "/repo", []TurnFile{{"/repo/a", "M", 1, 2, "<a> & b\n", false}, {Path: "/repo/b", Status: "A", Cut: true}}, 5, "s", "w", true},
			`{"type":"context","agent":"claude","cwd":"/repo/sub","repo":"/repo","turn_files":[` +
				`{"path":"/repo/a","status":"M","added":1,"removed":2,"patch":"<a> & b\n"},{"path":"/repo/b","status":"A","added":0,"removed":0,"patch":"","cut":true}],` +
				`"last_prompt_at":5,"session_id":"s","window_id":"w","turn_unknown":true}`,
		},
		{Resize{40, 50}, `{"type":"resize","cols":40,"rows":50}`},
		{Visible{true}, `{"type":"visible","visible":true}`},
		{Visible{false}, `{"type":"visible","visible":false}`},
		{
			Tab{
				Agents: []TabAgent{{
					"b1", "claude", "fix", "opus", "high", "working", 5, 10, "/t.jsonl", "/repo", true,
					[]TabSubagent{{"explore", "look <a> & b", 6}},
				}},
				Panes: []TabPane{{"b2", "logs", "tail", 11, 7, "/repo", new(0), 0, false}, {Block: "b3", Exit: new(2), Port: 8080}},
			},
			`{"type":"tab","agents":[{"block":"b1","agent":"claude","name":"fix","model":"opus","effort":"high","state":"working","started":5,` +
				`"pid":10,"transcript":"/t.jsonl","cwd":"/repo","focused":true,"subagents":[{"type":"explore","description":"look <a> & b","started":6}]}],` +
				`"panes":[{"block":"b2","label":"logs","program":"tail","pid":11,"started":7,"cwd":"/repo","exit":0,"port":0,"focused":false},` +
				`{"block":"b3","label":"","program":"","pid":0,"started":0,"cwd":"","exit":2,"port":8080,"focused":false}]}`,
		},
		{
			Tab{Agents: []TabAgent{{Block: "b1", Subagents: []TabSubagent{}}}, Panes: []TabPane{{Block: "b2"}}},
			`{"type":"tab","agents":[{"block":"b1","agent":"","name":"","model":"","effort":"","state":"","started":0,"pid":0,"transcript":"","cwd":"","focused":false,"subagents":[]}],` +
				`"panes":[{"block":"b2","label":"","program":"","pid":0,"started":0,"cwd":"","exit":null,"port":0,"focused":false}]}`,
		},
		{Key{"enter"}, `{"type":"key","key":"enter"}`},
		{Click{"open:a"}, `{"type":"click","id":"open:a"}`},
		{Input{ID: "i", Text: new("new")}, `{"type":"input","id":"i","text":"new"}`},
		{Input{ID: "i", Text: new("")}, `{"type":"input","id":"i","text":""}`},
		{Input{ID: "i"}, `{"type":"input","id":"i"}`},
		{Call{"1", "add", map[string]string{"title": "x"}}, `{"type":"call","id":"1","action":"add","args":{"title":"x"}}`},
		{Shutdown{}, `{"type":"shutdown"}`},
		{
			Render{Rows: []Row{{{Text: "a", Style: "bold accent", ID: "id"}, {Text: "b"}}, {{Text: "c"}}}, Footer: Row{{Text: "f"}}, Pinned: 1, Selected: &[2]int{0, 1}},
			`{"type":"render","rows":[[{"text":"a","style":"bold accent","id":"id"},{"text":"b"}],[{"text":"c"}]],"footer":[{"text":"f"}],"pinned":1,"selected":[0,1]}`,
		},
		{
			Render{Rows: []Row{{{Text: "a", Fg: "#0a80FF", Bg: "#000000"}, {Text: "b", Bg: "#ffffff"}}}},
			`{"type":"render","rows":[[{"text":"a","fg":"#0a80FF","bg":"#000000"},{"text":"b","bg":"#ffffff"}]]}`,
		},
		{Render{Rows: []Row{}}, `{"type":"render","rows":[]}`},
		{Unused{"g"}, `{"type":"unused","key":"g"}`},
		{Badge{"3"}, `{"type":"badge","text":"3"}`},
		{Badge{}, `{"type":"badge","text":""}`},
		{Open{Kind: "file", Path: "a", Line: 7}, `{"type":"open","kind":"file","path":"a","line":7}`},
		{Open{Kind: "diff", Path: "a", Mode: "base", Base: "main"}, `{"type":"open","kind":"diff","path":"a","mode":"base","base":"main"}`},
		{AskInput{"i", "Title", "old"}, `{"type":"ask_input","id":"i","title":"Title","value":"old"}`},
		{Result{ID: "1", Result: json.RawMessage(`{"a":1}`)}, `{"type":"result","id":"1","result":{"a":1}}`},
		{Result{ID: "1", Error: "no"}, `{"type":"result","id":"1","error":"no"}`},
		{Notify{"n"}, `{"type":"notify","text":"n"}`},
		{Log{"l"}, `{"type":"log","text":"l"}`},
		{Focus{"b1"}, `{"type":"focus","block":"b1"}`},
	} {
		seen[tt.m.kind()] = true
		line, err := Encode(tt.m)
		if err != nil || string(line) != tt.line+"\n" {
			t.Errorf("sent %s, %v, want %s", line, err, tt.line)
		}
		if got := read(t, tt.line+"\n"); !reflect.DeepEqual(got, tt.m) {
			t.Errorf("read %+v from %s", got, tt.line)
		}
	}
	if len(seen) != len(decoders) {
		t.Errorf("tried %v only", seen)
	}
	if line, err := Encode(Context{}); err != nil || !strings.Contains(string(line), `"turn_files":[]`) {
		t.Errorf("no files: %s, %v", line, err)
	}
	if line, err := Encode(Tab{}); err != nil || string(line) != `{"type":"tab","agents":[],"panes":[]}`+"\n" {
		t.Errorf("empty tab: %s, %v", line, err)
	}
	withAgent := Tab{Agents: []TabAgent{{Block: "b1"}}}
	if line, err := Encode(withAgent); err != nil || !strings.Contains(string(line), `"subagents":[]`) || withAgent.Agents[0].Subagents != nil {
		t.Errorf("no subagents: %s, %v, sent tab changed: %+v", line, err, withAgent)
	}
}

func TestReader(t *testing.T) {
	testenv.Isolate(t)
	r := NewReader(strings.NewReader(`{"type":"sparkle","rows":"x"}
{oops

{"key":"a"}
{"type":"key","key":5}
{"type":"key","key":"a","more":{}}
{"type":"ba`))
	if m, err := r.Read(); err != nil || m != (Unknown{"sparkle"}) {
		t.Errorf("unknown type: %+v, %v", m, err)
	}
	for _, want := range []string{"", "", "type is missing", "key: "} {
		if m, err := r.Read(); m != nil || !errors.Is(err, ErrBadLine) || !strings.Contains(err.Error(), want) {
			t.Errorf("broken line: %+v, %v, want %q", m, err, want)
		}
	}
	if m, err := r.Read(); err != nil || m != (Key{"a"}) {
		t.Errorf("line after them: %+v, %v", m, err)
	}
	if _, err := r.Read(); !errors.Is(err, ErrBadLine) {
		t.Errorf("cut off line: %v", err)
	}
	if _, err := r.Read(); err != io.EOF {
		t.Errorf("end: %v", err)
	}
}

func TestReceived(t *testing.T) {
	testenv.Isolate(t)
	in := strings.NewReader("{\"type\":\"key\",\"key\":\"a\"}\n{oops\n{\"type\":\"shutdown\"}\n")
	var got []Received
	for m := range Messages(context.Background(), in) {
		got = append(got, m)
		if m.Err != nil {
			break
		}
	}
	want := []Received{{Message: Key{"a"}}, {Message: Shutdown{}}, {Err: io.EOF}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestLineLimit(t *testing.T) {
	testenv.Isolate(t)
	empty, err := Encode(Log{})
	if err != nil {
		t.Fatal(err)
	}
	most := strings.Repeat("x", MaxLine-len(empty))
	line, err := Encode(Log{most})
	if err != nil || len(line) != MaxLine {
		t.Fatalf("%d bytes, %v", len(line), err)
	}
	if m := read(t, string(line)); m != (Log{most}) {
		t.Error("a line of the greatest size changed")
	}
	if _, err := Encode(Log{most + "x"}); !errors.Is(err, ErrTooLong) {
		t.Errorf("sending a line over the limit: %v", err)
	}
	if _, err := NewReader(strings.NewReader(" " + string(line))).Read(); !errors.Is(err, ErrTooLong) {
		t.Errorf("reading a line over the limit: %v", err)
	}
}

func TestResultThatDoesNotFit(t *testing.T) {
	testenv.Isolate(t)
	big, err := json.Marshal(strings.Repeat("x", MaxLine))
	if err != nil {
		t.Fatal(err)
	}
	line, err := Encode(Result{ID: "7", Result: big})
	if err != nil {
		t.Fatal(err)
	}
	got := read(t, string(line)).(Result)
	if got.ID != "7" || got.Result != nil || !strings.HasPrefix(got.Error, "the answer is too big: ") {
		t.Errorf("%+v", got)
	}
}

func TestOpen(t *testing.T) {
	testenv.Isolate(t)
	for _, tt := range []struct{ fields, want string }{
		{`"kind":"file","path":"a"`, ""},
		{`"kind":"patch","path":"a"`, ""},
		{`"kind":"diff","path":"a","mode":"staged"`, ""},
		{`"kind":"diff","path":"a","mode":"unstaged"`, ""},
		{`"kind":"diff","path":"a","mode":"head"`, ""},
		{`"kind":"diff","path":"a","mode":"untracked"`, ""},
		{`"path":"a"`, "kind must be"},
		{`"kind":"url","path":"a"`, `"url"`},
		{`"kind":"file"`, "path is missing"},
		{`"kind":"patch"`, "path is missing"},
		{`"kind":"diff","mode":"head"`, "path is missing"},
		{`"kind":"file","path":"a","line":-1`, "line must be"},
		{`"kind":"diff","path":"a"`, "mode must be"},
		{`"kind":"diff","path":"a","mode":"all"`, `"all"`},
		{`"kind":"diff","path":"a","mode":"base"`, "base is missing"},
	} {
		_, err := NewReader(strings.NewReader(`{"type":"open",` + tt.fields + "}\n")).Read()
		if tt.want == "" && err != nil {
			t.Errorf("%s: %v", tt.fields, err)
		}
		if tt.want != "" && (!errors.Is(err, ErrBadLine) || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s: %v, want %q", tt.fields, err, tt.want)
		}
	}
}

func TestEscapeSequences(t *testing.T) {
	testenv.Isolate(t)
	const evil, cleaned = `\u001b[2Ja\u001b]0;title\u0007\u0000b\nc\u202e`, "ab c"
	for line, want := range map[string]Message{
		`{"type":"render","rows":[[{"text":"` + evil + `"}]],"footer":[{"text":"` + evil + `"}]}`: Render{Rows: []Row{{{Text: cleaned}}}, Footer: Row{{Text: cleaned}}},
		`{"type":"badge","text":"` + evil + `"}`:                                                  Badge{cleaned},
		`{"type":"notify","text":"` + evil + `"}`:                                                 Notify{cleaned},
		`{"type":"log","text":"` + evil + `"}`:                                                    Log{cleaned},
		`{"type":"result","error":"` + evil + `"}`:                                                Result{Error: cleaned},
		`{"type":"ask_input","title":"` + evil + `","value":"` + evil + `"}`:                      AskInput{Title: cleaned, Value: cleaned},
	} {
		if got := read(t, line); !reflect.DeepEqual(got, want) {
			t.Errorf("read %+v from %s", got, line)
		}
	}
}

func TestRender(t *testing.T) {
	testenv.Isolate(t)
	for _, tt := range []struct {
		fields   string
		pinned   int
		selected *[2]int
	}{
		{`"pinned":2,"selected":[0,0]`, 2, &[2]int{0, 0}},
		{`"pinned":3,"selected":[1,2]`, 2, nil},
		{`"pinned":-1,"selected":[-1,1]`, 0, nil},
		{`"selected":[1,0]`, 0, nil},
		{`"selected":null`, 0, nil},
	} {
		got := read(t, `{"type":"render","rows":[[],[]],`+tt.fields+"}").(Render)
		if got.Pinned != tt.pinned || !reflect.DeepEqual(got.Selected, tt.selected) {
			t.Errorf("%s: pinned %d, selected %v", tt.fields, got.Pinned, got.Selected)
		}
	}

	many := `{"type":"render","rows":[` + strings.Repeat("[],", maxRows) + `[]],"pinned":9999,"selected":[0,5000]}`
	if got := read(t, many).(Render); len(got.Rows) != maxRows || got.Pinned != maxRows || got.Selected != nil {
		t.Errorf("%d rows, %d pinned, selected %v", len(got.Rows), got.Pinned, got.Selected)
	}
}

func TestStyles(t *testing.T) {
	testenv.Isolate(t)
	theme := ui.ThemeOf(agent.Codex)
	for style, want := range map[string]ui.Style{
		"":                  {},
		"accent":            {Colour: theme.Accent},
		"add":               {Colour: ui.Green},
		"del":               {Colour: ui.Red},
		"error":             {Colour: ui.Red},
		"warn":              {Colour: ui.Yellow},
		"bold dim  reverse": {Bold: true, Dim: true, Reverse: true},
		"blink warn bold":   {Colour: ui.Yellow, Bold: true},
		"\x1b[31m":          {},
	} {
		span := ui.Text("a", want)
		span.ID = "id"
		if got := (Row{{Text: "a", Style: style, ID: "id"}}).UI(theme); !reflect.DeepEqual(got, ui.Row{span}) {
			t.Errorf("%q: %+v", style, got)
		}
	}
}

func TestRowOf(t *testing.T) {
	testenv.Isolate(t)
	warn := ui.Style{Colour: InkWarn, Bold: true}
	r := ui.Row{ui.Text("a", warn), ui.Text("b", warn), ui.Text("", ui.Style{}), ui.Text("c", ui.Style{Dim: true, Reverse: true})}
	r[2].ID = "x"
	want := Row{{Text: "ab", Style: "warn bold"}, {Text: "c", Style: "dim reverse"}}
	if got := RowOf(r); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestColours(t *testing.T) {
	testenv.Isolate(t)
	theme := ui.ThemeOf(agent.Codex)
	for _, bad := range []string{"#fff", "red", "1", "#gggggg", "#1234567", "0a80ff", `#12\u001b[2J`} {
		line := `{"type":"render","rows":[[{"text":"a","style":"warn","fg":"` + bad + `","bg":"` + bad + `"}]]}`
		got := read(t, line).(Render)
		if want := (Row{{Text: "a", Style: "warn"}}); !reflect.DeepEqual(got.Rows[0], want) {
			t.Errorf("%s: %+v", bad, got.Rows[0])
		}
		row := Row{{Text: "a", Style: "warn", Fg: bad, Bg: bad}}.UI(theme)
		if want := (ui.Style{Colour: ui.Yellow}); row[0].Style != want {
			t.Errorf("%s: %+v", bad, row[0].Style)
		}
	}

	row := Row{{Text: "a", Style: "warn bold", Fg: "#0a80ff", Bg: "#102030"}}.UI(theme)
	if want := (ui.Style{Colour: "#0a80ff", Background: "#102030", Bold: true}); row[0].Style != want {
		t.Errorf("with a style: %+v", row[0].Style)
	}

	red, blue := ui.Style{Colour: "#ff0000", Background: "#000000"}, ui.Style{Colour: "#ff0000", Background: "#0000ff"}
	r := ui.Row{ui.Text("a", red), ui.Text("b", red), ui.Text("c", blue), ui.Text("d", ui.Style{Colour: InkWarn, Background: ui.Red, Dim: true})}
	sent := RowOf(r)
	want := Row{{Text: "ab", Fg: "#ff0000", Bg: "#000000"}, {Text: "c", Fg: "#ff0000", Bg: "#0000ff"}, {Text: "d", Style: "warn dim"}}
	if !reflect.DeepEqual(sent, want) {
		t.Errorf("sent %+v, want %+v", sent, want)
	}
	back := sent.UI(theme)
	if !reflect.DeepEqual(back[:2], ui.Row{ui.Text("ab", red), ui.Text("c", blue)}) {
		t.Errorf("back %+v", back)
	}
}

// Both ends as a plugin and the daemon use them, over a real pipe.
func TestSendRows(t *testing.T) {
	testenv.Isolate(t)
	out, in, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = out.Close() }()
	const senders = 8
	row := Row{{Text: strings.Repeat("<", 100_000)}} // more than a pipe takes at once
	for range senders {
		go func() {
			if err := Send(in, Render{Rows: []Row{row, row, row, row}}); err != nil {
				t.Error(err)
			}
		}()
	}
	r := NewReader(out)
	for range senders {
		if m, err := r.Read(); err != nil || !reflect.DeepEqual(m, Render{Rows: []Row{row, row, row, row}}) {
			t.Fatalf("%.200v, %v", m, err)
		}
	}
	_ = in.Close()
	if _, err := r.Read(); err != io.EOF {
		t.Errorf("end: %v", err)
	}
}

func TestRowsThatDoNotFit(t *testing.T) {
	testenv.Isolate(t)
	send := func(rows []Row) int {
		t.Helper()
		var b bytes.Buffer
		if err := Send(&b, Render{Rows: rows}); err != nil {
			t.Fatal(err)
		}
		return len(read(t, b.String()).(Render).Rows)
	}
	rows := make([]Row, maxRows+1)
	if got := send(rows); got != maxRows {
		t.Errorf("%d short rows", got)
	}
	for i := range rows {
		rows[i] = Row{{Text: strings.Repeat("x", 500)}}
	}
	if got := send(rows); got < 1500 || got > 2100 {
		t.Errorf("%d long rows", got)
	}
}

func TestContextThatDoesNotFit(t *testing.T) {
	testenv.Isolate(t)
	fit := func(c Context) Context {
		t.Helper()
		line, err := Encode(c)
		if err != nil {
			t.Fatal(err)
		}
		return read(t, string(line)).(Context)
	}
	patch := func(size int) string { return strings.Repeat("\n", size/2) } // two bytes each in JSON

	files := []TurnFile{
		{Path: "large", Added: 9, Patch: patch(600_000)},
		{Path: "small", Patch: patch(1000)},
		{Path: "none"},
		{Path: "larger", Patch: patch(700_000)},
		{Path: "cut before", Patch: patch(1000), Cut: true},
	}
	got := fit(Context{Agent: "claude", TurnFiles: files}).TurnFiles
	want := []TurnFile{files[0], files[1], files[2], {Path: "larger", Cut: true}, files[4]}
	if !reflect.DeepEqual(got, want) {
		for _, f := range got {
			t.Errorf("%s: %d bytes, cut %v", f.Path, len(f.Patch), f.Cut)
		}
	}
	if files[3].Patch == "" || files[3].Cut {
		t.Error("the caller's files changed")
	}

	// As many as a turn's 4 MiB can have.
	files = nil
	for i := range 4000 {
		files = append(files, TurnFile{Path: fmt.Sprint(i), Patch: patch(1000)})
	}
	got = fit(Context{TurnFiles: files}).TurnFiles
	whole := 0
	for _, f := range got {
		if !f.Cut {
			whole++
		}
	}
	if len(got) != len(files) || whole < 700 {
		t.Errorf("%d files, %d of them whole", len(got), whole)
	}

	// Too long even without patches.
	for i := range files {
		files[i].Path = strings.Repeat("p", 1000)
	}
	if got := fit(Context{Agent: "claude", TurnFiles: files}); got.Agent != "claude" || len(got.TurnFiles) < 800 {
		t.Errorf("%q with %d files", got.Agent, len(got.TurnFiles))
	}
	if _, err := Encode(Context{Cwd: strings.Repeat("p", MaxLine), TurnFiles: files}); !errors.Is(err, ErrTooLong) {
		t.Errorf("too long without files: %v", err)
	}
}

func TestTabThatDoesNotFit(t *testing.T) {
	testenv.Isolate(t)
	fit := func(tab Tab) Tab {
		t.Helper()
		line, err := Encode(tab)
		if err != nil {
			t.Fatal(err)
		}
		return read(t, string(line)).(Tab)
	}
	long := strings.Repeat("d", 1000)
	var subagents []TabSubagent
	for range 2000 {
		subagents = append(subagents, TabSubagent{Type: "Explore", Description: long})
	}
	tab := Tab{
		Agents: []TabAgent{{Block: "b1", Subagents: subagents}, {Block: "b2", Subagents: subagents}},
		Panes:  []TabPane{{Block: "b3"}},
	}
	got := fit(tab)
	if len(got.Agents) != 2 || len(got.Panes) != 1 || len(got.Agents[0].Subagents) < 300 || len(got.Agents[1].Subagents) < 300 {
		t.Errorf("%d agents, %d panes, %d subagents", len(got.Agents), len(got.Panes), len(got.Agents[0].Subagents))
	}
	if len(tab.Agents[0].Subagents) != 2000 {
		t.Error("the caller's tab changed")
	}

	// Too long even without subagents.
	var panes []TabPane
	for range 2000 {
		panes = append(panes, TabPane{Block: "b", Cwd: long})
	}
	got = fit(Tab{Agents: []TabAgent{{Block: "b1", Cwd: long, Subagents: subagents[:1]}}, Panes: panes})
	if len(got.Agents) != 1 || got.Agents[0].Subagents == nil || len(got.Panes) < 800 {
		t.Errorf("%d agents, %d panes", len(got.Agents), len(got.Panes))
	}
}
