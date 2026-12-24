package setup

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
)

// switchMarker starts a line that setup commented out. It holds neither
// blockBegin nor blockEnd, which blockFind would take for a damaged marker.
const switchMarker = "-- raptorpack:off "

// lineFamily is the lines of an older RaptorPack that one item switches off.
type lineFamily struct {
	id      string // of the item
	name    string
	require *regexp.Regexp // a whole line that setup comments out
	token   *regexp.Regexp // a name that loads one
}

// familySwitch has the 1.x extensions that raptorpack replaces.
var familySwitch = lineFamily{
	id:      idSwitch,
	name:    "1.x",
	require: regexp.MustCompile(`^[ \t]*require[ \t]*\([ \t]*("extensions\.rex-(sidecar|flow|hub|resume|crab-pond)"|'extensions\.rex-(sidecar|flow|hub|resume|crab-pond)')[ \t]*\)[ \t]*;?[ \t]*$`),
	token:   regexp.MustCompile(`rex-(sidecar|flow|hub|resume|crab-pond)\b`),
}

// familyV3 has the module that is the whole of RaptorPack 3. Our own block loads
// one of the same name, and scan leaves that alone.
var familyV3 = lineFamily{
	id:      idSwitchV3,
	name:    "RaptorPack 3",
	require: regexp.MustCompile(`^[ \t]*require[ \t]*\([ \t]*("extensions\.raptorpack\.config"|'extensions\.raptorpack\.config')[ \t]*\)[ \t]*;?[ \t]*$`),
	token:   regexp.MustCompile(`extensions\.raptorpack\.config\b`),
}

var families = []lineFamily{familySwitch, familyV3}

// familyOf tells whose lines a recorded Off holds.
func familyOf(off []string) lineFamily {
	if slices.ContainsFunc(off, familyV3.token.MatchString) {
		return familyV3
	}
	return familySwitch
}

// stopV1Watchers matches the three watchers that 1.x starts on each config load,
// and the sh loops around them, which would start them again.
const stopV1Watchers = `pkill -f '/rex --autostart=false do --all .*/\.config/rex/extensions/rex-(sidecar|flow|crab-pond)/watcher\.lua$'`

const switchNote = "It switches off the lines of rex-resume and rex-crab-pond too, since RaptorPack has both. " +
	"After `rex config reload`, the sidecar, rex-flow and crab pond watchers of 1.x keep running until Rex Server restarts. " +
	"To stop only those three now, run `" + stopV1Watchers + "`. Crab panes of 1.x that are open stay until you close them. " +
	"Agents that started under 1.x need a restart to talk."

const switchV3Note = "The files and settings of RaptorPack 3 stay. Rex runs it until `rex config reload`."

// foundLines is what init.lua loads of a family.
type foundLines struct {
	bare    []int // indexes of the lines that setup comments out
	others  []int // numbers of the lines that load it in another way
	marked  int   // lines that setup commented out
	sidecar bool  // whether some of them, or a marked line, load rex-sidecar
}

func switches(env Env) []Item {
	needs := []string{idRexPlugin}
	from1x := Item{ID: familySwitch.id, Title: "Switch from 1.x", Note: switchNote, Needs: needs}
	from3 := Item{ID: familyV3.id, Title: "Switch from RaptorPack 3", Note: switchV3Note, Needs: needs}
	return append(familySwitch.item(env, from1x), familyV3.item(env, from3)...)
}

// item completes the item that switches the family off. There is none when
// init.lua has none of its lines.
func (fam lineFamily) item(env Env, it Item) []Item {
	path := env.Paths.RexInit()
	// State and Plan read the file again, and report the error.
	init, _ := ReadFile(env.Paths.Home, path)
	found := fam.scan(init.Data)
	if len(found.bare)+len(found.others)+found.marked == 0 {
		// Only uninstall needs it then, to take it out of installed.json.
		if r, err := loadRecord(env.Paths.Home, env.Paths.Installed()); err != nil || !r.lists(it.ID) {
			return nil
		}
		it.unavailable = func() string { return path + " loads nothing of " + fam.name }
		return []Item{it}
	}
	if env.Paths.Moved() {
		it.unavailable = notInTrial
		return []Item{it}
	}
	// Without its markers, the line in our own block would pass for another's.
	if _, _, err := blockFind(init.Data, "--"); err != nil {
		it.unavailable = func() string { return path + ": " + err.Error() }
		return []Item{it}
	}
	it.changes, it.unavailable = fam.offChange(path, init.Data, found)
	return []Item{it}
}

// offChange is the change that comments out the family's lines in path, or
// why it can't be made.
func (fam lineFamily) offChange(path string, data []byte, found foundLines) ([]change, func() string) {
	after, _ := fam.switchOff(data)
	off := fam.offLines(after)
	reason := ""
	switch {
	case luaLongBracket.Match(data):
		reason = path + longBracket
	case len(off) == 0:
		reason = path + " " + fam.loadsOtherwise(found.others)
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

// scan finds the lines that load something of the family outside comments and
// outside our own block, which may hold such a name.
func (fam lineFamily) scan(data []byte) foundLines {
	text := string(data)
	ownStart, ownEnd, err := blockFind(data, "--")
	if err != nil {
		ownStart, ownEnd = -1, -1
	}
	code := withoutComments(text)
	active := map[int]bool{}
	var found foundLines
	for _, at := range luaTokens.FindAllStringIndex(text, -1) {
		token := text[at[0]:at[1]]
		switch {
		case strings.HasPrefix(token, "--"):
		case at[0] >= ownStart && at[0] < ownEnd:
		case fam.token.MatchString(token):
			active[strings.Count(text[:at[0]], "\n")] = true
			found.sidecar = found.sidecar || strings.Contains(token, "rex-sidecar")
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
func (fam lineFamily) offLines(data []byte) []string {
	var off []string
	for line := range bytes.Lines(data) {
		if text, ok := fam.switchedOff(line); ok {
			off = append(off, switchMarker+text)
		}
	}
	return off
}

// switchedOff tells whether line is one of the family that a switch commented
// out, and returns it as it was. A marked line that was edited since isn't one.
func (fam lineFamily) switchedOff(line []byte) (string, bool) {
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

// switchOff comments out the lines that only load the family, and shows them.
// Other lines that load it are only named, since they may hold anything.
func (fam lineFamily) switchOff(data []byte) (after []byte, diff []string) {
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
		diff = append(diff, "! It also "+fam.loadsOtherwise(found.others))
	}
	return after, diff
}

// switchOn undoes switchOff for the lines in off. A line that would no longer
// be a statement of its own where it is now stays, and is named. So does one
// whose module isn't in the extensions folder: Rex couldn't load anything then.
func (fam lineFamily) switchOn(data []byte, off []string, extensions string) (after []byte, diff []string) {
	code := withoutComments(string(data))
	after = make([]byte, 0, len(data)) // nil would delete the file
	var stay, gone []int
	i, pos := 0, 0
	for line := range bytes.Lines(data) {
		// An edited one stays, since it may hold anything.
		if text, ok := fam.switchedOff(line); ok && slices.Contains(off, switchMarker+text) {
			if !hasModule(extensions, text) {
				gone = append(gone, i+1)
			} else if standsAlone(code, pos, pos+len(line)) {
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
	if len(gone) > 0 {
		diff = append(diff, "! It leaves "+lineNumbers(gone)+" commented out, since "+extensions+" doesn't have what it loads")
	}
	if len(stay) > 0 {
		diff = append(diff, "! It leaves "+lineNumbers(stay)+" commented out, since the code around changed "+
			"and putting "+fam.name+" back there would break it. Put it back by hand where it fits")
	}
	return after, diff
}

var extensionModule = regexp.MustCompile(`extensions\.([\w.-]+)`)

// hasModule tells whether the extensions folder has the module that line loads.
func hasModule(extensions, line string) bool {
	m := extensionModule.FindStringSubmatch(line)
	if m == nil {
		return false
	}
	module := filepath.Join(extensions, strings.ReplaceAll(m[1], ".", "/"))
	for _, path := range []string{module + ".lua", filepath.Join(module, "init.lua")} {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return true
		}
	}
	return false
}

func extensionsPath(home string) string {
	return filepath.Dir(paths.Paths{Home: home}.LuaPlugin())
}

// extensionsFolder is what will be the extensions folder once a replaced link is back.
func (r *record) extensionsFolder() string {
	path := extensionsPath(r.home)
	target, replaced := r.Replaced[path]
	_, err := os.Readlink(path)
	switch {
	case !replaced || err == nil: // it is back, or leads to somewhere else since
		return path
	case filepath.IsAbs(target):
		return target
	}
	return filepath.Join(filepath.Dir(path), target)
}

// stayOff lists the lines of init.lua that a switch or 2.0 commented out and that
// uninstall won't put back, since installed.json doesn't list them.
func stayOff(p paths.Paths, r *record) string {
	init, _ := ReadFile(p.Home, p.RexInit())
	var listed, lines []string
	for _, rec := range r.Files {
		for _, was := range rec.Items {
			listed = append(listed, was.Off...)
		}
	}
	for _, fam := range families {
		for _, line := range fam.offLines(init.Data) {
			if !slices.Contains(listed, line) {
				lines = append(lines, line)
			}
		}
	}
	if len(lines) == 0 || p.Moved() {
		return ""
	}
	return "These lines of " + p.RexInit() + " were off before, and stay off. To turn one on, delete `" +
		strings.TrimSpace(switchMarker) + "` in front of it:\n  " + strings.Join(lines, "\n  ")
}

// judgeOff is judgeContent for the lines that the switch commented out.
// Without a record they are off all the same, but uninstall leaves them.
func (fam lineFamily) judgeOff(f File, was, want ours) (State, string) {
	found := fam.scan(f.Data)
	ours := found.marked > 0 && len(was.Off) > 0
	switch {
	case ours && len(want.Off) == 0:
		return Outdated, "has " + fam.name + " lines that setup commented out"
	case ours && len(found.bare) > 0:
		return Outdated, "has a " + fam.name + " line that is active again"
	case found.marked == 0 || len(found.bare) > 0 || len(want.Off) == 0:
		return Absent, ""
	}
	return Current, ""
}

// switchesOn tells whether removing the item turns lines on again.
func (it Item) switchesOn() bool {
	for _, rec := range it.record.Files {
		if len(rec.Items[it.ID].Off) > 0 {
			return true
		}
	}
	return false
}

// newlyOff is off without the lines that were commented out in data before,
// unless was lists them: those aren't ours to put back.
func newlyOff(data []byte, was, off []string) []string {
	before := familyOf(off).offLines(data)
	return slices.DeleteFunc(slices.Clone(off), func(line string) bool {
		return slices.Contains(before, line) && !slices.Contains(was, line)
	})
}

func (fam lineFamily) loadsOtherwise(lines []int) string {
	return "loads " + fam.name + " in another way on " + lineNumbers(lines) +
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
