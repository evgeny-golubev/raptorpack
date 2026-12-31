package daemon

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/dashboard"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/routine"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	routineFormFlavor = "dev.raptorpack.routine" // the Lua block type of the RaptorPack plugin

	factPromptRows  = 20 // of an agent's prompt, in the float about it
	factPromptWidth = 70 // columns
)

var (
	routineFormBounds = [4]float64{0.2, 0.1, 0.6, 0.75}

	routineFormLabels = map[string]string{
		"add": "Add Routine", "edit": "Edit Routine", "delete": "Delete Routine",
		"on": "Switch On Routine", "run": "Run Routine", "missed": "Missed Routines",
		"add-prompt": "Add Prompt", "edit-prompt": "Edit Prompt",
	}
)

// routineForm is a float that asks the user. Its block saves what the user says itself.
type routineForm struct {
	flavor       string // empty for a float about routines
	action, name string
	title        string // in place of name in the label
	focus        bool
	place        func([]rex.View) (session, tab string, err error)
}

func (f routineForm) label() string {
	if f.flavor == questionFormFlavor {
		return questionFormLabel(f.name)
	}
	if f.name == "" {
		return routineFormLabels[f.action]
	}
	return routineFormLabels[f.action] + ": " + cmp.Or(f.title, f.name)
}

// openForm opens the float, or goes to the one that is open already, with what the user has
// entered there. One that doesn't take the focus stays where it is.
func (h *hubs) openForm(ctx context.Context, f routineForm) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	server := h.model.status().Rex
	if !server.Connected {
		return errNoRex
	}
	views, err := h.views()
	if err != nil {
		return err
	}
	for block, p := range h.ui.panes(server.InstanceID) {
		if isForm(p.Flavor) && !paneAt(views, block).open() {
			if err := h.ui.removePane(server.InstanceID, block); err != nil {
				h.log.Warn("ui.json not saved", "pane", block, "err", err)
			}
		}
	}
	for block, label := range openForms(views) {
		switch {
		case label != f.label():
		case f.focus:
			return h.show(paneAt(views, block), block, "the float")
		default:
			return nil
		}
	}
	session, tab, err := f.place(views)
	if err != nil {
		return err
	}
	view := views[slices.IndexFunc(views, func(v rex.View) bool { return v.SessionID == session })]
	at := view.Windows[slices.IndexFunc(view.Windows, func(w rex.Window) bool { return w.WindowID == tab })]
	_, err = h.opener.open(h.ctx, openPane{
		instance: server.InstanceID, session: session, tab: tab, label: f.label(), flavor: cmp.Or(f.flavor, routineFormFlavor),
		focus: f.focus, bounds: routineFormBounds,
		options: map[string]string{
			"action": f.action, "name": f.name, "session": view.Label, "session_id": session, "back": at.FocusedBlockID,
		},
	})
	return err
}

func isForm(flavor string) bool { return flavor == routineFormFlavor || flavor == questionFormFlavor }

// inTabOf places a float in the tab of this pane.
func inTabOf(block string) func([]rex.View) (session, tab string, err error) {
	return func(views []rex.View) (string, string, error) {
		at := paneAt(views, block)
		if !at.open() {
			return "", "", errors.New("the pane to ask for isn't in Rex: name one with --block")
		}
		return at.session, at.tab.WindowID, nil
	}
}

// openForms gives the floats by their pane, with their labels.
func openForms(views []rex.View) map[string]string {
	found := map[string]string{}
	for _, v := range views {
		for _, tab := range v.Windows {
			for _, layer := range tab.Layers {
				for _, b := range layer.Blocks {
					if isForm(b.Flavor) {
						found[b.BlockID] = b.Label
					}
				}
			}
		}
	}
	return found
}

// closeForms is for uninstall.
func (h *hubs) closeForms() {
	h.mu.Lock()
	defer h.mu.Unlock()
	views, err := h.views()
	if err != nil {
		return
	}
	for block := range openForms(views) {
		if err := h.closePane(paneAt(views, block).session, block); err != nil {
			h.log.Warn("pane "+block+" not closed", "err", err)
		}
	}
}

// ask opens the float that asks the user. A routine that the user agreed to already is
// switched on or started at once.
func (r *routines) ask(ctx context.Context, who talker, p wire.RoutineAsk) (any, error) {
	if routineFormLabels[p.Action] == "" || p.Action == "on" && p.Name == "" {
		return nil, errBadTalk
	}
	form := routineForm{action: p.Action, focus: true, place: inTabOf(cmp.Or(p.Block, who.pane))}
	if strings.HasSuffix(p.Action, "-prompt") {
		form.name, form.title = p.Name, ui.Clip(ui.Clean(p.Title), 60)
		return nil, r.hubs.openForm(ctx, form)
	}
	action, name := p.Action, cmp.Or(p.Name, "NAME")
	if p.Action == "missed" {
		action, name = "ask", p.Action
	}
	if err := r.userOnly(ctx, who, action, name); err != nil {
		return nil, err
	}
	switch {
	case p.Action == "missed":
		missed, err := r.missed()
		if err != nil {
			return nil, err
		}
		if len(missed) == 0 {
			return nil, errors.New("no routine has a missed start to run now")
		}
	case p.Action != "add" && p.Name != "":
		found, err := r.all.Get(ctx, p.Name)
		if err != nil {
			return nil, err
		}
		form.name = found.Name
		switch {
		case isNew(found):
		case p.Action == "on":
			return r.change(ctx, who, p.Action, p.RoutineName, r.on)
		case p.Action == "run":
			return r.change(ctx, who, p.Action, p.RoutineName, r.startSoon)
		}
	}
	return nil, r.hubs.openForm(ctx, form)
}

// form is what a float shows.
func (r *routines) form(ctx context.Context, _ talker, p wire.RoutineAsk) (any, error) {
	shown := wire.RoutineForm{Folders: r.folders(p.Block)}
	switch {
	case p.Action == "missed":
		missed, err := r.missed()
		if err != nil {
			return nil, err
		}
		for _, one := range missed {
			one.Prompt = ""
			shown.Routines = append(shown.Routines, wireRoutine(one))
			shown.Missed = append(shown.Missed, missedWords(one, r.hubs.talk.now()))
		}
	case p.Name != "":
		found, err := r.all.Get(ctx, p.Name)
		if err != nil {
			return nil, err
		}
		shown.Routines = []wire.Routine{wireRoutine(found)}
		if isNew(found) {
			shown.Facts, shown.Seen = routineFacts(found), seenAs(found)
		}
	default:
		all, err := r.all.List(ctx)
		if err != nil {
			return nil, err
		}
		for _, one := range all {
			one.Prompt = "" // all of them can be too long for one answer
			shown.Routines = append(shown.Routines, wireRoutine(one))
		}
	}
	return shown, nil
}

// folders are those of the open panes: that of block first, then those of its tab, of its
// session and of the others.
func (r *routines) folders(block string) []string {
	panes := slices.Clone(r.hubs.model.allPanes().panes)
	var from rexPane
	if i := slices.IndexFunc(panes, func(pane rexPane) bool { return pane.block == block }); i >= 0 {
		from = panes[i]
	}
	far := func(pane rexPane) int {
		switch {
		case pane.block == from.block:
			return 0
		case pane.window == from.window:
			return 1
		case pane.session == from.session:
			return 2
		}
		return 3
	}
	slices.SortStableFunc(panes, func(a, b rexPane) int { return far(a) - far(b) })
	folders := []string{}
	for _, pane := range panes {
		if pane.cwd != "" && !slices.Contains(folders, pane.cwd) {
			folders = append(folders, pane.cwd)
		}
	}
	return folders
}

// seenAs tells the routine that the user read from what an agent makes of it later.
func seenAs(r routine.Routine) string {
	data, _ := json.Marshal(r)
	return fmt.Sprintf("%x", sha256.Sum256(data))[:16]
}

// routineFacts is what an agent's new routine does, as pairs of a name and a value.
func routineFacts(r routine.Routine) [][2]string {
	facts := [][2]string{{"Agent", string(r.Agent) + ", " + routine.ModeWords(r.Mode, r.Reuse)}}
	fact := func(name, value string) {
		if value = ui.Clean(value); value != "" {
			facts = append(facts, [2]string{name, value})
		}
	}
	fact("Model", r.Model)
	if r.Limit != 0 {
		limit := fmt.Sprintf("%d seconds", r.Limit)
		if r.Mode == hub.Interactive {
			limit += ", but only a oneshot has one"
		}
		fact("Limit", limit)
	}
	fact("Folder", r.Folder)
	session, tab := r.Session, r.Tab
	if r.Reuse {
		session, tab = routine.Existing(r.Session, r.Tab, r.Folder)
	}
	fact("Session", session)
	fact("Tab", tab)
	when := "by hand"
	if schedule, err := routine.Parse(r.Schedule); err == nil {
		when = schedule.Words()
	}
	fact("Schedule", when)
	rows, hidden := promptRows(r.Prompt)
	if hidden {
		fact("Hidden", "Parts of the prompt are hidden, and run too. In a terminal, read all with `"+
			wire.RoutineCommand("raptorpack", "show", r.Name)+"`")
	}
	for _, row := range rows {
		fact("Prompt", row)
	}
	return facts
}

// promptRows is the start of a prompt in rows, masked, and whether the agent gets more than
// they show.
func promptRows(prompt string) (rows []string, hidden bool) {
	start := transcript.Start(prompt, routineRead)
	text := dashboard.ClipPrompt(start)
	masked := strings.TrimSpace(transcript.Mask(hub.Plain(start)))
	hidden = len(prompt) > len(start) || strings.HasSuffix(text, "…") || masked != strings.TrimSpace(ui.Visible(start))
	for line := range strings.Lines(text) {
		line = strings.Join(strings.Fields(ui.Clean(line)), " ")
		for line != "" {
			if len(rows) == factPromptRows {
				return rows, true
			}
			row := ui.Clip(line, factPromptWidth)
			if i := strings.LastIndexByte(row, ' '); i > 0 && len(row) < len(line) {
				row = row[:i]
			}
			rows = append(rows, row)
			line = strings.TrimSpace(line[len(row):])
		}
	}
	return rows, hidden
}
