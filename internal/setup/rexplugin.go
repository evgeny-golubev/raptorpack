package setup

import (
	"fmt"
	"maps"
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

	// State and Plan read the file again, and report the error.
	init, _ := ReadFile(env.Paths.Home, env.Paths.RexInit())
	theirs, _ := RemoveBlock(init.Data, "--")
	_, returns := luaScan(theirs)
	reason := ""
	switch {
	case luaLongBracket.Match(theirs):
		reason = longBracket
	case returns && len(theirs) == len(init.Data): // one after our block does no harm
		reason = " ends with a top-level `return`, and Lua allows nothing after it. Remove that `return`, then run setup again"
	default:
		for _, fam := range families {
			found := fam.scan(init.Data)
			if len(found.others) > 0 {
				reason = " " + fam.loadsOtherwise(found.others)
				break
			}
			if len(found.bare) > 0 {
				it.Needs = append(it.Needs, fam.id)
			}
		}
	}
	if reason != "" {
		// Without changes, so that a half-installed item isn't completed either.
		it.unavailable = func() string { return env.Paths.RexInit() + reason }
		return it
	}
	it.changes = rexPluginChanges(env)
	return it
}

func rexPluginChanges(env Env) []change {
	files := raptorpack.LuaFiles()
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
