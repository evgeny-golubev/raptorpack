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

// v1Require is a whole line that only loads a 1.x extension that raptorpack
// replaces, or rex-resume, which is gone in 2.0 and fails after a pull.
var v1Require = regexp.MustCompile(`^[ \t]*require[ \t]*\([ \t]*("extensions\.rex-(sidecar|flow|hub|resume)"|'extensions\.rex-(sidecar|flow|hub|resume)')[ \t]*\)[ \t]*;?[ \t]*$`)

// v1Family is the 1.x extensions that one item switches off. The families
// share no line, so neither item counts the other's.
type v1Family struct {
	require *regexp.Regexp // a whole line that setup comments out
	token   *regexp.Regexp // a name that loads one, with the extension's in group 1
}

var (
	familySwitch = v1Family{require: v1Require, token: regexp.MustCompile(`rex-(sidecar|flow|hub|resume)\b`)}
	// The pond item switches off the 1.x crab pond, which the pond plugin replaces.
	familyPond = v1Family{
		require: regexp.MustCompile(`^[ \t]*require[ \t]*\([ \t]*("extensions\.rex-crab-pond"|'extensions\.rex-crab-pond')[ \t]*\)[ \t]*;?[ \t]*$`),
		token:   regexp.MustCompile(`rex-(crab-pond)\b`),
	}
)

// familyOf tells whose lines a recorded Off holds.
func familyOf(off []string) v1Family {
	for _, line := range off {
		if familyPond.require.MatchString(strings.TrimPrefix(line, switchMarker)) {
			return familyPond
		}
	}
	return familySwitch
}

// stopV1Watchers matches the two watchers that 1.x starts on each config load,
// and the sh loops around them, which would start them again.
const stopV1Watchers = `pkill -f '/rex --autostart=false do --all .*/\.config/rex/extensions/rex-(sidecar|flow)/watcher\.lua$'`

const switchNote = "It switches off the line of rex-resume too, since 2.0 has no rex-resume. After `rex config reload`, the sidecar and rex-flow watchers of 1.x keep running until Rex Server restarts. " +
	"To stop only those two now, run `" + stopV1Watchers + "`. Agents that started under 1.x need a restart to talk."

// v1Lines is what init.lua loads of 1.x.
type v1Lines struct {
	bare    []int // indexes of the lines that setup comments out
	others  []int // numbers of the lines that load 1.x in another way
	marked  int   // lines that setup commented out
	sidecar bool  // whether some of them, or a marked line, load rex-sidecar
}

func switchFrom1x(env Env) []Item {
	path := env.Paths.RexInit()
	// State and Plan read the file again, and report the error.
	init, _ := ReadFile(env.Paths.Home, path)
	found := familySwitch.scan(init.Data)
	it := Item{ID: idSwitch, Title: "Switch from 1.x", Note: switchNote}
	if len(found.bare)+len(found.others)+found.marked == 0 {
		// Only uninstall needs it then, to take it out of installed.json.
		if r, err := loadRecord(env.Paths.Home, env.Paths.Installed()); err != nil || !r.lists(idSwitch) {
			return nil
		}
		it.unavailable = func() string { return path + " loads nothing of 1.x" }
		return []Item{it}
	}
	it.changes, it.unavailable = familySwitch.offChange(path, init.Data, found)
	return []Item{it}
}

// offChange is the change that comments out the family's lines in path, or
// why it can't be made.
func (fam v1Family) offChange(path string, data []byte, found v1Lines) ([]change, func() string) {
	after, _ := fam.switchOff(data)
	off := fam.offLines(after)
	reason := ""
	switch {
	case luaLongBracket.Match(data):
		reason = path + longBracket
	case len(off) == 0:
		reason = path + " " + loadsV1Otherwise(found.others)
	}
	if reason != "" {
		return nil, func() string { return reason }
	}
	return []change{{path: filepath.Clean(path), ours: ours{Off: off}}}, nil
}

// switched is the Rex plugin with the options that it needs once the switch
// from 1.x is done, so that setup shows what it writes.
func (it Item) switched() Item {
	changes := slices.Clone(it.afterSwitch)
	for j := range changes {
		changes[j].path = it.changes[j].path // as installed.json knows it
	}
	it.changes = changes
	return it
}

// usesV1 tells whether the files still load 1.x once the plan is applied. The
// file may have changed since the items were made.
func (p Plan) usesV1() bool {
	for _, s := range p {
		theirs, _ := RemoveBlock(s.after, "--")
		if usesV1, _ := luaScan(theirs); usesV1 {
			return true
		}
	}
	return false
}

// scan finds the lines with an extension of the family outside comments and
// outside our own block, whose bin path may hold such a name.
func (fam v1Family) scan(data []byte) v1Lines {
	text := string(data)
	ownStart, ownEnd, err := blockFind(data, "--")
	if err != nil {
		ownStart, ownEnd = -1, -1
	}
	code := withoutComments(text)
	active := map[int]bool{}
	var found v1Lines
	for _, at := range luaTokens.FindAllStringIndex(text, -1) {
		token := text[at[0]:at[1]]
		switch {
		case strings.HasPrefix(token, "--"):
		case at[0] >= ownStart && at[0] < ownEnd:
		case fam.token.MatchString(token):
			active[strings.Count(text[:at[0]], "\n")] = true
			found.sidecar = found.sidecar || fam.token.FindStringSubmatch(token)[1] == "sidecar"
		}
	}
	i, pos := 0, 0
	for line := range strings.Lines(text) {
		off, marked := fam.switchedOff([]byte(line))
		switch {
		case marked:
			found.marked++
			found.sidecar = found.sidecar || strings.Contains(off, "rex-sidecar")
		case !active[i]:
		case fam.require.MatchString(strings.TrimRight(line, "\r\n")) && standsAlone(code, pos, pos+len(line)):
			found.bare = append(found.bare, i)
		default:
			found.others = append(found.others, i+1)
		}
		i++
		pos += len(line)
	}
	return found
}

// withoutComments is text with spaces for its comments, for standsAlone.
func withoutComments(text string) []byte {
	code := []byte(text)
	for _, at := range luaTokens.FindAllStringIndex(text, -1) {
		if !strings.HasPrefix(text[at[0]:at[1]], "--") {
			continue
		}
		for k := at[0]; k < at[1]; k++ {
			if code[k] != '\n' {
				code[k] = ' '
			}
		}
	}
	return code
}

// offLines are the lines that the switch commented out, as installed.json has them.
func (fam v1Family) offLines(data []byte) []string {
	var off []string
	for line := range bytes.Lines(data) {
		if text, ok := fam.switchedOff(line); ok {
			off = append(off, switchMarker+text)
		}
	}
	return off
}

// switchedOff tells whether line is a 1.x line that the switch commented out,
// and returns that 1.x line. A marked line that was edited since isn't one.
func (fam v1Family) switchedOff(line []byte) (string, bool) {
	rest, ok := bytes.CutPrefix(line, []byte(switchMarker))
	text := strings.TrimRight(string(rest), "\r\n")
	return text, ok && fam.require.MatchString(text)
}

const luaSpace = " \t\r\n\v\f"

// Words after which a line that starts with a name continues the statement.
var continuedBy = []string{"and", "or", "not", "return", "local", "if", "elseif", "while", "until", "in"}

// standsAlone tells whether code[start:end], a line that starts with a name,
// is a statement of its own, so that commenting it out leaves valid Lua. It
// isn't when it ends an expression of the lines before, as after `local x =`,
// or when the lines after continue it, as with `.setup()`. code has no comments.
func standsAlone(code []byte, start, end int) bool {
	if before := bytes.TrimRight(code[:start], luaSpace); len(before) > 0 {
		word := string(before[bytes.LastIndexFunc(before, notWord)+1:])
		if !strings.ContainsRune(`;)]}"'`, rune(before[len(before)-1])) && (word == "" || slices.Contains(continuedBy, word)) {
			return false
		}
	}
	if after := bytes.TrimLeft(code[end:], luaSpace); len(after) > 0 {
		n := bytes.IndexFunc(after, notWord)
		if n < 0 {
			n = len(after)
		}
		word := string(after[:n])
		if word == "" || word[0] >= '0' && word[0] <= '9' || word == "and" || word == "or" {
			return false
		}
	}
	return true
}

func notWord(r rune) bool {
	return r != '_' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9')
}

// switchOff comments out the lines that only load 1.x, and shows them. Other
// lines with 1.x are only named, since they may hold anything.
func (fam v1Family) switchOff(data []byte) (after []byte, diff []string) {
	found := fam.scan(data)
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

// switchOn undoes switchOff for the lines in off. A line that would no longer
// be a statement of its own where it is now stays, and is named.
func (fam v1Family) switchOn(data []byte, off []string) (after []byte, diff []string) {
	code := withoutComments(string(data))
	after = make([]byte, 0, len(data)) // nil would delete the file
	var stay []int
	i, pos := 0, 0
	for line := range bytes.Lines(data) {
		// An edited one stays, since it may hold anything.
		if text, ok := fam.switchedOff(line); ok && slices.Contains(off, switchMarker+text) {
			if standsAlone(code, pos, pos+len(line)) {
				diff = append(diff, "- "+switchMarker+text, "+ "+text)
				line = line[len(switchMarker):]
			} else {
				stay = append(stay, i+1)
			}
		}
		after = append(after, line...)
		i++
		pos += len(line)
	}
	if len(stay) > 0 {
		diff = append(diff, "! It leaves "+lineNumbers(stay)+" commented out, since the code around changed "+
			"and putting 1.x back there would break it. Put it back by hand where it fits")
	}
	return after, diff
}

// judgeOff is judgeContent for the lines that the switch commented out.
func (fam v1Family) judgeOff(f File, was, want ours) (State, string) {
	found := fam.scan(f.Data)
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
	return "loads 1.x in another way on " + lineNumbers(lines) +
		", which setup leaves alone. Comment that out by hand, then run setup again"
}

// lineNumbers is "line 3" or "lines 3, 5".
func lineNumbers(lines []int) string {
	numbers := make([]string, len(lines))
	for i, n := range lines {
		numbers[i] = strconv.Itoa(n)
	}
	where := "line "
	if len(lines) > 1 {
		where = "lines "
	}
	return where + strings.Join(numbers, ", ")
}
