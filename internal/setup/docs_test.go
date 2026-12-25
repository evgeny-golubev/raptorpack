package setup

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

// Setup's items are looked for by the form of their IDs, and behind --only.
var docItem = regexp.MustCompile("`((?:switch|hooks|statusline|skills|plugin|bin)-[a-z0-9-]+|[a-z0-9]+-(?:plugin|status|link))`|--only[ =]([a-z0-9,-]+[a-z0-9])[^a-z0-9<-]")

func TestDocsNameRealItems(t *testing.T) {
	ids := []string{
		idSwitch, idSwitchV3, idRexPlugin, idClaudeHooks, idCodexHooks, idAgyHooks, idPiPlugin, idOpenCodePlugin,
		idClaudeStatusline, idAgyStatusline, idPiStatus,
		idCodexSkills, idAgySkills, idPiSkills, idOpenCodeSkills, idCursorSkills, idBinLink, idClaudePlugin,
	}
	found := 0
	for file, blocks := range testenv.Guides(t, "../..") {
		for _, block := range blocks {
			for _, m := range docItem.FindAllStringSubmatch(block, -1) {
				for id := range strings.SplitSeq(m[1]+m[2], ",") {
					found++
					// A paragraph or table about 2.0 may name its items.
					if old := settingOf[id] != "" && strings.Contains(block, "2.0"); !old && !slices.Contains(ids, id) {
						t.Errorf("%s: setup has no item %q", file, id)
					}
				}
			}
		}
	}
	if found == 0 {
		t.Error("no item found in the docs")
	}
}
