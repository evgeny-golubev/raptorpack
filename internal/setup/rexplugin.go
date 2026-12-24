package setup

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/evgeny-golubev/raptorpack"
	"github.com/evgeny-golubev/raptorpack/internal/version"
)

// luaTokens finds the comments, strings and words of Lua code.
var luaTokens = regexp.MustCompile(`(?s)` + strings.Join([]string{
	`--\[\[.*?\]\]`, `--\[=\[.*?\]=\]`, `--\[==\[.*?\]==\]`, `--[^\n]*`,
	`\[\[.*?\]\]`, `\[=\[.*?\]=\]`, `\[==\[.*?\]==\]`,
	`"(?:\\.|[^"\\\n])*"`, `'(?:\\.|[^'\\\n])*'`,
	`[A-Za-z_]\w*`,
}, "|"))

// luaTokens doesn't know these, and would take what is in them for code.
var luaLongBracket = regexp.MustCompile(`\[={3,}\[`)

// rexRevisionNeeded is the API revision of Rex Server 1.1.
const rexRevisionNeeded = 64

const reloadRex = "Run `rex config reload`."

const longBracket = " has a long bracket with three or more `=`, such as `[===[`, and setup can't tell what is in it. Use fewer, then run setup again"

// notInTrial is why a trial can't have the Rex plugin or the Claude Code plugin:
// Rex and Claude Code would run them without its RAPTORPACK_HOME.
func notInTrial() string {
	return "RAPTORPACK_HOME is set, so this is a trial, and only the normal install can have it"
}

// The other 1.x extensions define no names that raptorpack.lua does.
var v1Extension = regexp.MustCompile(`rex-(sidecar|flow|hub)\b`)

func rexPlugin(env Env) Item {
	it := Item{ID: idRexPlugin, Title: "Rex plugin", Note: reloadRex}
	if env.Paths.Moved() {
		it.unavailable = notInTrial
		return it
	}

	it.folder = extensionsPath(env.Paths.Home)
	if env.removing {
		it.changes = rexPluginChanges(env)
		return it
	}
	var reason string
	if it.Needs, reason = initNeeds(env); reason == "" {
		reason = unlistedPlugin(env)
	}
	if reason == "" {
		revision, err := env.RexRevision()
		if err != nil {
			it.unchecked = "Setup can't check that Rex Server is 1.1 or later, which the Rex plugin needs: " + err.Error()
		} else if revision < rexRevisionNeeded {
			reason = "Rex Server is older than 1.1, which the Rex plugin needs. Update Rex, then run setup again"
		}
	}
	if reason != "" {
		// Without changes, so that a half-installed item isn't completed either, and
		// the plugin of 2.0 stays.
		it.unavailable = func() string { return reason }
		return it
	}
	it.changes = rexPluginChanges(env)
	return it
}

// initNeeds returns the switches that init.lua needs before it can load the
// plugin, or why it can't.
func initNeeds(env Env) (needs []string, reason string) {
	path := env.Paths.RexInit()
	// State and Plan read the file again, and report the error.
	init, _ := ReadFile(env.Paths.Home, path)
	theirs, _ := RemoveBlock(init.Data, "--")
	_, returns := luaScan(theirs)
	switch {
	case luaLongBracket.Match(theirs):
		return nil, path + longBracket
	case returns && len(theirs) == len(init.Data): // one after our block does no harm
		return nil, path + " ends with a top-level `return`, and Lua allows nothing after it. Remove that `return`, then run setup again"
	}
	for _, fam := range families {
		found := fam.scan(init.Data)
		if len(found.others) > 0 {
			return nil, path + " " + fam.loadsOtherwise(found.others)
		}
		if len(found.bare) > 0 {
			needs = append(needs, fam.id)
		}
	}
	folder, linked, _ := readFolderLink(env.Paths.Home, extensionsPath(env.Paths.Home))
	if lines := otherExtensions(init.Data); linked && len(lines) > 0 {
		return nil, fmt.Sprintf("%s loads another extension on %s, and setup would replace the link %s to %s, where it is. "+
			"Comment that out by hand, then run setup again", path, lineNumbers(lines), folder.Path, folder.Link)
	}
	return needs, ""
}

var anyExtension = regexp.MustCompile(`\bextensions\.\w|\brex/extensions/`)

// otherExtensions returns the numbers of the lines outside our block that load
// something of the extensions folder that no switch comments out.
func otherExtensions(data []byte) (lines []int) {
	start, end, _ := blockFind(data, "--")
	for _, at := range luaTokens.FindAllIndex(data, -1) {
		token := string(data[at[0]:at[1]])
		ours := at[0] >= start && at[0] < end ||
			slices.ContainsFunc(families, func(fam lineFamily) bool { return fam.token.MatchString(token) })
		if !ours && !strings.HasPrefix(token, "--") && anyExtension.MatchString(token) {
			lines = append(lines, bytes.Count(data[:at[0]], []byte("\n"))+1)
		}
	}
	return slices.Compact(lines)
}

// unlistedPlugin tells why the folder of the plugin can't be used, when it is
// there and installed.json lists nothing of it.
func unlistedPlugin(env Env) string {
	folder := env.Paths.LuaPlugin()
	if _, linked, err := readFolderLink(env.Paths.Home, filepath.Dir(folder)); linked || err != nil {
		return "" // it isn't in the folder that setup makes, or State reports the error
	}
	there, err := os.Lstat(folder)
	if err != nil {
		return ""
	}
	r, err := loadRecord(env.Paths.Home, env.Paths.Installed())
	if err != nil || slices.Contains(r.Folders, folder) {
		return ""
	}
	for path, rec := range r.Files {
		if _, ours := rec.Items[idRexPlugin]; !ours {
			continue
		}
		// The home folder may have another name now, as in knownPath.
		if dir, err := os.Stat(filepath.Dir(path)); err == nil && os.SameFile(dir, there) {
			return ""
		}
	}
	return folder + " is there already, and " + env.Paths.Installed() + " doesn't list it: move it away first"
}

// luaFiles is replaced in tests.
var luaFiles = raptorpack.LuaFiles

func rexPluginChanges(env Env) []change {
	files := luaFiles()
	files["version.lua"] = fmt.Appendf(nil, "return %q\n", version.Version)
	var changes []change
	for _, name := range slices.Sorted(maps.Keys(files)) {
		changes = append(changes, wholeFile(filepath.Join(env.Paths.LuaPlugin(), name), files[name]))
	}
	block := markedBlock(env.Paths.RexInit(), "--", `require("extensions.raptorpack.config")`)
	block.loader = true
	return append(changes, block)
}

// luaScan tells whether the code loads a 1.x extension whose actions ours
// would replace, and whether it has a return outside any function or block.
func luaScan(code []byte) (usesV1, returns bool) {
	depth := 0
	for _, token := range luaTokens.FindAllString(string(code), -1) {
		switch token {
		case "function", "do", "if", "repeat":
			depth++
		case "end", "until":
			depth--
		case "return":
			returns = returns || depth <= 0
		default:
			usesV1 = usesV1 || !strings.HasPrefix(token, "--") && v1Extension.MatchString(token)
		}
	}
	return usesV1, returns
}
