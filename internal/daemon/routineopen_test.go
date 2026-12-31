package daemon

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/routine"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// answerTrial is a routineTrial whose asks can open the runs of nightly.
type answerTrial struct {
	*routineTrial
	side *sidecars
	id   int64
}

func newAnswerTrial(t *testing.T, change func(*routine.Routine)) *answerTrial {
	t.Helper()
	d := &answerTrial{routineTrial: newRoutineTrial(t)}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	current := &settings{path: d.p.Settings(), log: log, level: &slog.LevelVar{}}
	d.side = newSidecars(d.model, &sources{}, current, d.ui, "/bin/raptorpack", "/home/me", d.p.State, make(chan struct{}, 1))
	s := newServer("1", log)
	d.r.handleOpen(s, newDashOpener(d.h, current), d.side)
	d.socket = filepath.Join(d.p.State, "open.sock")
	listener, err := listen(d.socket)
	uiMust(t, err)
	ended := make(chan struct{})
	go func() { defer close(ended); _ = s.serve(d.h.ctx, listener) }()
	t.Cleanup(func() { d.end(); <-ended })
	d.id = d.adds(func(r *routine.Routine) {
		r.Schedule = ""
		if change != nil {
			change(r)
		}
	}).ID
	return d
}

func (d *answerTrial) opens(run int64, block string) error {
	d.t.Helper()
	return d.asks(d.shell, wire.MethodRoutineOpen, wire.RoutineOpen{RoutineName: wire.RoutineName{Name: "Nightly"}, Run: run, Block: block}, nil)
}

// begins starts a run and gives it back.
func (d *answerTrial) begins() routine.Run {
	d.t.Helper()
	uiMust(d.t, d.r.start(d.t.Context(), d.id))
	return d.gets().Runs[0]
}

func (d *answerTrial) over(run routine.Run, state routine.State, why, answer string) {
	d.t.Helper()
	run.State, run.Error, run.Answer = state, why, answer
	uiMust(d.t, d.r.all.End(d.t.Context(), run, d.now()))
}

// shows checks the last opened float, and gives its block and its file.
func (d *answerTrial) shows(what, tab, want string) (block, file string) {
	d.t.Helper()
	calls := d.rex.Calls("session.new_layer")
	var p struct {
		Tab    string `json:"window_id"`
		Focus  bool   `json:"focus"`
		Layout struct {
			Block struct {
				Label   string `json:"label"`
				Options struct {
					Command []string `json:"command"`
				} `json:"options"`
			} `json:"block"`
		} `json:"layout"`
	}
	uiMust(d.t, json.Unmarshal(calls[len(calls)-1].Payload, &p))
	command := p.Layout.Block.Options.Command
	if n := len(command); p.Tab != tab || !p.Focus || p.Layout.Block.Label != "View: nightly" || n < 3 || !slices.Equal(command[n-3:n-1], []string{"diff", "--view"}) {
		d.t.Fatalf("%s: opened %+v", what, p)
	}
	file = command[len(command)-1]
	text, err := os.ReadFile(file)
	uiMust(d.t, err)
	info, err := os.Stat(file)
	uiMust(d.t, err)
	if string(text) != want || info.Mode().Perm() != 0o600 || filepath.Dir(file) != diffFolder(d.p.State) || filepath.Ext(file) != ".patch" {
		d.t.Errorf("%s: %s with %v has %q, want %q", what, file, info.Mode(), text, want)
	}
	return d.side.answer, file
}

func (d *answerTrial) files() int {
	found, _ := filepath.Glob(filepath.Join(diffFolder(d.p.State), "*"))
	return len(found)
}

func TestRoutineOpenAnswer(t *testing.T) {
	d := newAnswerTrial(t, nil)
	wantRefused(t, "without runs", d.opens(0, d.shell.block), "failed", "nightly has no runs yet")
	first := d.begins()
	answer := strings.Repeat("long\n", 5000) + "\x1b]0;title\x07\x1b[31mred\x1b[0m\r\nlast"
	d.over(first, routine.Done, "", answer)
	uiMust(t, d.opens(0, ""))
	safe := strings.Repeat("long\n", 5000) + "red\nlast"
	one, _ := d.shows("an ended run", d.tab, safe)

	second := d.begins()
	d.over(second, routine.Failed, "no\x1b[2J login", "")
	uiMust(t, d.opens(0, d.other.block))
	two, _ := d.shows("a failed run, over the pane's tab", d.web, "Failed: no login\n")
	if one == two || one == "" || sidecarWindow(t, d.rex, one).WindowID != "" || sidecarWindow(t, d.rex, two).WindowID != d.web {
		t.Errorf("%q is open beside %q", one, two)
	}
	// It is ours, so what closes the panes of a daemon before this one leaves it.
	d.side.mu.Lock()
	d.side.closeOld(t.Context())
	d.side.mu.Unlock()
	if sidecarWindow(t, d.rex, two).WindowID != d.web {
		t.Error("the answer was closed")
	}

	third := d.begins()
	d.over(third, routine.Failed, "too slow", "half")
	uiMust(t, d.opens(0, ""))
	d.shows("a failed run with an answer", d.tab, "Failed: too slow\n\nhalf")
	uiMust(t, d.opens(first.ID, ""))
	last, _ := d.shows("an older run", d.tab, safe)

	fourth := d.begins()
	d.over(fourth, routine.Done, "", "\x1b[0m\n")
	before, files := d.panesOpened(), d.files()
	wantRefused(t, "without an answer", d.opens(0, ""), "failed", "run 4 of nightly gave no answer")
	wantRefused(t, "no such run", d.opens(99, ""), "failed", "nightly has no run 99")
	wantRefused(t, "an unknown pane", d.opens(first.ID, "block:nope"), "failed", "name one with --block")
	wantRefused(t, "an agent", d.asks(d.claude, wire.MethodRoutineOpen, wire.RoutineOpen{RoutineName: wire.RoutineName{Name: "nightly"}}, nil),
		"failed", "Ask the user to run `raptorpack routine open nightly`")
	if d.panesOpened() != before || d.files() != files {
		t.Error("a refused call opened something")
	}
	d.rex.Refuse("session.new_layer", d.work, rex.CodeConflict)
	wantRefused(t, "a float that Rex refuses", d.opens(first.ID, ""), "failed", "the test refuses")
	if d.files() != files || sidecarWindow(t, d.rex, last).WindowID != "" || d.side.answer != "" {
		t.Errorf("%d files, and the answer %q", d.files(), d.side.answer)
	}
}

func TestRoutineOpenAnswerClosesWithRaptorPack(t *testing.T) {
	d := newAnswerTrial(t, nil)
	d.over(d.begins(), routine.Done, "", "ok")
	uiMust(t, d.opens(0, ""))
	block, _ := d.shows("an answer", d.tab, "ok")
	d.side.closeAll(t.Context())
	if sidecarWindow(t, d.rex, block).WindowID != "" {
		t.Error("the answer stays open")
	}
}

func TestRoutineOpenAnswerOfTheDaemonBefore(t *testing.T) {
	d := newAnswerTrial(t, nil)
	d.over(d.begins(), routine.Done, "", "ok")
	uiMust(t, d.opens(0, ""))
	block, _ := d.shows("an answer", d.tab, "ok")
	side := newSidecars(d.model, &sources{}, d.side.settings, d.ui, "/bin/raptorpack", "/home/me", d.p.State, make(chan struct{}, 1))
	side.mu.Lock()
	defer side.mu.Unlock()
	if _, _, ok := side.ready(); !ok {
		t.Fatal("no Rex")
	}
	side.closeOld(t.Context())
	if sidecarWindow(t, d.rex, block).WindowID != "" {
		t.Error("the answer stays open")
	}
}

func TestRoutineOpenRunning(t *testing.T) {
	d := newAnswerTrial(t, nil)
	d.rex.AddApp()
	dash := d.rex.AddFloat(d.web)
	d.rex.FlavorPane(dash, dashboardFlavor)
	eventually(t, "the Dashboard", func() bool { return d.model.tab(dash).id != "" })
	d.over(d.begins(), routine.Skipped, "", "")
	wantRefused(t, "a skipped run", d.opens(0, ""), "failed", "run 1 of nightly was skipped, as the one before it was still going")

	run := d.begins()
	layer := d.layerOf(run)
	before, opened := len(d.moves()), d.panesOpened()
	uiMust(t, d.opens(0, dash))
	d.wantVisit("a oneshot", run.Block)
	d.wantMoves("a oneshot", before, layerState(layer, "focus"), `focus_block {"block_id":"`+run.Block+`"}`)
	if did := d.performed(); !slices.Contains(did, "session.select") || d.panesOpened() != opened || d.files() != 0 {
		t.Errorf("Rex.app did %q, and %d panes opened", did, d.panesOpened()-opened)
	}
	if sidecarWindow(t, d.rex, dash).WindowID != "" {
		t.Error("the Dashboard float hides the agent")
	}
	d.rex.ClosePane(run.Block)
	wantRefused(t, "a closed pane", d.opens(run.ID, ""), "failed", "is closed")
}

// layerOf is the layer of a run's float.
func (d *answerTrial) layerOf(run routine.Run) string {
	d.t.Helper()
	d.h.mu.Lock()
	defer d.h.mu.Unlock()
	shown, err := d.h.shown(run.HubRun)
	uiMust(d.t, err)
	if shown.Layer != wire.LayerMinimized {
		d.t.Fatalf("the float is %+v", shown)
	}
	return shown.LayerID
}

func TestRoutineOpenAgent(t *testing.T) {
	d := newAnswerTrial(t, existing)
	run := d.begins()
	before := len(d.moves())
	uiMust(t, d.opens(0, ""))
	d.wantVisit("an agent that was there", d.codex.block)
	d.wantMoves("an agent that was there", before, `focus_block {"block_id":"`+d.codex.block+`"}`)
	d.rex.ClosePane(d.codex.block)
	eventually(t, "the pane closes", func() bool {
		return !slices.ContainsFunc(d.model.status().Agents, func(a wire.AgentPane) bool { return a.BlockID == run.Block })
	})
	wantRefused(t, "its pane is gone", d.opens(0, ""), "failed", errNoAgentPane.Error())

	d = newAnswerTrial(t, interactive)
	run = d.begins()
	layer := d.layerOf(run)
	before = len(d.moves())
	uiMust(t, d.opens(run.ID, ""))
	d.wantMoves("a new agent", before, layerState(layer, "focus"), `focus_block {"block_id":"`+run.Block+`"}`)

	start, err := newAnswerTrial(t, nil).r.all.Start(t.Context(), 1, d.now())
	uiMust(t, err)
	if err := d.h.goTo(t.Context(), start.Run); err == nil || !strings.Contains(err.Error(), "just starting") {
		t.Errorf("without its agent: %v", err)
	}
}
