package changes

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/files"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
)

const (
	patchFolder = "patch-" // starts the name of a folder for one patch in data_dir
	maxName     = 200      // bytes of a file's name in that of its patch

	lockLimit = time.Second
)

// intervals are the times between two looks at git.
type intervals struct{ shown, hidden time.Duration }

// Run is the plugin's program. It returns when in ends or says shutdown.
func Run(in io.Reader, out io.Writer) error {
	return serve(in, out, intervals{shown: 2 * time.Second, hidden: time.Minute})
}

func serve(in io.Reader, out io.Writer, every intervals) (err error) {
	defer recovered(&err)
	ctx, end := context.WithCancel(context.Background())
	t := &tab{
		ctx: ctx, out: out, every: every, want: uncommitted,
		selected: map[scope]string{}, loaded: make(chan result, 1),
		prs: map[place]lookup{}, asked: make(chan lookup, 1),
	}
	defer t.loading.Wait()
	defer end()

	messages := make(chan message)
	go read(ctx, in, messages)
	for t.err == nil {
		select {
		case m := <-messages:
			if errors.Is(m.err, io.EOF) || m.Message == (plugin.Shutdown{}) {
				return nil
			}
			if m.err != nil {
				return m.err
			}
			t.take(m.Message)
		case r := <-t.loaded:
			t.finish(r)
		case l := <-t.asked:
			t.prs[l.place], t.asking = l, false
			t.refresh()
		case <-t.due:
			t.refresh()
		}
		t.show()
	}
	return t.err
}

// recovered makes a panic an error, as the app shows the last line of standard
// error. The trace before it is for the log.
func recovered(err *error) {
	if p := recover(); p != nil {
		debug.PrintStack()
		*err = fmt.Errorf("it broke: %v", p)
	}
}

type message struct {
	plugin.Message
	err error
}

func read(ctx context.Context, in io.Reader, to chan<- message) {
	for r := plugin.NewReader(in); ; {
		m, err := r.Read()
		if errors.Is(err, plugin.ErrBadLine) {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case to <- message{m, err}:
		}
		if err != nil {
			return
		}
	}
}

// tab is the plugin's state, which belongs to the goroutine of serve.
type tab struct {
	ctx   context.Context
	out   io.Writer
	err   error // ends the plugin
	every intervals

	dataDir string
	cols    int
	visible bool
	context plugin.Context

	want     scope // the one that the user chose, also while another stands in for it
	selected map[scope]string
	saved    saved

	status  status
	listing listing
	known   bool   // listing was read without an error, so a later error leaves its rows
	items   []item // as drawn last

	lastRender plugin.Render
	lastBadge  string

	loading sync.WaitGroup
	loaded  chan result
	stop    context.CancelFunc // of the load that runs, or nil
	again   bool               // load once more after it
	due     <-chan time.Time   // the next load

	// The rows never wait for the pull request, as gh can take long.
	prs    map[place]lookup
	asking bool
	asked  chan lookup
}

func (t *tab) folder() string { return folderOf(t.context) }

func (t *tab) send(m plugin.Message) { t.err = cmp.Or(t.err, plugin.Send(t.out, m)) }

func (t *tab) notify(text string) { t.send(plugin.Notify{Text: text}) }

func (t *tab) take(m plugin.Message) {
	switch m := m.(type) {
	case plugin.Init:
		t.dataDir, t.cols = m.DataDir, m.Cols
		t.saved = readSaved(t.dataDir)
	case plugin.Context:
		t.follow(m)
	case plugin.Resize:
		t.cols = m.Cols
	case plugin.Visible:
		t.setVisible(m.Visible)
	case plugin.Key:
		if !t.key(m.Key) {
			t.send(plugin.Unused(m))
		}
	case plugin.Click:
		t.click(m.ID)
	}
}

func (t *tab) follow(c plugin.Context) {
	old := t.context
	t.context = c
	moved := folderOf(c) != folderOf(old)
	if moved {
		t.status, t.selected = status{}, map[scope]string{}
	}
	switch {
	case moved || c.Agent != old.Agent || c.SessionID != old.SessionID:
		t.empty(t.listing.scope)
		t.restart()
	case c.TurnUnknown != old.TurnUnknown || !reflect.DeepEqual(c.TurnFiles, old.TurnFiles):
		t.refresh()
	}
}

func (t *tab) setVisible(visible bool) {
	if visible == t.visible {
		return
	}
	t.visible = visible
	if visible {
		t.restart()
	} else if t.due != nil {
		t.due = time.After(t.every.hidden)
	}
}

// empty removes the rows until the next ones are loaded.
func (t *tab) empty(s scope) {
	t.listing = listing{scopes: t.listing.scopes, scope: s, note: "Loading…"}
	t.known = false
}

type job struct {
	ctx     context.Context
	context plugin.Context
	status  status // the last one
	scope   scope
	visible bool // else only the status is read, for the badge
	prs     map[place]lookup
}

type result struct {
	job
	listing listing
	err     error // of the listing
	broken  error
}

// refresh loads now, or once more when a load runs already.
func (t *tab) refresh() {
	if t.stop != nil {
		t.again = true
		return
	}
	// Other sidecars fold too.
	t.saved.Folded = readSaved(t.dataDir).Folded
	j := job{
		context: t.context, status: t.status, scope: t.want, visible: t.visible,
		prs: maps.Clone(t.prs),
	}
	j.ctx, t.stop = context.WithCancel(t.ctx)
	t.due, t.again = nil, false
	t.loading.Go(func() { t.loaded <- j.do() })
}

// restart is refresh for when the load that runs is of no use any more.
func (t *tab) restart() {
	if t.stop != nil {
		t.stop()
	}
	t.refresh()
}

func (j job) do() (r result) {
	r.job = j
	defer recovered(&r.broken)
	s, err := readStatus(j.ctx, folderOf(j.context))
	if err == nil {
		r.status = s
	}
	if j.visible {
		pr := j.prs[place{folderOf(j.context), r.status.branch}].found
		r.listing, r.err = list(j.ctx, j.context, r.status, pr, j.scope)
	}
	switch {
	case err == nil:
	case r.listing.scope != lastTurn:
		r.err = err
	case r.status.branch == "" && len(r.listing.groups) == 0:
		r.listing.problem = err.Error()
	}
	return r
}

func (t *tab) finish(r result) {
	outdated := r.ctx.Err() != nil
	t.stop()
	t.stop = nil
	t.err = cmp.Or(t.err, r.broken)
	if !outdated {
		t.status = r.status
		t.sendBadge()
		if r.visible {
			t.askPullRequest()
			if r.err == nil || !t.known {
				t.listing, t.known = r.listing, r.err == nil
			}
			if r.err != nil {
				t.listing.problem = r.err.Error()
			}
		}
	}
	t.due = time.After(t.every.hidden)
	if t.visible {
		t.due = time.After(t.every.shown)
	}
	if t.again {
		t.refresh()
	}
}

func (t *tab) askPullRequest() {
	at := place{t.folder(), t.status.branch}
	last := t.prs[at]
	if t.asking || !last.due(t.status) {
		return
	}
	t.asking = true
	t.loading.Go(func() { t.asked <- last.again(t.ctx, at) })
}

func (t *tab) sendBadge() {
	badge := ""
	if n := len(t.status.files); n > 0 {
		badge = strconv.Itoa(n)
	}
	if badge != t.lastBadge {
		t.lastBadge = badge
		t.send(plugin.Badge{Text: badge})
	}
}

func (t *tab) show() {
	if !t.visible || t.cols < 1 {
		return
	}
	title := t.status.branch
	if title == "" && t.folder() != "" {
		title = filepath.Base(t.folder())
	}
	v := view{
		listing: t.listing, title: title, tree: t.saved.Tree,
		folded: t.saved.Folded[t.folder()], selected: t.selected[t.listing.scope],
	}
	var render plugin.Render
	render, t.items = v.draw(t.cols)
	if !reflect.DeepEqual(render, t.lastRender) {
		t.lastRender = render
		t.send(render)
	}
}

// key is false for a key that the plugin doesn't use.
func (t *tab) key(key string) bool {
	switch key {
	case "s":
		t.nextScope()
	case "t":
		t.toggleTree()
	case "j", "down":
		return t.move(1)
	case "k", "up":
		return t.move(-1)
	case "enter":
		return t.openSelected()
	default:
		return false
	}
	return true
}

func (t *tab) click(id string) {
	if id == treeID {
		t.toggleTree()
		return
	}
	if name, ok := strings.CutPrefix(id, scopePrefix); ok {
		if slices.Contains(t.listing.scopes, scope(name)) {
			t.setScope(scope(name))
		}
		return
	}
	if i := t.find(id); i >= 0 {
		t.open(t.items[i])
	}
}

func (t *tab) nextScope() {
	if scopes := t.listing.scopes; len(scopes) > 1 {
		t.setScope(scopes[(slices.Index(scopes, t.listing.scope)+1)%len(scopes)])
	}
}

func (t *tab) setScope(s scope) {
	t.want = s
	t.empty(s)
	t.restart()
}

// find gives the place of the item in the last render, or -1.
func (t *tab) find(id string) int {
	return slices.IndexFunc(t.items, func(it item) bool { return it.id == id })
}

func (t *tab) findSelected() int { return t.find(t.selected[t.listing.scope]) }

func (t *tab) move(step int) bool {
	if len(t.items) == 0 {
		return false
	}
	at := max(0, min(len(t.items)-1, t.findSelected()+step))
	t.selected[t.listing.scope] = t.items[at].id
	return true
}

// openSelected takes the first file when nothing is selected.
func (t *tab) openSelected() bool {
	at := t.findSelected()
	if at < 0 {
		at = slices.IndexFunc(t.items, func(it item) bool { return it.folder == "" })
	}
	if at >= 0 {
		t.open(t.items[at])
	}
	return at >= 0
}

// open shows a file's diff, or folds a folder.
func (t *tab) open(it item) {
	t.selected[t.listing.scope] = it.id
	if it.folder != "" {
		repository, folded := t.folder(), !t.saved.Folded[t.folder()][it.folder]
		t.save(func(s *saved) { s.fold(repository, it.folder, folded) })
		return
	}
	name := filepath.Base(it.row.path)
	if it.row.mode != patchMode {
		// A full path, since the app may know of another folder by now.
		o := plugin.Open{Kind: "diff", Path: filepath.Join(t.folder(), it.row.path), Mode: it.row.mode}
		if o.Mode == "base" {
			o.Base = t.listing.base
		}
		t.send(o)
		return
	}
	if it.row.turn.Patch == "" {
		t.notify("No diff of " + name + ": the agent didn't say what it changed, and git has no change.")
		return
	}
	path, err := writePatch(t.dataDir, name, it.row.turn.Patch)
	if err != nil {
		t.notify("Can't save the diff: " + files.Briefly(name, err).Error())
		return
	}
	t.send(plugin.Open{Kind: "patch", Path: path})
}

// writePatch gives each patch a folder of its own, since its name is shown and
// the app deletes it after use.
func writePatch(dataDir, name, patch string) (string, error) {
	removePatches(dataDir)
	folder, err := os.MkdirTemp(dataDir, patchFolder)
	if err != nil {
		return "", err
	}
	name = strings.ToValidUTF8(name[:min(len(name), maxName)], "")
	path := filepath.Join(folder, name+".patch")
	return path, os.WriteFile(path, []byte(patch), 0o600)
}

// removePatches leaves what another sidecar's process may be about to use.
func removePatches(dataDir string) {
	entries, _ := os.ReadDir(dataDir)
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !strings.HasPrefix(e.Name(), patchFolder) {
			continue
		}
		folder := filepath.Join(dataDir, e.Name())
		switch age := time.Since(info.ModTime()); {
		case age > 24*time.Hour:
			_ = os.RemoveAll(folder)
		case age > time.Minute:
			_ = os.Remove(folder) // only an empty one
		}
	}
}

func (t *tab) toggleTree() {
	tree := !t.saved.Tree
	t.save(func(s *saved) { s.Tree = tree })
}

// save makes the change here and in the file, where other sidecars may have
// changed something else.
func (t *tab) save(change func(*saved)) {
	change(&t.saved)
	if err := changeSaved(t.dataDir, change); err != nil {
		t.notify("Can't save this: " + files.Briefly(settingsFile(t.dataDir), err).Error())
	}
}

// saved is settings.json in data_dir, which all sidecars share.
type saved struct {
	Tree   bool                       `json:"tree"`
	Folded map[string]map[string]bool `json:"folded,omitempty"` // by repository and folder
}

func (s *saved) fold(repository, folder string, folded bool) {
	if !folded {
		delete(s.Folded[repository], folder)
		return
	}
	if s.Folded == nil {
		s.Folded = map[string]map[string]bool{}
	}
	if s.Folded[repository] == nil {
		s.Folded[repository] = map[string]bool{}
	}
	s.Folded[repository][folder] = true
}

func settingsFile(dataDir string) string { return filepath.Join(dataDir, "settings.json") }

// readSaved starts anew when the file is missing or broken.
func readSaved(dataDir string) saved {
	var s saved
	data, err := os.ReadFile(settingsFile(dataDir))
	if err != nil || json.Unmarshal(data, &s) != nil {
		return saved{}
	}
	return s
}

func changeSaved(dataDir string, change func(*saved)) error {
	unlock, err := lock(filepath.Join(dataDir, "lock"))
	if err != nil {
		return err
	}
	defer unlock()
	s := readSaved(dataDir)
	change(&s)
	for repository, folders := range s.Folded {
		if _, err := os.Stat(repository); len(folders) == 0 || errors.Is(err, fs.ErrNotExist) {
			delete(s.Folded, repository)
		}
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return files.Replace(settingsFile(dataDir), append(data, '\n'))
}

// lock waits for other sidecars, but never so long that the app ends the plugin.
func lock(path string) (unlock func(), err error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for end := time.Now().Add(lockLimit); ; time.Sleep(5 * time.Millisecond) {
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = file.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) || time.Now().After(end) {
			_ = file.Close()
			return nil, err
		}
	}
}
