package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	t.Cleanup(func() {
		feed.mu.Lock()
		readers := slices.Collect(maps.Keys(feed.windows))
		feed.mu.Unlock()
		for _, reader := range readers {
			feed.stop(reader)
		}
	})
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
	feed.mu.Lock()
	shared := len(feed.feeds) == 2 && len(feed.feeds[tab].readers) == 2
	feed.mu.Unlock()
	if !shared {
		t.Error("two readers of a window have no one feed")
	}
	feed.stop(side)
	if !exists(file) {
		t.Error("the stop of the first reader removed the file of the window")
	}
	s.ClosePane(side)
	more := s.AddSplit(a)
	s.SetProcess(more, program(9, "claude", "/src"))
	eventually(t, "the new agent without the first reader", func() bool {
		_, got, ok := readSnap(file)
		return ok && len(got.Members) == 2
	})

	feed.start(hidden, tab)
	if exists(behindFile) {
		t.Error("a sidecar that moved left the file of its old tab")
	}
	feed.stop(hidden)
	if !exists(file) {
		t.Error("a sidecar that moved away removed the file of its new tab's other one")
	}
	pond := s.AddSplit(b)
	s.LabelPane(pond, "Crabs")
	feed.start(pond, behind)
	eventually(t, "the file of a pond alone", func() bool { return exists(behindFile) })
	feed.stop(pond)
	if exists(behindFile) {
		t.Error("the stop of a pond alone left its file")
	}

	s.DropConnections()
	data := result(t, "the lost link", lost)
	if e, _, ok := readSnap(file); !ok || e.RexLink {
		t.Errorf("after a disconnect: %s", data)
	} else if !bytes.Contains(data, []byte(`"rex_link":false`)) {
		t.Errorf("after a disconnect: %s", data)
	}

	feed.stop(second)
	for _, name := range []string{".json", ".seq"} {
		if _, err := os.Stat(strings.TrimSuffix(file, ".json") + name); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s after the stop: %v", name, err)
		}
	}
}
