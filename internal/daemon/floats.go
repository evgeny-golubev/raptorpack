package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/files"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	viewer "github.com/evgeny-golubev/raptorpack/internal/view"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

var errNoRex = errors.New("the daemon isn't connected to Rex")

const (
	viewLabel     = "View: "
	diffLabel     = "Diff: "
	settingsLabel = "raptorpack: Settings"

	floatEvery = 2 * time.Second // for a float's end that came without an event
)

// floats opens our floats, one over a tab. Only those that ui.json lists are ever
// closed, since 1.x uses the same labels.
type floats struct {
	ctx     context.Context // the daemon's, as a float can outlast its sidecar
	model   *model
	ui      *uiState
	opener  *opener
	log     *slog.Logger
	every   time.Duration
	running sync.WaitGroup // one for each open float

	mu      sync.Mutex        // held for a whole open or look
	patches map[string]string // the files to delete after use, by the float's block ID
}

// float is one that runs `raptorpack <args>`.
type float struct {
	pane    string // it goes over this one's tab, and gives it the focus back
	session string // without a pane, the session whose shown tab and focused pane it takes
	label   string // starts with viewLabel or diffLabel, or is settingsLabel
	folder  string
	args    []string
	patch   string // a file to delete after use, or empty
}

// openFloat is where a float is.
type openFloat struct{ instance, session, block, pane string }

func newFloats(ctx context.Context, m *model, binary string, ui *uiState) *floats {
	return &floats{
		ctx: ctx, model: m, ui: ui, opener: newOpener(nil, binary, m.log, ui), log: m.log, every: floatEvery,
		patches: map[string]string{},
	}
}

// handle adds the methods that open our own floats.
func (f *floats) handle(to *server, home string) {
	for method, p := range map[string]float{
		wire.MethodSettingsOpen: {label: settingsLabel, args: []string{"pane", "settings"}},
		wire.MethodLeafInstall:  {label: viewLabel + "Install leaf", args: []string{"view", "--install-leaf"}},
	} {
		to.handle(method, func(_ context.Context, hello wire.Hello, params json.RawMessage) (any, *wire.Error) {
			var over wire.FloatOver
			broken := len(params) > 0 && json.Unmarshal(params, &over) != nil
			if over == (wire.FloatOver{}) {
				over.Block = hello.Block
			}
			if broken || over == (wire.FloatOver{}) {
				return nil, &wire.Error{Code: wire.CodeBadParams, Message: "a pane or a session is needed"}
			}
			opened := p
			opened.pane, opened.session, opened.folder = over.Block, over.Session, home
			switch err := f.open(opened); {
			case errors.Is(err, errNoRex):
				return nil, &wire.Error{Code: wire.CodeNoAgent, Message: err.Error()}
			case err != nil:
				return nil, &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
			}
			return nil, nil
		})
	}
}

// open replaces the float that is over the tab. It waits for Rex.
func (f *floats) open(p float) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	defer f.deletePatch(p.patch) // does nothing once the float has it

	now := f.model.status().Rex
	if !now.Connected {
		return errNoRex
	}
	if f.opener.rex == nil {
		f.opener.rex = f.model.connection()
	}
	pane, session, shown, err := f.find(p)
	if err != nil {
		return err
	}
	tab, _ := paneIn(shown, pane)
	for block, old := range f.ours(now.InstanceID) {
		at, layer := paneIn(shown, block)
		over := at.WindowID == tab.WindowID && layer == rex.LayerFloating
		if old.Session != session || layer != "" && !over {
			continue
		}
		if over {
			err := f.opener.call(f.ctx, "block.close", map[string]any{"session_id": session, "block_id": block}, nil)
			if err != nil && !gone(err) {
				return fmt.Errorf("close %q: %w", old.Label, err)
			}
		}
		f.forget(now.InstanceID, block)
	}

	block, err := f.opener.open(f.ctx, openPane{
		instance: now.InstanceID, session: session, tab: tab.WindowID,
		label: p.label, folder: p.folder, args: p.args,
		focus: inFront(shown, tab), bounds: [4]float64{0.1, 0.075, 0.8, 0.85},
	})
	if err != nil {
		return err
	}
	if p.patch != "" {
		f.patches[block] = p.patch
	}
	f.running.Go(func() { f.watch(openFloat{now.InstanceID, session, block, pane}) })
	return nil
}

// find gives the pane that the float goes over, and its session. It asks Rex
// itself, since the model may be behind.
func (f *floats) find(p float) (pane, session string, shown rex.View, err error) {
	var list struct {
		Sessions []rex.Session `json:"sessions"`
	}
	if err := f.opener.call(f.ctx, "session.list", nil, &list); err != nil {
		return "", "", rex.View{}, err
	}
	for _, s := range list.Sessions {
		if p.pane == "" && s.SessionID != p.session {
			continue
		}
		var v rex.View
		err := f.opener.call(f.ctx, "session.view", map[string]any{"session_id": s.SessionID}, &v)
		pane := p.pane
		for _, w := range v.Windows {
			if pane == "" && inFront(v, w) {
				pane = w.FocusedBlockID
			}
		}
		if _, layer := paneIn(v, pane); err == nil && layer != "" {
			return pane, s.SessionID, v, nil
		}
	}
	return "", "", rex.View{}, errors.New("the tab wasn't found")
}

// paneIn gives the pane's tab and the kind of its layer, which is empty when the
// session doesn't have the pane.
func paneIn(v rex.View, block string) (tab rex.Window, layer string) {
	for _, w := range v.Windows {
		for _, l := range w.Layers {
			if slices.ContainsFunc(l.Blocks, func(b rex.Block) bool { return b.BlockID == block }) {
				return w, l.Kind
			}
		}
	}
	return rex.Window{}, ""
}

func inFront(v rex.View, tab rex.Window) bool {
	return v.ActiveWindowID == "" || v.ActiveWindowID == tab.WindowID
}

// ours are the recorded floats, by block ID.
func (f *floats) ours(instance string) map[string]uiPane {
	panes := f.ui.panes(instance)
	maps.DeleteFunc(panes, func(_ string, p uiPane) bool {
		return p.Label != settingsLabel && !strings.HasPrefix(p.Label, viewLabel) && !strings.HasPrefix(p.Label, diffLabel)
	})
	return panes
}

func (f *floats) forget(instance, block string) {
	if err := f.ui.removePane(instance, block); err != nil {
		f.log.Warn("ui.json not saved", "pane", block, "err", err)
	}
}

func (f *floats) watch(o openFloat) {
	woken := make(chan struct{}, 1)
	defer f.model.watch(woken)()
	for !f.ended(o) {
		select {
		case <-f.ctx.Done():
		case <-woken:
		case <-time.After(f.every):
		}
	}
}

// ended tells whether the float has closed or the daemon stops, and then cleans up.
func (f *floats) ended(o openFloat) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	var shown rex.View
	err := f.opener.call(f.ctx, "session.view", map[string]any{"session_id": o.session}, &shown)
	stopping := f.ctx.Err() != nil
	if _, layer := paneIn(shown, o.block); !stopping && (layer != "" || err != nil && !gone(err)) {
		return false
	}
	patch := f.patches[o.block]
	delete(f.patches, o.block)
	f.deletePatch(patch)
	if stopping {
		return true // its record is for the next daemon
	}
	f.forget(o.instance, o.block)

	tab, layer := paneIn(shown, o.pane)
	if layer == "" || !inFront(shown, tab) {
		return true
	}
	for block := range f.ours(o.instance) {
		if at, layer := paneIn(shown, block); at.WindowID == tab.WindowID && layer == rex.LayerFloating {
			return true // it was replaced
		}
	}
	// Rex gives the focus to whichever pane it picks.
	focus := map[string]any{"session_id": o.session, "block_id": o.pane}
	if err := f.opener.call(f.ctx, "session.focus_block", focus, nil); err != nil {
		f.log.Warn("focus not given back", "pane", o.pane, "err", err)
	}
	return true
}

// discard is for a float that isn't opened after all.
func (f *floats) discard(p float) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletePatch(p.patch)
}

// deletePatch leaves one that another open float has, as a plugin may use the same
// name again.
func (f *floats) deletePatch(path string) {
	if path == "" || slices.Contains(slices.Collect(maps.Values(f.patches)), path) {
		return
	}
	// os.Remove would also delete an empty folder.
	if err := syscall.Unlink(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		f.log.Warn("patch not deleted", "path", path, "err", err)
	}
}

// pluginFloat is what a plugin asked for, when it may have it. data is its own
// folder.
func pluginFloat(o plugin.Open, c plugin.Context, data string) (float, error) {
	root := cmp.Or(c.Repo, c.Cwd)
	path := filepath.Clean(o.Path) // a slash at the end would hide the name from Dir
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	folders, where := []string{c.Repo, c.Cwd, data}, "the agent's repository or folder"
	if o.Kind == "patch" {
		folders, where = []string{data}, "the plugin's data folder"
	}
	name := ui.Clean(filepath.Base(path))
	path, err := pathInside(path, folders, o.Kind != "diff") // git shows where a link leads, and not the file there
	if err != nil {
		return float{}, err
	}
	if path == "" {
		return float{}, fmt.Errorf("%s isn't in %s", name, where)
	}

	p := float{label: diffLabel + name, folder: cmp.Or(root, data)}
	switch o.Kind {
	case "file":
		p.label, p.args = viewLabel+name, []string{"view", path}
		if o.Line > 0 {
			p.args = append(p.args, strconv.Itoa(o.Line))
		}
	case "patch":
		p.label, p.patch = diffLabel+strings.TrimSuffix(name, ".patch"), path
		p.args, err = viewer.Diff{Mode: "patch", Path: path}.Args()
	default:
		p.args, err = viewer.Diff{Mode: o.Mode, Path: path, Base: o.Base}.Args()
	}
	return p, err
}

// pathInside gives path with the links on the way to it followed, or nothing when
// it is in none of the folders. With read, the file that it links to has to be in
// there too.
func pathInside(path string, folders []string, read bool) (string, error) {
	parent, err := files.FollowLinks(filepath.Dir(path))
	if err != nil {
		return "", files.Briefly(path, err)
	}
	path = filepath.Join(parent, filepath.Base(path))
	target := path
	if read {
		if target, err = files.FollowLinks(path); err != nil {
			return "", files.Briefly(path, err)
		}
	}
	for _, folder := range folders {
		if !filepath.IsAbs(folder) {
			continue // not known
		}
		if folder, err := files.FollowLinks(folder); err == nil && inside(path, folder) && inside(target, folder) {
			return path, nil
		}
	}
	return "", nil
}

func inside(path, folder string) bool {
	relative, err := filepath.Rel(folder, path)
	return err == nil && filepath.IsLocal(relative)
}

// hubRun is an ID of hub.NewID, which can't lead out of the runs' folder.
var hubRun = regexp.MustCompile(`^[a-z]+-[a-z0-9]+$`)

// answerFloat shows the answer that a Hub run saved in the file at path.
func answerFloat(run, path string) (float, error) {
	folder, err := os.Lstat(filepath.Dir(path))
	file, missing := os.Lstat(path)
	if err != nil || missing != nil || !folder.IsDir() || !file.Mode().IsRegular() || file.Size() == 0 {
		return float{}, fmt.Errorf("%s has no saved answer", run)
	}
	return float{label: viewLabel + "answer of " + run, folder: filepath.Dir(path), args: []string{"view", path}}, nil
}

// postsFloat shows posts from a file of their own. It's plain text, or leaf would draw what
// an agent wrote as Markdown.
func postsFloat(name string, posts []threads.Post) (float, error) {
	file, err := os.CreateTemp("", "raptorpack-*.txt")
	if err != nil {
		return float{}, err
	}
	_, err = file.WriteString(postsPage(posts))
	if err = errors.Join(err, file.Close()); err != nil {
		_ = os.Remove(file.Name())
		return float{}, err
	}
	return float{
		label: viewLabel + name, folder: filepath.Dir(file.Name()), args: []string{"view", file.Name()}, patch: file.Name(),
	}, nil
}

// postsPage indents each text under our line that says who wrote it, so that nothing in
// it can pass for such a line.
func postsPage(posts []threads.Post) string {
	var page strings.Builder
	for _, p := range posts {
		text := transcript.Mask(hub.Plain(p.Text))
		fmt.Fprintf(&page, "%s\n\n  %s\n\n", postHead(p), strings.ReplaceAll(text, "\n", "\n  "))
	}
	return page.String()
}

func postHead(p threads.Post) string {
	from := cmp.Or(p.From.Name, string(p.From.Author))
	if p.From.Author == threads.User {
		from = "you"
	}
	about := ""
	switch p.Kind {
	case threads.KindAsk:
		var asked []string
		for _, r := range p.Requests {
			asked = append(asked, fmt.Sprintf("%s (request %d, %s)", r.Name, r.ID, r.State))
		}
		about = " to " + strings.Join(asked, ", ")
	case threads.KindAnswer:
		about = fmt.Sprintf(" · answer to request %d", p.Request)
	case threads.KindHold:
		about = fmt.Sprintf(" · why request %d is left to you", p.Request)
	case threads.KindNote:
		about = fmt.Sprintf(" · about request %d", p.Request)
	}
	return ui.Clean("From " + from + about + " · " + time.Unix(p.At, 0).Format("2 Jan 15:04"))
}
