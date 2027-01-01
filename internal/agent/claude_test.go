package agent

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

// claudeTest is an adapter and its empty ~/.claude.
func claudeTest(t *testing.T) (Adapter, string) {
	t.Helper()
	h := testHost(t, nil)
	return adapters[Claude](h), filepath.Join(h.paths.Home, ".claude")
}

func claudeGet(t *testing.T, a Adapter, pid int) *Session {
	t.Helper()
	s, err := a.Session(t.Context(), Pane{Identity: Identity{Kind: Claude, PID: pid}})
	if err != nil || s == nil {
		t.Fatalf("process %d: got %v, %v", pid, s, err)
	}
	return s
}

func TestClaudeSession(t *testing.T) {
	a, config := claudeTest(t)
	path := filepath.Join(config, "projects", "-src-my-app", "sid.jsonl")
	testWrite(t, path, "")
	testWrite(t, config+"/sessions/42.json", `{"sessionId":"sid","cwd":"/src/my.app","startedAt":5000,"status":"busy","name":"fallback"}`)
	line := config + "/state/statusline/sid.json"
	testWrite(t, line, `{"session_name":"Panel work","model":{"id":"claude-test-1-0","display_name":"Test 1.0"},
		"effort":{"level":"high"},"context_window":{"context_window_size":200000,"used_percentage":12.5},
		"rate_limits":{"five_hour":{"used_percentage":30,"resets_at":9},"seven_day":{"used_percentage":60}}}`)

	used := 12.5
	want := &Session{
		ID: "sid", Transcript: path, Folder: "/src/my.app", Title: "Panel work", Started: 5,
		Model: "claude-test-1-0", ModelLabel: "Test 1.0", Effort: "high", State: Working, Used: &used,
		Status: transcript.Status{Window: 200000, Limits: []transcript.Limit{{Label: "5h", Used: 30, ResetsAt: 9}, {Label: "7d", Used: 60}}},
	}
	if got := claudeGet(t, a, 42); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}

	testWrite(t, line, `{"context_window":{"context_window_size":200000},"rate_limits":{"seven_day":{"used_percentage":60,"resets_at":9}}}`)
	window := &Session{ID: "sid", Transcript: path, Folder: "/src/my.app", Title: "fallback", Started: 5, State: Working,
		Status: transcript.Status{Window: 200000, Limits: []transcript.Limit{{Label: "7d", Used: 60, ResetsAt: 9}}}}
	if got := claudeGet(t, a, 42); !reflect.DeepEqual(got, window) {
		t.Errorf("a window without its use: got %+v, want %+v", got, window)
	}

	plain := &Session{ID: "sid", Transcript: path, Folder: "/src/my.app", Title: "fallback", Started: 5, State: Working}
	for _, text := range []string{
		`{"session_name":`,
		`[]`,
		`{"session_name":1,"model":"x","effort":"high","context_window":{"context_window_size":"x","used_percentage":"x"},
			"rate_limits":{"five_hour":{"used_percentage":null},"seven_day":{"used_percentage":"x"}}}`,
	} {
		testWrite(t, line, text)
		if got := claudeGet(t, a, 42); !reflect.DeepEqual(got, plain) {
			t.Errorf("status line %s: got %+v", text, got)
		}
	}
	if err := os.Remove(line); err != nil {
		t.Fatal(err)
	}
	if got := claudeGet(t, a, 42); !reflect.DeepEqual(got, plain) {
		t.Errorf("no status line: got %+v", got)
	}
}

// Claude can go on with a pane's conversation in a background process.
func TestClaudeInBackground(t *testing.T) {
	a, config := claudeTest(t)
	old, moved := filepath.Join(config, "projects", "-src-app", "old.jsonl"), filepath.Join(config, "projects", "-src-app", "new.jsonl")
	testWrite(t, old, "")
	testWrite(t, moved, "")
	check := func(what, id, path string, state State) {
		t.Helper()
		if s := claudeGet(t, a, 42); s.ID != id || s.Transcript != path || s.State != state {
			t.Errorf("%s: got %+v", what, s)
		}
	}
	testWrite(t, config+"/sessions/42.json", `{"sessionId":"old","cwd":"/src/app","status":"busy","parkedJobId":"j1"}`)
	check("the job isn't known", "old", old, Working)
	testWrite(t, config+"/jobs/j1/state.json", `{"sessionId":"new","cwd":"/src/app","state":"done"}`)
	check("its process ended", "new", moved, Unknown)
	testWrite(t, config+"/sessions/7.json", `{"sessionId":"other","cwd":"/src/app","status":"busy","jobId":"j2"}`)
	testWrite(t, config+"/sessions/8.json", `{"sessionId":"new","cwd":"/src/app","status":"idle","jobId":"j1"}`)
	check("it runs", "new", moved, Idle)

	home := filepath.Dir(config)
	for pid, want := range map[int]int{8: 42, 7: 0, 42: 0, 99: 0} {
		if got := ClaudeInPane(home, pid); got != want {
			t.Errorf("process %d: in the pane is %d, want %d", pid, got, want)
		}
	}
	testWrite(t, config+"/sessions/42.json", `{"sessionId":"old","cwd":"/src/app","status":"busy"}`)
	check("the pane has it back", "old", old, Working)
	testWrite(t, config+"/sessions/42.json", `{"sessionId":"old","cwd":"/src/app","status":"busy","parkedJobId":"../j1"}`)
	check("no ID of a job", "old", old, Working)
}

func TestClaudeState(t *testing.T) {
	a, config := claudeTest(t)
	for status, want := range map[string]State{`"busy"`: Working, `"idle"`: Idle, `"waiting"`: Unknown, `"other"`: Unknown, `null`: Unknown, `7`: Unknown} {
		testWrite(t, config+"/sessions/44.json", `{"sessionId":"sid","cwd":"/src/app","status":`+status+`}`)
		if got := claudeGet(t, a, 44).State; got != want {
			t.Errorf("%s: got %q, want %q", status, got, want)
		}
	}
}

func TestClaudeTranscript(t *testing.T) {
	a, config := claudeTest(t)
	testWrite(t, config+"/sessions/42.json", `{"sessionId":"sid","cwd":"/src/app"}`)
	check := func(want string) {
		t.Helper()
		if got := claudeGet(t, a, 42).Transcript; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	check("")
	testWrite(t, config+"/projects/-other/else.jsonl", "")
	check("")
	elsewhere := config + "/projects/-src-a-cut-name/sid.jsonl"
	testWrite(t, elsewhere, "")
	check(elsewhere)
	moved := config + "/projects/-src-app/sid.jsonl"
	testWrite(t, moved, "")
	check(moved)
}

func TestClaudeConfigDir(t *testing.T) {
	a, config := claudeTest(t)
	custom := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", custom)
	testWrite(t, config+"/sessions/1.json", `{"sessionId":"home"}`)
	testWrite(t, config+"/sessions/2.json", `{"sessionId":"home"}`)
	testWrite(t, custom+"/sessions/1.json", `{"sessionId":"custom"}`)
	testWrite(t, custom+"/state/statusline/custom.json", `{"session_name":"Own"}`)
	if got := claudeGet(t, a, 1); got.ID != "custom" || got.Title != "Own" {
		t.Errorf("got %+v", got)
	}
	if got := claudeGet(t, a, 2); got.ID != "home" {
		t.Errorf("got %+v", got)
	}
	testWrite(t, custom+"/sessions/2.json", `{`)
	if got := claudeGet(t, a, 2); got.ID != "home" {
		t.Errorf("after a broken file: got %+v", got)
	}
}

func TestClaudeUnreadable(t *testing.T) {
	a, config := claudeTest(t)
	get := func() (*Session, error) {
		return a.Session(t.Context(), Pane{Identity: Identity{Kind: Claude, PID: 43}})
	}
	if s, err := get(); s != nil || err != nil {
		t.Errorf("no folder: got %v, %v", s, err)
	}
	testWrite(t, config+"/sessions/42.json", `{"sessionId":"sid"}`)
	if s, err := get(); s != nil || err != nil {
		t.Errorf("no session file: got %v, %v", s, err)
	}
	for text, want := range map[string]string{
		``:                       "43.json: unexpected end of JSON input",
		`{"sessionId":`:          "43.json: unexpected end of JSON input",
		`[1]`:                    "43.json: no session ID",
		`{"session":"sid"}`:      "43.json: no session ID",
		`{"sessionId":7}`:        "43.json: no session ID",
		`{"sessionId":"../sid"}`: "43.json: no session ID",
	} {
		testWrite(t, config+"/sessions/43.json", text)
		if s, err := get(); s != nil || err == nil || err.Error() != want {
			t.Errorf("%q: got %v, %v", text, s, err)
		}
	}
}

func TestClaudeSubagents(t *testing.T) {
	a, config := claudeTest(t)
	s := &Session{ID: "sid"}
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
	s.Transcript = config + "/projects/-src-app/sid.jsonl"
	if got := get(nil); len(got) != 0 {
		t.Errorf("no folder: got %v", got)
	}

	folder := config + "/projects/-src-app/sid/subagents"
	path := func(id string) string { return folder + "/agent-" + id + ".jsonl" }
	// An old modification time also moves the time of creation back.
	add := func(id string, age time.Duration, meta string) {
		t.Helper()
		testWrite(t, path(id), "")
		at := time.Now().Add(-age)
		if err := os.Chtimes(path(id), at, at); err != nil {
			t.Fatal(err)
		}
		if meta != "" {
			testWrite(t, folder+"/agent-"+id+".meta.json", meta)
		}
	}
	add("a1", 3*time.Minute, `{"agentType":"Explore","description":"find it","name":"not a teammate"}`)
	add("a2", 4*time.Minute, `{"agentType":"Plan","finished":true}`)
	add("a3", 11*time.Minute, `{"agentType":"Plan"}`)
	add("a4", 2*time.Minute, `{"taskKind":"in_process_teammate","name":"critic"}`)
	add("a5", time.Minute, `{"agentType":`)
	add("a6", 0, "")
	testWrite(t, folder+"/notes.jsonl", "")
	testWrite(t, folder+"/agent-.jsonl", "")

	want := []Subagent{
		{ID: "a3", Transcript: path("a3"), Type: "Plan"},
		{ID: "a2", Transcript: path("a2"), Type: "Plan", Finished: true},
		{ID: "a1", Transcript: path("a1"), Type: "Explore", Description: "find it"},
		{ID: "a4", Transcript: path("a4"), Teammate: "critic"},
		{ID: "a5", Transcript: path("a5")},
		{ID: "a6", Transcript: path("a6")},
	}
	if got := get(nil); !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}

	want[2] = Subagent{ID: "a1", Transcript: path("a1"), Finished: true}
	if got := get(map[string]bool{"a1": true}); !slices.Equal(got, want) {
		t.Errorf("one known finished: got %+v, want %+v", got, want)
	}
}

func TestClaudeResume(t *testing.T) {
	a, _ := claudeTest(t)
	if got := a.ResumeArgv(&Session{ID: "sid"}); !slices.Equal(got, []string{"claude", "--resume", "sid"}) {
		t.Errorf("got %q", got)
	}
	for _, id := range []string{"", "--help", "a b"} {
		if got := a.ResumeArgv(&Session{ID: id}); got != nil {
			t.Errorf("%q: got %q", id, got)
		}
	}
}
