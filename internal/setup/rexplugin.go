package setup

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/evgeny-golubev/raptorpack/assets"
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
	usesV1, returns := luaScan(theirs)
	reason := ""
	unreadable := luaLongBracket.Match(theirs)
	if unreadable {
		reason = longBracket
	} else if returns {
		reason = " ends with a top-level `return`, and Lua allows nothing after it. Remove that `return`, then run setup again"
	}
	// A return after our block does no harm.
	if unreadable || returns && len(theirs) == len(init.Data) {
		// Without changes, so that a half-installed item isn't completed either.
		it.unavailable = func() string { return env.Paths.RexInit() + reason }
		return it
	}

	it.changes = rexPluginChanges(env, usesV1)
	if usesV1 {
		switched, _ := familySwitch.switchOff(theirs)
		if stillV1, _ := luaScan(switched); !stillV1 {
			it.afterSwitch = rexPluginChanges(env, false)
		}
	}
	return it
}

// rexPluginChanges defines the 1.x actions only when 1.x doesn't, so that the
// two never define the same names.
func rexPluginChanges(env Env, usesV1 bool) []change {
	options := "bin = " + luaString(env.bin())
	if !usesV1 {
		options += ", v1_actions = true"
	}
	return []change{
		wholeFile(env.Paths.RexPlugin(), assets.RexPlugin),
		markedBlock(env.Paths.RexInit(), "--", `require("raptorpack").setup{ `+options+` }`),
	}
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

// luaString quotes s for Lua 5.1, which doesn't know all escapes of %q.
func luaString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, c := range []byte(s) {
		switch {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < ' ' || c == 0x7f:
			fmt.Fprintf(&b, `\%03d`, c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}
