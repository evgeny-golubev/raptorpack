package setup

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

func jsonHook(event, command string) jsonEntry {
	return jsonEntry{Path: []string{"hooks", event}, Item: true, Value: map[string]any{"command": command}}
}

var (
	jsonStop  = jsonHook("Stop", "'/opt/r p' hook 2>&1 && true")
	jsonStart = jsonHook("SessionStart", "start")
	jsonNamed = jsonEntry{Path: []string{"raptorpack"}, Value: map[string]any{"Stop": []any{1}}}
)

const jsonOurs = `{"command":"'/opt/r p' hook 2>&1 && true"}`

func jsonMustAdd(t *testing.T, src string, e jsonEntry) (string, []jsonParent) {
	t.Helper()
	out, parents, err := jsonAdd([]byte(src), e)
	if err != nil {
		t.Fatalf("add to %q: %v", src, err)
	}
	return string(out), parents
}

func jsonMustRemove(t *testing.T, src string, e jsonEntry, parents []jsonParent, want string, wantFound bool) {
	t.Helper()
	out, found, err := jsonRemove([]byte(src), e, parents)
	if err != nil {
		t.Fatalf("remove from %q: %v", src, err)
	}
	if string(out) != want || found != wantFound {
		t.Errorf("remove from:\n%s\ngave %v:\n%q\nwant %v:\n%q", src, found, out, wantFound, want)
	}
}

func TestJSONAddAndRemove(t *testing.T) {
	testenv.Isolate(t)
	const command = `"command": "'/opt/r p' hook 2>&1 && true"`
	for _, tt := range []struct {
		name  string
		entry jsonEntry
		src   string
		want  string
	}{
		{"empty file", jsonStop, "",
			"{\n  \"hooks\": {\n    \"Stop\": [\n      {\n        " + command + "\n      }\n    ]\n  }\n}\n"},
		{"only whitespace", jsonNamed, " \r\n",
			"{\n  \"raptorpack\": {\n    \"Stop\": [\n      1\n    ]\n  }\n}\n"},
		{"empty object", jsonNamed, "{}",
			"{\n  \"raptorpack\": {\n    \"Stop\": [\n      1\n    ]\n  }\n}"},
		{"gap in an empty object", jsonNamed, "{\n\n}\n",
			"{\n  \"raptorpack\": {\n    \"Stop\": [\n      1\n    ]\n  }\n}\n"},
		{"another tool's entry", jsonStop,
			"{\n  \"hooks\": {\n    \"Stop\": [\n      {\"a\":  1.0}\n    ]\n  },\n  \"z\": \"\\u0026\"\n}\n",
			"{\n  \"hooks\": {\n    \"Stop\": [\n      {\"a\":  1.0},\n      {\n        " + command + "\n      }\n    ]\n  },\n  \"z\": \"\\u0026\"\n}\n"},
		{"another event", jsonStop,
			"{\n  \"hooks\": {\n    \"Other\": []\n  }\n}\n",
			"{\n  \"hooks\": {\n    \"Other\": [],\n    \"Stop\": [\n      {\n        " + command + "\n      }\n    ]\n  }\n}\n"},
		{"empty array that isn't ours", jsonStop,
			"{\n  \"hooks\": {\n    \"Stop\": [ ]\n  }\n}\n",
			"{\n  \"hooks\": {\n    \"Stop\": [\n      {\n        " + command + "\n      }\n    ]\n  }\n}\n"},
		{"three spaces", jsonStop,
			"{\n   \"hooks\": {}\n}",
			"{\n   \"hooks\": {\n      \"Stop\": [\n         {\n            " + command + "\n         }\n      ]\n   }\n}"},
		{"tabs", jsonStop,
			"{\n\t\"a\": 1\n}\n",
			"{\n\t\"a\": 1,\n\t\"hooks\": {\n\t\t\"Stop\": [\n\t\t\t{\n\t\t\t\t" + command + "\n\t\t\t}\n\t\t]\n\t}\n}\n"},
		{"uneven indentation", jsonNamed,
			"{\n \"a\": {\n     \"b\": 1\n },\n   \"c\": 2 }\n",
			"{\n \"a\": {\n     \"b\": 1\n },\n   \"c\": 2,\n   \"raptorpack\": {\n    \"Stop\": [\n     1\n    ]\n   } }\n"},
		{"CRLF", jsonNamed,
			"{\r\n  \"a\": 1\r\n}\r\n",
			"{\r\n  \"a\": 1,\r\n  \"raptorpack\": {\r\n    \"Stop\": [\r\n      1\r\n    ]\r\n  }\r\n}\r\n"},
		{"CRLF in the gap", jsonNamed, "{\r\n}\r\n",
			"{\r\n  \"raptorpack\": {\r\n    \"Stop\": [\r\n      1\r\n    ]\r\n  }\r\n}\r\n"},
		{"one line", jsonStop, `{"hooks":{"Stop":[{"a":1}]}}`, `{"hooks":{"Stop":[{"a":1},` + jsonOurs + `]}}`},
		{"one line, new parents", jsonStop, `{"a":1}`, `{"a":1,"hooks":{"Stop":[` + jsonOurs + `]}}`},
		{"brackets that share a line", jsonStop,
			"{\n  \"hooks\": {\"Stop\": [{\n    \"a\": 1\n  }]}\n}\n",
			"{\n  \"hooks\": {\"Stop\": [{\n    \"a\": 1\n  }, {\n    " + command + "\n  }]}\n}\n"},
		{"key with a dot", jsonEntry{Path: []string{"a.b", "c"}, Value: true}, `{"a":1}`, `{"a":1,"a.b":{"c":true}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, parents := jsonMustAdd(t, tt.src, tt.entry)
			if got != tt.want {
				t.Errorf("got:\n%q\nwant:\n%q", got, tt.want)
			}
			jsonMustRemove(t, got, tt.entry, parents, tt.src, true)

			// As read back from installed.json.
			var saved jsonEntry
			text, err := json.Marshal(tt.entry)
			if err == nil {
				err = json.Unmarshal(text, &saved)
			}
			if err != nil {
				t.Fatal(err)
			}
			jsonMustRemove(t, got, saved, parents, tt.src, true)
		})
	}
}

func TestJSONSharedParentsInAnyOrder(t *testing.T) {
	testenv.Isolate(t)
	for _, src := range []string{"", "{ }", "{\n  \"a\": 1\n}\n", "{\n  \"hooks\": {\n  }\n}\n", `{"hooks":{"Stop":[]}}`} {
		entries := []jsonEntry{jsonStart, jsonStop, jsonHook("Stop", "second")}
		for range entries {
			entries = append(entries[1:], entries[0])
			for _, order := range [][]int{{0, 1, 2}, {2, 1, 0}, {1, 2, 0}} {
				text := src
				var parents []jsonParent
				for _, e := range entries {
					var more []jsonParent
					text, more = jsonMustAdd(t, text, e)
					parents = append(parents, more...)
				}
				for _, i := range order {
					out, found, err := jsonRemove([]byte(text), entries[i], parents)
					if err != nil || !found {
						t.Fatalf("remove from %q: %v, %v", text, found, err)
					}
					text = string(out)
				}
				if text != src {
					t.Errorf("order %v gave %q, want %q", order, text, src)
				}
			}
		}
	}
}

func TestJSONEditsBetweenAddAndRemove(t *testing.T) {
	testenv.Isolate(t)
	const compact = `{"a":1,"hooks":{"Stop":[` + jsonOurs + `]}}`
	const others = `{"a":1,"hooks":{"Stop":[{"x":1},{"y":2}]}}`
	_, parents := jsonMustAdd(t, `{"a":1}`, jsonStop)
	_, foreign := jsonMustAdd(t, `{"hooks":{"Stop":[]}}`, jsonStop)

	for _, tt := range []struct {
		name      string
		parents   []jsonParent
		src, want string
		found     bool
	}{
		{"unrelated key", parents, strings.Replace(compact, `1,`, `2, "b": [ ],`, 1), `{"a":2, "b": [ ]}`, true},
		{"before ours", parents, strings.Replace(others, `{"y":2}`, `{"y":2},`+jsonOurs, 1), others, true},
		{"between", parents, strings.Replace(others, `{"y":2}`, jsonOurs+`,{"y":2}`, 1), others, true},
		{"after ours", parents, strings.Replace(others, `{"x":1}`, jsonOurs+`, {"x":1}`, 1), others, true},
		{"laid out again", parents, "{\n\t\"a\": 1,\n\t\"hooks\": {\n\t\t\"Stop\": [\n\t\t\t" +
			strings.Replace(jsonOurs, "&&", `\u0026\u0026`, 1) + "\n\t\t]\n\t}\n}\n", "{\n\t\"a\": 1\n}\n", true},
		{"other event added", parents, strings.Replace(compact, `]}}`, `],"Other":[]}}`, 1), `{"a":1,"hooks":{"Other":[]}}`, true},
		{"entry changed", parents, strings.Replace(compact, "true", "false", 1), strings.Replace(compact, "true", "false", 1), false},
		{"entry gone", parents, `{"a":1,"hooks":{"Stop":[]}}`, `{"a":1}`, false},
		{"event gone", parents, `{"a":1,"hooks":{}}`, `{"a":1}`, false},
		{"all gone", parents, `{"a":1}`, `{"a":1}`, false},
		{"parent of another type", parents, `{"hooks":[1]}`, `{"hooks":[1]}`, false},
		{"file emptied", parents, "", "", false},
		{"parents that aren't ours", foreign, `{"hooks":{"Stop":[` + jsonOurs + `]}}`, `{"hooks":{"Stop":[]}}`, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			jsonMustRemove(t, tt.src, jsonStop, tt.parents, tt.want, tt.found)
		})
	}

	named, parents := jsonMustAdd(t, "", jsonNamed)
	changed := strings.Replace(named, "1", "2", 1)
	jsonMustRemove(t, changed, jsonNamed, parents, changed, false)
}

func TestJSONRefusals(t *testing.T) {
	testenv.Isolate(t)
	for _, tt := range []struct {
		name  string
		entry jsonEntry
		src   string
		want  string
	}{
		{"root array", jsonStop, `[]`, "the file is an array, not an object"},
		{"root string", jsonStop, `"a"`, "the file is a string, not an object"},
		{"parent array", jsonStop, `{"hooks":[]}`, "hooks is an array, not an object"},
		{"parent null", jsonStop, `{"hooks":null}`, "hooks is null, not an object"},
		{"target object", jsonStop, `{"hooks":{"Stop":{}}}`, "hooks.Stop is an object, not an array"},
		{"key taken", jsonNamed, `{"raptorpack":1}`, "raptorpack is already set to something else"},
		{"duplicate key", jsonStop, "{\"a\":1,\n\"\\u0061\":2}", `line 2: the key "a" is there twice`},
		{"nested duplicate key", jsonStop, `{"b":[{"a":1,"a":1}]}`, `line 1: the key "a" is there twice`},
		{"comment", jsonStop, "{\n  // note\n  \"a\": 1\n}", "line 2 isn't plain JSON"},
		{"trailing comma", jsonStop, "{\n  \"a\": [1,]\n}", "line 2 isn't plain JSON"},
		{"text after the end", jsonStop, "{}\n{}", "line 2 isn't plain JSON"},
		{"cut off", jsonStop, `{"a":`, "line 1 isn't plain JSON"},
		{"value with a duplicate key", jsonEntry{Path: []string{"k"}, Value: jsonRaw(`{"a":1,"a":2}`)}, "{}", "twice"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out, _, err := jsonAdd([]byte(tt.src), tt.entry)
			if err == nil || !strings.Contains(err.Error(), tt.want) || out != nil {
				t.Errorf("got %q and error %v, want %q", out, err, tt.want)
			}
		})
	}
	for _, src := range []string{`{"a":1,"a":2}`, "{/**/}"} {
		if out, _, err := jsonRemove([]byte(src), jsonStop, nil); err == nil || out != nil {
			t.Errorf("remove from %s gave %q and no error", src, out)
		}
	}
}

type jsonRaw string

func (r jsonRaw) MarshalJSON() ([]byte, error) { return []byte(r), nil }

func TestJSONAddTwice(t *testing.T) {
	testenv.Isolate(t)
	for _, e := range []jsonEntry{jsonStop, jsonNamed} {
		once, _ := jsonMustAdd(t, "", e)
		if _, _, err := jsonAdd([]byte(once), e); !errors.Is(err, errJSONExists) {
			t.Errorf("the second add of %v gave %v", e.Path, err)
		}
	}
}

func TestJSONKeepsInput(t *testing.T) {
	testenv.Isolate(t)
	src := []byte(`{"a":12345678901234567890,"b":1e999}`)
	kept := slices.Clone(src)
	out, parents := jsonMustAdd(t, string(src), jsonStop)
	if _, _, err := jsonAdd(src, jsonStop); err != nil || !slices.Equal(src, kept) {
		t.Errorf("the input became %q, error %v", src, err)
	}
	jsonMustRemove(t, out, jsonStop, parents, string(src), true)
}
