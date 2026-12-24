package cli

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack"
	"github.com/evgeny-golubev/raptorpack/internal/config"
)

const repo = "../.."

var (
	docFence   = regexp.MustCompile("(?ms)^[ \t]*```.*?^[ \t]*```[ \t]*$")
	docSpan    = regexp.MustCompile("`(?:[^`\n]|\n[^`\n])+`") // a paragraph's end ends it
	docHeading = regexp.MustCompile(`(?m)^#+ +(.+?) *$`)
	docLink    = regexp.MustCompile(`\]\(([^)\s]+)`)

	docCommand = regexp.MustCompile(`\braptorpack[ \t]+([a-z][a-z-]*)`)
	docSetting = regexp.MustCompile("settings (?:get|set) ([a-z][a-z_.]*)|`((?:sidecar|plugins|dashboard|pond|resume)\\.[a-z_]+)`")
	docTitle   = regexp.MustCompile("(?:\\*\\*|\"|`)(RaptorPack: [^*\"`]+)")
	luaTitle   = regexp.MustCompile(`\btitle = "(RaptorPack: [^"]+)"`)

	// Names of 2.0, which a paragraph or table about 2.0 may use.
	names20 = strings.NewReplacer("raptorpack plugin ", "", "raptorpack strip ", "",
		"RaptorPack: Settings", "", "RaptorPack: Toggle Crabs Pane", "")
)

// guides returns the README and the guides by path, without 2.0's names.
func guides(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, pattern := range []string{"README.md", "docs/raptorpack/*.md", "agents/README.md", "plugins/*/README.md"} {
		files, err := filepath.Glob(filepath.Join(repo, pattern))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: %v, %v", pattern, files, err)
		}
		for _, file := range files {
			blocks := strings.Split(readDoc(t, file), "\n\n")
			for i, block := range blocks {
				if strings.Contains(block, "2.0") {
					blocks[i] = names20.Replace(block)
				}
			}
			out[file] = strings.Join(blocks, "\n\n")
		}
	}
	return out
}

func readDoc(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestDocsNameRealCommands(t *testing.T) {
	known := map[string]bool{}
	for _, c := range append(commands(), hidden()...) {
		known[c.name] = true
	}
	checkDocs(t, known, "command", func(text string) [][]string {
		code := docFence.FindAllString(text, -1)
		for _, span := range docSpan.FindAllString(docFence.ReplaceAllString(text, ""), -1) {
			code = append(code, strings.ReplaceAll(span, "\n", " "))
		}
		return docCommand.FindAllStringSubmatch(strings.Join(code, "\n"), -1)
	})
}

func TestDocsNameRealSettings(t *testing.T) {
	known := map[string]bool{}
	for _, item := range config.Items(config.Defaults()) {
		known[item.Key] = true
	}
	checkDocs(t, known, "setting", func(text string) [][]string {
		var out [][]string
		for _, m := range docSetting.FindAllStringSubmatch(text, -1) {
			switch filepath.Ext(m[2]) {
			case ".json", ".lua", ".png", ".prev", ".done": // a file, such as resume.json
			default:
				out = append(out, m)
			}
		}
		return out
	})
}

func TestDocsNameRealPaletteTitles(t *testing.T) {
	known := map[string]bool{}
	for _, data := range raptorpack.LuaFiles() {
		for _, m := range luaTitle.FindAllStringSubmatch(string(data), -1) {
			known[m[1]] = true
		}
	}
	checkDocs(t, known, "palette title", func(text string) [][]string {
		return docTitle.FindAllStringSubmatch(text, -1)
	})
}

// checkDocs fails for each name that find returns, in a match's groups, and
// known lacks.
func checkDocs(t *testing.T, known map[string]bool, kind string, find func(text string) [][]string) {
	t.Helper()
	found := 0
	for file, text := range guides(t) {
		for _, m := range find(text) {
			found++
			if name := strings.Join(strings.Fields(strings.Join(m[1:], "")), " "); !known[name] {
				t.Errorf("%s: there is no %s %q", file, kind, name)
			}
		}
	}
	if found == 0 {
		t.Errorf("no %s found in the docs", kind)
	}
}

func TestDocsLinksLeadSomewhere(t *testing.T) {
	found := 0
	err := filepath.WalkDir(repo, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); file != repo && strings.HasPrefix(name, ".") || name == "plans" || name == "dist" {
				return fs.SkipDir
			}
			return nil
		}
		if filepath.Ext(file) != ".md" {
			return nil
		}
		prose := docSpan.ReplaceAllString(docFence.ReplaceAllString(readDoc(t, file), ""), "")
		for _, m := range docLink.FindAllStringSubmatch(prose, -1) {
			if strings.Contains(m[1], ":") { // https: or mailto:
				continue
			}
			found++
			target, anchor, _ := strings.Cut(m[1], "#")
			if target == "" {
				target = file
			} else {
				target = filepath.Join(filepath.Dir(file), target)
			}
			if _, err := os.Stat(target); err != nil {
				t.Errorf("%s: %s leads nowhere", file, m[1])
			} else if anchor != "" && !anchors(readDoc(t, target))[anchor] {
				t.Errorf("%s: %s has no such heading", file, m[1])
			}
		}
		return nil
	})
	if err != nil || found == 0 {
		t.Errorf("%d links found, %v", found, err)
	}
}

// anchors returns the anchors that GitHub gives a page's headings.
func anchors(text string) map[string]bool {
	out := map[string]bool{}
	for _, m := range docHeading.FindAllStringSubmatch(docFence.ReplaceAllString(text, ""), -1) {
		slug := regexp.MustCompile(`[^\pL\pN _-]`).ReplaceAllString(strings.ToLower(m[1]), "")
		slug = strings.ReplaceAll(slug, " ", "-")
		anchor := slug
		for n := 1; out[anchor]; n++ {
			anchor = slug + "-" + strconv.Itoa(n)
		}
		out[anchor] = true
	}
	return out
}
