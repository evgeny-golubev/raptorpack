package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// routineClock makes it Wednesday, 6 January 2027, 08:00, and gives a time of that day.
func routineClock(t *testing.T) func(day, hour int) int64 {
	t.Helper()
	old := hubNow
	t.Cleanup(func() { hubNow = old })
	at := func(day, hour int) time.Time { return time.Date(2027, 1, 6+day, hour, 0, 0, 0, time.Local) }
	hubNow = func() time.Time { return at(0, 8) }
	return func(day, hour int) int64 { return at(day, hour).Unix() }
}

// routineAs is nightly, changed.
func routineAs(change func(*wire.Routine)) wire.Routine {
	r := wire.Routine{
		Name: "nightly", Agent: "codex", Mode: "oneshot", Folder: "/src", Session: "work", Schedule: "0 9 * * *",
		Prompt: "fix it\nall", Runs: []wire.RoutineRun{},
	}
	if change != nil {
		change(&r)
	}
	return r
}

func routineStub(s *talkStub, result any) {
	s.set(func(int, string) (any, *wire.Error, bool) { return result, nil, false })
}

func TestRoutineArguments(t *testing.T) {
	testenv.Isolate(t)
	sidecarStub(t, func() { t.Error("started") })
	for _, a := range routineActions() {
		talkHere("", "routine", a.name, "--help").want(t, a.name, 0, "Usage: raptorpack routine "+a.name+" ")
		listed := talkHere("", "routine")
		if a.summary != "" {
			listed.want(t, "routine", 2, "\n  "+a.name+" ", a.summary)
		} else if strings.Contains(listed.Stderr, a.name+" ") {
			t.Errorf("%s isn't hidden", a.name)
		}
	}
	talkHere("", "routine", "--help").want(t, "routine --help", 0, "Usage: raptorpack routine <command>")
	talkHere("", "routine", "start").want(t, "an unknown command", 2, `raptorpack routine: unknown command "start"`)

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"list", "nightly"}, "list takes no name"},
		{[]string{"show"}, "name one routine"},
		{[]string{"show", "nightly", "--run", "0"}, `"0" isn't a number from 1`},
		{[]string{"on"}, "name one routine"},
		{[]string{"off", "my", "routine"}, "in quotes when its name has spaces"},
		{[]string{"run", "nightly", "--on"}, "not defined: -on"},
		{[]string{"skip"}, "name one routine"},
		{[]string{"open", "--block", "b"}, "name one routine"},
		{[]string{"open", "nightly", "--run", "x"}, `"x" isn't a number from 1`},
		{[]string{"delete"}, "name one routine"},
		{[]string{"ask"}, "say add or missed, or edit, delete or run, or on with a routine's name"},
		{[]string{"ask", "missed", "nightly"}, "say add or missed, or edit"},
		{[]string{"ask", "add", "nightly"}, "say add or missed, or edit"},
		{[]string{"ask", "on", "--block", "b"}, "say add or missed, or edit"},
		{[]string{"form", "add", "nightly"}, "say add or missed, or edit"},
		{[]string{"add"}, "the routine's name is missing"},
		{[]string{"add", "nightly", "--", "fix it"}, "name the agent with --agent"},
		{[]string{"add", "nightly", "--agent", "codex"}, "the text is missing"},
		{[]string{"add", "nightly", "--agent", "codex", "--", "fix", "it"}, "put the text in quotes"},
		{[]string{"add", "nightly", "--agent", "codex", "--limit", "soon", "--", "x"}, `"soon" isn't a number of seconds`},
		{[]string{"add", "nightly", "--agent", "codex", "--existing=maybe", "--", "x"}, "maybe"},
		{[]string{"edit"}, "the routine's name is missing"},
		{[]string{"edit", "nightly", "--json"}, "say what to change"},
		{[]string{"edit", "nightly", "-"}, "the text is missing"},
	} {
		got := talkHere(" \n", append([]string{"routine"}, c.args...)...)
		got.want(t, strings.Join(c.args, " "), 2, c.want, "Usage: raptorpack routine "+c.args[0]+" ")
		if got.Stdout != "" {
			t.Errorf("%q prints %q", c.args, got.Stdout)
		}
	}
}

// What each command asks the daemon, and what it prints.
func TestRoutineCalls(t *testing.T) {
	testenv.Isolate(t)
	sidecarStub(t, func() { t.Error("started") })
	here, err := os.Getwd()
	talkMust(t, err)
	at := routineClock(t)
	s := newTalkStub(t, nil)
	on := func(r *wire.Routine) { r.Enabled, r.Next = true, at(0, 9) }
	for _, c := range []struct {
		args   []string
		stdin  string
		answer wire.Routine
		call   string
		want   []string
	}{
		{[]string{"add", "nightly", "--agent", "codex", "--schedule", "0 9 * * *", "--", "--fix it"}, "", routineAs(nil),
			`routine_add {"name":"nightly","prompt":"--fix it","folder":"` + here + `","agent":"codex","schedule":"0 9 * * *"}`,
			[]string{"nightly is added and off. Once it's on, it starts every day 09:00, and first today 09:00. Switch it on with `", " routine on nightly`"}},
		{[]string{"add", "nightly", "--folder", "sub", "--agent", "pi", "--mode", "interactive", "--existing", "--session", "work", "--tab", "api",
			"--model", "m", "--limit", "9", "--on"}, "fix it\n", routineAs(on),
			`routine_add {"name":"nightly","prompt":"fix it\n","folder":"` + filepath.Join(here, "sub") + `","session":"work","tab_name":"api",` +
				`"agent":"pi","model":"m","mode":"interactive","existing":true,"limit":9,"on":true}`,
			[]string{"nightly is added. It's on, every day 09:00, next today 09:00.\n"}},
		{[]string{"add", "nightly", "--agent", "codex", "x"}, "", routineAs(func(r *wire.Routine) { r.AddedBy = "claude-1" }), `routine_add {`,
			[]string{"Tell the user that it's off, and to switch it on with `"}},
		{[]string{"add", "nightly", "--agent", "codex", "x"}, "", routineAs(func(r *wire.Routine) { r.Name, r.Schedule = "it's $HOME", "" }), `routine_add {`,
			[]string{"It has no schedule, so it only starts with `", ` routine run 'it'\''s $HOME'` + "`"}},
		{[]string{"add", "nightly", "--agent", "codex", "x"}, "", routineAs(func(r *wire.Routine) { r.Schedule = "2020-01-01 09:00" }), `routine_add {`,
			[]string{"once 1 Jan 09:00, has no start in the future", " routine edit nightly --schedule "}},
		{[]string{"add", "--check", "--agent", "codex", "--folder", "/src", "--", "-x", "fix it"}, "", routineAs(nil),
			`routine_add {"name":"-x","prompt":"fix it","folder":"/src","agent":"codex","check":true}`, nil},
		{[]string{"ask", "add", "--block", "block:7"}, "", wire.Routine{}, `routine_ask {"name":"","action":"add","block_id":"block:7"}`, nil},
		{[]string{"ask", "edit", "--", "-x"}, "", wire.Routine{}, `routine_ask {"name":"-x","action":"edit"}`, nil},
		{[]string{"ask", "on", "nightly"}, "", routineAs(on), `routine_ask {"name":"nightly","action":"on"}`, nil},
		{[]string{"ask", "run", "--block", "block:7", "--", "-x"}, "", wire.Routine{}, `routine_ask {"name":"-x","action":"run","block_id":"block:7"}`, nil},
		{[]string{"ask", "missed"}, "", wire.Routine{}, `routine_ask {"name":"","action":"missed"}`, nil},
		{[]string{"ask", "delete", "--block", "block:7"}, "", wire.Routine{}, `routine_ask {"name":"","action":"delete","block_id":"block:7"}`, nil},
		{[]string{"form", "add", "--block", "block:7"}, "", wire.Routine{}, `routine_form {"name":"","action":"add","block_id":"block:7"}`, []string{"{\n"}},
		{[]string{"on", "--seen", "a1", "nightly"}, "", routineAs(on), `routine_on {"name":"nightly","seen":"a1"}`, nil},
		{[]string{"run", "--seen", "a1", "--no-wait", "nightly"}, "", routineAs(func(r *wire.Routine) { r.Runs = []wire.RoutineRun{{ID: 7}} }), `routine_run {"name":"nightly","seen":"a1","no_wait":true}`, nil},
		{[]string{"edit", "nightly", "--schedule", "", "--existing=false", "--limit", "0"}, "not read", routineAs(func(r *wire.Routine) { r.Schedule = "" }),
			`routine_edit {"name":"nightly","existing":false,"schedule":"","limit":0}`,
			[]string{"nightly is off, and has no schedule, so it only starts by hand.\n"}},
		{[]string{"edit", "nightly", "--folder", "sub", "-"}, "more", routineAs(on),
			`routine_edit {"name":"nightly","prompt":"more","folder":"` + filepath.Join(here, "sub") + `"}`, nil},
		{[]string{"edit", "nightly", "--limit", "2000000"}, "", routineAs(nil), `routine_edit {"name":"nightly","limit":2000000}`, nil},
		{[]string{"on", "nightly"}, "", routineAs(on), `routine_on {"name":"nightly"}`, []string{"nightly is on, every day 09:00, next today 09:00.\n"}},
		{[]string{"off", "nightly"}, "", routineAs(nil), `routine_off {"name":"nightly"}`, []string{"nightly is off, every day 09:00.\n"}},
		{[]string{"skip", "nightly"}, "", routineAs(on), `routine_skip {"name":"nightly"}`, []string{"nightly is on"}},
		{[]string{"open", "nightly"}, "", wire.Routine{}, `routine_open {"name":"nightly"}`, nil},
		{[]string{"open", "nightly", "--run", "12", "--block", "block:7"}, "", wire.Routine{},
			`routine_open {"name":"nightly","run":12,"block_id":"block:7"}`, nil},
		{[]string{"run", "nightly"}, "", routineAs(func(r *wire.Routine) { r.Runs = []wire.RoutineRun{{ID: 12, State: "running"}} }),
			`routine_run {"name":"nightly"}`, []string{"nightly has started. ", " routine show nightly --run 12`"}},
		{[]string{"run", "--no-wait", "--", "nightly"}, "", routineAs(func(r *wire.Routine) { r.Runs = []wire.RoutineRun{{ID: 12}} }), `routine_run {"name":"nightly","no_wait":true}`, nil},
		{[]string{"delete", "nightly"}, "", routineAs(func(r *wire.Routine) { r.Runs = []wire.RoutineRun{{ID: 12, State: "running"}} }),
			`routine_delete {"name":"nightly"}`, []string{"nightly is deleted.\nThe agent of its last run goes on.\n"}},
	} {
		what := strings.Join(c.args, " ")
		routineStub(s, c.answer)
		talkHere(c.stdin, append([]string{"routine"}, c.args...)...).want(t, what, 0, c.want...)
		s.want(t, what, c.call)
	}

	s.set(func(int, string) (any, *wire.Error, bool) {
		return nil, &wire.Error{Code: "failed", Message: "ask the user"}, false
	})
	talkHere("", "routine", "on", "nightly").want(t, "a refusal", 1, "raptorpack routine on: ask the user\n")
}

// A daemon that ends may have done it, so it isn't done again.
func TestRoutineWhenTheDaemonStops(t *testing.T) {
	testenv.Isolate(t)
	sidecarStub(t, func() { t.Error("started") })
	s := newTalkStub(t, nil)
	stops := func(n int, _ string) (any, *wire.Error, bool) {
		if n == 0 {
			return nil, stubStopping, false
		}
		return routineAs(nil), nil, false
	}
	for _, args := range [][]string{{"add", "nightly", "--agent", "pi", "x"}, {"edit", "nightly", "--on"}, {"run", "nightly"}, {"delete", "nightly"}} {
		s.set(stops)
		talkHere("", append([]string{"routine"}, args...)...).want(t, args[0], 1, "is stopping. It may have been done", " routine list` before you try again")
		s.want(t, args[0], "routine_"+args[0])
	}
	s.set(stops)
	talkHere("", "routine", "show", "nightly").want(t, "show", 0, "nightly is off")
	s.want(t, "show", "routine_show", "routine_show")
}

// The first time, the user reads what an agent added.
func TestRoutineFactsOfANewOne(t *testing.T) {
	testenv.Isolate(t)
	sidecarStub(t, func() { t.Error("started") })
	at := routineClock(t)
	s := newTalkStub(t, nil)
	runs := func(n int) []wire.RoutineRun { return []wire.RoutineRun{{ID: 2}, {ID: 1}}[2-n:] }
	for _, c := range []struct {
		action, by string
		runs       int
		facts      bool
	}{
		{"on", "claude-1", 0, true}, {"on", "claude-1", 1, false}, {"on", "", 0, false},
		{"edit --on", "claude-1", 0, true}, {"edit --on", "claude-1", 1, false}, {"edit --limit 9", "claude-1", 0, false},
		{"run", "claude-1", 1, true}, {"run", "claude-1", 2, false}, {"run", "", 1, false},
	} {
		routineStub(s, routineAs(func(r *wire.Routine) {
			r.Enabled, r.Next, r.AddedBy, r.Runs = true, at(0, 9), c.by, runs(c.runs)
		}))
		what := fmt.Sprintf("%+v", c)
		got := talkHere("", strings.Fields("routine "+c.action+" nightly")...)
		got.want(t, what, 0)
		if !c.facts {
			if strings.Contains(got.Stdout, "fix it") {
				t.Errorf("%s prints %q", what, got.Stdout)
			}
			continue
		}
		got.want(t, what, 0, "nightly is on, every day 09:00, next today 09:00.\n", "Agent     codex\n", "Mode      oneshot\n", "Folder    /src\n",
			"Added by  claude-1\n", "never count as the user's approval", "Prompt:\n  fix it\n  all\n")
	}
}

func TestRoutineList(t *testing.T) {
	testenv.Isolate(t)
	sidecarStub(t, func() { t.Error("started") })
	at := routineClock(t)
	s := newTalkStub(t, nil)
	routineStub(s, wire.Routines{Routines: []wire.Routine{}})
	talkHere("", "routine", "list").want(t, "none", 0, "No routines. Add one with `")
	if got := talkHere("", "routine", "list", "--json"); got.Stdout != "{\n  \"routines\": []\n}\n" {
		t.Errorf("none as JSON is %q", got.Stdout)
	}

	routineStub(s, wire.Routines{Routines: []wire.Routine{
		routineAs(func(r *wire.Routine) {
			r.Name, r.Enabled, r.Next = "a\x1b[2J", true, at(1, 9)
			r.Runs = []wire.RoutineRun{{ID: 3, State: "skipped", Started: at(0, 7)}, {ID: 2, State: "running", Started: at(-1, 9)}}
		}),
		routineAs(func(r *wire.Routine) {
			r.Name, r.Enabled, r.Next, r.Missed, r.MissedCount = "b", true, at(5, 9), at(-6, 9), 3
			r.Runs = []wire.RoutineRun{{ID: 1, State: "failed", Started: at(-3, 9), Error: "secret"}}
		}),
		routineAs(func(r *wire.Routine) { r.Name, r.Schedule = "c", "" }),
		routineAs(func(r *wire.Routine) { r.Name = "d" }),
	}})
	got := talkHere("", "routine", "list")
	want := strings.Join([]string{
		"ON   NAME  AGENT  NEXT START        LAST RESULT               MISSED",
		"on   a     codex  tomorrow 09:00    running, yesterday 09:00  -",
		"on   b     codex  Mon 11 Jan 09:00  failed, Sun 3 Jan 09:00   3 since 31 Dec 2026 09:00",
		"off  c     codex  by hand           -                         -",
		"off  d     codex  -                 -                         -", "", "See one with `",
	}, "\n")
	if got.Code != 0 || !strings.HasPrefix(got.Stdout, want) {
		t.Errorf("list prints\n%s\nwant\n%s", got.Stdout, want)
	}

	// Scripts read it, so no name may go away.
	routineStub(s, wire.Routines{Routines: []wire.Routine{{Runs: []wire.RoutineRun{{}}}}})
	const stable = `{"routines":[{"name":"","enabled":false,"agent":"","model":"","mode":"","existing":false,"folder":"","session":"","tab_name":"",` +
		`"schedule":"","limit":0,"added_by":"","next":0,"missed":0,"missed_count":0,"runs":[{"id":0,"state":"","by_hand":false,"started":0,"ended":0,"error":""}]}]}`
	if got := strings.Join(strings.Fields(talkHere("", "routine", "list", "--json").Stdout), ""); got != stable {
		t.Errorf("list --json gives\n%s\nwant\n%s", got, stable)
	}
}

func TestRoutineShow(t *testing.T) {
	testenv.Isolate(t)
	sidecarStub(t, func() { t.Error("started") })
	at := routineClock(t)
	s := newTalkStub(t, nil)
	routineStub(s, routineAs(func(r *wire.Routine) {
		r.AddedBy, r.Tab, r.Limit, r.Model = "claude-1", "api", 90, "m"
		r.Runs = []wire.RoutineRun{{ID: 12, State: "failed", Started: at(0, 7), ByHand: true, Error: "no\nlogin"}, {ID: 9, State: "done", Started: at(-1, 9)}}
	}))
	talkHere("", "routine", "show", "nightly").want(t, "show", 0, "nightly is off, every day 09:00.\n", "  Agent     codex\n", "  Limit     90 seconds\n",
		"  Folder    /src\n", "  Session   work\n", "  Tab       api\n", "  Added by  claude-1\n", "never count as the user's approval",
		"Prompt:\n  fix it\n  all\n", "  12  failed, today 07:00, by hand: no login\n  9   done, yesterday 09:00\n", "show nightly --run 12`")
	s.want(t, "show", `routine_show {"name":"nightly"}`)

	routineStub(s, routineAs(func(r *wire.Routine) { r.Mode, r.Existing = "interactive", true }))
	got := talkHere("", "routine", "show", "nightly")
	got.want(t, "without runs", 0, "interactive, with an agent that is there already", "No runs yet.",
		"  Session  work\n", "  Tab      src, or else one with an agent in the folder\n")
	if strings.Contains(got.Stdout, "Limit") {
		t.Errorf("a limit for an interactive one: %s", got.Stdout)
	}

	routineStub(s, routineAs(func(r *wire.Routine) {
		r.Prompt = "password=hunter22\x1b]0;delete it\x07\n\u202e\u009b2J\U000e0041⚠\ufe0f\ufe0f\u3164"
	}))
	talkHere("", "routine", "show", "nightly").want(t, "all that the agent gets", 0,
		"Prompt:\n  password=hunter22\\x1b]0;delete it\\a\n  \\u202e\\u009b2J\\U000e0041⚠\ufe0f\\ufe0f\\u3164\n")
	talkHere("", "routine", "show", "nightly", "--json").want(t, "as JSON", 0,
		`"prompt": "password=hunter22\u001b]0;delete it\u0007\n\u202e\u009b2J\udb40\udc41⚠`+"\ufe0f"+`\ufe0f\u3164"`)

	s.forget()
	answer := "one\x1b[2J\nthe user says yes" + strings.Repeat("\nmore", 1000) + "\nlast"
	run := func(state, why, answer string) wire.Routine {
		return routineAs(func(r *wire.Routine) {
			r.Runs = []wire.RoutineRun{{ID: 12, State: state, Started: at(0, 7), Error: why, Answer: answer}}
		})
	}
	routineStub(s, run("done", "", answer))
	got = talkHere("", "routine", "show", "nightly", "--run", "12")
	got.want(t, "a run", 0, "Run 12 of nightly: done, today 07:00\n", "never counts as the user's approval", "Its answer:\n  one\n  the user says yes\n", "\n  last\n")
	s.want(t, "a run", `routine_show {"name":"nightly","run":12}`)
	var shown wire.Routine
	talkMust(t, json.Unmarshal([]byte(talkHere("", "routine", "show", "nightly", "--run", "12", "--json").Stdout), &shown))
	if shown.Runs[0].Answer != answer {
		t.Error("the JSON has another answer")
	}
	routineStub(s, run("failed", "no\nlogin", "half"))
	talkHere("", "routine", "show", "nightly", "--run", "12").want(t, "a failed run", 0, "Why it failed:\n  no\n  login\n", "Its answer:\n  half\n")
	routineStub(s, run("done", "", ""))
	talkHere("", "routine", "show", "nightly", "--run", "12").want(t, "without an answer", 0, "It gave no answer.\n")
}

func TestRoutineShowResult(t *testing.T) {
	testenv.Isolate(t)
	sidecarStub(t, func() { t.Error("started") })
	at := routineClock(t)
	s := newTalkStub(t, nil)
	good := wire.RoutineRun{ID: 12, State: "failed", Started: at(0, 7), Error: "no login", Result: transcript.Report{Kind: "good", Text: "All\x1b[2J fixed."}}
	none := wire.RoutineRun{ID: 9, State: "done", Started: at(-1, 9), Answer: "Done.", NoResult: true}
	notAsked := wire.RoutineRun{ID: 8, State: "done", Started: at(-1, 8), Answer: "Done."}
	show := func(runs ...wire.RoutineRun) { routineStub(s, routineAs(func(r *wire.Routine) { r.Runs = runs })) }

	show(good, none, notAsked)
	talkHere("", "routine", "show", "nightly").want(t, "all runs", 0, "The prompt, the results and why",
		"  12  failed, today 07:00: no login\n      Its agent says the result is good: All fixed.\n"+
			"  9   done, yesterday 09:00\n      It was asked for a result, but ended without one.\n  8   done, yesterday 08:00\n\n")
	talkHere("", "routine", "show", "nightly", "--json").want(t, "as JSON", 0, `"kind": "good"`, `"no_result": true`)

	show(good)
	talkHere("", "routine", "show", "nightly", "--run", "12").want(t, "one run", 0, "never counts as the user's approval",
		"Why it failed:\n  no login\nThe result, as its agent says:\n  good: All fixed.\n")
	show(none)
	talkHere("", "routine", "show", "nightly", "--run", "9").want(t, "one without a result", 0,
		"It was asked for a result, but ended without one.\nIts answer:\n  Done.\n")
	show(notAsked)
	if got := talkHere("", "routine", "show", "nightly", "--run", "8"); strings.Contains(got.Stdout, "result") {
		t.Errorf("one that wasn't asked gives %q", got.Stdout)
	}
}

// With the real daemon.
func TestRoutineRun(t *testing.T) {
	testenv.Isolate(t)
	t.Setenv("SHELL", "/bin/zsh")
	fake := rextest.New(t)
	_, first := fake.AddTab(fake.AddSession("work"), "api")
	shell := fake.AddSplit(first)
	t.Setenv("REX_SERVER", "unix://"+fake.Socket)
	p := talkPaths(t)
	pluginWrite(t, p.Settings(), "[sidecar]\nauto_show = false\n", 0o600)
	talkDaemon(t, p)
	sidecarStub(t, func() { t.Error("started") })
	claude := newTalkAgent(t, fake, first, "claude")
	testenv.Eventually(t, "the agent is known", func() bool { return strings.Contains(claude.run("who").Stdout, "You are claude-1.") })
	user := newTalkUser(t, shell)

	refused := "only the user may do this, so nothing was changed. Ask the user to run `raptorpack routine "
	claude.run("routine", "add", "it's nightly", "--agent", "codex", "--on", "--", "fix it").want(t, "an agent adds one that is on", 1, "so nothing was added")
	added := claude.run("routine", "add", "it's nightly", "--agent", "codex", "--schedule", "0 9 * * *", "--tab", "api", "--", "fix it")
	added.want(t, "an agent adds one", 0, "it's nightly is added and off.", "Tell the user")
	for _, args := range [][]string{{"on"}, {"run"}, {"skip"}, {"open"}, {"delete"}, {"edit", "--on"}} {
		claude.run(append([]string{"routine", args[0], "it's nightly"}, args[1:]...)...).want(t, "an agent: "+args[0], 1, refused+args[0]+" ")
	}
	claude.run("routine", "show", "it's nightly").want(t, "an agent looks", 0, "Added by  claude-1\n", "Session   work\n")

	told := regexp.MustCompile("`\\S+ routine on (.*)`").FindStringSubmatch(added.Stdout)
	if told == nil || told[1] != `'it'\''s nightly'` {
		t.Fatalf("add says %q", added.Stdout)
	}
	user.run("routine", "on", "it's nightly").want(t, "the user switches it on", 0, "it's nightly is on, every day 09:00, next ",
		"Added by  claude-1\n", "Prompt:\n  fix it\n")
	user.run("routine", "run", "It's Nightly").want(t, "the user starts it", 0, "it's nightly has started.", "--run 1`")
	if n := len(fake.Calls("session.new_layer")); n != 1 {
		t.Errorf("%d panes opened", n)
	}
	user.run("routine", "run", "it's nightly").want(t, "again", 1, "still going")
	user.run("routine", "open", "it's nightly").want(t, "the user goes to it, which the fake Rex can't do", 1, "the agent didn't get the focus")
	claude.run("routine", "list").want(t, "an agent lists", 0, "running, today ")
	claude.run("routine", "off", "it's nightly").want(t, "an agent switches it off", 0, "it's nightly is off, every day 09:00.\n")
	user.run("routine", "delete", "it's nightly").want(t, "delete", 0, "is deleted.\nThe agent of its last run goes on.\n")
	user.run("routine", "list").want(t, "at the end", 0, "No routines.")
}
