package transcript

import (
	"regexp"
	"strconv"
	"strings"
)

var hunkHeader = regexp.MustCompile(`^@@ -(\d+),?(\d*) \+(\d+),?(\d*) @@`)

// diffHunks reads the unified diff of one file.
func diffHunks(diff string) []Hunk {
	var hunks []Hunk
	for line := range strings.SplitSeq(diff, "\n") {
		if m := hunkHeader.FindStringSubmatch(line); m != nil {
			hunks = append(hunks, Hunk{
				OldStart: hunkNumber(m[1]), OldLines: hunkNumber(m[2]),
				NewStart: hunkNumber(m[3]), NewLines: hunkNumber(m[4]),
			})
			continue
		}
		if len(hunks) > 0 && line != "" && strings.Contains(" +-", line[:1]) {
			hunk := &hunks[len(hunks)-1]
			hunk.Lines = append(hunk.Lines, line)
		}
	}
	return hunks
}

// hunkNumber is a number in a hunk's header, where a count of 1 can be left out.
func hunkNumber(digits string) int {
	n, err := strconv.Atoi(digits)
	if err != nil {
		return 1
	}
	return n
}

// replacedHunks is an edit that the agent recorded as the old and the new text,
// without line numbers, so it starts at line 1. Without any text it is none.
func replacedHunks(before, after string) []Hunk {
	removed, added := signedLines("-", before), signedLines("+", after)
	if len(removed)+len(added) == 0 {
		return nil
	}
	return []Hunk{{
		OldStart: 1, OldLines: len(removed),
		NewStart: 1, NewLines: len(added),
		Lines: append(removed, added...),
	}}
}

// createdHunks is a whole new file.
func createdHunks(content string) []Hunk {
	lines := signedLines("+", content)
	return []Hunk{{NewStart: 1, NewLines: len(lines), Lines: lines}}
}

// deletedHunks is a whole file that is gone.
func deletedHunks(content string) []Hunk {
	lines := signedLines("-", content)
	return []Hunk{{OldStart: 1, OldLines: len(lines), Lines: lines}}
}

// signedLines is the lines of text, each with sign in front.
func signedLines(sign, text string) []string {
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = sign + line
	}
	return lines
}
