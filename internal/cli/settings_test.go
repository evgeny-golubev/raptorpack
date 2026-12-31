package cli

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func settingsFile(t *testing.T) string {
	t.Helper()
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	return p.Settings()
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSettingsList(t *testing.T) {
	testenv.Isolate(t)
	code, stdout, stderr := runMain("settings", "list")
	want := `[{"key":"sidecar.auto_show","label":"Auto-show sidecar","kind":"bool","value":true},` +
		`{"key":"sidecar.width","label":"Width","kind":"int","value":30,"min":10,"max":90,"step":5,"unit":"%","note":"applies to new sidecars"},` +
		`{"key":"plugins.changes","label":"Changes tab","kind":"bool","value":false},` +
		`{"key":"plugins.tasks","label":"Tasks tab","kind":"bool","value":false},` +
		`{"key":"plugins.reminders","label":"Reminders tab","kind":"bool","value":false},` +
		`{"key":"plugins.prompts","label":"Prompts tab","kind":"bool","value":false},` +
		`{"key":"prompts.storage","label":"Prompts kept in","kind":"choice","value":"sqlite","choices":["sqlite","notes"]},` +
		`{"key":"dashboard.open","label":"Dashboard opens in","kind":"choice","value":"float","choices":["float","tab"]},` +
		`{"key":"pond.auto_show","label":"Pond auto-show","kind":"bool","value":true},` +
		`{"key":"resume.enabled","label":"Resume after a Rex restart","kind":"bool","value":true},` +
		`{"key":"resume.mode","label":"Resume programs","kind":"choice","value":"allow_full","choices":["allow_full","allow_name","any_full"]},` +
		`{"key":"autopilot.all","label":"Autopilot for all agents","kind":"bool","value":false,"note":"takes what Claude recommends, also a merge, push or delete"},` +
		`{"key":"autopilot.seconds","label":"Autopilot answers after","kind":"int","value":10,"min":3,"max":600,"step":5,"unit":"s"}]` + "\n"
	if code != 0 || stdout != want || stderr != "" {
		t.Errorf("list: %d, %q, %q", code, stdout, stderr)
	}
}

func TestSettingsSet(t *testing.T) {
	testenv.Isolate(t)
	path := settingsFile(t)
	before := "# mine\n[sidecar]\n# how wide\nwidth = 30 # columns\nauto_show = true\n"
	pluginWrite(t, path, before, 0o644)

	code, stdout, stderr := runMain("settings", "set", "sidecar.width", "35")
	want := `{"key":"sidecar.width","label":"Width","kind":"int","value":35,"min":10,"max":90,"step":5,"unit":"%","note":"applies to new sidecars"}` + "\n"
	if code != 0 || stdout != want || stderr != "" {
		t.Errorf("set width: %d, %q, %q", code, stdout, stderr)
	}
	if got := readFile(t, path); got != strings.Replace(before, "width = 30", "width = 35", 1) {
		t.Errorf("file is %q", got)
	}
	if code, stdout, _ := runMain("settings", "get", "sidecar.width"); code != 0 || stdout != `{"key":"sidecar.width","value":35}`+"\n" {
		t.Errorf("get width: %d, %q", code, stdout)
	}

	if code, _, stderr := runMain("settings", "set", "sidecar.auto_show", "off"); code != 0 || stderr != "" {
		t.Errorf("set auto_show: %d, %q", code, stderr)
	}
	if got := readFile(t, path); !strings.Contains(got, "auto_show = false\n") {
		t.Errorf("file is %q", got)
	}
	if code, stdout, _ := runMain("settings", "get", "sidecar.auto_show"); code != 0 || stdout != `{"key":"sidecar.auto_show","value":false}`+"\n" {
		t.Errorf("get auto_show: %d, %q", code, stdout)
	}
}

func TestSettingsSetChoice(t *testing.T) {
	testenv.Isolate(t)
	path := settingsFile(t)
	before := "# mine\n[sidecar]\nwidth = 30\n"
	pluginWrite(t, path, before, 0o644)

	code, stdout, stderr := runMain("settings", "set", "dashboard.open", "tab")
	want := `{"key":"dashboard.open","label":"Dashboard opens in","kind":"choice","value":"tab","choices":["float","tab"]}` + "\n"
	if code != 0 || stdout != want || stderr != "" {
		t.Errorf("set dashboard.open: %d, %q, %q", code, stdout, stderr)
	}
	if code, stdout, _ := runMain("settings", "get", "dashboard.open"); code != 0 || stdout != `{"key":"dashboard.open","value":"tab"}`+"\n" {
		t.Errorf("get dashboard.open: %d, %q", code, stdout)
	}
	if code, _, stderr := runMain("settings", "set", "resume.mode", "any_full"); code != 0 || stderr != "" {
		t.Errorf("set resume.mode: %d, %q", code, stderr)
	}
	if code, stdout, _ := runMain("settings", "get", "resume.mode"); code != 0 || stdout != `{"key":"resume.mode","value":"any_full"}`+"\n" {
		t.Errorf("get resume.mode: %d, %q", code, stdout)
	}
	got := readFile(t, path)
	for _, line := range []string{"open = \"tab\"\n", "mode = \"any_full\"\n"} {
		if !strings.Contains(got, line) || !strings.HasPrefix(got, before) {
			t.Errorf("file is %q, want %q in it", got, line)
		}
	}
	for _, args := range [][]string{{"resume.mode", "bogus"}, {"dashboard.open", "side"}} {
		code, stdout, stderr := runMain("settings", "set", args[0], args[1])
		if code != 2 || stdout != "" || !strings.Contains(stderr, args[0]) {
			t.Errorf("set %q: %d, %q, %q", args, code, stdout, stderr)
		}
	}
	if readFile(t, path) != got {
		t.Error("a refused value changed the file")
	}
}

func TestSettingsSetTab(t *testing.T) {
	testenv.Isolate(t)
	path := settingsFile(t)
	before := "# mine\n[sidecar]\n# how wide\nwidth = 30 # columns\n"
	pluginWrite(t, path, before, 0o644)

	code, stdout, stderr := runMain("settings", "set", "plugins.changes", "on")
	if want := `{"key":"plugins.changes","label":"Changes tab","kind":"bool","value":true}` + "\n"; code != 0 || stdout != want || stderr != "" {
		t.Errorf("on: %d, %q, %q", code, stdout, stderr)
	}
	on := readFile(t, path)
	if !strings.HasPrefix(on, "plugins = [\"changes\"]\n") || !strings.HasSuffix(on, before) {
		t.Errorf("file after on is %q", on)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runMain("settings", "set", "plugins.changes", "on"); code != 0 || stderr != "" {
		t.Errorf("second on: %d, %q", code, stderr)
	}
	again, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != on || !os.SameFile(info, again) {
		t.Errorf("a second on changed the file: %q", got)
	}
	if code, stdout, _ := runMain("settings", "get", "plugins.changes"); code != 0 || stdout != `{"key":"plugins.changes","value":true}`+"\n" {
		t.Errorf("get changes: %d, %q", code, stdout)
	}

	if code, _, stderr := runMain("settings", "set", "plugins.changes", "off"); code != 0 || stderr != "" {
		t.Errorf("off: %d, %q", code, stderr)
	}
	if got := readFile(t, path); strings.Contains(got, "\"changes\"") || !strings.Contains(got, before) {
		t.Errorf("file after off is %q", got)
	}
	if code, stdout, _ := runMain("settings", "get", "plugins.reminders"); code != 0 || stdout != `{"key":"plugins.reminders","value":false}`+"\n" {
		t.Errorf("get reminders: %d, %q", code, stdout)
	}
}

func TestSettingsRefusals(t *testing.T) {
	testenv.Isolate(t)
	path := settingsFile(t)
	before := "[sidecar]\nwidth = 30\n"
	pluginWrite(t, path, before, 0o644)
	for _, args := range [][]string{
		{"set", "sidecar.width", "95"},
		{"set", "nope", "1"},
		{"get", "nope"},
		{"set", "sidecar.width"},
		{"list", "more"},
		{"what"},
		nil,
	} {
		code, stdout, stderr := runMain(append([]string{"settings"}, args...)...)
		if code != 2 || stdout != "" || stderr == "" {
			t.Errorf("%q: %d, %q, %q", args, code, stdout, stderr)
		}
	}
	if got := readFile(t, path); got != before {
		t.Errorf("file is %q", got)
	}
	if _, _, stderr := runMain("settings", "set", "sidecar.width", "95"); !strings.Contains(stderr, "sidecar.width") {
		t.Errorf("stderr %q doesn't name the key", stderr)
	}
}

func TestSettingsBrokenFile(t *testing.T) {
	testenv.Isolate(t)
	pluginWrite(t, settingsFile(t), "[sidecar\n", 0o644)
	for _, args := range [][]string{{"list"}, {"get", "sidecar.width"}, {"set", "sidecar.width", "40"}} {
		if code, stdout, stderr := runMain(append([]string{"settings"}, args...)...); code != 1 || stdout != "" || !strings.Contains(stderr, "config.toml") {
			t.Errorf("%q: %d, %q, %q", args, code, stdout, stderr)
		}
	}
}

func TestSettingsTellsTheDaemon(t *testing.T) {
	testenv.Isolate(t)
	if code, _, stderr := runMain("settings", "set", "sidecar.width", "40"); code != 0 || stderr != "" {
		t.Errorf("without a daemon: %d, %q", code, stderr)
	}

	calls := make(chan wire.Message, 4)
	fakeDaemon(t, func(m wire.Message) wire.Message {
		calls <- m
		return wire.Message{}
	})
	if code, _, stderr := runMain("settings", "set", "sidecar.width", "45"); code != 0 || stderr != "" {
		t.Errorf("with a daemon: %d, %q", code, stderr)
	}
	if code, _, stderr := runMain("settings", "set", "plugins.tasks", "on"); code != 0 || stderr != "" {
		t.Errorf("a tab with a daemon: %d, %q", code, stderr)
	}
	if code, _, _ := runMain("settings", "list"); code != 0 {
		t.Errorf("list: %d", code)
	}
	// Not closed: a call that took longer than notifySettings waits can still come.
	for _, what := range []string{"width", "tab"} {
		select {
		case m := <-calls:
			if m.Method != wire.MethodSettingsChanged {
				t.Errorf("%s: the daemon got %q", what, m.Method)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s: the daemon got nothing", what)
		}
	}
	select {
	case m := <-calls:
		t.Errorf("the daemon also got %q", m.Method)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestSettingsOtherVersion(t *testing.T) {
	testenv.Isolate(t)
	oldVersion := version
	t.Cleanup(func() { version = oldVersion })
	fakeDaemon(t, func(m wire.Message) wire.Message {
		t.Errorf("called %s", m.Method)
		return wire.Message{}
	})
	version = "9.9.9"
	if code, _, stderr := runMain("settings", "set", "sidecar.width", "50"); code != 0 || stderr != "" {
		t.Errorf("a daemon of another version: %d, %q", code, stderr)
	}
	if code, stdout, _ := runMain("settings", "get", "sidecar.width"); code != 0 || stdout != `{"key":"sidecar.width","value":50}`+"\n" {
		t.Errorf("get: %d, %q", code, stdout)
	}
}

func TestSettingsOfAutopilot(t *testing.T) {
	testenv.Isolate(t)
	sidecarStub(t, func() { t.Error("started") })
	path := settingsFile(t)
	const before = "[sidecar]\nwidth = 30\n"
	pluginWrite(t, path, before, 0o644)
	set := []string{"settings", "set", "autopilot.all", "on"}
	unknown := "raptorpack settings: only the daemon can tell whether you or an agent runs this, so nothing was changed: "

	talkHere("", set...).want(t, "without a daemon", 1, unknown+wire.ErrNotRunning.Error()+"\n")
	talkHere("", "settings", "set", "autopilot.seconds", "20").want(t, "without a daemon", 1, unknown)
	talkHere("", "settings", "get", "autopilot.all").want(t, "a look without a daemon", 0, `"value":false`)

	s := newTalkStub(t, func(int, string) (any, *wire.Error, bool) {
		return nil, &wire.Error{Code: wire.CodeFailed, Message: "only the user"}, false
	})
	talkHere("", set...).want(t, "refused", 1, "raptorpack settings: only the user\n")
	s.want(t, "refused", wire.MethodAutopilotAllowed)
	s.set(func(int, string) (any, *wire.Error, bool) { return nil, nil, true })
	talkHere("", set...).want(t, "a lost answer", 1, unknown)
	s.want(t, "a lost answer", wire.MethodAutopilotAllowed)
	talkHere("", "settings", "set", "autopilot.seconds", "2").want(t, "a wrong value", 2, "from 3 to 600")
	s.want(t, "a wrong value")
	if got := readFile(t, path); got != before {
		t.Errorf("file is %q", got)
	}

	s.set(func(int, string) (any, *wire.Error, bool) { return nil, nil, false })
	talkHere("", set...).want(t, "allowed", 0, `"value":true`)
	if got := readFile(t, path); !strings.Contains(got, "all = true\n") {
		t.Errorf("file is %q", got)
	}
}
