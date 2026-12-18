package setup

import (
	"bytes"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// switchMarker starts a 1.x line that setup commented out. It holds neither
// blockBegin nor blockEnd, which blockFind would take for a damaged marker.
const switchMarker = "-- raptorpack:off "

// v1Require is a whole line that only loads a 1.x extension whose names the
// Rex plugin defines too.
var v1Require = regexp.MustCompile(`^[ \t]*require[ \t]*\([ \t]*("extensions\.rex-(sidecar|flow|hub)"|'extensions\.rex-(sidecar|flow|hub)')[ \t]*\)[ \t]*;?[ \t]*$`)

// stopV1Watchers matches the two watchers that 1.x starts on each config load,
// and the sh loops around them, which would start them again.
const stopV1Watchers = `pkill -f '/rex --autostart=false do --all .*/\.config/rex/extensions/rex-(sidecar|flow)/watcher\.lua$'`

const switchNote = "After `rex config reload`, the sidecar and rex-flow watchers of 1.x keep running until Rex Server restarts. " +
	"To stop only those two now, run `" + stopV1Watchers + "`. Agents that started under 1.x need a restart to talk."

// v1Lines is what init.lua loads of 1.x.
type v1Lines struct {
	bare   []int // indexes of the lines that setup comments out
	others []int // numbers of the lines that load 1.x in another way
	marked int   // lines that setup commented out
}

func switchFrom1x(env Env) []Item {
	path := env.Paths.RexInit()
	// State and Plan read the file again, and report the error.
	init, _ := ReadFile(env.Paths.Home, path)
	found := scanV1(init.Data)
	it := Item{ID: idSwitch, Title: "Switch from 1.x", Note: switchNote}
	if len(found.bare)+len(found.others)+found.marked == 0 {
		// Only uninstall needs it then, to take it out of installed.json.
		if r, err := loadRecord(env.Paths.Home, env.Paths.Installed()); err != nil || !r.lists(idSwitch) {
			return nil
		}
		it.unavailable = func() string { return path + " loads nothing of 1.x" }
		return []Item{it}
	}
	after, _ := switchOff(init.Data)
	var off []string
	for line := range bytes.Lines(after) {
		if bytes.HasPrefix(line, []byte(switchMarker)) {
			off = append(off, strings.TrimRight(string(line), "\r\n"))
		}
	}
	reason := ""
	switch {
	case luaLongBracket.Match(init.Data):
		reason = path + longBracket
	case len(off) == 0:
		reason = path + " " + loadsV1Otherwise(found.others)
	}
	if reason != "" {
		it.unavailable = func() string { return reason }
		return []Item{it}
	}
	it.changes = []change{{path: filepath.Clean(path), ours: ours{Off: off}}}
	return []Item{it}
}

// withSwitch gives the Rex plugin the options that it needs once the chosen
// switch is done, so that setup shows what it writes.
func withSwitch(items []Item) []Item {
	i := slices.IndexFunc(items, func(it Item) bool { return it.ID == idSwitch })
	if i < 0 {
		return items
	}
	// An edited switch may be left alone, and 1.x stays active then.
	if state, _ := items[i].State(); state == Edited {
		return items
	}
	for i, it := range items {
		if it.ID != idRexPlugin || it.afterSwitch == nil {
			continue
		}
		changes := slices.Clone(it.afterSwitch)
		for j := range changes {
			changes[j].path = it.changes[j].path // as installed.json knows it
		}
		items[i].changes = changes
	}
	return items
}

func (r *record) lists(id string) bool {
	for _, rec := range r.Files {
		if _, ok := rec.Items[id]; ok {
			return true
		}
	}
	return false
}

// scanV1 finds the lines with a 1.x extension outside comments.
func scanV1(data []byte) v1Lines {
	text := string(data)
	active := map[int]bool{}
	for _, at := range luaTokens.FindAllStringIndex(text, -1) {
		token := text[at[0]:at[1]]
		if !strings.HasPrefix(token, "--") && v1Extension.MatchString(token) {
			active[strings.Count(text[:at[0]], "\n")] = true
		}
	}
	var found v1Lines
	i := 0
	for line := range strings.Lines(text) {
		switch {
		case strings.HasPrefix(line, switchMarker):
			found.marked++
		case !active[i]:
		case v1Require.MatchString(strings.TrimRight(line, "\r\n")):
			found.bare = append(found.bare, i)
		default:
			found.others = append(found.others, i+1)
		}
		i++
	}
	return found
}

// switchOff comments out the lines that only load 1.x, and shows them. Other
// lines with 1.x are only named, since they may hold anything.
func switchOff(data []byte) (after []byte, diff []string) {
	found := scanV1(data)
	after = make([]byte, 0, len(data)+len(found.bare)*len(switchMarker))
	i := 0
	for line := range bytes.Lines(data) {
		if slices.Contains(found.bare, i) {
			text := strings.TrimRight(string(line), "\r\n")
			diff = append(diff, "- "+text, "+ "+switchMarker+text)
			after = append(after, switchMarker...)
		}
		after = append(after, line...)
		i++
	}
	if len(found.others) > 0 {
		diff = append(diff, "! It also "+loadsV1Otherwise(found.others))
	}
	return after, diff
}

// switchOn undoes switchOff.
func switchOn(data []byte) (after []byte, diff []string) {
	after = make([]byte, 0, len(data)) // nil would delete the file
	for line := range bytes.Lines(data) {
		if rest, ok := bytes.CutPrefix(line, []byte(switchMarker)); ok {
			text := strings.TrimRight(string(rest), "\r\n")
			if v1Require.MatchString(text) {
				diff = append(diff, "- "+switchMarker+text, "+ "+text)
			} else {
				diff = append(diff, "+ "+editedPart)
			}
			line = rest
		}
		after = append(after, line...)
	}
	return after, diff
}

// judgeOff is judgeContent for the lines that the switch commented out.
func judgeOff(f File, was, want ours) (State, string) {
	found := scanV1(f.Data)
	switch {
	case found.marked == 0:
		return Absent, ""
	case len(was.Off) == 0:
		return Edited, notListed
	case len(want.Off) == 0:
		return Outdated, "has 1.x lines that setup commented out"
	case len(found.bare) > 0:
		return Outdated, "has a 1.x line that is active again"
	}
	return Current, ""
}

func loadsV1Otherwise(lines []int) string {
	numbers := make([]string, len(lines))
	for i, n := range lines {
		numbers[i] = strconv.Itoa(n)
	}
	where := "line "
	if len(lines) > 1 {
		where = "lines "
	}
	return "loads 1.x in another way on " + where + strings.Join(numbers, ", ") +
		", which setup leaves alone. Comment that out by hand, then run setup again"
}
