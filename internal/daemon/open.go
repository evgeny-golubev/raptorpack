package daemon

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
)

// opener opens every pane of ours.
type opener struct {
	rex    rex.API
	log    *slog.Logger
	ui     *uiState
	binary string        // the running one
	settle time.Duration // until Rex.app has evened out a new split
	limit  time.Duration // of one call to Rex
}

// openPane is a pane that runs `raptorpack <args>`, or a block of flavor: a split
// beside anchor, a tab of its own, or else a float in the tab.
type openPane struct {
	instance string // Rex's
	session  string
	tab      string
	label    string
	folder   string
	args     []string
	flavor   string // a block type of a Rex plugin, which runs no command
	focus    bool

	anchor    string                     // a pane or a split
	direction string                     // of the split: rex.SplitHorizontal, the default, or rex.SplitVertical
	side      string                     // of anchor: "after", the default, to the right or below, or "before"
	beside    string                     // the pane on the other side of the new one, whose share is set again
	share     func(block string) float64 // of what is on the left or above, as it is now, for the new pane, or "" before it opens; nil leaves it to Rex

	newTab bool // a tab of its own in the session, with the pane's label

	bounds    [4]float64 // of a float: x, y, width and height, as parts of the tab
	minimized bool       // only for a float

	shell string // a login shell to start it through, for a program that needs the user's PATH

	options map[string]string // of a block of flavor

	startTab string // a Dashboard's, kept in ui.json
	stays    bool   // a pond's, kept in ui.json
}

func newOpener(api rex.API, binary string, log *slog.Logger, ui *uiState) *opener {
	return &opener{
		rex: api, log: log, ui: ui, binary: binary,
		settle: 500 * time.Millisecond, limit: 5 * time.Second,
	}
}

// open returns the ID of the new pane. A split's share is set again after open
// has returned, unless ctx ends first.
func (o *opener) open(ctx context.Context, p openPane) (string, error) {
	block := map[string]any{"flavor": p.flavor, "label": p.label}
	if p.flavor == "" {
		command := openCommand(o.binary, os.Getenv("RAPTORPACK_HOME"), os.Getenv("HOME"), p.args)
		if p.shell != "" {
			command = hub.LoginCommand(p.shell, command)
		}
		block["flavor"] = "com.superlogical.terminal.shell"
		block["options"] = map[string]any{"command": command, "shell": "none", "cwd": p.folder}
	} else if p.options != nil {
		block["options"] = p.options
	}
	params := map[string]any{"session_id": p.session, "layout": map[string]any{"block": block}}
	method := "session.new_layer"
	switch {
	case p.newTab:
		method = "session.new_window"
		params["window_label"] = p.label
	case p.anchor != "":
		method = "session.new_split"
		params["anchor_id"], params["direction"], params["side"] = p.anchor, p.split(), cmp.Or(p.side, "after")
		params["focus"] = p.focus
		if p.share != nil {
			params["ratio"] = p.share("")
		}
	default:
		params["window_id"], params["bounds"], params["focus"] = p.tab, p.bounds, p.focus
	}
	var opened struct {
		LayerID  string   `json:"layer_id"`
		BlockIDs []string `json:"block_ids"`
	}
	if err := o.call(ctx, method, params, &opened); err != nil {
		return "", fmt.Errorf("open %q: %w", p.label, err)
	}
	// Disowning without an ID would give up every pane of the session.
	if len(opened.BlockIDs) != 1 || opened.BlockIDs[0] == "" {
		return "", fmt.Errorf("open %q: Rex named %d new panes instead of one", p.label, len(opened.BlockIDs))
	}
	id := opened.BlockIDs[0]

	if p.minimized {
		hide := map[string]any{"session_id": p.session, "layer_id": opened.LayerID, "state": "minimized"}
		if err := o.call(ctx, "session.set_layer_state", hide, nil); err != nil {
			o.log.Warn("float not minimized", "pane", id, "err", err)
		}
	}
	o.own(ctx, p, id)
	return id, nil
}

// own records a pane that open made, hands it to Rex.app, and sets its share.
func (o *opener) own(ctx context.Context, p openPane, block string) {
	record := uiPane{Session: p.session, Tab: p.tab, Label: p.label, Flavor: p.flavor, StartTab: p.startTab, Stays: p.stays}
	if err := o.ui.addPane(p.instance, block, record); err != nil {
		o.log.Warn("ui.json not saved", "pane", block, "err", err)
	}
	o.disown(ctx, p.session, block)
	if p.anchor != "" && p.share != nil {
		go o.settleShare(ctx, p, block)
	}
}

// disown is needed since Rex.app sizes only panes that no other client owns.
func (o *opener) disown(ctx context.Context, session, block string) {
	disown := map[string]any{"session_id": session, "block_ids": []string{block}}
	if err := o.call(ctx, "session.disown_block", disown, nil); err != nil {
		o.log.Warn("pane not handed to Rex.app", "pane", block, "err", err)
	}
}

// openShell opens a tab with the user's shell in the background, and gives its session
// and ID. Without a session it's in a new one with sessionLabel. The pane is the user's
// own, so it has no label of ours and isn't in ui.json.
func (o *opener) openShell(ctx context.Context, session, sessionLabel, label, folder string) (string, string, error) {
	type tab struct {
		ID     string   `json:"window_id"`
		Blocks []string `json:"block_ids"`
	}
	block := map[string]any{"flavor": "com.superlogical.terminal.shell", "options": map[string]any{"cwd": folder}}
	params := map[string]any{"window_label": label, "layout": map[string]any{"block": block}}
	var opened tab
	if session == "" {
		var created struct {
			SessionID string `json:"session_id"`
			Tabs      []tab  `json:"initial_windows"`
		}
		err := o.call(ctx, "session.create", map[string]any{"label": sessionLabel, "initial_windows": []any{params}}, &created)
		if err != nil {
			return "", "", fmt.Errorf("create the session %q: %w", sessionLabel, err)
		}
		if len(created.Tabs) == 1 {
			session, opened = created.SessionID, created.Tabs[0]
		}
	} else {
		params["session_id"], params["focus"] = session, false
		if err := o.call(ctx, "session.new_window", params, &opened); err != nil {
			return "", "", fmt.Errorf("open the tab %q: %w", label, err)
		}
		if len(opened.Blocks) == 1 {
			o.disown(ctx, session, opened.Blocks[0])
		}
	}
	if session == "" || opened.ID == "" {
		return "", "", fmt.Errorf("open the tab %q: Rex didn't name it", label)
	}
	return session, opened.ID, nil
}

// settleShare tries again when Rex gave no answer, or when the share changed
// meanwhile, as the new one may have been set first. A refusal is final.
func (o *opener) settleShare(ctx context.Context, p openPane, block string) {
	for try := range 4 {
		select {
		case <-ctx.Done():
			return
		case <-time.After(o.settle << try):
		}
		share := p.share(block)
		before, after := p.beside, block
		if p.side == "before" {
			before, after = block, p.beside
		}
		err := o.resize(ctx, p.session, p.split(), before, after, share)
		if ctx.Err() != nil || err == nil && p.share(block) == share {
			return
		}
		if err != nil && (!unanswered(err) || try == 3) {
			o.log.Warn("pane not resized", "pane", block, "err", err)
			return
		}
	}
}

// unanswered tells that Rex may have done what it was asked, or not.
func unanswered(err error) bool {
	return errors.Is(err, rex.ErrDisconnected) || errors.Is(err, context.DeadlineExceeded)
}

func (p openPane) split() string { return cmp.Or(p.direction, rex.SplitHorizontal) }

// resize gives the first of two panes, side by side or one above the other, its
// share of their width or height.
func (o *opener) resize(ctx context.Context, session, direction, before, after string, share float64) error {
	return o.call(ctx, "session.resize_pane", map[string]any{
		"session_id": session, "direction": direction,
		"before_block_id": before, "after_block_id": after, "ratio": share,
	}, nil)
}

func (o *opener) call(ctx context.Context, method string, params, out any) error {
	ctx, cancel := context.WithTimeout(ctx, o.limit)
	defer cancel()
	_, err := o.rex.Call(ctx, method, params, out)
	return err
}

// openCommand passes RAPTORPACK_HOME on, since Rex starts the pane and not we.
// HOME goes with it: a Hub pane's login(1) sets the user's real HOME, which a
// trial (tests, --dev) must never see.
func openCommand(binary, rpHome, home string, args []string) []string {
	var command []string
	if rpHome != "" {
		command = []string{"/usr/bin/env", "RAPTORPACK_HOME=" + rpHome}
		if home != "" {
			command = append(command, "HOME="+home)
		}
	}
	return append(append(command, binary), args...)
}
