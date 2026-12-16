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
	setup = regexp.MustCompile(`^[A-Za-z_]\w*=(?:\\.|"(?:\\.|[^"\\])*"|'[^']*'|[^;"'\\])+; *`)
)

// displayCommand is a command as the log shows it without a description: no
// leading `cd DIR &&` and `NAME=value;`, and short paths. Mask it before it's shown.
func displayCommand(cmd, root string) string {
	line := commandLine(cmd)
	for at := setup.FindStringIndex(line); at != nil && at[1] < len(line); at = setup.FindStringIndex(line) {
		line = line[at[1]:]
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

// Mask replaces what looks like a credential with •••: the value after a name
// that says token, key, password and the like, a bearer token, the login in a
// URL, and long runs of key-like characters. It also runs on prose, but when in
// doubt it hides. It runs on every command, so it reads text byte by byte: regexps
// took half a second for 1 MB. The result is a copy, or all of a tool's output
// would stay in memory with its first line.
func Mask(text string) string {
	text = maskLogins(strings.TrimRight(text, space))
	text = maskValues(text)
	short := maskLongKeys(text)
	if short == text {
		return strings.Clone(text)
	}
	// A long name is gone too, and what it stood before may read differently now.
	return strings.Clone(maskValues(short))
}

// maskLogins hides user:password in each URL, and a login without a password
// with http, where it's a token.
func maskLogins(text string) string {
	var out strings.Builder
	written, noneBefore := 0, 0
	for i := 0; ; {
		next := strings.Index(text[i:], "://")
		if next < 0 {
			break
		}
		scheme := text[written : i+next]
		i += next + len("://")
		end := i
		at, colon := -1, -1
		for ; end < len(text) && text[end] != '/' && !isSpace(text[end]); end++ {
			if text[end] == '@' {
				at = end
			} else if text[end] == ':' && colon < 0 && at < 0 {
				colon = end
			}
		}
		isHTTP := hasSuffixFold(scheme, "http") || hasSuffixFold(scheme, "https")
		if at < 0 && colon >= 0 && i >= noneBefore { // maybe a password with a slash
			wordEnd := runUntil(text, end, func(c byte) bool { return c == '@' || isSpace(c) })
			if wordEnd < len(text) && text[wordEnd] == '@' {
				at = wordEnd
			}
			noneBefore = wordEnd
		}
		if at >= 0 && (colon >= 0 || isHTTP) {
			out.WriteString(text[written:i] + hidden)
			i, written = at, at
		}
	}
	return out.String() + text[written:]
}

func hasSuffixFold(s, suffix string) bool {
	return len(s) >= len(suffix) && strings.EqualFold(s[len(s)-len(suffix):], suffix)
}

// maskLongKeys hides each word with 32 key-like characters in a row, unless it
// has a slash, as a path does.
func maskLongKeys(text string) string {
	var out strings.Builder
	written := 0
	for i := 0; i < len(text); {
		if isSpace(text[i]) {
			i++
			continue
		}
		end := runUntil(text, i, isSpace)
		if isLongKey(text[i:end]) {
			out.WriteString(text[written:i] + hidden)
			written = end
		}
		i = end
	}
	return out.String() + text[written:]
}

func isLongKey(word string) bool {
	run := 0
	for i := 0; i < len(word) && run < 32; i++ {
		if c := word[i]; isWordByte(c) || c == '+' || c == '/' || c == '=' || c == '-' {
			run++
		} else {
			run = 0
		}
	}
	return run == 32 && !strings.Contains(word, "/")
}

func maskValues(text string) string {
	var out strings.Builder
	apostrophe := lastClosingApostrophe(text)
	written := 0
	wordStart, wordEnd, longWord := 0, 0, false // the word with the latest value
	for i := 0; i < len(text); {
		if !isNameByte(text[i]) {
			i++
			continue
		}
		nameEnd := runWhile(text, i, isNameByte)
		value, kind := credentialAfter(text, i, nameEnd)
		if value < 0 {
			i = nameEnd
			continue
		}
		if value >= wordEnd {
			wordStart = strings.LastIndexAny(text[:value], space) + 1
			wordEnd = runUntil(text, value, isSpace)
			longWord = isLongKey(text[wordStart:wordEnd])
		}
		from := value
		var end int
		if kind == headerValue {
			end = headerEnd(text, i, nameEnd, value, apostrophe)
		} else {
			end = valueEnd(text, value, apostrophe, kind == urlValue)
		}
		// A word with a long key is hidden whole, but not a name that it starts with.
		if longWord && wordStart < value && (i != wordStart || nameEnd+1 != value) {
			from, end = wordStart, max(end, wordEnd)
		}
		if end > value {
			out.WriteString(text[written:max(written, from)] + hidden)
			written = end
		}
		i = end
		if kind == headerValue && end < len(text) && isQuote(text[end]) {
			// What follows the closing quote directly belongs to the same argument.
			end = len(text)
			if !goesOn(text, i+1) {
				end = valueEnd(text, i+1, apostrophe, false)
			}
			if strings.Trim(text[i:end], closers) != "" {
				out.WriteString(text[written:i+1] + hidden)
				written = end
			}
			i = end
		}
	}
	return out.String() + text[written:]
}

type valueKind int

const (
	plainValue  valueKind = iota
	urlValue              // a parameter in a URL
	headerValue           // of a header that may have several words
)

// credentialAfter is where the credential starts that text[start:end], a name or
// option, stands before, or -1.
func credentialAfter(text string, start, end int) (value int, kind valueKind) {
	name := text[start:end]
	lower := strings.ToLower(name)
	if isSecretName(lower) {
		return namedValue(text, start, end, lower)
	}
	at := end
	switch {
	case lower == "-u" && (start == 0 || strings.IndexByte(space+"\"'`([", text[start-1]) >= 0):
		if strings.HasPrefix(text[at:], `",`) || strings.HasPrefix(text[at:], "',") {
			at += 2
		}
		if value = runWhile(text, at, isSpace); value > at && value < len(text) {
			return value, plainValue
		}
	case lower == "bearer":
		if strings.HasPrefix(text[at:], ":") {
			at++
		}
		value = runWhile(text, at, isSpace)
		if value > end && value < len(text) && (name[0] == 'B' || !isBearerProse(text[value:])) {
			return value, plainValue
		}
	}
	return -1, plainValue
}

// namedValue is credentialAfter for a name that says it's secret.
func namedValue(text string, start, end int, lower string) (value int, kind valueKind) {
	at := runWhile(text, end, func(c byte) bool { return isQuote(c) || strings.IndexByte(`,\]*`, c) >= 0 })
	closing := text[end:at]
	separator := runWhile(text, at, func(c byte) bool { return c == ' ' || c == '\t' })
	if separator == len(text) {
		return -1, plainValue
	}
	blank := separator > at // before the separator
	sign := text[separator]
	if sign != '=' && sign != ':' {
		value = runWhile(text, separator, isSpace)
		isOption := lower[0] == '-' && (closing == "" || strings.HasSuffix(closing, `",`) || strings.HasSuffix(closing, "',"))
		if value == at || !isOption {
			return -1, plainValue
		}
		return value, plainValue
	}

	signEnd := separator + 1
	if blank { // as in `key := value` and `key => value`
		signEnd = runWhile(text, separator, func(c byte) bool { return c == '=' || c == ':' })
		if strings.HasPrefix(text[signEnd:], ">") {
			signEnd++
		}
	}
	if strings.HasPrefix(text[signEnd:], "** ") { // bold in Markdown
		signEnd += 2
	}
	value = runWhile(text, signEnd, isSpace)
	spaced := value > signEnd && (blank || sign == ':')
	if spaced {
		value = skipIntroducer(text, skipListMark(text, value))
	} else {
		value = separator + 1
		if value == len(text) || isSpace(text[value]) { // NAME= and no value
			return -1, plainValue
		}
	}

	bare := strings.TrimLeft(text[value:], `\`)
	quotedValue := bare != "" && isQuote(bare[0]) || strings.HasPrefix(bare, hidden) // masked already
	if sign == ':' && (strings.HasSuffix(lower, "authorization") || strings.HasSuffix(lower, "cookie")) &&
		(closing == "" || !quotedValue) {
		kind = headerValue
	}

	joined := closing == "" && !blank && !spaced // NAME=value
	first := start == 0 || isSpace(text[start-1])
	switch {
	case joined && first:
		return value, kind
	case isCount(lower, text[value:]), isAuthor(lower):
		return -1, plainValue
	case !joined || first:
		return value, kind
	}
	before := text[start-1]
	switch {
	case before == '/' && sign == ':' && isPortOrLine(text[value:]):
		return -1, plainValue
	case isQuote(before) && text[value] == before: // a quoted name
		if value+1 == len(text) || closesQuote(text[value+1]) && !isQuote(text[value+1]) {
			return -1, plainValue // as in `Authorization:`
		}
		if kind != headerValue {
			return value + 1, plainValue
		}
	case sign == '=' && (before == '?' || before == '&' || before == '#'):
		return value, urlValue
	}
	return value, kind
}

var secretWords = []string{"token", "secret", "password", "passwd", "pwd", "auth", "key", "credential", "cookie"}

func isSecretName(lower string) bool {
	for _, word := range secretWords {
		if strings.Contains(lower, word) {
			return true
		}
	}
	return false
}

// isBearerProse tells whether "bearer" before text is only a word, as in "a
// bearer token".
func isBearerProse(text string) bool {
	switch strings.TrimRight(text[:runWhile(text, 0, isNameByte)], ".-") {
	case "token", "tokens", "auth", "authentication", "authorization":
		return true
	}
	return false
}

// isCount tells whether a name and its value are a number of tokens.
func isCount(lower, value string) bool {
	if !strings.HasSuffix(lower, "tokens") && !strings.HasSuffix(lower, "count") {
		return false
	}
	value = strings.TrimPrefix(value, "~")
	if value == "" || value[0] < '0' || value[0] > '9' {
		return false
	}
	value = strings.TrimLeft(value, "0123456789.,_")
	if value != "" && strings.IndexByte("kKmM", value[0]) >= 0 {
		value = value[1:]
	}
	return value == "" || !isWordByte(value[0])
}

func isAuthor(lower string) bool {
	for _, word := range []string{"author", "authors", "authored", "authored-by"} {
		if strings.HasSuffix(lower, word) {
			return true
		}
	}
	return false
}

func isPortOrLine(value string) bool {
	digits := runWhile(value, 0, func(c byte) bool { return '0' <= c && c <= '9' })
	return 0 < digits && digits <= 5 && (digits == len(value) || !isWordByte(value[digits]) && value[digits] != '@')
}

// skipListMark skips what YAML or Markdown put before a value on its own line.
func skipListMark(text string, i int) int {
	at := i
	if at < len(text) && strings.IndexByte("-*|>", text[at]) >= 0 {
		at++
		if at < len(text) && text[at] == '-' {
			at++
		}
		if value := runWhile(text, at, isSpace); value > at {
			return value
		}
	}
	return i
}

// skipIntroducer skips an auth scheme or a secret's option at i: after a secret
// name it isn't the value, but comes before it.
func skipIntroducer(text string, i int) int {
	end := runWhile(text, i, isNameByte)
	value := runWhile(text, end, isSpace)
	if end == i || value == end {
		return i
	}
	switch word := strings.ToLower(text[i:end]); word {
	case "bearer", "basic", "token", "digest", "-u":
		return value
	default:
		if word[0] == '-' && isSecretName(word) {
			return value
		}
	}
	return i
}

func skipIntroducers(text string, i int) int {
	for next := skipIntroducer(text, i); next > i; next = skipIntroducer(text, i) {
		i = next
	}
	return i
}

// valueEnd is where the value at i ends: at a space that is neither quoted nor
// escaped, or in a URL at the next parameter. A value that starts with a quote
// that is never closed takes all the text. apostrophe is the text's
// lastClosingApostrophe.
func valueEnd(text string, i, apostrophe int, inURL bool) int {
	if !inURL {
		i = skipIntroducers(text, i)
	}
	start := i
	var quote byte
	depth := 0 // backslashes before the opening quote
	for i < len(text) {
		if quote == 0 && isSpace(text[i]) {
			return i
		}
		at := runWhile(text, i, func(c byte) bool { return c == '\\' })
		if at == len(text) {
			return at
		}
		c := text[at]
		switch {
		case quote == 0 && inURL && c == '&':
			return i
		case quote == 0 && isQuote(c):
			first := i == start || isSpace(text[i-1]) || text[start:i] == "$"
			// Else it may close a quote from before the value, or be an apostrophe.
			opens := at+1 < len(text) && !closesQuote(text[at+1]) && (c != '\'' || at < apostrophe)
			if first || opens {
				quote, depth = c, at-i
			}
		case quote != 0 && c == quote && at-i <= depth:
			if goesOn(text, at+1) {
				return len(text)
			}
			quote = 0
		}
		i = at + 1
		inURL = inURL && !isSpace(c)
		if quote == 0 && isSpace(c) { // escaped
			if c == '\r' || c == '\n' {
				i = runWhile(text, i, isSpace)
			}
			i = skipIntroducers(text, i)
		}
	}
	return len(text)
}

// goesOn tells whether a quoted part that ended before i goes on with another
// quote or an escaped one. Where that ends isn't worth finding out: hide the rest.
func goesOn(text string, i int) bool {
	return i < len(text) && strings.IndexByte("\"'\\", text[i]) >= 0
}

// headerEnd is where a header's value ends: at the quote that encloses the
// header text[name:nameEnd], or else with the line. A line goes on after a backslash,
// and after an option that takes a value.
func headerEnd(text string, name, nameEnd, value, apostrophe int) int {
	if name == 0 || !isQuote(text[name-1]) || strings.IndexByte(": \t", text[nameEnd]) < 0 {
		word := value // the latest one of the line
		for i := valueEnd(text, value, apostrophe, false); i < len(text); i++ {
			switch {
			case text[i] == '\n' && !strings.HasSuffix(strings.TrimSuffix(text[value:i], "\r"), `\`):
				next := skipIntroducer(text, word)
				if next <= i {
					return i
				}
				i, word = next-1, next
			case !isSpace(text[i]) && isSpace(text[i-1]):
				word = i
			}
		}
		return len(text)
	}
	quote := text[name-1]
	depth := name - 1 - len(strings.TrimRight(text[:name-1], `\`))
	slashes := 0
	for i := value; i < len(text); i++ {
		switch {
		case text[i] == quote && slashes <= depth:
			return i
		case text[i] == '\\':
			slashes++
		default:
			slashes = 0
		}
	}
	return len(text)
}

// closers are what may stand between a quoted text and the space after it.
const closers = ",;:.)]}|&>\"'`\\"

// closesQuote tells whether a quote before c is more likely a closing one.
func closesQuote(c byte) bool {
	return isSpace(c) || c != '\\' && strings.IndexByte(closers, c) >= 0
}

// lastClosingApostrophe is where the last ' that isn't between two letters is, or -1.
func lastClosingApostrophe(text string) int {
	for i := len(text) - 1; i >= 0; i-- {
		if text[i] == '\'' && (i == 0 || i == len(text)-1 || !isLetter(text[i-1]) || !isLetter(text[i+1])) {
			return i
		}
	}
	return -1
}

// runWhile is where the bytes from i on that are in a class end.
func runWhile(text string, i int, in func(byte) bool) int {
	for i < len(text) && in(text[i]) {
		i++
	}
	return i
}

func runUntil(text string, i int, stop func(byte) bool) int {
	for i < len(text) && !stop(text[i]) {
		i++
	}
	return i
}

func isSpace(c byte) bool {
	return c == ' ' || '\t' <= c && c <= '\r'
}

func isQuote(c byte) bool {
	return c == '"' || c == '\'' || c == '`'
}

func isLetter(c byte) bool {
	return 'a' <= c|0x20 && c|0x20 <= 'z'
}

func isWordByte(c byte) bool {
	return isLetter(c) || '0' <= c && c <= '9' || c == '_'
}

func isNameByte(c byte) bool {
	return isWordByte(c) || c == '.' || c == '-'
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

// The time to look into a command grows with the square of its length.
const readCommandLimit = 4 << 10

// isReadCommand tells whether a command only looks at things: it is one line,
// each part of it is known to change nothing, and no output goes to a file.
func isReadCommand(cmd string) bool {
	cmd = strings.Trim(cmd, space)
	if len(cmd) > readCommandLimit || strings.Contains(cmd, "\n") {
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
