package setup

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
)

// ErrUnknownItem means that SetupOptions.Only has an ID that no item has.
var ErrUnknownItem = errors.New("unknown item")

type SetupOptions struct {
	Yes    bool
	DryRun bool
	Only   []string // IDs; nil asks, or takes every item with Yes or DryRun
}

type UninstallOptions struct {
	Yes   bool
	Purge bool
}

const otherInstall = "If another install of raptorpack put this there, uninstall that one first."

// dialog asks all its questions before anything is written.
type dialog struct {
	in  *bufio.Reader
	out io.Writer
	yes bool
	// removing goes on without an item that can't be planned.
	removing bool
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
	if !o.DryRun {
		lock, err := takeLock(env.Paths)
		if err != nil {
			return err
		}
		defer func() { _ = lock.Close() }()
	}
	env.Version = versionOnce(env.Version)
	items, err := Items(env)
	if err != nil {
		return err
	}
	return install(items, o, in, out)
}

func install(items []Item, o SetupOptions, in io.Reader, out io.Writer) error {
	d := dialog{in: bufio.NewReader(in), out: out, yes: o.Yes}
	chosen, err := d.choose(items, o)
	if err != nil {
		return err
	}
	jobs, _, err := d.review(chosen, o.DryRun)
	if err != nil {
		return err
	}
	if len(jobs) == 0 {
		d.say("\nNothing to change.\n")
		return nil
	}
	if o.DryRun {
		d.say("\nNothing was changed.\n")
		return nil
	}
	// What was edited has its own question.
	if slices.ContainsFunc(jobs, job.notAsked) {
		if ok, err := d.ask("\nMake these changes?"); err != nil || !ok {
			return err
		}
	}
	if err := check(jobs); err != nil {
		return fmt.Errorf("nothing was changed. %w", err)
	}

	written := map[string][]byte{}
	for i, j := range jobs {
		if err := j.apply(written); err != nil {
			d.installed(jobs[:i])
			var ids []string
			for _, j := range jobs[i:] {
				ids = append(ids, j.item.ID)
			}
			d.say("\nNot done: %s.\nCorrect the error below, then run `raptorpack setup --only %s`. `raptorpack uninstall` undoes what was done.\n",
				titles(jobs[i:]), strings.Join(ids, ","))
			return fmt.Errorf("%s: %w", j.item.Title, err)
		}
	}
	d.installed(jobs)
	return nil
}

func (d dialog) installed(jobs []job) {
	if len(jobs) == 0 {
		return
	}
	d.say("\nInstalled: %s.\n", titles(jobs))
	var notes []string
	for _, j := range jobs {
		if j.item.Note != "" {
			notes = append(notes, j.item.Note)
		}
	}
	if len(notes) > 0 {
		d.say("\nNext steps:\n- %s\n", strings.Join(notes, "\n- "))
	}
}

// Uninstall shows what it would remove, asks, calls stop to end the daemon, and
// removes what installed.json lists.
func Uninstall(env Env, o UninstallOptions, stop func() error, in io.Reader, out io.Writer) error {
	lock, err := takeLock(env.Paths)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	items, err := Items(env)
	if err != nil {
		return err
	}
	return uninstall(items, env.Paths, o, stop, in, out)
}

func uninstall(items []Item, p paths.Paths, o UninstallOptions, stop func() error, in io.Reader, out io.Writer) error {
	d := dialog{in: bufio.NewReader(in), out: out, yes: o.Yes, removing: true}
	var own ownFiles
	if o.Purge {
		var err error
		if own, err = findOwnFiles(p); err != nil {
			return err
		}
	}

	record := items[0].record
	var recorded []Item
	var unlisted []string
	for _, it := range items {
		it.unavailable = nil
		if it.recorded() {
			it.changes = nil
			recorded = append(recorded, it)
		} else if state, _ := it.State(); state == Outdated || state == Edited {
			d.say("\n%s: a part of it is there, but %s doesn't list it. If a raptorpack with another RAPTORPACK_HOME installed it, "+
				"it can stay. Once only such parts are left, you can delete %s and %s by hand.\n", it.Title, record.path, p.Config, p.State)
			if !it.isNormalRexPlugin(p) {
				d.say("Otherwise run `raptorpack setup --only %s` and answer y, then uninstall again.\n", it.ID)
			}
			unlisted = append(unlisted, it.Title)
		}
	}
	jobs, left, err := d.review(recorded, false)
	if err != nil {
		return err
	}
	left = append(left, unlisted...)
	stillInstalled := fmt.Errorf("still installed: %s. The settings and the state are kept too", strings.Join(left, ", "))
	links := 0
	for _, path := range slices.Sorted(maps.Keys(record.Links)) {
		_, used := record.Files[path]
		if !used || slices.ContainsFunc(jobs, func(j job) bool { return j.changes(path) }) {
			links++
			d.say("\nPut back the link %s to %s\n", path, record.Links[path].Target)
		}
	}
	switch {
	case len(jobs)+links == 0 && len(left) > 0:
		return stillInstalled
	case len(jobs)+links == 0:
		d.say("\nNo item is installed.\n")
	case len(jobs) == 0 || slices.ContainsFunc(jobs, job.notAsked):
		if ok, err := d.ask("\nRemove all this?"); err != nil || !ok {
			return err
		}
	}
	purge := len(own.folders) > 0 && len(left) == 0
	if purge {
		d.say("\nSettings and state:\n  %s\n", strings.Join(own.folders, "\n  "))
		d.foreign(own)
		if purge, err = d.ask("Delete raptorpack's own files there?"); err != nil {
			return err
		}
	}

	if err := check(jobs); err != nil {
		return fmt.Errorf("nothing was removed. %w", err)
	}
	if err := stop(); err != nil {
		return fmt.Errorf("nothing was removed: %w", err)
	}
	var removed []job
	var failures []string
	written := map[string][]byte{}
	for _, j := range slices.Backward(jobs) {
		if err := j.apply(written); err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", j.item.Title, err))
		} else {
			removed = append(removed, j)
		}
	}
	linksLeft, err := record.tidy()
	if err = errors.Join(linksLeft, err); err != nil {
		failures = append(failures, err.Error())
	}
	if len(removed) > 0 {
		d.say("\nRemoved: %s.\n", titles(removed))
	}
	if slices.ContainsFunc(removed, func(j job) bool { return j.item.Note == reloadRex }) {
		d.say("\nNext step: %s\n", reloadRex)
	}
	switch {
	case len(failures) > 0:
		return errors.New(strings.Join(failures, "\n"))
	case len(left) > 0:
		return stillInstalled
	case !purge:
		return nil
	case len(record.Files) > 0:
		return fmt.Errorf("the settings and the state are kept, since another version's files are still in %s", record.path)
	}
	return d.purge(p)
}

// ownFiles is what --purge finds in the folders of the settings and the state.
type ownFiles struct {
	folders, files, others []string
}

// findOwnFiles knows the files by name, since RAPTORPACK_HOME may name a folder
// with other things in it. A link may lead to anything, so it is refused.
func findOwnFiles(p paths.Paths) (ownFiles, error) {
	known := []string{p.Settings(), p.Installed(), p.Socket(), p.Lock(), p.Log(), p.Log() + ".old"}
	var own ownFiles
	for _, folder := range []string{p.Config, p.State} {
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
			if slices.Contains(known, path) && (e.Type().IsRegular() || e.Type() == fs.ModeSocket) {
				own.files = append(own.files, path)
			} else {
				own.others = append(own.others, path)
			}
		}
	}
	return own, nil
}

func (d dialog) foreign(own ownFiles) {
	if len(own.others) > 0 {
		d.say("These stay, since raptorpack doesn't know them:\n  %s\n", strings.Join(own.others, "\n  "))
	}
}

func (d dialog) purge(p paths.Paths) error {
	own, err := findOwnFiles(p) // again, since stopping and removing changed them
	if err != nil {
		return err
	}
	for _, path := range own.files {
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	if err := fileRemoveDirs(own.folders); err != nil {
		return err
	}
	d.say("\nDeleted raptorpack's settings and state.\n")
	d.foreign(own)
	return nil
}

// choose returns the items to install: those in o.Only, or what the user picks.
func (d dialog) choose(items []Item, o SetupOptions) ([]Item, error) {
	var ids []string
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	for _, id := range o.Only {
		if !slices.Contains(ids, id) {
			return nil, fmt.Errorf("%w %q, the items are %s", ErrUnknownItem, id, strings.Join(ids, ", "))
		}
	}

	if o.Only != nil {
		items = slices.DeleteFunc(slices.Clone(items), func(it Item) bool { return !slices.Contains(o.Only, it.ID) })
	}
	on, labels := make([]bool, len(items)), make([]string, len(items))
	unavailable := make([]bool, len(items))
	for i, it := range items {
		state, reason := it.State()
		switch state {
		case Absent:
			labels[i] = "not installed"
		case Current:
			labels[i] = "installed"
		case Outdated:
			labels[i] = "needs an update"
		case Edited:
			labels[i] = "edited: " + reason
		case Unavailable:
			labels[i] = "can't be installed: " + reason
			if it.installed() {
				labels[i] = "can't be changed and stays as it is: " + reason
			}
			if o.Only != nil {
				return nil, fmt.Errorf("%s %s", it.Title, labels[i])
			}
			if d.yes || o.DryRun {
				d.say("%s: %s\n", it.Title, labels[i])
			}
		}
		unavailable[i] = state == Unavailable
		on[i] = !unavailable[i]
	}

	for asking := o.Only == nil && !d.yes && !o.DryRun; asking; {
		d.say("\n")
		for i, it := range items {
			mark := " "
			if on[i] {
				mark = "x"
			}
			d.say("%3d [%s] %-18s %s\n", i+1, mark, it.Title, labels[i])
		}
		d.say("\nSetup leaves an item that is off as it is.\n")
		line, err := d.line("Numbers to turn on or off, or only Enter to go on: ")
		if err != nil {
			return nil, err
		}
		numbers := strings.FieldsFunc(line, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
		asking = len(numbers) > 0
		for _, text := range numbers {
			n, err := strconv.Atoi(text)
			switch {
			case err != nil || n < 1 || n > len(items):
				d.say("There is no item %q.\n", text)
			case unavailable[n-1]:
				d.say("%s %s.\n", items[n-1].Title, labels[n-1])
			default:
				on[n-1] = !on[n-1]
			}
		}
	}

	var chosen []Item
	for i, it := range items {
		if on[i] {
			chosen = append(chosen, it)
		}
	}
	return chosen, nil
}

// review shows what each item would change. It asks about the edited ones, and
// left has the titles of those that stay.
func (d dialog) review(items []Item, dryRun bool) (jobs []job, left []string, err error) {
	for _, it := range items {
		state, reason := it.State()
		if state == Current {
			continue
		}
		if state == Edited && d.yes {
			d.say("\n%s was edited, so it's left alone: %s\n%s\n", it.Title, reason, otherInstall)
			left = append(left, it.Title)
			continue
		}
		p, err := it.Plan()
		if err != nil && d.removing {
			d.say("\n%s can't be removed: %v\n", it.Title, err)
			left = append(left, it.Title)
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("nothing was changed. %s: %w", it.Title, err)
		}
		d.show(it, p)
		if state == Edited {
			d.say("\n%s was edited: %s\n%s\n", it.Title, reason, otherInstall)
			if dryRun {
				d.say("Without --dry-run, setup asks about it.\n")
			} else if ok, err := d.ask("Make the change above all the same, also to what you edited?"); err != nil {
				return nil, nil, err
			} else if !ok {
				left = append(left, it.Title)
				continue
			}
		}
		jobs = append(jobs, job{it, p, state == Edited})
	}
	return jobs, left, nil
}

func (d dialog) show(it Item, p Plan) {
	d.say("\n== %s\n", it.Title)
	changed := false
	for _, s := range p {
		if !s.changed {
			continue
		}
		changed = true
		path, lines := s.file.Path, len(slices.Collect(strings.Lines(string(s.after))))
		if s.file.Link != "" {
			d.say("Replace the link %s to %s by a file\n", path, s.file.Link)
		}
		switch {
		case s.after == nil:
			d.say("Delete %s\n", path)
		case s.change.whole != nil && s.change.empty():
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
		d.say("Only raptorpack's own list changes: %s\n", it.record.path)
	}
}

// notAsked tells that the question for all has to cover j.
func (j job) notAsked() bool { return !j.edited }

func (j job) changes(path string) bool {
	return slices.ContainsFunc(j.plan, func(s step) bool { return s.file.Path == path })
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
		again, err := j.item.step(s.change)
		if err != nil {
			return err
		}
		if !bytes.Equal(again.file.Data, before) {
			return fmt.Errorf("%s: %w", s.file.Path, ErrChanged)
		}
		p[i] = again
	}
	if err := j.item.Apply(p); err != nil {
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
