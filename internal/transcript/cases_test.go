package transcript

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestCases runs the cases of every agent whose parser exists.
func TestCases(t *testing.T) {
	agents := set("claude codex agy pi opencode cursor")
	folders, err := os.ReadDir("testdata")
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range folders {
		if !folder.IsDir() {
			continue
		}
		t.Run(folder.Name(), func(t *testing.T) {
			if !agents[folder.Name()] {
				t.Fatal("not an agent's ID")
			}
			if parsers[folder.Name()] == nil {
				if _, err := loadCases(filepath.Join("testdata", folder.Name())); err != nil {
					t.Fatal(err)
				}
				t.Skip("no parser yet")
			}
			runCases(t, folder.Name())
		})
	}
}

// runCases checks an agent's parser with each case in testdata/<agent>, as
// testdata/README.md says.
func runCases(t *testing.T, agent string) {
	t.Helper()
	cases, err := loadCases(filepath.Join("testdata", agent))
	if err != nil {
		t.Fatal(err)
	}
	if parsers[agent] == nil {
		t.Fatalf("%s has no parser", agent)
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, problem := range c.check(agent) {
				t.Error(problem)
			}
		})
	}
}

type parserCase struct {
	name       string
	transcript []byte
	want       map[string]any // state, or agent and perhaps gate
}

// caseFile is a case's JSON with the fields it may have.
type caseFile struct {
	Lua   string `json:"lua"`
	State *State `json:"state"`
	Agent *Agent `json:"agent"`
	Gate  *Gate  `json:"gate"`
}

func loadCases(folder string) ([]parserCase, error) {
	files, err := os.ReadDir(folder)
	if err != nil {
		return nil, err
	}
	var cases []parserCase
	for _, file := range files {
		path := filepath.Join(folder, file.Name())
		name, isCase := strings.CutSuffix(path, ".jsonl")
		if !isCase {
			transcript := strings.TrimSuffix(path, ".json") + ".jsonl"
			if _, err := os.Stat(transcript); err != nil {
				return nil, fmt.Errorf("%s has no transcript: %w", path, err)
			}
			continue
		}
		transcript, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		expected, err := os.ReadFile(name + ".json")
		if err != nil {
			return nil, err
		}
		c, err := newCase(filepath.Base(name), transcript, expected)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		cases = append(cases, c)
	}
	if len(cases) == 0 {
		return nil, fmt.Errorf("no cases in %s", folder)
	}
	return cases, nil
}

func newCase(name string, transcript, expected []byte) (parserCase, error) {
	c := parserCase{name: name, transcript: transcript}
	if !bytes.HasSuffix(transcript, []byte("\n")) {
		return c, errors.New("the transcript doesn't end with a newline")
	}
	if err := json.Unmarshal(expected, &c.want); err != nil {
		return c, err
	}
	state, agent, gate := c.want["state"] != nil, c.want["agent"] != nil, c.want["gate"] != nil
	switch {
	case caseEmpty(c.want["lua"]):
		return c, errors.New(`"lua" is missing`)
	case state == agent:
		return c, errors.New(`it needs either "state" or "agent"`)
	case state && gate:
		return c, errors.New(`"gate" beside "state": it goes inside`)
	}
	// A misspelled field with an empty value would always match.
	strict := json.NewDecoder(bytes.NewReader(caseJSON(caseNulls(c.want))))
	strict.DisallowUnknownFields()
	if err := strict.Decode(&caseFile{}); err != nil {
		return c, err
	}
	delete(c.want, "lua")
	return c, nil
}

// caseNulls is v with null for each empty value, which may be of any kind and
// so wouldn't always decode into its field.
func caseNulls(v any) any {
	if caseEmpty(v) {
		return nil
	}
	switch v := v.(type) {
	case map[string]any:
		object := map[string]any{}
		for key, value := range v {
			object[key] = caseNulls(value)
		}
		return object
	case []any:
		var list []any
		for _, item := range v {
			list = append(list, caseNulls(item))
		}
		return list
	}
	return v
}

// check reads the transcript whole, in two pieces split at every byte, and byte
// by byte. It returns what differs in the first of these that does.
func (c parserCase) check(agent string) []string {
	whole := c.read(agent, c.transcript)
	if problems := caseDiff("", c.want, caseValue(whole)); len(problems) > 0 {
		return prefixed("read whole", problems)
	}
	compare := func(how string, got []byte) []string {
		if bytes.Equal(got, whole) {
			return nil
		}
		problems := caseDiff("", caseValue(whole), caseValue(got))
		if len(problems) == 0 {
			problems = []string{fmt.Sprintf("got %s, want %s", got, whole)}
		}
		return prefixed(how+", unlike read whole", problems)
	}
	for i := 1; i < len(c.transcript); i++ {
		how := fmt.Sprintf("split at byte %d (line %d)", i, 1+bytes.Count(c.transcript[:i], []byte("\n")))
		if problems := compare(how, c.read(agent, c.transcript[:i], c.transcript[i:])); problems != nil {
			return problems
		}
	}
	return compare("byte by byte", c.read(agent, slices.Collect(slices.Chunk(c.transcript, 1))...))
}

// read is the JSON of what the parser makes of the pieces.
func (c parserCase) read(agent string, pieces ...[]byte) []byte {
	got := map[string]any{}
	if c.want["agent"] != nil {
		r, gate := NewAgentReader("", NewAgent("sub", agent)), newGate()
		for _, piece := range pieces {
			r.file.feed(piece, func(line []byte) { r.line(line, &gate) })
		}
		got["agent"], got["gate"] = r.Agent, gate
	} else {
		r := NewReader("", agent)
		for _, piece := range pieces {
			r.file.feed(piece, r.line)
		}
		got["state"] = r.State
	}
	return caseJSON(got)
}

func caseJSON(v any) []byte {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return data
}

func caseValue(data []byte) any {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		panic(err)
	}
	return v
}

// oddValues calls try with each value inside v gone, and then with one of each
// kind in its place.
func oddValues(v any, try func()) {
	odd := []any{
		nil, true, "", "x", -1, 1.5, 1e300, json.Number("9223372036854775807"),
		[]any{}, []any{nil, 7, "x", map[string]any{}}, map[string]any{}, map[string]any{"x": 1, "type": 1},
	}
	switch v := v.(type) {
	case map[string]any:
		for key, value := range maps.Clone(v) {
			delete(v, key)
			try()
			for _, v[key] = range odd {
				try()
			}
			v[key] = value
			oddValues(value, try)
		}
	case []any:
		for i, value := range v {
			for _, v[i] = range odd {
				try()
			}
			v[i] = value
			oddValues(value, try)
		}
	}
}

func prefixed(how string, problems []string) []string {
	for i, problem := range problems {
		problems[i] = how + ": " + problem
	}
	return problems
}

// caseDiff compares decoded JSON by the rules in testdata/README.md.
func caseDiff(path string, want, got any) []string {
	differs := []string{fmt.Sprintf("%s: got %s, want %s", path, caseJSON(got), caseJSON(want))}
	if caseEmpty(want) {
		if caseEmpty(got) {
			return nil
		}
		return differs
	}
	var problems []string
	switch want := want.(type) {
	case map[string]any:
		object, ok := got.(map[string]any)
		if !ok && !caseEmpty(got) {
			return differs
		}
		for _, key := range slices.Sorted(maps.Keys(want)) {
			problems = append(problems, caseDiff(strings.TrimPrefix(path+"."+key, "."), want[key], object[key])...)
		}
	case []any:
		list, _ := got.([]any)
		if len(list) != len(want) {
			return differs
		}
		for i := range want {
			problems = append(problems, caseDiff(fmt.Sprintf("%s[%d]", path, i), want[i], list[i])...)
		}
	default:
		if want != got {
			return differs
		}
	}
	return problems
}

func caseEmpty(v any) bool {
	switch v := v.(type) {
	case map[string]any:
		return len(v) == 0
	case []any:
		return len(v) == 0
	}
	return v == nil || v == "" || v == 0.0 || v == false
}

func TestCaseDiff(t *testing.T) {
	for _, c := range []struct{ name, want, got, problems string }{
		{"equal", `{"a":1,"b":"x","c":true}`, `{"a":1,"b":"x","c":true}`, ""},
		{"other keys", `{"a":{"b":1}}`, `{"a":{"b":1,"c":2},"d":3}`, ""},
		{"empty and missing", `{"a":null,"b":{},"c":[],"d":"","e":0,"f":false}`, `{}`, ""},
		{"empty of another kind", `{"a":null,"b":{},"c":0}`, `{"a":0,"b":[],"c":false}`, ""},
		{"a key that is gone", `{"a":{"x":null}}`, `{"a":{"y":1}}`, ""},
		{"a key gone with its object", `{"a":{"x":null}}`, `{}`, ""},
		{"a key that isn't gone", `{"a":{"x":null}}`, `{"a":{"x":{"n":1}}}`, `a.x: got {"n":1}, want null`},
		{"an object that isn't empty", `{"a":{}}`, `{"a":{"x":1}}`, `a: got {"x":1}, want {}`},
		{"a missing value", `{"a":{"b":"x"}}`, `{}`, `a.b: got null, want "x"`},
		{"two values", `{"b":2,"a":1}`, `{"a":3,"b":4}`, "a: got 3, want 1\nb: got 4, want 2"},
		{"types", `{"a":1}`, `{"a":"1"}`, `a: got "1", want 1`},
		{"no object", `{"a":{"b":null}}`, `{"a":"x"}`, `a: got "x", want {"b":null}`},
		{"items", `{"a":[{"b":1},{"b":2}]}`, `{"a":[{"b":1,"c":1},{"b":3}]}`, "a[1].b: got 3, want 2"},
		{"a longer list", `{"a":[1]}`, `{"a":[1,2]}`, "a: got [1,2], want [1]"},
		{"a missing list", `{"a":[0]}`, `{}`, "a: got null, want [0]"},
	} {
		got := caseDiff("", caseValue([]byte(c.want)), caseValue([]byte(c.got)))
		equal(t, c.name, strings.Join(got, "\n"), c.problems)
	}
}

func TestCheckCase(t *testing.T) {
	reads := 0
	parser := stepParser{
		"prompt": func(s *State) { s.addPrompt("Gö") },
		"count":  func(s *State) { reads++; s.Title = fmt.Sprint(reads) },
	}
	useParser(t, parser)
	check := func(transcript, expected string) string {
		t.Helper()
		c, err := newCase("made up", []byte(transcript), []byte(expected))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(c.check("test"), "\n")
	}
	prompts := `{"at":"2026-12-02T10:00:01Z","do":"prompt","x":"ö"}` + "\n{broken\n"

	equal(t, "a state", check(prompts, `{"lua":"x","state":{"broken":1,"prompts":[{"text":"Gö"}]}}`), "")
	equal(t, "another state", check(prompts, `{"lua":"x","state":{"broken":2}}`),
		"read whole: state.broken: got 1, want 2")
	equal(t, "a subagent", check(prompts, `{"lua":"x","agent":{"start":1796205601},"gate":{"total":1}}`), "")
	equal(t, "another gate", check(prompts, `{"lua":"x","agent":{},"gate":{"total":2}}`),
		`read whole: agent: got {"id":"sub","last":1796205601,"parser":"test","start":1796205601}, want {}`+
			"\nread whole: gate.total: got 1, want 2")
	equal(t, "a split", check(`{"do":"count"}`+"\n", `{"lua":"x","state":{"title":"1"}}`),
		`split at byte 1 (line 1), unlike read whole: state.title: got "2", want "1"`)
}

func TestLoadCases(t *testing.T) {
	good := map[string]string{"a.jsonl": "{}\n", "a.json": `{"lua":"x","state":{"title":""}}`}
	for _, c := range []struct {
		name, file, text, problem string
	}{
		{"good", "a.jsonl", "{}\n{}\n", ""},
		{"empty values of another kind", "a.json", `{"lua":"x","state":{"todos":{},"tools":[],"title":0,"turn":{"ms":false}}}`, ""},
		{"no newline", "a.jsonl", "{}", "doesn't end with a newline"},
		{"a misspelled field", "a.json", `{"lua":"x","state":{"ttile":""}}`, `unknown field "ttile"`},
		{"a misspelled field after one", "a.json", `{"lua":"x","state":{"todos":{},"turn":{"mss":0}}}`, `unknown field "mss"`},
		{"no source", "a.json", `{"state":{}}`, `"lua" is missing`},
		{"nothing expected", "a.json", `{"lua":"x"}`, `either "state" or "agent"`},
		{"both", "a.json", `{"lua":"x","state":{},"agent":{}}`, `either "state" or "agent"`},
		{"a gate outside", "a.json", `{"lua":"x","state":{},"gate":{}}`, "it goes inside"},
		{"only a transcript", "b.jsonl", "{}\n", "b.json: no such file"},
		{"only a state", "b.json", `{}`, "b.json has no transcript"},
	} {
		folder := t.TempDir()
		files := maps.Clone(good)
		files[c.file] = c.text
		for name, text := range files {
			writeTranscript(t, filepath.Join(folder, name), text)
		}
		cases, err := loadCases(folder)
		if c.problem == "" {
			if err != nil || len(cases) != 1 || cases[0].name != "a" {
				t.Errorf("%s: got %v, %v", c.name, cases, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), c.problem) {
			t.Errorf("%s: got error %v, want %q", c.name, err, c.problem)
		}
	}
	if _, err := loadCases(t.TempDir()); err == nil {
		t.Error("an empty folder: got no error")
	}
}
