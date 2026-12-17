package cli

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/daemon"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func TestHookTest(t *testing.T) {
	testenv.Isolate(t)
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	expect := func(code int, message string, args ...string) {
		t.Helper()
		var stdout, stderr strings.Builder
		got := Main(append([]string{"hook-test"}, args...), strings.NewReader(""), &stdout, &stderr)
		if got != code || stdout.Len() > 0 || stderr.String() != message {
			t.Errorf("%d arguments: %d, %q, %q", len(args), got, stdout.String(), stderr.String())
		}
	}
	usage := "Usage: raptorpack hook-test <pane> 'text'\n"
	expect(2, usage)
	expect(2, usage, "b", "--secret", "more")
	expect(1, "raptorpack hook-test: the raptorpack daemon isn't running\n", "b", "secret")

	s := rextest.New(t)
	_, pane := s.AddTab(s.AddSession("work"), "editor")
	s.SetProcess(pane, rex.Process{Foreground: &rex.Proc{PID: os.Getpid(), Argv0: "claude"}})
	t.Setenv("REX_SERVER", "unix://"+s.Socket)
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- daemon.Run(ctx, p, version, false) }()
	t.Cleanup(func() {
		cancel()
		if err := <-ended; err != nil {
			t.Error(err)
		}
	})
	var got wire.Status
	for end := time.Now().Add(10 * time.Second); len(got.Agents) == 0 || got.Agents[0].Started == 0; time.Sleep(10 * time.Millisecond) {
		if code, stdout, _ := status(t, "--json"); code == 0 {
			if err := json.Unmarshal([]byte(stdout), &got); err != nil {
				t.Fatal(err)
			}
		}
		if time.Now().After(end) {
			t.Fatal("the agent isn't there in time")
		}
	}

	expect(1, "raptorpack hook-test: no agent runs in pane other\n", "other", "secret")
	expect(0, "", pane, "--secret")

	c, err := wire.Dial(t.Context(), p.Socket(), wire.Hello{Version: version, Role: "hook", Block: pane})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var text wire.HookText
	call := wire.HookCall{Agent: "claude", PID: os.Getpid(), Started: got.Agents[0].Started, Event: "post-tool"}
	if err := c.Call(t.Context(), wire.MethodHookClaim, call, &text); err != nil || !strings.Contains(text.Text, "\n  --secret\n") {
		t.Errorf("claimed %+v, %v", text, err)
	}
	_, stdout, _ := status(t)
	lines := strings.Split(stdout, "\n")
	if len(lines) < 5 || !strings.Contains(lines[3], "LAST HOOK") || !strings.Contains(lines[4], ":") || !strings.Contains(lines[4], " post-tool ") {
		t.Errorf("status:\n%s", stdout)
	}
	if strings.Contains(stdout, "secret") {
		t.Error("the text is in the status")
	}
}
