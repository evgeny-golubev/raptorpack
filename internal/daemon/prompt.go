package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
)

const promptLimit = 10 * time.Minute

var errAsking = errors.New("another question is open")

// prompter asks the user in Rex's palette, one question at a time.
type prompter struct {
	socket string // Rex's
	asking sync.Mutex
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
