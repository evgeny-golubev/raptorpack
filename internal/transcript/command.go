package transcript

import (
	"os"
	"regexp"
	"strings"
)

var cdPrefix = regexp.MustCompile(`^cd +[^&;|]+&& *(.+)$`)

// commandLine is a command's first line without a leading `cd DIR &&`.
func commandLine(cmd string) string {
	line := spaces.ReplaceAllString(firstLine(cmd), " ")
	if m := cdPrefix.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	return line
}

var (
	spaces = regexp.MustCompile(`[\s\v]+`)
	// The value is read with its quotes: cut at a `;` inside them, the rest of a
	// secret would be shown without the name that makes Mask hide it.
	setup = regexp.MustCompile(`^[A-Za-z_]\w*=(?:\\.|"(?:\\.|[^"\\])*"|'[^']*'|[^;"'\\])+; *([^ ].*)$`)
)

// displayCommand is a command as the log shows it without a description: no
// leading `cd DIR &&` and `NAME=value;`, and short paths. Mask it before it's shown.
func displayCommand(cmd, root string) string {
	line := commandLine(cmd)
	for m := setup.FindStringSubmatch(line); m != nil; m = setup.FindStringSubmatch(line) {
		line = m[1]
	}
	if root != "" {
		line = strings.ReplaceAll(line, root+"/", "")
	}
	if home := os.Getenv("HOME"); home != "" {
		inHome := regexp.MustCompile(regexp.QuoteMeta(home) + `($|[^\w.-])`)
		line = inHome.ReplaceAllString(line, "~$1")
	}
	return line
}

const hidden = "•••"

var (
	secretWords = []string{"token", "secret", "password", "passwd", "pwd", "auth", "key", "credential", "cookie"}

	assigned = regexp.MustCompile(`^([\w.-]+)[=:]`)
	option   = regexp.MustCompile(`^--?[\w-]+$`)
	longKey  = regexp.MustCompile(`[\w+/=-]{32}`)
)

func secretName(name string) bool {
	name = strings.ToLower(name)
	for _, word := range secretWords {
		if strings.Contains(name, word) {
			return true
		}
	}
	return false
}

// Mask replaces what looks like a credential with •••: the value of a NAME=,
// name: or --name whose name says token, key, password and the like, a bearer
// token, and long runs of key-like characters.
func Mask(text string) string {
	var out strings.Builder
	hideNext := false
	for {
		rest := strings.TrimLeft(text, space)
		if rest == "" {
			return out.String()
		}
		out.WriteString(text[:len(text)-len(rest)])

		end := strings.IndexAny(rest, space)
		if end < 0 {
			end = len(rest)
		}
		word := rest[:end]
		shown := word
		name := assigned.FindStringSubmatch(word)
		switch {
		case hideNext:
			hideNext = false
			shown, end = hidden, valueEnd(rest)
		case name != nil && secretName(name[1]) && len(word) > len(name[0]):
			shown = name[0] + hidden
			end = len(name[0]) + valueEnd(rest[len(name[0]):])
		case option.MatchString(word) && secretName(word), word == "Bearer", word == "-u", word == "-U":
			hideNext = true
		case longKey.MatchString(word) && !strings.Contains(word, "/"):
			shown = hidden
		}
		out.WriteString(shown)
		text = rest[end:]
	}
}

// valueEnd is where the value at the start of s ends: at a space, but not at one
// inside the quotes of a quoted value. With a quote left open it's all of s.
func valueEnd(s string) int {
	quoted := s[0] == '"' || s[0] == '\''
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote == 0 && strings.IndexByte(space, c) >= 0:
			return i
		case !quoted:
		case c == '\\' && quote != '\'':
			i++
		case c == quote:
			quote = 0
		case quote == 0 && (c == '"' || c == '\''):
			quote = c
		}
	}
	return len(s)
}

func set(words string) map[string]bool {
	s := map[string]bool{}
	for word := range strings.FieldsSeq(words) {
		s[word] = true
	}
	return s
}

var (
	testRunners   = set("pytest jest vitest rspec ctest swift-test")
	toolsWithTest = set("npm pnpm yarn bun deno go cargo swift xcodebuild make mix dotnet gradle gradlew mvn")
	scriptRunners = set("rex lua node python python3 ruby sh bash zsh")

	toStdout   = regexp.MustCompile(`[\s\v]*2>&1`)
	envWord    = regexp.MustCompile(`^\w+=`)
	testScript = regexp.MustCompile(`(?:test|spec)[^/]*\.[A-Za-z]+$`)
)

// testCommand is the part of a command's first line that runs tests, or "": a
// test runner, a build tool's `test`, or a script whose name says test or spec.
func testCommand(cmd string) string {
	line, _, _ := strings.Cut(cmd, "\n")
	line = toStdout.ReplaceAllString(line, "")
	for segment := range strings.FieldsFuncSeq(line, func(r rune) bool { return strings.ContainsRune(";&|", r) }) {
		words := strings.FieldsFunc(segment, func(r rune) bool { return strings.ContainsRune(space, r) })
		for len(words) > 0 && envWord.MatchString(words[0]) {
			words = words[1:]
		}
		if len(words) > 0 && runsTests(baseName(words[0]), words[1:]) {
			return strings.Trim(segment, space)
		}
	}
	return ""
}

func runsTests(tool string, args []string) bool {
	if testRunners[tool] {
		return true
	}
	for _, arg := range args {
		arg = strings.ToLower(arg)
		if toolsWithTest[tool] && strings.HasPrefix(arg, "test") || scriptRunners[tool] && testScript.MatchString(arg) {
			return true
		}
	}
	return false
}

func baseName(path string) string {
	return path[strings.LastIndexByte(path, '/')+1:]
}

// splitSegments splits a shell command at each `;`, `&&`, `||` and `|` outside
// quotes.
func splitSegments(s string) []string {
	var segments []string
	start := 0
	cut := func(end, next int) {
		if segment := strings.Trim(s[start:end], space); segment != "" {
			segments = append(segments, segment)
		}
		start = next
	}
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' && quote != '\'':
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == ';' || c == '|':
			cut(i, i+1)
		case strings.HasPrefix(s[i:], "&&"):
			cut(i, i+2)
			i++
		}
	}
	cut(len(s), len(s))
	return segments
}

type segmentKind int

const (
	otherSegment segmentKind = iota
	readSegment
	plainSegment // changes nothing and reads nothing, such as cd, echo or NAME=value
)

var (
	readPrograms = set(`ls cat head tail find fd rg grep ag wc stat file tree pwd ps pgrep lsof
		sort uniq cut tr diff uptime sysctl df du vm_stat iostat memory_pressure pmset top
		uname whoami id date readlink realpath basename dirname jq test [`)
	plainPrograms = set("cd echo printf true done fi")
	readGit       = set("status log diff show branch rev-parse ls-files ls-tree")

	blockStart   = regexp.MustCompile(`^do[\s\v]+`)
	branchStart  = regexp.MustCompile(`^then[\s\v]+`)
	blockEnd     = regexp.MustCompile(`[\s\v]+done$`)
	branchEnd    = regexp.MustCompile(`[\s\v]+fi$`)
	forLoop      = regexp.MustCompile(`^for[\s\v]+[A-Za-z_]\w*[\s\v]+in[\s\v]+`)
	envPrefix    = regexp.MustCompile(`(?s)^[A-Za-z_]\w*=[^\s\v]+[\s\v]+([^\s\v].*)$`)
	assignment   = regexp.MustCompile(`^[A-Za-z_]\w*=`)
	substitution = regexp.MustCompile(`(?s)^[A-Za-z_]\w*=\$\((.+)\)$`)
	sedInPlace   = regexp.MustCompile(`(?:^|[\s\v])-i|--in-place`)
	gitFolder    = regexp.MustCompile(`^-C[\s\v]+(?:'[^']+'|"[^"]+"|[^\s\v]+)[\s\v]+`)

	harmlessRedirects = strings.NewReplacer("2>/dev/null", "", "2>&1", "", "2>&-", "")
)

// isReadCommand tells whether a command only looks at things: it is one line,
// each part of it is known to change nothing, and no output goes to a file.
func isReadCommand(cmd string) bool {
	cmd = strings.Trim(cmd, space)
	if strings.Contains(cmd, "\n") {
		return false
	}
	cmd = harmlessRedirects.Replace(cmd)
	if strings.Contains(cmd, ">") {
		return false
	}
	reads := false
	for _, segment := range splitSegments(cmd) {
		switch kindOfSegment(segment) {
		case otherSegment:
			return false
		case readSegment:
			reads = true
		}
	}
	return reads
}

func kindOfSegment(s string) segmentKind {
	for _, keyword := range []*regexp.Regexp{blockStart, branchStart, blockEnd, branchEnd} {
		s = keyword.ReplaceAllString(s, "")
	}
	if s == "" {
		return plainSegment
	}
	if forLoop.MatchString(s) {
		if runsInside(s) {
			return otherSegment
		}
		return plainSegment
	}
	for m := envPrefix.FindStringSubmatch(s); m != nil; m = envPrefix.FindStringSubmatch(s) {
		s = m[1]
	}
	if assignment.MatchString(s) {
		if m := substitution.FindStringSubmatch(s); m != nil && isReadCommand(m[1]) {
			return readSegment
		}
		if runsInside(s) {
			return otherSegment
		}
		return plainSegment
	}

	program, args := s, ""
	if i := strings.IndexAny(s, space); i >= 0 {
		program, args = s[:i], strings.TrimLeft(s[i:], space)
	}
	program = baseName(program)
	switch {
	case plainPrograms[program]:
		return plainSegment
	case readPrograms[program],
		program == "sed" && !sedInPlace.MatchString(args),
		program == "git" && readGit[gitVerb(args)]:
		return readSegment
	}
	return otherSegment
}

// runsInside tells whether the shell runs a command to fill in part of s.
func runsInside(s string) bool {
	return strings.Contains(s, "$(") || strings.Contains(s, "`")
}

func gitVerb(args string) string {
	for gitFolder.MatchString(args) {
		args = gitFolder.ReplaceAllString(args, "")
	}
	if i := strings.IndexAny(args, space); i >= 0 {
		args = args[:i]
	}
	return args
}
