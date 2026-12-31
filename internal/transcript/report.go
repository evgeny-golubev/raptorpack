package transcript

import (
	"regexp"
	"strings"
)

// Report is a line in which an agent says its stage or its result, such as
// "STAGE planning: Reading the tests" or "RESULT good: All tests pass". Its Kind
// is "" when there is none. Its text isn't masked.
type Report struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

var (
	stageLine  = regexp.MustCompile(`^STAGE (analyzing|planning|implementing|reviewing|waiting):[ \t]*(\S.*)$`)
	resultLine = regexp.MustCompile(`^RESULT (good|bad|neutral):[ \t]*(\S.*)$`)
)

// ResultOf is the result in the last line of an agent's whole answer.
func ResultOf(answer string) Report {
	lines := unfenced(strings.TrimRight(answer, space))
	return reportIn(lines[len(lines)-1], resultLine)
}

// stageOf is the last stage in a text.
func stageOf(text string) Report {
	var stage Report
	if !strings.Contains(text, "STAGE ") {
		return stage
	}
	for _, line := range unfenced(text) {
		if r := reportIn(line, stageLine); r.Kind != "" {
			stage = r
		}
	}
	return stage
}

const reportLimit = 512

func reportIn(line string, form *regexp.Regexp) Report {
	m := form.FindStringSubmatch(strings.TrimRight(line, space))
	if m == nil {
		return Report{}
	}
	// Copies, or the whole text would stay in memory.
	return Report{Kind: strings.Clone(m[1]), Text: strings.Clone(Start(m[2], reportLimit))}
}

// codeFence can also be in a quote or a list.
var codeFence = regexp.MustCompile("^(?:[ \t>]|[-*+][ \t]|\\d+[.)][ \t])*(`{3,}|~{3,})(.*)$")

// unfenced is the text's lines, with "" for each one in a code fence.
func unfenced(text string) []string {
	lines := strings.Split(text, "\n")
	fence := ""
	for i, line := range lines {
		m := codeFence.FindStringSubmatch(line)
		switch {
		case fence != "":
			lines[i] = ""
			if m != nil && strings.HasPrefix(m[1], fence) && !hasText(m[2]) {
				fence = ""
			}
		case m != nil && (m[1][0] == '~' || !strings.Contains(m[2], "`")):
			lines[i] = ""
			fence = m[1]
		}
	}
	return lines
}
