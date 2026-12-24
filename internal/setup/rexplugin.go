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

const longBracket = " has a long bracket with three or more `=`, such as `[===[`, and setup can't tell what is in it. Use fewer, then run setup again"

// notInTrial is why a trial can't have the Rex plugin or the Claude Code plugin:
// Rex and Claude Code would run them without its RAPTORPACK_HOME.
func notInTrial() string {
	return "RAPTORPACK_HOME is set, so this is a trial, and only the normal install can have it"
}

func rexPlugin(env Env) Item {
	it := Item{ID: idRexPlugin, Title: "Rex plugin"}
	if env.Paths.Moved() {
		it.unavailable = notInTrial
		return it
	}

	it.folder = extensionsPath(env.Paths.Home)
	it.dev = env.devFolder() != ""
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
	switch {
	case luaLongBracket.Match(theirs):
		return nil, path + longBracket
	case returnsEarly(theirs) && len(theirs) == len(init.Data): // one after our block does no harm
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
	if !linked {
		return needs, ""
	}
	what, lines := "another extension", otherExtensions(init.Data)
	if len(lines) == 0 {
		what = "an extension"
		path, lines = loadsExtension(filepath.Dir(path), init.Data)
	}
	if len(lines) > 0 {
		return nil, fmt.Sprintf("%s loads %s on %s, and setup would replace the link %s to %s, where it is. "+
			"Comment that out by hand, then run setup again", path, what, lineNumbers(lines), folder.Path, folder.Link)
	}
	return needs, ""
}

// loadsExtension finds the first Lua file that init.lua loads with require, itself or
// through another one, and that loads something of the extensions folder. No switch
// comments out lines there, so those of the older versions count too.
func loadsExtension(folder string, init []byte) (file string, lines []int) {
	seen := map[string]bool{}
	for todo := requiredFiles(folder, init); len(todo) > 0; todo = todo[1:] {
		path := todo[0]
		if seen[path] {
			continue
		}
		seen[path] = true
		data, _ := os.ReadFile(path) // what can't be read, Rex can't load either
		lines = codeLines(data, func(token string, _ int) bool { return anyExtension.MatchString(token) || ofFamily(token) })
		if len(lines) > 0 {
			return path, lines
		}
		todo = append(todo, requiredFiles(folder, data)...)
	}
	return "", nil
}

// requiredFiles returns the files in Rex's folder that the code requires by name,
// without those of the extensions folder.
func requiredFiles(folder string, code []byte) (paths []string) {
	extensions, last := filepath.Join(folder, "extensions"), ""
	for _, token := range luaTokens.FindAllString(string(code), -1) {
		if strings.HasPrefix(token, "--") {
			continue
		}
		if last == "require" && strings.ContainsAny(token[:1], "\"'[") {
			path := filepath.Join(folder, strings.ReplaceAll(strings.Trim(token, "\"'[=]"), ".", "/"))
			for _, file := range []string{path + ".lua", filepath.Join(path, "init.lua")} {
				if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() && !inFolder(extensions, file) {
					paths = append(paths, file)
					break
				}
			}
		}
		last = token
	}
	return paths
}

// The path of another program's extensions, such as VS Code's, doesn't count.
var anyExtension = regexp.MustCompile(`\bextensions\.\w|\brex/extensions/|^["'\[=]+/?extensions/\w`)

// otherExtensions returns the numbers of the lines outside our block that load
// something of the extensions folder that no switch comments out.
func otherExtensions(data []byte) []int {
	start, end, _ := blockFind(data, "--")
	return codeLines(data, func(token string, at int) bool {
		return (at < start || at >= end) && !ofFamily(token) && anyExtension.MatchString(token)
	})
}

func ofFamily(token string) bool {
	return slices.ContainsFunc(families, func(fam lineFamily) bool { return fam.token.MatchString(token) })
}

// codeLines returns the numbers of the lines with a token outside comments that
// matches.
func codeLines(data []byte, matches func(token string, at int) bool) (lines []int) {
	for _, at := range luaTokens.FindAllIndex(data, -1) {
		token := string(data[at[0]:at[1]])
		if !strings.HasPrefix(token, "--") && matches(token, at[0]) {
			lines = append(lines, bytes.Count(data[:at[0]], []byte("\n"))+1)
		}
	}
	return slices.Compact(lines)
}

// otherModules lists what Rex can load from the extensions folder besides
// RaptorPack's own, of any version.
func otherModules(folder string) (names []string) {
	entries, _ := os.ReadDir(folder)
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || name == "raptorpack" || familySwitch.token.MatchString(name) {
			continue
		}
		inside, _ := filepath.Glob(filepath.Join(folder, name, "*.lua"))
		if len(inside) > 0 || filepath.Ext(name) == ".lua" {
			names = append(names, name)
		}
	}
	return names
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
	if there.IsDir() {
		entries, err := os.ReadDir(folder)
		if err == nil && !slices.ContainsFunc(entries, func(e os.DirEntry) bool { return !isLeftover(e) }) {
			return "" // such as after a setup that failed at the first file
		}
	}
	r, err := loadRecord(env.Paths.Home, env.Paths.Installed())
	if err != nil || slices.Contains(r.Folders, folder) || r.devFolder(folder) != "" {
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
	var changes []change
	if dev := env.devFolder(); dev != "" {
		link := managedLink(env.Paths.LuaPlugin(), dev)
		link.overFiles = true
		changes = append(changes, link)
	} else {
		files := luaFiles()
		files["version.lua"] = fmt.Appendf(nil, "return %q\n", version.Version)
		for _, name := range slices.Sorted(maps.Keys(files)) {
			changes = append(changes, wholeFile(filepath.Join(env.Paths.LuaPlugin(), name), files[name]))
		}
	}
	block := markedBlock(env.Paths.RexInit(), "--", `require("extensions.raptorpack.config")`)
	block.loader = true
	return append(changes, block)
}

// devFolder returns the folder that the plugin is a link to, or "" for files.
func (env Env) devFolder() string {
	if env.dev != nil {
		return *env.dev
	}
	r, err := loadRecord(env.Paths.Home, env.Paths.Installed())
	if err != nil {
		return "" // withRecord reports it
	}
	return r.devFolder(env.Paths.LuaPlugin())
}

// devFolder is the target of the plugin's link at path. The last one is the
// newest, when a change wasn't finished.
func (r *record) devFolder(path string) string {
	links := r.Files[r.knownPath(idRexPlugin, path)].Items[idRexPlugin].Link
	if len(links) == 0 {
		return ""
	}
	return links[len(links)-1]
}

// checkoutLua returns the Lua folder of the checkout that the binary was built in.
func checkoutLua(binary string) (string, error) {
	real, err := filepath.EvalSymlinks(binary)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrNoCheckout, err)
	}
	folder := filepath.Join(filepath.Dir(filepath.Dir(real)), "lua", "raptorpack")
	info, err := os.Stat(filepath.Join(folder, "config.lua"))
	if err != nil || !info.Mode().IsRegular() || filepath.Base(real) != "raptorpack" || filepath.Base(filepath.Dir(real)) != "bin" {
		return "", fmt.Errorf("%w, and this one is %s", ErrNoCheckout, real)
	}
	return folder, nil
}

// returnsEarly tells whether the code has a return outside any function or block.
func returnsEarly(code []byte) bool {
	depth := 0
	for _, token := range luaTokens.FindAllString(string(code), -1) {
		switch token {
		case "function", "do", "if", "repeat":
			depth++
		case "end", "until":
			depth--
		case "return":
			if depth <= 0 {
				return true
			}
		}
	}
	return false
}
