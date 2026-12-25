package setup

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/resume"
	"github.com/evgeny-golubev/raptorpack/internal/store"
)

// ErrUnknownItem means that SetupOptions.Only has an ID that no item has.
var ErrUnknownItem = errors.New("unknown item")

// ErrNoCheckout means that SetupOptions.Dev is set, but the binary isn't a checkout's.
var ErrNoCheckout = errors.New("--dev needs the RaptorPack that `make build` puts in a checkout, as bin/raptorpack")

type SetupOptions struct {
	Yes    bool
	DryRun bool
	Only   []string // IDs; nil asks, or with Yes or DryRun takes every item but the Claude Code plugin
	// Dev links the Rex plugin to the Lua folder of the binary's checkout. Without
	// it, the plugin is files, also when it was a link.
	Dev bool
	// Import copies the data of 1.x and RaptorPack 3 without asking. Without it, setup asks when it
	// finds some, but not with Yes or Only.
	Import bool
	// StopDaemon stops a running daemon for the import, keeps another from
	// starting until unlock, and tells whether one ran. StartDaemon starts it
	// again then. Without them no daemon runs.
	StopDaemon  func() (unlock func(), ran bool, err error)
	StartDaemon func() error
	// ReplaceDaemon is as in RefreshOptions. Setup calls it when the Rex plugin is
	// installed, which can't use a daemon of another version.
	ReplaceDaemon func() (replaced bool, err error)
}

type UninstallOptions struct {
	Yes   bool
	Purge bool
}

const otherInstall = "If another install of RaptorPack put this there, uninstall that one first."

// dialog asks all its questions before anything is written.
type dialog struct {
	in  *bufio.Reader
	out io.Writer
	yes bool
	// dryRun shows an edited item without asking about it.
	dryRun bool
	// removing goes on without an item that can't be planned.
	removing bool
	rex      *rexReload // nil for items without Rex
	// replaceDaemon is SetupOptions.ReplaceDaemon.
	replaceDaemon func() (replaced bool, err error)
}

// job is an item with the plan that the user saw.
type job struct {
	item   Item
	plan   Plan
	edited bool
}

// Setup shows what it would change, asks, and installs the items. It stops at
// the first failure.
func Setup(env Env, o SetupOptions, in io.Reader, out io.Writer) error {
	env.dev = new(string)
	if o.Dev {
		dev, err := checkoutLua(env.Binary)
		if err != nil {
			return err
		}
		env.dev = &dev
	}
	if !o.DryRun {
		lock, err := takeLock(env.Paths)
		if err != nil {
			return err
		}
		defer func() { _ = lock.Close() }()
	}
	env.Version = versionOnce(env.Version)
	items, err := Items(env)
	if err == nil {
		err = checkOnly(items, o.Only)
	}
	if err != nil {
		return err
	}
	d := newDialog(o, in, out)
	d.rex, d.replaceDaemon = newRexReload(env), o.ReplaceDaemon
	if err := d.adoptV3(env, items); err != nil {
		return err
	}
	if err := d.offerImport(env, o); err != nil {
		return err
	}
	return d.install(items, o)
}

func newDialog(o SetupOptions, in io.Reader, out io.Writer) dialog {
	return dialog{in: bufio.NewReader(in), out: out, yes: o.Yes, dryRun: o.DryRun}
}

func (d dialog) install(items []Item, o SetupOptions) error {
	chosen, stays, err := d.choose(items, o.Only)
	if err != nil {
		return err
	}
	jobs, left, err := d.review(chosen)
	if err != nil {
		return err
	}
	if len(jobs) == 0 {
		if stays || len(left) > 0 {
			d.say("%s", nothingElse)
		} else {
			d.say("\nNothing to change.\n")
		}
		if o.DryRun {
			return nil
		}
		return d.load(nil)
	}
	if adopting := slices.DeleteFunc(slices.Clone(jobs), func(j job) bool { return len(j.item.adopted) == 0 }); len(adopting) > 0 {
		d.say("\nRaptorPack 3 installed a part of these, and this version takes it over: %s.\n"+
			"`raptorpack uninstall` then removes it. To have RaptorPack 3's again, run `bin/raptorpack setup --yes` in its folder.\n", titles(adopting))
	}
	if o.DryRun {
		d.say("\nNothing was changed.\n")
		return nil
	}
	// What was edited has its own question.
	if anyUnedited(jobs) {
		if ok, err := d.ask("\nMake these changes?"); err != nil || !ok {
			return err
		}
	}
	if err := check(jobs); err != nil {
		return fmt.Errorf("nothing was changed. %w", err)
	}
	if err := d.snapBinFirst(jobs); err != nil {
		return err
	}

	done, notDone, err := d.applyAll(jobs)
	if err != nil {
		d.say("\nNot done: %s.\nCorrect the error below, then run `%s`. `raptorpack uninstall` undoes what was done.\n",
			titles(jobs[len(done):]), setupOnly(notDone...))
		// Rex keeps what it runs while the plugin is only half there.
		if !hasRexPlugin(notDone) {
			err = errors.Join(err, d.load(done))
		}
		return err
	}
	return d.load(done)
}

// applyAll stops at the first failure, and left has the items from there on.
func (d dialog) applyAll(jobs []job) (done []job, left []Item, err error) {
	written := map[string][]byte{}
	for i, j := range jobs {
		if err := j.apply(written); err != nil {
			d.installed(jobs[:i])
			for _, j := range jobs[i:] {
				left = append(left, j.item)
			}
			return jobs[:i], left, fmt.Errorf("%s: %w", j.item.Title, err)
		}
	}
	d.installed(jobs)
	return jobs, nil, nil
}

func hasRexPlugin(items []Item) bool {
	return slices.ContainsFunc(items, func(it Item) bool { return it.ID == idRexPlugin })
}

// snapBinFirst writes snap/bin before the Rex plugin, since Rex may load that before
// the run ends, or after it was stopped halfway.
func (d dialog) snapBinFirst(jobs []job) error {
	if d.rex == nil || !slices.ContainsFunc(jobs, func(j job) bool { return j.item.ID == idRexPlugin }) {
		return nil
	}
	if err := d.rex.writeSnapBin(); err != nil {
		return fmt.Errorf("nothing was changed. %w", err)
	}
	return nil
}

// nothingElse ends a run without changes that named an item which stays as it is.
const nothingElse = "\nNothing else to change.\n"

func (d dialog) installed(jobs []job) {
	if len(jobs) == 0 {
		return
	}
	d.say("\nInstalled: %s.\n", titles(jobs))
	var notes []string
	for _, j := range jobs {
		if j.item.Note != "" && !slices.Contains(notes, j.item.Note) {
			notes = append(notes, j.item.Note)
		}
	}
	if len(notes) > 0 {
		d.say("\nNext steps:\n- %s\n", strings.Join(notes, "\n- "))
	}
}

// Uninstall shows what it would remove, asks, calls stop to end the daemon, and
// removes what installed.json lists. No daemon starts until it calls unlock at the
// end, or the purge would delete the files under it.
func Uninstall(env Env, o UninstallOptions, stop func() (unlock func(), err error), in io.Reader, out io.Writer) error {
	lock, err := takeLock(env.Paths)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	env.removing = true
	items, err := Items(env)
	if err != nil {
		return err
	}
	d := newRemoval(o, in, out)
	d.rex = newRexReload(env)
	d.leaveV3(env, items)
	return d.uninstall(items, env.Paths, o, stop)
}

func newRemoval(o UninstallOptions, in io.Reader, out io.Writer) dialog {
	return dialog{in: bufio.NewReader(in), out: out, yes: o.Yes, removing: true}
}

func (d dialog) uninstall(items []Item, p paths.Paths, o UninstallOptions, stop func() (unlock func(), err error)) error {
	var own ownFiles
	if o.Purge {
		var err error
		if own, err = findOwnFiles(p, claudeOf(items)); err != nil {
			return err
		}
	}

	record := items[0].record
	recorded, unlisted := d.findInstalled(items, p)
	blocked := record.blockedLinks(recorded)
	recorded, switches := d.keepSwitches(recorded, blocked)
	jobs, left, err := d.review(recorded)
	if err != nil {
		return err
	}
	left = slices.Concat(left, switches, unlisted)
	if text := stayOff(p, record); text != "" {
		d.say("\n%s\n", text)
	}
	var stillInstalled error
	if len(left) > 0 {
		stillInstalled = fmt.Errorf("still installed: %s. The settings and the state are kept too", titles(left))
	}
	links := 0
	for _, path := range slices.Sorted(maps.Keys(record.Links)) {
		_, used := record.Files[path]
		if !used || slices.ContainsFunc(jobs, func(j job) bool { return j.touches(path) }) {
			links++
			d.say("\nPut back the link %s to %s\n", path, record.Links[path].Target)
		}
	}
	for _, path := range slices.Sorted(maps.Keys(record.Replaced)) {
		if _, managed := record.Files[path]; managed {
			if slices.ContainsFunc(jobs, func(j job) bool { return j.deletes(path) }) {
				links++
				d.say("\nPut back the link %s -> %s\n", path, record.Replaced[path])
			}
			continue
		}
		stays := false
		for file := range record.Files {
			stays = stays || inFolder(path, file) && !slices.ContainsFunc(jobs, func(j job) bool { return j.touches(file) })
		}
		if _, err := os.Readlink(path); err != nil && !stays {
			if blocked[path] != nil {
				d.say("\nThe link can't come back yet: %v\n", blocked[path])
				continue
			}
			links++
			d.say("\nPut back the link %s -> %s in place of the folder\n", path, record.Replaced[path])
		}
	}
	switch {
	case len(jobs)+links == 0 && len(left)+len(blocked) > 0:
		return errors.Join(append(slices.Collect(maps.Values(blocked)), stillInstalled)...)
	case len(jobs)+links == 0:
		d.say("\nNo item is installed.\n")
	case len(jobs) == 0 || anyUnedited(jobs):
		if ok, err := d.ask("\nRemove all this?"); err != nil || !ok {
			return err
		}
	}
	purge := len(own.folders) > 0 && len(left)+len(blocked) == 0
	if purge {
		d.say("\nSettings and state:\n  %s\n", strings.Join(own.folders, "\n  "))
		if len(own.trees) > 0 {
			d.say("Deleted with all that is in them:\n  %s\n", strings.Join(own.trees, "\n  "))
		}
		if slices.ContainsFunc(jobs, func(j job) bool { return j.item.claude != nil }) {
			own.market = nil // its plan says what becomes of the folder
		}
		d.foreign(own)
		if purge, err = d.ask("Delete RaptorPack's own files there?"); err != nil {
			return err
		}
	}

	if err := check(jobs); err != nil {
		return fmt.Errorf("nothing was removed. %w", err)
	}
	unlock, err := stop()
	if err != nil {
		return fmt.Errorf("nothing was removed: %w", err)
	}
	defer unlock()
	var removed, kept, failed []job
	var failures []string
	// A link that an earlier uninstall left comes back before a switch turns on
	// the lines that need it. The last tidy reports what can't be done.
	_, _ = record.tidy(true)
	installed := slices.Sorted(maps.Keys(record.Files))
	written := map[string][]byte{}
	for _, j := range slices.Backward(jobs) {
		if slices.ContainsFunc(failed, func(f job) bool { return tied(j.item, f.item) }) {
			failed, kept = append(failed, j), append(kept, j)
			continue
		}
		if j.item.switchesOn() && record.linkAway() {
			failed, kept = append(failed, j), append(kept, j)
			failures = append(failures, j.item.Title+": what it switched off is behind a link that isn't back")
			continue
		}
		err := j.apply(written)
		if err != nil {
			failed = append(failed, j)
			failures = append(failures, fmt.Sprintf("%s: %v", j.item.Title, err))
		}
		if err == nil || !j.item.recorded() {
			removed = append(removed, j)
			if c := j.item.claude; c != nil {
				installed = append(installed, filepath.Join(c.folder, "settings.json")) // no Files entry
			}
		} else {
			kept = append(kept, j)
		}
	}
	linksLeft, err := record.tidy(true)
	if linksLeft != nil && !strings.Contains(strings.Join(failures, "\n"), linksLeft.Error()) {
		failures = append(failures, linksLeft.Error())
	}
	if err != nil {
		failures = append(failures, err.Error())
	}
	if len(removed) > 0 {
		d.say("\nRemoved: %s.\n", titles(removed))
	}
	slices.Sort(installed)
	if backups := record.backupsLeft(slices.Compact(installed)); len(backups) > 0 {
		d.say("\nThese backups stay, with what was in the files before setup changed them. Delete them once you don't need them:\n  %s\n",
			strings.Join(backups, "\n  "))
	}
	if len(kept) > 0 {
		d.say("\nNot removed: %s.\nCorrect the error below, then run `raptorpack uninstall` again.\n", titles(kept))
	}
	// Before the purge, since the plugin writes in the state folder while it runs.
	if err := d.reload(removed); err != nil {
		failures = append(failures, err.Error())
		if purge {
			failures = append(failures, "the settings and the state are kept, so run `raptorpack uninstall --purge` after that")
		}
	}
	switch {
	case len(failures) > 0:
		if stillInstalled != nil {
			failures = append(failures, stillInstalled.Error())
		}
		return errors.New(strings.Join(failures, "\n"))
	case len(left) > 0:
		return stillInstalled
	case !purge:
		return nil
	case len(record.Files)+len(record.Replaced)+len(record.Programs) > 0:
		return fmt.Errorf("the settings and the state are kept, since another version's items are still in %s", record.path)
	}
	return d.purge(p, claudeOf(items))
}

// keepSwitches takes the switches out of items while the link of the extensions
// folder can't come back: what their lines load is behind it.
func (d dialog) keepSwitches(items []Item, blocked map[string]error) (others []Item, kept []job) {
	for _, it := range items {
		link := extensionsPath(it.home)
		if blocked[link] == nil || !it.switchesOn() {
			others = append(others, it)
			continue
		}
		d.say("\n%s stays, since what it switched off is behind the link %s, which can't come back yet.\n", it.Title, link)
		kept = append(kept, job{item: it})
	}
	return others, kept
}

// leaveV3 takes what RaptorPack 3 installed, maybe over 2.0's, from the list, and a
// Claude Code plugin from a folder that isn't ours: this uninstall leaves them.
func (d dialog) leaveV3(env Env, items []Item) {
	_, unread := adoptV3(env, items)
	if unread != nil {
		d.say("\nRaptorPack 3's list in %s can't be read, so uninstall doesn't know what it installed.\n", v3State(env.Paths.Home))
	}
	var theirs []job
	for _, it := range items {
		if it.claudeIsV3() {
			theirs = append(theirs, job{item: it})
			it.record.Programs = slices.DeleteFunc(it.record.Programs, func(id string) bool { return id == it.ID })
		} else if folder := it.claudeLeftFolder(); folder != "" {
			d.say("\n%s stays, since it comes from the folder %s, which isn't this RaptorPack's. `claude plugin uninstall %s` removes it.\n", it.Title, folder, claudePluginID)
			it.record.Programs = slices.DeleteFunc(it.record.Programs, func(id string) bool { return id == it.ID })
		}
		if len(it.adopted) == 0 {
			continue
		}
		theirs = append(theirs, job{item: it})
		for path := range it.adopted {
			rec := it.record.Files[path]
			delete(rec.Items, it.ID)
			if len(rec.Items) == 0 {
				delete(it.record.Files, path)
			}
		}
	}
	switch {
	case len(theirs) == 0:
	case unread != nil: // only the Claude Code plugin
		d.say("\n%s may be RaptorPack 3's, so it stays. `claude plugin uninstall %s` removes it.\n", titles(theirs), claudePluginID)
	default:
		d.say("\nRaptorPack 3 installed a part of these, which stays: %s.\n`bin/raptorpack setup --yes --undo ITEM` in RaptorPack 3's folder removes it.\n", titles(theirs))
	}
}

// findInstalled returns what can be removed, and the items that are there
// without being listed, after it explained those.
func (d dialog) findInstalled(items []Item, p paths.Paths) (recorded []Item, unlisted []job) {
	for _, it := range items {
		if it.recorded() {
			recorded = append(recorded, it.asRemoval())
			continue
		}
		it.unavailable = nil
		state, _ := it.State()
		if it.byHand || state != Edited && (state != Outdated || len(it.adopted) > 0) {
			continue
		}
		first := ""
		if _, err := os.Lstat(p.LuaPlugin()); err == nil && it.ID == idRexPlugin {
			first = "move " + p.LuaPlugin() + " away, " // setup leaves one that isn't listed
		}
		d.say("\n%s: a part of it is there, but %s doesn't list it. If a RaptorPack with another RAPTORPACK_HOME installed it, "+
			"it can stay. Once only such parts are left, you can delete %s and %s by hand.\n"+
			"Otherwise %srun `raptorpack setup --only %s` and answer y, then uninstall again.\n", it.Title, it.record.path, p.Config, p.State, first, it.ID)
		unlisted = append(unlisted, job{item: it})
	}
	return recorded, unlisted
}

// ownFiles is what --purge finds in the folders of the settings and the state.
type ownFiles struct {
	folders, files []string
	trees          []string // deleted with all that is in them

	// These stay.
	plugins []string // of 2.0, and their data
	v3      []string // of RaptorPack 3, which has the same folders
	market  []string // Claude Code gets plugins from there
	saved   []string // what a failed setup has to put back into Claude Code
	others  []string
	runsErr error // why the files of Hub runs are among the others
}

// What a crash leaves of a file that was being replaced.
var unfinishedFile = regexp.MustCompile(`^\.(.+)\.[0-9]+\.tmp$`)

// The copy of a session, whose name is an ID as internal/agent takes it.
var transcriptCopy = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}\.jsonl$`)

// A window's snapshot, or its unfinished copy (internal/snap).
var snapFile = regexp.MustCompile(`^[A-Za-z0-9._-]+\.(json|seq)(\.tmp[0-9]+)?$`)

// A diff that no pager showed (internal/daemon).
var patchFile = regexp.MustCompile(`^[0-9]+\.patch$`)

// pluginsWithData are ours, in 2.0 too.
var pluginsWithData = []string{"changes", "tasks", "reminders", "pond"}

// findOwnFiles knows the files by name, since RAPTORPACK_HOME may name a folder
// with other things in it, and RaptorPack 3 has the same folders. A link may lead
// to anything, so it is refused. claude is nil when that item isn't there.
func findOwnFiles(p paths.Paths, claude *claudePlugin) (ownFiles, error) {
	var own ownFiles
	// Read first, since closing the database deletes its -wal and -shm files.
	runs, err := hubFiles(p)
	own.runsErr = err

	replaced := []string{
		p.Settings(), p.Installed(), p.UI(), p.SnapBin(), filepath.Join(p.State, resume.File), filepath.Join(p.State, resume.PrevFile),
	}
	known := append([]string{
		p.Socket(), p.Lock(), p.Log(), p.Log() + ".old",
		p.Database(), p.Database() + "-wal", p.Database() + "-shm",
		// The Rex plugin's.
		filepath.Join(p.State, pluginLoaded), filepath.Join(p.State, pluginLoaded+".tmp"), filepath.Join(p.State, "resume.done"),
	}, runs...)
	v3Files := v3State(p.Home)
	v3 := []string{
		v3Settings(p.Home), filepath.Join(v3Config(p.Home), "tasks_state.json"), filepath.Join(v3Config(p.Home), "reminders_state.json"),
		v3List(p.Home), v3Chat(p.Home, ""),
		filepath.Join(v3Files, "hub", "runs.jsonl"), filepath.Join(v3Files, "hub", "heartbeat"),
	}
	saved := ""
	var market []string
	marketUsed := false
	if claude != nil {
		saved = claude.saved
		next, last := claude.unfinished()
		market = []string{claude.market, next, last}
		files, err := claude.readFiles()
		marketUsed = err != nil || files.marketplace || claude.elsewhere()
	}
	copies := []string{p.Transcripts("opencode"), p.Transcripts("cursor")}
	pluginData, patches := p.PluginData(""), filepath.Join(p.State, "diff")
	inside := append([]string{filepath.Dir(copies[0]), p.Plugins(), pluginData, p.Hub(), p.Snap(), patches}, copies...)
	folders := []string{p.Config, p.State}
	for i := 0; i < len(folders); i++ {
		folder := folders[i]
		if err := fileCheckLinks(p.Home, folder); err != nil {
			return own, fmt.Errorf("--purge deletes nothing behind a link: %w. Run `raptorpack uninstall` without it, then delete %s yourself", err, folder)
		}
		entries, err := os.ReadDir(folder)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return own, err
		}
		own.folders = append(own.folders, folder)
		for _, e := range entries {
			path := filepath.Join(folder, e.Name())
			var want fs.FileMode // a regular file
			if path == p.Socket() {
				want = fs.ModeSocket
			}
			final := path
			if m := unfinishedFile.FindStringSubmatch(e.Name()); m != nil {
				final = filepath.Join(folder, m[1])
			}
			ours := slices.Contains(known, path) || slices.Contains(replaced, final) ||
				final == saved && path != saved ||
				slices.Contains(copies, folder) && transcriptCopy.MatchString(filepath.Base(final)) ||
				folder == p.Snap() && snapFile.MatchString(e.Name()) ||
				folder == patches && patchFile.MatchString(e.Name()) ||
				isFinderFile(e)
			switch {
			case e.IsDir() && slices.Contains(inside, path):
				folders = append(folders, path)
			case e.IsDir() && slices.Contains(market, path):
				if marketUsed {
					own.market = append(own.market, path)
				} else {
					own.trees = append(own.trees, path)
				}
			case e.IsDir() && folder == pluginData && slices.Contains(pluginsWithData, e.Name()):
				own.trees = append(own.trees, path)
			case ours && e.Type() == want:
				own.files = append(own.files, path)
			case folder == p.Plugins() && !e.Type().IsRegular() || e.IsDir() && folder == pluginData:
				own.plugins = append(own.plugins, path)
			case slices.Contains(v3, path):
				own.v3 = append(own.v3, path)
			case path == saved:
				own.saved = append(own.saved, path)
			default:
				own.others = append(own.others, path)
			}
		}
	}
	if i := slices.Index(own.files, p.Installed()); i >= 0 && len(own.market) > 0 {
		// It says whose Claude Code folder uses the marketplace.
		own.files, own.market = slices.Delete(own.files, i, i+1), append(own.market, p.Installed())
	}
	return own, nil
}

// hubFiles returns the files that the runs in the database can have. The folder
// is RaptorPack 3's too, whose files have the same kind of names.
func hubFiles(p paths.Paths) (paths []string, err error) {
	ctx := context.Background()
	s, err := store.OpenToRead(ctx, p.Database())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = s.Close() }()
	ids, err := hub.NewRuns(s, p.Hub()).IDs(ctx)
	for _, id := range ids {
		for _, name := range hub.FileNames(id) {
			paths = append(paths, filepath.Join(p.Hub(), name))
		}
	}
	return paths, err
}

func claudeOf(items []Item) *claudePlugin {
	for _, it := range items {
		if it.claude != nil {
			return it.claude
		}
	}
	return nil
}

// foreign names what the purge leaves, and why.
func (d dialog) foreign(own ownFiles) {
	list := func(why string, paths []string) {
		if len(paths) > 0 {
			d.say("%s:\n  %s\n", why, strings.Join(paths, "\n  "))
		}
	}
	list("These stay, since they are plugins that were added to RaptorPack 2.0, or their data. This version doesn't use them", own.plugins)
	list("These stay, since they are RaptorPack 3's", own.v3)
	list("This stays, since Claude Code may still get plugins from it. `claude plugin marketplace remove "+claudeMarketplace+
		"` uninstalls those, and then `raptorpack uninstall --purge` deletes it", own.market)
	list("This stays, since a setup that failed saved Claude Code plugins or their options there. `"+setupOnly(Item{ID: idClaudePlugin})+
		"` puts them back", own.saved)
	list("These stay, since RaptorPack doesn't know them", own.others)
	if own.runsErr != nil && slices.ContainsFunc(own.others, func(path string) bool { return filepath.Base(filepath.Dir(path)) == "hub" }) {
		d.say("The files of Hub runs are among them, since the list of the runs can't be read: %v\n", own.runsErr)
	}
}

func (d dialog) purge(p paths.Paths, claude *claudePlugin) error {
	own, err := findOwnFiles(p, claude) // again, since stopping and removing changed them
	if err != nil {
		return err
	}
	for _, folder := range own.trees {
		if err := os.RemoveAll(folder); err != nil {
			return err
		}
	}
	// The database goes after the files of its runs, which nothing else lists.
	// The daemon's lock goes last of all: without it a daemon could start again.
	files := slices.DeleteFunc(own.files, func(path string) bool { return path == p.Lock() })
	for _, path := range slices.Backward(append([]string{p.Lock()}, files...)) {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if err := fileRemoveDirs(own.folders); err != nil {
		return err
	}
	d.say("\nDeleted RaptorPack's settings and state.\n")
	d.foreign(own)
	return nil
}

// choice is a line of the menu.
type choice struct {
	item      Item
	label     string
	available bool
	on        bool
}

// choose returns the items to install: those in only, or what the user picks. stays
// is true when it named an installed or chosen one that can't be changed.
func (d dialog) choose(items []Item, only []string) (chosen []Item, stays bool, err error) {
	var choices []choice
	for _, it := range items {
		if only != nil && !slices.Contains(only, it.ID) {
			continue
		}
		label, available := it.label()
		if !available && only != nil {
			return nil, false, fmt.Errorf("%s %s", it.Title, label)
		}
		if !available && (d.yes || d.dryRun) {
			d.say("%s: %s\n", it.Title, label)
		}
		stays = stays || !available && it.installed()
		on := available && (only != nil || it.claude == nil || it.installed())
		choices = append(choices, choice{item: it, label: label, available: available, on: on})
	}
	if only == nil && !d.yes && !d.dryRun {
		if err := d.menu(choices); err != nil {
			return nil, false, err
		}
	}

	for _, c := range choices {
		if c.on {
			chosen = append(chosen, c.item)
		}
	}
	count := len(chosen)
	chosen, err = d.checkNeeds(items, chosen, only != nil)
	return chosen, stays || len(chosen) < count, err
}

// checkNeeds drops the items whose needs aren't met, or fails when the user
// named them.
func (d dialog) checkNeeds(items, chosen []Item, named bool) ([]Item, error) {
	for i := 0; i < len(chosen); i++ {
		it := chosen[i]
		if len(it.Needs) == 0 {
			continue
		}
		unmet := it.unmet(items, chosen)
		if state, _ := it.State(); len(unmet) == 0 || state == Current {
			continue
		}
		if named {
			return nil, errors.New(needsText(items, chosen, it, unmet))
		}
		d.say("\n%s\n", needsText(items, []Item{it}, it, unmet))
		chosen = slices.Delete(chosen, i, i+1)
		i = -1 // another may need it
	}
	return chosen, nil
}

// needsText says what it needs, and how to install wanted with all that is needed.
func needsText(items, wanted []Item, it Item, unmet []Item) string {
	var needs []string
	available := true
	for _, n := range unmet {
		label, ok := n.label()
		available = available && ok
		needs = append(needs, n.Title+" ("+label+")")
	}
	text := fmt.Sprintf("%s is left alone, since it needs %s.", it.Title, strings.Join(needs, ", "))
	if !available {
		return text
	}
	all := slices.Clone(wanted)
	for i := 0; i < len(all); i++ {
		all = append(all, all[i].unmet(items, all)...)
	}
	return text + " Run `" + setupOnly(all...) + "`"
}

func checkOnly(items []Item, only []string) error {
	var ids []string
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	for _, id := range only {
		if key := settingOf[id]; key != "" {
			return fmt.Errorf("%w %q, since it is a setting now: run `raptorpack settings set %s on`", ErrUnknownItem, id, key)
		}
		if !slices.Contains(ids, id) {
			return fmt.Errorf("%w %q, the items are %s", ErrUnknownItem, id, strings.Join(ids, ", "))
		}
	}
	return nil
}

// label describes the item's state, and tells whether setup can install it.
func (it Item) label() (label string, available bool) {
	state, reason := it.State()
	switch state {
	case Absent:
		return "not installed", true
	case Current:
		return "installed", true
	case Outdated:
		return "needs an update", true
	case Edited:
		return "edited: " + reason, true
	}
	if it.installed() {
		return "can't be changed and stays as it is: " + reason, false
	}
	return "can't be installed: " + reason, false
}

// menu lets the user turn choices on and off.
func (d dialog) menu(choices []choice) error {
	for {
		d.say("\n")
		for i, c := range choices {
			mark := " "
			if c.on {
				mark = "x"
			}
			d.say("%3d [%s] %-18s %s\n", i+1, mark, c.item.Title, c.label)
		}
		d.say("\nSetup leaves an item that is off as it is.\n")
		line, err := d.line("Numbers to turn on or off, or only Enter to go on: ")
		if err != nil {
			return err
		}
		numbers := strings.FieldsFunc(line, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
		if len(numbers) == 0 {
			return nil
		}
		for _, text := range numbers {
			n, err := strconv.Atoi(text)
			if err != nil || n < 1 || n > len(choices) {
				d.say("There is no item %q.\n", text)
				continue
			}
			c := &choices[n-1]
			if c.available {
				c.on = !c.on
			} else {
				d.say("%s %s.\n", c.item.Title, c.label)
			}
		}
	}
}

// review shows what each item would change. It asks about the edited ones, and
// left has those that stay, also since another one does.
func (d dialog) review(items []Item) (jobs, left []job, err error) {
	for _, it := range items {
		// Planned first: an edit since then shows in the state, and a later one
		// fails the check before anything is written.
		p, err := it.Plan()
		state, reason := it.State()
		if state == Current {
			continue
		}
		if errors.Is(err, errUserLink) {
			d.say("\n%s is left alone: %v\n", it.Title, err)
			left = append(left, job{item: it})
			continue
		}
		if state == Edited && d.yes {
			d.say("\n%s was edited, so it's left alone: %s\n%s\n", it.Title, reason, otherInstall)
			left = append(left, job{item: it})
			continue
		}
		if err != nil && d.removing {
			d.say("\n%s can't be removed: %v\n", it.Title, err)
			left = append(left, job{item: it})
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("nothing was changed. %s: %w", it.Title, err)
		}
		d.show(it, p)
		if state == Edited {
			d.say("\n%s was edited: %s\n%s\n", it.Title, reason, otherInstall)
			if d.dryRun {
				d.say("Without --dry-run, setup asks about it.\n")
			} else if ok, err := d.ask("Make the change above all the same, also to what you edited?"); err != nil {
				return nil, nil, err
			} else if !ok {
				left = append(left, job{item: it})
				continue
			}
		}
		jobs = append(jobs, job{it, p, state == Edited})
	}
	jobs, left = d.keepTogether(items, jobs, left)
	return jobs, left, nil
}

// keepTogether moves the jobs that can't be done without an item in left there.
func (d dialog) keepTogether(items []Item, jobs, left []job) ([]job, []job) {
	at := func(j job) int { return slices.IndexFunc(items, func(it Item) bool { return it.ID == j.item.ID }) }
	for i := 0; i < len(left); i++ {
		stays := left[i]
		jobs = slices.DeleteFunc(jobs, func(j job) bool {
			switch {
			case d.removing && at(j) < at(stays) && tied(j.item, stays.item):
				d.say("\n%s stays too, since the %s stays.\n", j.item.Title, stays.item.Title)
			case !d.removing && slices.Contains(j.item.Needs, stays.item.ID):
				d.say("\n%s is left alone too, since it needs %s.\n", j.item.Title, stays.item.Title)
			default:
				return false
			}
			left = append(left, j)
			return true
		})
	}
	return jobs, left
}

func (d dialog) show(it Item, p Plan) {
	d.say("\n== %s\n", it.Title)
	if it.claude != nil {
		d.say("%s\n", strings.Join(it.claudeShow(), "\n"))
		return
	}
	changed := false
	type group struct{ verb, folder string }
	groups := map[group]int{}
	for _, s := range p {
		groups[group{s.wholeVerb(), filepath.Dir(s.file.Path)}]++
	}
	shown := map[group]bool{}
	for _, s := range p {
		if s.after == nil && it.record.dropsBackup(it.record.Files[s.file.Path], s) {
			changed = true
			d.say("Delete %s\n", s.file.Path+backupSuffix)
		}
		if !s.changed {
			// A note, such as of the lines that uninstall leaves commented out.
			notes := slices.DeleteFunc(slices.Clone(s.diff), func(line string) bool { return !strings.HasPrefix(line, "! ") })
			if len(notes) > 0 {
				d.say("Leave %s as it is\n%s\n", s.file.Path, strings.Join(notes, "\n"))
			}
			continue
		}
		changed = true
		if s.folder {
			d.say("Replace the link %s -> %s with a folder\n", s.file.Path, s.file.Link)
			if others := otherModules(s.file.Path); len(others) > 0 {
				d.say("Rex won't find what else is there until uninstall puts the link back: %s\n", strings.Join(others, ", "))
			}
			continue
		}
		if s.file.managed {
			d.showLink(s)
			continue
		}
		g := group{s.wholeVerb(), filepath.Dir(s.file.Path)}
		if g.verb != "" && groups[g] > namedFiles {
			if !shown[g] {
				d.say("%s %d files in %s\n", g.verb, groups[g], g.folder)
			}
			shown[g] = true
			continue
		}
		path, lines := s.file.Path, len(slices.Collect(strings.Lines(string(s.after))))
		if s.file.Link != "" {
			d.say("Replace the link %s to %s by a file\n", path, s.file.Link)
		}
		switch {
		case s.after == nil:
			d.say("Delete %s\n", path)
		case s.restored:
			d.say("Put back %s from %s\n", path, path+backupSuffix)
		case !s.file.Exists:
			d.say("Create %s (%d lines)\n", path, lines)
		case s.change.whole != nil:
			d.say("Replace %s (%d lines)\n", path, lines)
		default:
			d.say("Change %s\n", path)
		}
		if s.after != nil && s.diff != nil {
			d.say("%s\n", strings.Join(s.diff, "\n"))
		}
		if s.backup {
			d.say("The file as it is now is kept as %s\n", path+backupSuffix)
		}
	}
	if !changed {
		d.say("Only RaptorPack's own list changes: %s\n", it.record.path)
	}
	if it.unchecked != "" {
		d.say("%s\n", it.unchecked)
	}
}

// namedFiles is how many new or deleted files of one folder are named one by one.
const namedFiles = 5

// wholeVerb is "Create" or "Delete" for a whole file of ours that has nothing of
// the user's in it, and "" for any other step.
func (s step) wholeVerb() string {
	switch {
	case !s.changed || s.folder || s.file.managed || s.file.Link != "" || s.edited || s.backup || s.restored || s.diff != nil:
		return ""
	case s.after == nil:
		return "Delete"
	case !s.file.Exists:
		return "Create"
	}
	return ""
}

func (d dialog) showLink(s step) {
	path := s.file.Path
	switch {
	case s.after == nil:
		d.say("Delete the link %s -> %s\n", path, s.file.Data)
	case s.file.Exists:
		d.say("Replace the link %s -> %s by a link to %s\n", path, s.file.Data, s.after)
	case s.file.taken:
		d.say("Replace the folder %s by a link to %s\n", path, s.after)
	default:
		d.say("Create the link %s -> %s\n", path, s.after)
	}
}

func anyUnedited(jobs []job) bool {
	return slices.ContainsFunc(jobs, func(j job) bool { return !j.edited })
}

func (j job) touches(path string) bool {
	return slices.ContainsFunc(j.plan, func(s step) bool { return s.file.Path == path })
}

func (j job) deletes(path string) bool {
	return slices.ContainsFunc(j.plan, func(s step) bool { return s.file.Path == path && s.after == nil })
}

func check(jobs []job) error {
	for _, j := range jobs {
		if err := j.plan.check(); err != nil {
			return fmt.Errorf("%s: %w", j.item.Title, err)
		}
	}
	return nil
}

// apply applies the plan that was shown. Only for a file that an earlier job
// wrote, as written has it, the step is planned again.
func (j job) apply(written map[string][]byte) error {
	p := slices.Clone(j.plan)
	for i, s := range p {
		before, ok := written[s.file.Path]
		if !ok {
			continue
		}
		again, err := j.item.planStep(s.change)
		if err != nil {
			return err
		}
		if !bytes.Equal(again.file.Data, before) {
			return fmt.Errorf("%s: %w", s.file.Path, ErrChanged)
		}
		p[i] = again
	}
	if err := p.planLoader(); err != nil {
		return err
	}
	err := j.item.Apply(p)
	if j.item.claude != nil {
		// claude changes its settings, which have our hooks too.
		if f, err := j.item.claudeSettings(); err == nil {
			written[f.Path] = f.Data
		}
	}
	if err != nil {
		return err
	}
	for _, s := range p {
		if s.changed {
			written[s.file.Path] = s.after
		}
	}
	return nil
}

func titles(jobs []job) string {
	var all []string
	for _, j := range jobs {
		all = append(all, j.item.Title)
	}
	return strings.Join(all, ", ")
}

// say drops control characters, since files and paths could have some that
// hide a part of the change from the user.
func (d dialog) say(format string, args ...any) {
	_, _ = io.WriteString(d.out, strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, fmt.Sprintf(format, args...)))
}

func (d dialog) line(prompt string) (string, error) {
	d.say("%s", prompt)
	line, err := d.in.ReadString('\n')
	if err != nil {
		return "", errors.New("no answer, so nothing was changed")
	}
	return strings.TrimSpace(line), nil
}

func (d dialog) ask(question string) (bool, error) {
	if d.yes {
		return true, nil
	}
	line, err := d.line(question + " [y/N] ")
	if err != nil {
		return false, err
	}
	answer := strings.ToLower(line)
	if answer == "y" || answer == "yes" {
		return true, nil
	}
	d.say("It stays as it is.\n")
	return false, nil
}
