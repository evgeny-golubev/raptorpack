package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const dashboardLabel = "Agent Dashboard"

var dashboardBounds = [4]float64{0.05, 0.06, 0.9, 0.86} // of its float, as in 1.x

// dashOpener opens our Dashboard and finds it again. Only those that ui.json lists
// count, since 1.x uses the same label. It has no watcher: a record whose pane is
// gone is dropped at the next open, and no pane gets the focus back when it closes,
// as that would undo a jump.
type dashOpener struct {
	h        *hubs // for its connection and lock
	settings *settings
	asked    map[string]string // by our Dashboard's pane, the tab that it selected first; under h.mu
}

func newDashOpener(h *hubs, current *settings) *dashOpener {
	return &dashOpener{h: h, settings: current, asked: map[string]string{}}
}

func (d *dashOpener) handle(to *server) {
	to.handle(wire.MethodDashboardOpen, func(ctx context.Context, _ wire.Hello, params json.RawMessage) (any, *wire.Error) {
		var p wire.DashboardOpen
		places := []string{"", wire.DashboardFloat, wire.DashboardTab}
		if json.Unmarshal(params, &p) != nil || p.Block == "" && p.For == "" || !slices.Contains(places, p.Place) {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "a pane is needed, and the place is float or tab"}
		}
		switch err := d.open(ctx, p); {
		case errors.Is(err, errNoRex):
			return nil, &wire.Error{Code: wire.CodeNoAgent, Message: err.Error()}
		case err != nil:
			return nil, &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
		}
		return nil, nil
	})
}

// open focuses our Dashboard, or opens one by the pane. A Dashboard that has to select
// another tab first is closed and opened again by the pane, as a float or a tab as it
// was, since it reads that tab only at its start.
func (d *dashOpener) open(ctx context.Context, p wire.DashboardOpen) error {
	d.h.mu.Lock()
	defer d.h.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	server := d.h.model.status().Rex
	if !server.Connected {
		return errNoRex
	}
	views, err := d.views()
	if err != nil {
		return err
	}
	by := paneAt(views, cmp.Or(p.For, p.Block))
	if !by.open() {
		return fmt.Errorf("the pane %s isn't in Rex", cmp.Or(p.For, p.Block))
	}
	tab := ""
	if p.For != "" {
		tab = by.tab.WindowID
	}

	block, at := d.find(server.InstanceID, views)
	switch {
	case block == "":
		return d.start(server.InstanceID, by, d.place(p.Place) == wire.DashboardFloat, tab)
	case tab != "" && p.For != block && d.asked[block] != tab:
		// Closed first, or Rex would give the focus away as it closes.
		if err := d.close(server.InstanceID, at.session, block); err != nil {
			return err
		}
		return d.start(server.InstanceID, by, at.layer.Kind != rex.LayerTiled, tab)
	}
	return d.show(at, block)
}

// place is where a Dashboard opens: where its caller asks, or else by the settings.
func (d *dashOpener) place(asked string) string {
	return cmp.Or(asked, string(d.settings.load().Dashboard.Open))
}

// views are all sessions as Rex has them now.
func (d *dashOpener) views() ([]rex.View, error) {
	var list struct {
		Sessions []rex.Session `json:"sessions"`
	}
	if err := d.h.call("session.list", nil, &list); err != nil {
		return nil, err
	}
	var views []rex.View
	for _, s := range list.Sessions {
		var v rex.View
		err := d.h.call("session.view", map[string]any{"session_id": s.SessionID}, &v)
		if gone(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		v.SessionID = s.SessionID
		views = append(views, v)
	}
	return views, nil
}

// paneAt is where the pane is. Without a layer, Rex doesn't have it.
func paneAt(views []rex.View, block string) hubPlace {
	for _, v := range views {
		for _, tab := range v.Windows {
			for _, layer := range tab.Layers {
				if slices.ContainsFunc(layer.Blocks, func(b rex.Block) bool { return b.BlockID == block }) {
					return hubPlace{v.SessionID, v, tab, layer}
				}
			}
		}
	}
	return hubPlace{}
}

// find gives our open Dashboard and where it is, and drops the records of those that
// Rex no longer has.
func (d *dashOpener) find(instance string, views []rex.View) (string, hubPlace) {
	found, at := "", hubPlace{}
	ours := d.h.ui.panes(instance)
	for _, block := range slices.Sorted(maps.Keys(ours)) {
		if ours[block].Label != dashboardLabel {
			continue
		}
		switch place := paneAt(views, block); {
		case !place.open():
			d.drop(instance, block)
		case found == "":
			found, at = block, place
		}
	}
	return found, at
}

// start opens a Dashboard by the pane at: a float over its tab, or a tab of its own in
// its session. It selects tab first, unless that's empty.
func (d *dashOpener) start(instance string, at hubPlace, float bool, tab string) error {
	args := []string{"pane", "dashboard", "--session", at.session}
	if float {
		args = append(args, "--float")
	}
	if tab != "" {
		args = append(args, "--tab", tab)
	}
	pane := openPane{
		instance: instance, session: at.session, tab: at.tab.WindowID, label: dashboardLabel,
		folder: d.h.home, args: args, focus: true, bounds: dashboardBounds,
	}
	open := d.openTab
	if float {
		open = func(p openPane) (string, error) { return d.h.opener.open(d.h.ctx, p) }
	}
	block, err := open(pane)
	if err != nil {
		return err
	}
	d.asked[block] = tab
	var v rex.View
	if err := d.h.call("session.view", map[string]any{"session_id": at.session}, &v); err != nil {
		return err
	}
	v.SessionID = at.session
	return d.show(paneAt([]rex.View{v}, block), block)
}

// openTab opens the pane in a new tab, which the opener doesn't do.
func (d *dashOpener) openTab(p openPane) (string, error) {
	params := map[string]any{
		"session_id":   p.session,
		"window_label": p.label,
		"layout": map[string]any{"block": map[string]any{
			"flavor": "com.superlogical.terminal.shell",
			"label":  p.label,
			"options": map[string]any{
				"command": openCommand(d.h.opener.binary, os.Getenv("RAPTORPACK_HOME"), p.args),
				"shell":   "none",
				"cwd":     p.folder,
			},
		}},
	}
	var opened struct {
		BlockIDs []string `json:"block_ids"`
	}
	if err := d.h.call("session.new_window", params, &opened); err != nil {
		return "", fmt.Errorf("open %q: %w", p.label, err)
	}
	// Disowning without an ID would give up every pane of the session.
	if len(opened.BlockIDs) != 1 || opened.BlockIDs[0] == "" {
		return "", fmt.Errorf("open %q: Rex named %d new panes instead of one", p.label, len(opened.BlockIDs))
	}
	d.h.opener.own(d.h.ctx, p, opened.BlockIDs[0])
	return opened.BlockIDs[0], nil
}

// show brings back the Dashboard's minimized float, gives it the focus, and has each
// Rex.app show its session and tab.
func (d *dashOpener) show(at hubPlace, block string) error {
	if !at.open() {
		return errors.New("the Dashboard closed at once")
	}
	if at.state() == wire.LayerMinimized {
		if err := d.h.setFloat(at, at.layer.LayerID, "normal", true); err != nil {
			return fmt.Errorf("the Dashboard's float didn't come back: %w", err)
		}
	}
	if err := d.h.call("session.focus_block", map[string]any{"session_id": at.session, "block_id": block}, nil); err != nil {
		return fmt.Errorf("the Dashboard didn't get the focus: %w", err)
	}
	d.h.perform("session.select", map[string]any{"session_id": at.session, "window_id": at.tab.WindowID}, true)
	return nil
}

// close is for the Dashboard that a new one replaces.
func (d *dashOpener) close(instance, session, block string) error {
	err := d.h.call("block.close", map[string]any{"session_id": session, "block_id": block}, nil)
	if err != nil && !gone(err) {
		return fmt.Errorf("the open Dashboard didn't close: %w", err)
	}
	d.drop(instance, block)
	return nil
}

func (d *dashOpener) drop(instance, block string) {
	delete(d.asked, block)
	if err := d.h.ui.removePane(instance, block); err != nil {
		d.h.log.Warn("ui.json not saved", "pane", block, "err", err)
	}
}
