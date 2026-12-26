package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
)

// promptLimit is of all the questions of an action. The plugin gives each one 10 minutes.
const promptLimit = time.Hour

var errAsking = errors.New("another question is open in Rex")

// promptAnswer is the result of an action of ours that asks.
type promptAnswer struct {
	Reason string `json:"reason"` // why there is no answer, by rex.ui, or empty
	Detail string `json:"detail"`
	Choice string `json:"choice"`
}

// failed is why Rex couldn't ask, or nil also when the user gave no answer.
func (a promptAnswer) failed() error {
	switch a.Reason {
	case "", "cancelled", "timeout":
		return nil
	case "no_client":
		return errors.New("no Rex app is open to ask in")
	case "unsupported":
		return errors.New("the open Rex app can't ask questions, so update it")
	case "busy":
		return errAsking
	}
	return fmt.Errorf("the question failed: %s", cmp.Or(a.Detail, a.Reason))
}

// prompter asks the user in Rex's palette, one question at a time.
type prompter struct {
	socket string // Rex's
	asking sync.Mutex
}

// answer is ask that also reads the result, and fails when Rex couldn't ask.
func (p *prompter) answer(ctx context.Context, action string, args any, session string) (promptAnswer, error) {
	var answer promptAnswer
	result, err := p.ask(ctx, action, args, session)
	if err == nil && len(result) > 0 {
		err = json.Unmarshal(result, &answer)
	}
	return answer, cmp.Or(err, answer.failed())
}

// ask performs a palette action of ours, which asks, and returns its result. It has a
// connection of its own, since Rex takes the question away when that closes.
func (p *prompter) ask(ctx context.Context, action string, args any, session string) (json.RawMessage, error) {
	if !p.asking.TryLock() {
		return nil, errAsking
	}
	defer p.asking.Unlock()
	ctx, cancel := context.WithTimeout(ctx, promptLimit)
	defer cancel()
	client, err := rex.Dial(ctx, p.socket)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	// The session's events come too, and the client gives up when too many wait.
	go func() {
		for range client.Events() {
		}
	}()
	if _, err := client.Call(ctx, "session.attach", map[string]any{"session_id": session}, nil); err != nil {
		return nil, fmt.Errorf("ask in Rex: %w", err)
	}
	var answer struct {
		Result json.RawMessage `json:"result"`
	}
	params := map[string]any{"action": action, "args": args, "session_id": session}
	if _, err := client.Call(ctx, "client.action", params, &answer); err != nil {
		return nil, fmt.Errorf("ask in Rex: %w", err)
	}
	return answer.Result, nil
}
