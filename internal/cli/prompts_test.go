package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func TestPrompts(t *testing.T) {
	testenv.Isolate(t)
	talkHere("", "prompts", "list").want(t, "none", 0, "There are no prompts yet.")
	talkHere("", "prompts", "list", "--json", "--cached").want(t, "none as JSON", 0, `{"storage":"sqlite","prompts":[]}`)
	talkHere("", "prompts", "add", "--", "Review", "-look").want(t, "add", 0, "")
	talkHere("two\nlines\n", "prompts", "add", "Other", "-").want(t, "add from stdin", 0, "")
	talkHere("", "prompts", "list").want(t, "list", 0, "2  Other\n1  Review")
	talkHere("", "prompts", "show", "other").want(t, "show", 0, "two\nlines")
	talkHere("", "prompts", "edit", "Review", "--title", "R", "--text", "all").want(t, "edit", 0, "")
	talkHere("", "prompts", "edit", "--title", "-R", "--", "1").want(t, "edit by ID", 0, "")
	talkHere("", "prompts", "show", "--json", "1").want(t, "show as JSON", 0, `{"id":"1","title":"-R","text":"all"}`)
	talkHere("", "prompts", "delete", "--json", "--", "2").want(t, "delete", 0, `{"storage":"sqlite","prompts":[{"id":"1","title":"-R","text":"all"}]}`)
	talkHere("", "prompts", "delete", "Other").want(t, "gone", 1, `raptorpack prompts delete: there is no prompt "Other"`)
	talkHere("", "prompts", "edit", "1").want(t, "no change", 1, "--title or --text")
	talkHere("", "prompts", "--help").want(t, "help", 0, "Usage: raptorpack prompts list")
	for _, args := range [][]string{{}, {"add", "x"}, {"none"}, {"list", "x"}, {"list", "--bad"}} {
		talkHere("", append([]string{"prompts"}, args...)...).want(t, strings.Join(args, " "), 2, "Usage: raptorpack prompts list")
	}
}

func TestPromptsCopy(t *testing.T) {
	testenv.Isolate(t)
	talkHere("", "prompts", "add", "a", "Привет\nyou").want(t, "add", 0, "")
	talkHere("", "prompts", "copy", "1").want(t, "no stub", 1, "real clipboard")
	dir := t.TempDir()
	pbcopy = filepath.Join(dir, "pbcopy")
	t.Cleanup(func() { pbcopy = realPbcopy })
	pluginWrite(t, pbcopy, "#!/bin/sh\n{ echo $LC_ALL; /bin/cat; } >"+dir+"/copied\n", 0o755)
	talkHere("", "prompts", "copy", "--", "1").want(t, "copy", 0, "")
	if got, _ := os.ReadFile(dir + "/copied"); string(got) != "en_US.UTF-8\nПривет\nyou" {
		t.Errorf("copied %q", got)
	}
}

func TestPromptsAsk(t *testing.T) {
	testenv.Isolate(t)
	s := newTalkStub(t, func(int, string) (any, *wire.Error, bool) { return struct{}{}, nil, false })
	talkHere("", "prompts", "ask", "add", "--block", "side:1").want(t, "add", 0, "")
	talkHere("", "prompts", "ask", "edit", "--block", "side:1", "--title", "T", "--", "x-coredata://1").want(t, "edit", 0, "")
	s.wantBlocks(t, "ask", "side:1", "side:1")
	s.want(t, "ask", `routine_ask {"name":"","action":"add-prompt"}`, `routine_ask {"name":"x-coredata://1","action":"edit-prompt","title":"T"}`)
	talkHere("", "prompts", "ask", "edit", "1").want(t, "without a title", 1, "say add, or edit")
}
