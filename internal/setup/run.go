package setup

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"reflect"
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
	env.Version = new(Report).checkAgents(env.Version) // each program runs once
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
	if slices.ContainsFunc(jobs, job.changesFile) {
		d.say("\nBefore its first change, a file is copied to <file>%s.\n", backupSuffix)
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

	written := map[string][]byte{}
	for i, j := range jobs {
		p, err := j.planAgain(written)
		if err == nil {
			err = j.item.Apply(p)
		}
		if err != nil {
			d.installed(jobs[:i])
			d.say("\nNot done: %s.\nCorrect the error below, then run `raptorpack setup` again. `raptorpack uninstall` undoes what was done.\n",
				titles(jobs[i:]))
			return fmt.Errorf("%s: %w", j.item.Title, err)
		}
		for _, f := range p.Files {
			written[f.Path] = f.After
		}
	}
	d.installed(jobs)
	return nil
}

func (d dialog) installed(jobs []job) {
	if len(jobs) == 0 {
		return
	}
	d.say("\nInstalled: %s.\n\nNext steps:\n", titles(jobs))
	steps := []string{"Run `rex config reload`."}
	for _, j := range jobs {
		if j.item.Note != "" && !slices.Contains(steps, j.item.Note) {
			steps = append(steps, j.item.Note)
		}
	}
	for _, step := range steps {
		d.say("- %s\n", step)
	}
}

// Uninstall shows what it would remove, asks, calls stop to end the daemon, and
// removes what installed.json lists.
func Uninstall(env Env, o UninstallOptions, stop func() error, in io.Reader, out io.Writer) error {
	items, err := Items(env)
	if err != nil {
		return err
	}
	return uninstall(items, env.Paths, o, stop, in, out)
}

func uninstall(items []Item, p paths.Paths, o UninstallOptions, stop func() error, in io.Reader, out io.Writer) error {
	d := dialog{in: bufio.NewReader(in), out: out, yes: o.Yes, removing: true}
	var folders []string
	if o.Purge {
		var err error
		if folders, err = ownFolders(p); err != nil {
			return err
		}
	}

	record := items[0].record
	var recorded []Item
	for i := range items {
		it := &items[i]
		it.unavailable = nil
		state, _ := it.State()
		it.changes = nil // so that its plan takes out all that is recorded
		if len(it.targets()) > 0 {
			recorded = append(recorded, *it)
		} else if state == Outdated || state == Edited {
			d.say("\n%s: a part of it is there, but %s doesn't list it. If you installed it with another RAPTORPACK_HOME, "+
				"set that and uninstall again. Otherwise run `raptorpack setup --only %s` first.\n", it.Title, record.path, it.ID)
		}
	}
	jobs, left, err := d.review(recorded, false)
	if err != nil {
		return err
	}
	stillInstalled := fmt.Errorf("still installed: %s. The settings and the state are kept too", strings.Join(left, ", "))
	if len(left) > 0 && len(jobs) == 0 {
		return stillInstalled
	}
	for _, l := range record.Links {
		d.say("\nPut back the link %s to %s\n", l.Path, l.Target)
	}
	switch {
	case len(recorded)+len(record.Links) == 0:
		d.say("\nNo item is installed.\n")
	case len(jobs) == 0 || slices.ContainsFunc(jobs, job.notAsked):
		if ok, err := d.ask("\nRemove all this?"); err != nil || !ok {
			return err
		}
	}
	purge := len(folders) > 0 && len(left) == 0
	if purge {
		d.say("\nSettings and state, with everything in them:\n  %s\n", strings.Join(folders, "\n  "))
		if purge, err = d.ask("Delete these folders?"); err != nil {
			return err
		}
	}

	if err := stop(); err != nil {
		return fmt.Errorf("nothing was removed: %w", err)
	}
	var removed []job
	var failures []string
	written := map[string][]byte{}
	for _, it := range slices.Backward(items) {
		if slices.Contains(left, it.Title) {
			continue
		}
		i := slices.IndexFunc(jobs, func(j job) bool { return j.item.ID == it.ID })
		if i < 0 {
			err = it.Remove(false) // it tries again to put back links
		} else {
			err = jobs[i].remove(written)
			if len(it.targets()) == 0 {
				removed = append(removed, jobs[i])
			}
		}
		if err != nil && !slices.Contains(failures, err.Error()) {
			failures = append(failures, err.Error())
		}
	}
	if len(removed) > 0 {
		d.say("\nRemoved: %s.\n\nNext step: run `rex config reload`.\n", titles(removed))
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

	// Putting back a link may have changed where the folders are.
	if folders, err = ownFolders(p); err != nil {
		return err
	}
	for _, folder := range folders {
		if err := os.RemoveAll(folder); err != nil {
			return err
		}
		d.say("Deleted %s\n", folder)
	}
	return nil
}

func (j job) remove(written map[string][]byte) error {
	p, err := j.planAgain(written)
	if err != nil {
		return err
	}
	err = j.item.Remove(j.edited)
	for _, f := range p.Files {
		written[f.Path] = f.After
	}
	return err
}

// ownFolders returns the folders that purge deletes. A link there may lead to
// anything, so it is refused.
func ownFolders(p paths.Paths) ([]string, error) {
	var folders []string
	for _, folder := range []string{p.Config, p.State} {
		if err := fileCheckLinks(p.Home, folder); err != nil {
			return nil, fmt.Errorf("--purge deletes nothing behind a link: %w. Run `raptorpack uninstall` without it, then delete %s yourself", err, folder)
		}
		info, err := os.Lstat(folder)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("%s isn't a folder", folder)
		}
		folders = append(folders, folder)
	}
	return folders, nil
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

	on, labels := make([]bool, len(items)), make([]string, len(items))
	unavailable := make([]string, len(items))
	for i, it := range items {
		state, reason := it.State()
		on[i] = o.Only == nil || slices.Contains(o.Only, it.ID)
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
			if o.Only != nil && on[i] {
				return nil, fmt.Errorf("%s can't be installed: %s", it.Title, reason)
			}
			on[i] = false
			unavailable[i] = reason
			labels[i] = "can't be installed: " + reason
		}
	}

	if o.Only == nil && (d.yes || o.DryRun) {
		for i, it := range items {
			if unavailable[i] != "" {
				d.say("%s: %s\n", it.Title, labels[i])
			}
		}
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
			case unavailable[n-1] != "":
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
			d.say("\n%s was edited, so it's left alone: %s\n", it.Title, reason)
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
			d.say("\n%s was edited: %s\n", it.Title, reason)
			if dryRun {
				d.say("Without --dry-run, setup asks about it.\n")
			} else if ok, err := d.ask("Make the change above all the same? Your edits to it are lost."); err != nil {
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
	for _, l := range p.Links {
		if l.Folder != "" {
			d.say("Replace the link %s to %s by a folder with links to what is in it\n", l.Path, l.Target)
		} else {
			d.say("Replace the link %s to %s by a file\n", l.Path, l.Target)
		}
	}
	for i, f := range p.Files {
		if i > 0 {
			d.say("\n")
		}
		switch {
		case f.After == nil:
			d.say("Delete %s\n", f.Path)
			continue
		case f.Before == nil:
			d.say("Create %s\n", f.Path)
		default:
			d.say("Change %s\n", f.Path)
		}
		d.say("%s", lineDiff(f.Before, f.After))
	}
	if len(p.Files) == 0 {
		d.say("Only raptorpack's own list changes: %s\n", it.record.path)
	}
}

// notAsked tells that the question for all has to cover j.
func (j job) notAsked() bool { return !j.edited }

func (j job) changesFile() bool {
	return slices.ContainsFunc(j.plan.Files, func(f FileChange) bool { return f.Before != nil })
}

// planAgain makes the plan for the files as they are now. It must be the one
// that was shown, except in a file that an earlier job wrote in between.
func (j job) planAgain(written map[string][]byte) (Plan, error) {
	now, err := j.item.Plan()
	if err != nil {
		return Plan{}, err
	}
	for _, f := range now.Files {
		before, ours := written[f.Path]
		shown := slices.ContainsFunc(j.plan.Files, func(old FileChange) bool { return reflect.DeepEqual(old, f) })
		if !shown && (!ours || !bytes.Equal(before, f.Before)) {
			return Plan{}, fmt.Errorf("%s: %w", f.Path, ErrChanged)
		}
	}
	for _, l := range now.Links {
		if !slices.Contains(j.plan.Links, l) {
			return Plan{}, fmt.Errorf("%s: %w", l.Path, ErrChanged)
		}
	}
	return now, nil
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

// One line, since what is near a change in a settings file may be a token.
const diffContext = 1

type diffLine struct {
	op   byte // ' ', '-' or '+'
	text string
}

// lineDiff returns the changed lines as in a unified diff.
func lineDiff(before, after []byte) string {
	lines := diffLines(splitLines(before), splitLines(after))
	near := make([]bool, len(lines))
	for i, l := range lines {
		if l.op != ' ' {
			for k := max(0, i-diffContext); k <= min(len(lines)-1, i+diffContext); k++ {
				near[k] = true
			}
		}
	}

	var b strings.Builder
	oldLine, newLine := 1, 1
	for i, l := range lines {
		if near[i] {
			if i == 0 || !near[i-1] {
				fmt.Fprintf(&b, "@@ -%d +%d @@\n", oldLine, newLine)
			}
			b.WriteByte(l.op)
			b.WriteString(l.text)
			if !strings.HasSuffix(l.text, "\n") {
				b.WriteString("\n\\ No newline at end of file\n")
			}
		}
		if l.op != '+' {
			oldLine++
		}
		if l.op != '-' {
			newLine++
		}
	}
	return b.String()
}

func splitLines(data []byte) []string {
	return slices.Collect(strings.Lines(string(data)))
}

func diffLines(a, b []string) []diffLine {
	start, end := 0, 0
	for start < min(len(a), len(b)) && a[start] == b[start] {
		start++
	}
	for end < min(len(a), len(b))-start && a[len(a)-1-end] == b[len(b)-1-end] {
		end++
	}
	x, y := a[start:len(a)-end], b[start:len(b)-end]

	// same[i][j] is how many lines x[i:] and y[j:] can have in common.
	same := make([][]int, len(x)+1)
	for i := range same {
		same[i] = make([]int, len(y)+1)
	}
	for i := len(x) - 1; i >= 0; i-- {
		for j := len(y) - 1; j >= 0; j-- {
			if x[i] == y[j] {
				same[i][j] = same[i+1][j+1] + 1
			} else {
				same[i][j] = max(same[i+1][j], same[i][j+1])
			}
		}
	}

	var lines []diffLine
	for _, text := range a[:start] {
		lines = append(lines, diffLine{' ', text})
	}
	for i, j := 0, 0; i < len(x) || j < len(y); {
		switch {
		case i < len(x) && j < len(y) && x[i] == y[j]:
			lines = append(lines, diffLine{' ', x[i]})
			i++
			j++
		case j == len(y) || i < len(x) && same[i+1][j] >= same[i][j+1]:
			lines = append(lines, diffLine{'-', x[i]})
			i++
		default:
			lines = append(lines, diffLine{'+', y[j]})
			j++
		}
	}
	for _, text := range a[len(a)-end:] {
		lines = append(lines, diffLine{' ', text})
	}
	return lines
}
