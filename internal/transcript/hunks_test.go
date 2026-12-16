package transcript

import (
	"fmt"
	"strings"
	"testing"
)

// hunkText is hunks as a patch shows them.
func hunkText(hunks []Hunk) string {
	var out []string
	for _, h := range hunks {
		out = append(out, fmt.Sprintf("@@ -%d,%d +%d,%d @@", h.OldStart, h.OldLines, h.NewStart, h.NewLines))
		out = append(out, h.Lines...)
	}
	return strings.Join(out, "\n")
}

func TestDiffHunks(t *testing.T) {
	for _, c := range []struct{ name, diff, want string }{
		{
			"codex, with a blank line between hunks and a count left out",
			"@@ -1,2 +1,2 @@\n x\n-old\n+new\n\n@@ -10 +10,2 @@\n y\n+z\n",
			"@@ -1,2 +1,2 @@\n x\n-old\n+new\n@@ -10,1 +10,2 @@\n y\n+z",
		},
		{
			"opencode, with the file's names",
			"--- a/a.go\n+++ b/a.go\n@@ -3,2 +3,2 @@\n keep\n-old\n+new\n",
			"@@ -3,2 +3,2 @@\n keep\n-old\n+new",
		},
		{
			"a section's name and no final newline",
			"@@ -0,0 +1 @@ func main() {\n+a\n\\ No newline at end of file",
			"@@ -0,0 +1,1 @@\n+a",
		},
		{"a removed line that starts with dashes", "@@ -1 +0,0 @@\n--- x", "@@ -1,1 +0,0 @@\n--- x"},
		{"empty", "", ""},
		{"no diff", " a\n+b\n", ""},
	} {
		equal(t, c.name, hunkText(diffHunks(c.diff)), c.want)
	}
}

func TestReplacedHunks(t *testing.T) {
	for _, c := range []struct{ name, before, after, want string }{
		{"one line", "old", "new", "@@ -1,1 +1,1 @@\n-old\n+new"},
		{"fewer lines", "old1\nold2", "new1", "@@ -1,2 +1,1 @@\n-old1\n-old2\n+new1"},
		{"a final newline and a blank line", "a\n\nb\n", "a\n", "@@ -1,3 +1,1 @@\n-a\n-\n-b\n+a"},
		{"only new text", "", "a", "@@ -1,0 +1,1 @@\n+a"},
		{"only old text", "a", "", "@@ -1,1 +1,0 @@\n-a"},
		{"no text", "", "", ""},
	} {
		equal(t, c.name, hunkText(replacedHunks(c.before, c.after)), c.want)
	}
}

func TestWholeFileHunks(t *testing.T) {
	equal(t, "a new file", hunkText(createdHunks("one\ntwo\n")), "@@ -0,0 +1,2 @@\n+one\n+two")
	equal(t, "an empty new file", hunkText(createdHunks("")), "@@ -0,0 +1,0 @@")
	equal(t, "a deleted file", hunkText(deletedHunks("one\ntwo")), "@@ -1,2 +0,0 @@\n-one\n-two")
}
