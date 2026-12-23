package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	sessiontab "github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/snap"
)

var update = flag.Bool("update", false, "write testdata/snap again")

// readSnap is the envelope and the Snapshot in a snapshot file, or ok false.
func readSnap(path string) (e snap.Envelope, s sessiontab.Snapshot, ok bool) {
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &e) != nil || json.Unmarshal(e.Data, &s) != nil {
		return e, s, false
	}
	return e, s, true
}

func TestSnapfeed(t *testing.T) {
	p := isolate(t)
	s := rextest.New(t)
	work := s.AddSession("work")
	tab, a := s.AddTab(work, "api")
	side := s.AddSplit(a)
	s.FlavorPane(side, sidecarFlavor)
	s.SetProcess(a, program(7, "claude", "/src"))
	behind, b := s.AddTab(work, "web")
	hidden := s.AddSplit(b)
	s.FlavorPane(hidden, sidecarFlavor)
	s.SetProcess(b, program(8, "claude", "/src"))
	s.Focus(a)

	writer, err := snap.New(p.Snap(), time.Now)
	uiMust(t, err)
	file := filepath.Join(p.Snap(), snap.FileName(tab)+".json")
	lost := make(chan []byte, 1)
	m := newModel("1", slog.New(slog.NewTextHandler(&syncBuffer{}, nil)), func() {})
	m.processes = func(_ context.Context, pid int) (map[int]agent.Process, error) {
		return map[int]agent.Process{pid: {Started: int64(pid)}}, nil
	}
	// Called in the model's goroutine, so the file can't go back to up meanwhile.
	m.linked = func(up bool) {
		uiMust(t, writer.SetLink(up))
		if !up {
			data, _ := os.ReadFile(file)
			select {
			case lost <- data:
			default:
			}
		}
	}
	conversation := newTalk(t.Context(), p.Database(), m, nil, "")
	t.Cleanup(conversation.close)
	conversation.answerFile = p.HubAnswer
	from := &sources{git: func(context.Context, string) (string, error) { return "", errors.New("no repository") }}

	client, err := rex.Dial(testContext(t), s.Socket)
	uiMust(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	followed := make(chan struct{})
	go func() { m.follow(ctx, client); close(followed) }()
	t.Cleanup(func() { cancel(); <-followed; client.Close() })
	eventually(t, "the agents", func() bool { return len(m.status().Agents) == 2 && !m.tab(hidden).active })

	feed := newSnapfeed(ctx, m, conversation, from, writer, config.Defaults)
	feed.start(side, tab)
	t.Cleanup(func() { feed.stop(side) })
	for end := time.Now().Add(time.Second); ; time.Sleep(10 * time.Millisecond) {
		e, got, ok := readSnap(file)
		if ok && len(got.Members) == 1 && got.Members[0].Block == a && got.Selected == a {
			if e.Kind != sidecarKind || e.Schema != snap.Schema || !e.RexLink {
				t.Errorf("envelope %+v", e)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatalf("no snapshot with the agent in a second: %+v", got)
		}
	}

	exists := func(file string) bool {
		_, err := os.Stat(file)
		return err == nil
	}
	behindFile := filepath.Join(p.Snap(), snap.FileName(behind)+".seq")
	feed.start(hidden, behind)
	eventually(t, "the file of a tab behind", func() bool { return exists(behindFile) })

	second := s.AddSplit(a)
	feed.start(second, tab)
	feed.stop(second)
	if !exists(file) {
		t.Error("the stop of a second sidecar in the tab removed its file")
	}
	feed.start(hidden, tab)
	if exists(behindFile) {
		t.Error("a sidecar that moved left the file of its old tab")
	}
	feed.stop(hidden)
	if !exists(file) {
		t.Error("a sidecar that moved away removed the file of its new tab's other one")
	}

	s.DropConnections()
	data := result(t, "the lost link", lost)
	if e, _, ok := readSnap(file); !ok || e.RexLink {
		t.Errorf("after a disconnect: %s", data)
	} else if !bytes.Contains(data, []byte(`"rex_link":false`)) {
		t.Errorf("after a disconnect: %s", data)
	}

	feed.stop(side)
	for _, name := range []string{".json", ".seq"} {
		if _, err := os.Stat(strings.TrimSuffix(file, ".json") + name); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s after the stop: %v", name, err)
		}
	}
}

// TestSnapFixtures writes the snapshot files that the Lua tests read.
func TestSnapFixtures(t *testing.T) {
	used := 42.5
	claude := sessiontab.Member{Block: "block:1", Agent: agent.Claude, Model: "Opus 4.7", State: rex.PaneWorking, Title: "Fix the login", Used: &used, Name: "claude-1"}
	codex := sessiontab.Member{Block: "block:2", Agent: agent.Codex, State: rex.PaneIdle, Title: "Write the tests", Name: "codex-1"}
	long := strings.Repeat("a very long title that goes on ", 6)
	fixtures := map[string]sessiontab.Snapshot{
		"one_agent": {
			Tab: "demo", Members: []sessiontab.Member{claude}, Selected: "block:1", Agent: agent.Claude,
			Title: claude.Title, Model: claude.Model, Branch: "main", Repo: "/tmp/demo",
		},
		"two_agents": {
			Tab: "demo", Members: []sessiontab.Member{claude, codex}, Selected: "block:2", Agent: agent.Codex,
			Title: codex.Title, Branch: "main", Repo: "/tmp/demo",
		},
		"no_agents": {Tab: "demo"},
		"long_names": {
			Tab:      "a tab with a name much longer than the sidecar",
			Members:  []sessiontab.Member{{Block: "block:1", Agent: agent.Claude, State: rex.PaneWorking, Title: long, Name: "claude-1"}},
			Selected: "block:1", Agent: agent.Claude, Title: long,
			Branch: "feature/" + strings.Repeat("very-long-branch-name-", 4) + "end", Repo: "/tmp/demo",
		},
	}
	clock := time.UnixMilli(1_766_000_000_000)
	dir := t.TempDir()
	w, err := snap.New(dir, func() time.Time { return clock })
	uiMust(t, err)
	folder := filepath.Join("..", "..", "testdata", "snap")
	for _, name := range slices.Sorted(maps.Keys(fixtures)) { // in order, for fixed seqs
		data, err := json.Marshal(fixtures[name])
		uiMust(t, err)
		uiMust(t, w.Write(name, sidecarKind, data))
		got, err := os.ReadFile(filepath.Join(dir, name+".json"))
		uiMust(t, err)
		snapFixture(t, filepath.Join(folder, name+".json"), got)
	}

	names := map[string]string{}
	for _, window := range []string{"window:1", "tab-2.a_b", "w/../x", "tab 1", "é"} {
		names[window] = snap.FileName(window)
	}
	data, err := json.MarshalIndent(names, "", "  ")
	uiMust(t, err)
	snapFixture(t, filepath.Join(folder, "names.json"), append(data, '\n'))
}

func snapFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if *update {
		uiMust(t, os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, data, 0o644))
		return
	}
	want, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, want) {
		t.Errorf("%s differs (run with -update): %v\ngot  %s\nwant %s", path, err, data, want)
	}
}
