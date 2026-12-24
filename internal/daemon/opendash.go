package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const dashboardFlavor = "dev.raptorpack.dashboard" // the Lua block type of the RaptorPack plugin

var dashboardBounds = [4]float64{0.05, 0.06, 0.9, 0.86} // of its float, as in 1.x

// dashOpener opens our Dashboard and finds it again. A block is ours by its flavor,
// since 1.x uses the same label, and one that ui.json doesn't list is adopted. The
// reading drops the record of a pane that is gone. No pane gets the focus back when
// it closes, as that would undo a jump.
type dashOpener struct {
	h        *hubs // for its connection and lock
	settings *settings
	woken    chan struct{} // of the Dashboard's reading, after an open or close
}

func newDashOpener(h *hubs, current *settings) *dashOpener {
	return &dashOpener{h: h, settings: current}
}

func (d *dashOpener) handle(to *server) {
	to.handle(wire.MethodDashboardOpen, func(ctx context.Context, _ wire.Hello, params json.RawMessage) (any, *wire.Error) {
		var p wire.DashboardOpen
		places := []string{"", wire.DashboardFloat, wire.DashboardTab}
		if json.Unmarshal(params, &p) != nil || p.Block == "" && p.For == "" || !slices.Contains(places, p.Place) {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "a pane is needed, and the place is float or tab"}
		}
		return nil, rexFailure(d.open(ctx, p))
	})
	to.handle(wire.MethodDashboardClose, func(ctx context.Context, _ wire.Hello, params json.RawMessage) (any, *wire.Error) {
		var p wire.DashboardClose
		if json.Unmarshal(params, &p) != nil || p.Block == "" {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "a Dashboard is needed"}
		}
		return nil, rexFailure(d.closeOne(ctx, p.Block, false))
	})
}

// open focuses our Dashboard, or opens one by the pane. A Dashboard that has to select
// another tab first is closed and opened again by the pane, as a float or a tab as it
// was, since its block reads that tab only from its ui.json record.
func (d *dashOpener) open(ctx context.Context, p wire.DashboardOpen) error {
	d.h.mu.Lock()
	defer d.h.mu.Unlock()
	defer wake(d.woken)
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

	block, record, at := d.find(server.InstanceID, views)
	switch {
	case block == "":
		return d.start(server.InstanceID, by, d.place(p.Place) == wire.DashboardFloat, tab)
	case tab != "" && p.For != block && record.StartTab != tab:
		// Closed first, or Rex would give the focus away as it closes.
		if err := d.close(server.InstanceID, at.session, block); err != nil {
			return err
		}
		return d.start(server.InstanceID, by, at.layer.Kind != rex.LayerTiled, tab)
	}
	return d.h.show(at, block, "the Dashboard")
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

// adopt records the Dashboards that Rex has and ui.json doesn't list, as Rex brings
// them back after its restart. With no start_tab, a --for opens one anew. It runs
// under d.h.mu, as start does, so it never takes a Dashboard that start is opening.
func (d *dashOpener) adopt(instance string, views []rex.View) {
	ours := d.h.ui.panes(instance)
	for _, v := range views {
		for _, tab := range v.Windows {
			for _, layer := range tab.Layers {
				for _, b := range layer.Blocks {
					if _, known := ours[b.BlockID]; known || b.Flavor != dashboardFlavor {
						continue
					}
					d.h.log.Info("found a Dashboard", "pane", b.BlockID)
					pane := openPane{instance: instance, session: v.SessionID, tab: tab.WindowID, label: b.Label, flavor: dashboardFlavor}
					d.h.opener.own(d.h.ctx, pane, b.BlockID)
				}
			}
		}
	}
}

func (d *dashOpener) adoptAll(instance string) error {
	views, err := d.views()
	if err != nil {
		return err
	}
	d.adopt(instance, views)
	return nil
}

// opened tells whether our Dashboard is open in the running Rex, and the tab it
// started on. As it adopts those that Rex brought back, they get data unasked. It
// asks Rex only when one is known.
func (d *dashOpener) opened() (startTab string, open bool, err error) {
	d.h.mu.Lock()
	defer d.h.mu.Unlock()
	server := d.h.model.status().Rex
	if !server.Connected {
		return "", false, errNoRex
	}
	if !d.known(server.InstanceID) {
		return "", false, nil
	}
	views, err := d.views()
	if err != nil {
		return "", false, err
	}
	block, record, _ := d.find(server.InstanceID, views)
	return record.StartTab, block != "", nil
}

// known tells whether ui.json or the model has a Dashboard. The model can be behind,
// and has those that Rex brought back.
func (d *dashOpener) known(instance string) bool {
	for _, p := range d.h.ui.panes(instance) {
		if p.Flavor == dashboardFlavor {
			return true
		}
	}
	return slices.ContainsFunc(d.h.model.allPanes().panes, func(p rexPane) bool { return p.flavor == dashboardFlavor })
}

// find gives our open Dashboard, its record and where it is, and drops the records
// of those that Rex no longer has.
func (d *dashOpener) find(instance string, views []rex.View) (string, uiPane, hubPlace) {
	d.adopt(instance, views)
	found, record, at := "", uiPane{}, hubPlace{}
	ours := d.h.ui.panes(instance)
	for _, block := range slices.Sorted(maps.Keys(ours)) {
		if ours[block].Flavor != dashboardFlavor {
			continue
		}
		switch place := paneAt(views, block); {
		case !place.open():
			d.drop(instance, block)
		case found == "":
			found, record, at = block, ours[block], place
		}
	}
	return found, record, at
}

// start opens a Dashboard by the pane at: a float over its tab, or a tab of its own in
// its session. It selects tab first, unless that's empty.
func (d *dashOpener) start(instance string, at hubPlace, float bool, tab string) error {
	block, err := d.h.opener.open(d.h.ctx, openPane{
		instance: instance, session: at.session, tab: at.tab.WindowID, label: dashboardLabel,
		flavor: dashboardFlavor, focus: true, newTab: !float, bounds: dashboardBounds, startTab: tab,
	})
	if err != nil {
		return err
	}
	var v rex.View
	if err := d.h.call("session.view", map[string]any{"session_id": at.session}, &v); err != nil {
		return err
	}
	v.SessionID = at.session
	opened := paneAt([]rex.View{v}, block)
	if !opened.open() {
		return errors.New("the Dashboard closed at once")
	}
	return d.h.show(opened, block, "the Dashboard")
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
	if err := d.h.ui.removePane(instance, block); err != nil {
		d.h.log.Warn("ui.json not saved", "pane", block, "err", err)
	}
}

// closeOne closes the block when it is our Dashboard, and refuses any other. With
// floatOnly, as after a jump from it, only our Dashboard float closes, and any other
// block is left alone without an error.
func (d *dashOpener) closeOne(ctx context.Context, block string, floatOnly bool) error {
	d.h.mu.Lock()
	defer d.h.mu.Unlock()
	defer wake(d.woken)
	if err := ctx.Err(); err != nil {
		return err
	}
	server := d.h.model.status().Rex
	if !server.Connected {
		return errNoRex
	}
	if _, ok := d.h.ui.panes(server.InstanceID)[block]; !ok {
		if err := d.adoptAll(server.InstanceID); err != nil {
			return err
		}
	}
	record, ok := d.h.ui.panes(server.InstanceID)[block]
	switch {
	case (!ok || record.Flavor != dashboardFlavor) && floatOnly:
		return nil
	case !ok || record.Flavor != dashboardFlavor:
		return fmt.Errorf("%s isn't a RaptorPack Dashboard", block)
	case !floatOnly:
		return d.close(server.InstanceID, record.Session, block)
	}
	var v rex.View
	err := d.h.call("session.view", map[string]any{"session_id": record.Session}, &v)
	if err != nil && !gone(err) {
		return err
	}
	v.SessionID = record.Session
	at := paneAt([]rex.View{v}, block)
	switch {
	case !at.open():
		d.drop(server.InstanceID, block)
		return nil
	case at.layer.Kind == rex.LayerTiled:
		return nil
	}
	return d.close(server.InstanceID, at.session, block)
}

// closeAll closes our Dashboards of the running Rex, for uninstall.
func (d *dashOpener) closeAll() {
	d.h.mu.Lock()
	defer d.h.mu.Unlock()
	server := d.h.model.status().Rex
	if !server.Connected {
		return
	}
	if err := d.adoptAll(server.InstanceID); err != nil {
		d.h.log.Warn("Dashboards not looked for", "err", err)
	}
	for block, p := range d.h.ui.panes(server.InstanceID) {
		if p.Flavor != dashboardFlavor {
			continue
		}
		if err := d.close(server.InstanceID, p.Session, block); err != nil {
			d.h.log.Warn("pane "+block+" not closed", "err", err)
		}
	}
}
