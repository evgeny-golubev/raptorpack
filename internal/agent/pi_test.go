package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

const (
	piAnswer   = `{"type":"message","message":{"role":"assistant","model":"m-2","content":[],"stopReason":"stop"}}` + "\n"
	piToolCall = `{"type":"message","message":{"role":"assistant","model":"m-2",` +
		`"content":[{"type":"toolCall","id":"1","name":"subagent","arguments":{"model":"other"}}],"stopReason":"toolUse"}}` + "\n"
	piPrompt = `{"type":"message","message":{"role":"user","content":[]}}` + "\n"
)

// piTest is an adapter and its empty ~/.pi/agent.
func piTest(t *testing.T) (Adapter, string) {
	t.Helper()
	h := testHost(t, nil)
	return adapters[Pi](h), filepath.Join(h.paths.Home, ".pi", "agent")
}

func piPane(pid int, started int64) Pane {
	return Pane{Identity: Identity{Kind: Pi, PID: pid, Started: started}, Folder: "/src/pi"}
}

func piGet(t *testing.T, a Adapter, p Pane) *Session {
	t.Helper()
	s, err := a.Session(t.Context(), p)
	if err != nil || s == nil {
		t.Fatalf("process %d: got %v, %v", p.PID, s, err)
	}
	return s
}

func piNone(t *testing.T, a Adapter, p Pane) {
	t.Helper()
	if s, err := a.Session(t.Context(), p); s != nil || err != nil {
		t.Errorf("process %d: got %+v, %v", p.PID, s, err)
	}
}

func piTouch(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestPiSessions(t *testing.T) {
	for cwd, want := range map[string]string{
		"/Users/me/my.app": "/pi/sessions/--Users-me-my.app--",
		`/src/a:b\c`:       "/pi/sessions/--src-a-b-c--",
	} {
		if got := piSessions("/pi", cwd); got != want {
			t.Errorf("%s: got %q, want %q", cwd, got, want)
		}
	}
}

func TestPiNewestSession(t *testing.T) {
	a, home := piTest(t)
	piNone(t, a, piPane(60, 0)) // no folder

	folder := home + "/sessions/--src-pi--"
	older, newer := folder+"/2026-01-01T00-00-00-000Z_old.jsonl", folder+"/2026-01-02T00-00-00-000Z_new.jsonl"
	testWrite(t, older, `{"type":"session","id":"old","cwd":"/src/pi"}`+"\n")
	testWrite(t, newer, `{"type":"session","id":"new","cwd":"/src/pi"}
{"type":"model_change","modelId":"m-1"}
{"type":"thinking_level_change","thinkingLevel":"high"}
`+piAnswer)
	testWrite(t, folder+"/notes.txt", "")
	changed := time.Unix(1_000_000, 0)
	piTouch(t, older, changed.Add(-time.Hour))
	piTouch(t, newer, changed)

	want := &Session{ID: "new", Transcript: newer, Folder: "/src/pi", Started: 1_000_002,
		Model: "m-2", ModelLabel: "m-2", Effort: "high", State: Idle}
	if got := piGet(t, a, piPane(61, 1_000_002)); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if got := piGet(t, a, piPane(61, 0)); got.ID != "new" {
		t.Errorf("an unknown start: got %+v", got)
	}
	piNone(t, a, piPane(62, 1_000_003)) // none saved since this Pi started
	piNone(t, a, Pane{Identity: Identity{Kind: Pi, PID: 62}})
}

func TestPiRecordedSession(t *testing.T) {
	a, home := piTest(t)
	folder := home + "/sessions/--src-pi--"
	testWrite(t, folder+"/new.jsonl", `{"type":"session","id":"new"}`+"\n"+piAnswer)
	recorded := filepath.Join(t.TempDir(), "a b.jsonl")
	testWrite(t, recorded, `{"type":"session","id":"old","cwd":"/src/other"}`+"\n"+piAnswer)
	status := func(pid int, text string) {
		testWrite(t, fmt.Sprintf("%s/state/rex/%d.json", home, pid), text)
	}

	status(63, `{"pid":63,"sessionFile":"`+recorded+`","cwd":"/src/pi",
		"model":{"id":"m-9","provider":"p","name":"Model Nine","contextWindow":200000},
		"thinkingLevel":"low","working":true,"updatedAt":1}`)
	want := &Session{ID: "old", Transcript: recorded, Folder: "/src/pi", Started: 9, Model: "m-9", ModelLabel: "Model Nine",
		Effort: "low", State: Working, Status: transcript.Status{Window: 200000}}
	if got := piGet(t, a, piPane(63, 9)); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}

	status(64, `{"sessionFile":"`+recorded+`","cwd":null,"model":null,"thinkingLevel":null}`)
	if got := piGet(t, a, piPane(64, 0)); got.Folder != "/src/other" || got.ModelLabel != "m-2" || got.State != Idle {
		t.Errorf("without details: got %+v", got)
	}
	status(65, `{"sessionFile":null,"working":true}`)
	if got := piGet(t, a, piPane(65, 0)); got.ID != "new" || got.State != Working {
		t.Errorf("no session file: got %+v", got)
	}
	for pid, text := range map[int]string{66: `{"sessionFile":`, 67: `[]`, 68: `{"sessionFile":7,"model":"x","working":"yes"}`} {
		status(pid, text)
		if got := piGet(t, a, piPane(pid, 0)); got.ID != "new" || got.State != Idle {
			t.Errorf("%s: got %+v", text, got)
		}
	}
	prompted := filepath.Join(t.TempDir(), "prompted.jsonl")
	testWrite(t, prompted, piAnswer+piPrompt)
	status(71, `{"sessionFile":"`+prompted+`","working":false}`)
	if got := piGet(t, a, piPane(71, 0)); got.State != Idle {
		t.Errorf("idle by the extension: got %+v", got)
	}
	status(69, `{"sessionFile":"`+folder+`/2026-01-03T00-00-00-000Z_unsaved.jsonl","model":{"id":"m-9"},"working":false}`)
	want = &Session{ID: "unsaved", Folder: "/src/pi", Model: "m-9", ModelLabel: "m-9", State: Idle}
	if got := piGet(t, a, piPane(69, 0)); !reflect.DeepEqual(got, want) {
		t.Errorf("before the first message: got %+v, want %+v", got, want)
	}
	status(70, `{"sessionFile":"`+folder+`"}`)
	if s, err := a.Session(t.Context(), piPane(70, 0)); s != nil || err == nil {
		t.Errorf("a folder: got %v, %v", s, err)
	}
}

// Pi crashed and left its file, and a new one has its PID.
func TestPiStaleRecord(t *testing.T) {
	a, home := piTest(t)
	started := time.Now().Add(-time.Minute)
	testWrite(t, home+"/sessions/--src-pi--/new.jsonl", `{"type":"session","id":"new"}`+"\n"+piAnswer)
	old := home + "/sessions/--src-pi--/old.jsonl"
	testWrite(t, old, `{"type":"session","id":"old"}`+"\n"+piAnswer)
	piTouch(t, old, started.Add(-time.Hour))
	record := home + "/state/rex/63.json"
	testWrite(t, record, `{"sessionFile":"`+old+`","model":{"id":"m-9"},"working":true}`)

	if got := piGet(t, a, piPane(63, started.Unix())); got.ID != "old" || got.State != Working {
		t.Errorf("recorded since the start: got %+v", got)
	}
	piTouch(t, record, started.Add(-time.Minute))
	if got := piGet(t, a, piPane(63, started.Unix()+1)); got.ID != "new" || got.Model != "m-2" || got.State != Idle {
		t.Errorf("recorded before the start: got %+v", got)
	}
}

func TestPiHome(t *testing.T) {
	a, _ := piTest(t)
	own := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", own)
	testWrite(t, own+"/sessions/--src-pi--/own.jsonl", "")
	if got := piGet(t, a, piPane(61, 0)); got.ID != "own" {
		t.Errorf("got %+v", got)
	}
}

func TestPiState(t *testing.T) {
	a, home := piTest(t)
	path := home + "/sessions/--src-pi--/s.jsonl"
	// One process, so each case also shows that the state isn't kept.
	for _, c := range []struct {
		name, records string
		want          State
	}{
		{"an answer", piAnswer + `{"type":"model_change","modelId":"m-3"}` + "\n", Idle},
		{"a prompt", piAnswer + piPrompt, Working},
		{"a tool call", piToolCall, Working},
		{"half an answer", piPrompt + piAnswer[:40], Working},
		{"an answer without a reason", `{"type":"message","message":{"role":"assistant","content":[]}}`, Working},
		{"no message", "", Unknown},
		{"an odd message", `{"type":"message","message":7}`, Unknown},
	} {
		testWrite(t, path, `{"type":"session","id":"p"}`+"\n"+c.records)
		if got := piGet(t, a, piPane(61, 0)).State; got != c.want {
			t.Errorf("after %s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestPiModel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	change := `{"type":"model_change","modelId":"m-3"}` + "\n"
	for records, want := range map[string]string{
		change + piToolCall: "m-2", // not the one it gives its subagent
		piAnswer + change:   "m-3",
		piAnswer + piPrompt: "m-2",
		piPrompt:            "",
	} {
		testWrite(t, path, records)
		if got := piLatest(path).model; got != want {
			t.Errorf("%s: got %q, want %q", records, got, want)
		}
	}
}

func TestPiUnknownFormat(t *testing.T) {
	a, home := piTest(t)
	path := home + "/sessions/--src-pi--/2026_odd.jsonl"
	want := &Session{ID: "2026_odd", Transcript: path, Folder: "/src/pi"}
	for i, text := range []string{
		"", "plain text\n", "[]\n7\nnull\n", "\x00\xff\n", strings.Repeat("x", piTail+10),
		`{"type":7,"id":"../x","cwd":[]}` + "\n" + `{"type":"model_change","modelId":{}}`,
	} {
		testWrite(t, path, text)
		got := piGet(t, a, piPane(100+i, 0))
		if !reflect.DeepEqual(got, want) {
			t.Errorf("file %d: got %+v", i, got)
		}
		testWrite(t, strings.TrimSuffix(path, ".jsonl")+"/ab12/run-0/s.jsonl", text)
		subs, err := a.Subagents(t.Context(), got, nil)
		if err != nil || len(subs) != 1 || subs[0].Description != "run 0" || !subs[0].Running {
			t.Errorf("subagent %d: got %+v, %v", i, subs, err)
		}
	}
}

func TestPiSubagents(t *testing.T) {
	a, _ := piTest(t)
	s := &Session{ID: "new"}
	get := func(done map[string]bool) []Subagent {
		t.Helper()
		got, err := a.Subagents(t.Context(), s, done)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := get(nil); len(got) != 0 {
		t.Errorf("no transcript: got %v", got)
	}
	// Brackets are in the folder names of some web frameworks.
	folder := filepath.Join(t.TempDir(), "--src-[id]--", "new")
	s.Transcript = folder + ".jsonl"
	if got := get(nil); len(got) != 0 {
		t.Errorf("no folder: got %v", got)
	}

	now := time.Now()
	add := func(name string, age time.Duration, records string) (string, int64) {
		t.Helper()
		path, at := filepath.Join(folder, name), now.Add(-age)
		testWrite(t, path, records)
		piTouch(t, path, at)
		return path, at.Unix()
	}
	task := `{"type":"message","message":{"role":"user","content":[{"type":"text","text":"Task: [Read from: /x]\n\nMap the code"}]}}` + "\n"
	answered, at0 := add("ab12/run-0/t_a.jsonl", time.Minute, task+piAnswer)
	calling, at1 := add("ab12/run-1/t_b.jsonl", 2*time.Minute, piToolCall)
	stopped, at2 := add("ab12/run-2/t_c.jsonl", 11*time.Minute, task+piToolCall)
	add("ab12/run-x/t.jsonl", 0, piAnswer)
	add("a_b/run-1/t.jsonl", 0, piAnswer)
	add("ab12/run-3/notes.txt", 0, "")
	add("ab12/t.jsonl", 0, piAnswer)

	want := []Subagent{
		{ID: "ab12-2", Transcript: stopped, Type: "subagent", Description: "Map the code", Updated: at2},
		{ID: "ab12-1", Transcript: calling, Type: "subagent", Description: "run 1", Updated: at1, Running: true},
		{ID: "ab12-0", Transcript: answered, Type: "subagent", Description: "Map the code", Updated: at0, Finished: true},
	}
	if got := get(nil); !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	want[1].Finished, want[1].Running, want[1].Description = true, false, ""
	if got := get(map[string]bool{"ab12-1": true}); !slices.Equal(got, want) {
		t.Errorf("known finished: got %+v, want %+v", got, want)
	}
}

func TestPiTask(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	for content, want := range map[string]string{
		`[{"type":"text","text":"Say \"hi\""}]`:                                "Say \"hi\"",
		`[{"type":"image"},{"type":"text","text":"Look"}]`:                     "Look",
		`[{"type":"text","text":"` + strings.Repeat("a", 59) + `éé"}]`:         strings.Repeat("a", 59),
		`[{"type":"text","text":"` + strings.Repeat("a", piHead) + `"}]`:       "",
		`[{"type":"text","text":"[Write to: /a] [Read from: /b]\nTask:\nGo"}]`: "Go",
		`"only text"`: "",
		`7`:           "",
	} {
		testWrite(t, path, `{"type":"message","message":{"role":"user","content":`+content+`}}`+"\n")
		if got := piTask(path); got != want {
			t.Errorf("%.80s: got %q, want %q", content, got, want)
		}
	}
}

func TestPiResume(t *testing.T) {
	a, _ := piTest(t)
	for path, want := range map[string][]string{
		"/s/a b.jsonl": {"pi", "--session", "/s/a b.jsonl"}, "": nil, "--help": nil,
	} {
		if got := a.ResumeArgv(&Session{ID: "p", Transcript: path}); !slices.Equal(got, want) {
			t.Errorf("%q: got %q", path, got)
		}
	}
}
