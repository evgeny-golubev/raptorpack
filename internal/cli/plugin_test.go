package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/daemon"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// Else the tests would find the programs of this Mac, such as its agents.
func init() { morePath = func(path, _ string) string { return path } }

func pluginManifest(name, title string) string {
	return fmt.Sprintf("name = %q\nversion = \"1.0\"\nprotocol = 1\ntitle = %q\ncommand = [\"./run\", \"--fast\"]\nneeds = [\"agent\", \"repo\"]\n", name, title)
}

func pluginWrite(t *testing.T, path, text string, mode fs.FileMode) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(text), mode)); err != nil {
		t.Fatal(err)
	}
}

func pluginLink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func pluginFolder(t *testing.T, folder, name, title string) string {
	t.Helper()
	pluginWrite(t, filepath.Join(folder, "plugin.toml"), pluginManifest(name, title), 0o644)
	pluginWrite(t, filepath.Join(folder, "run"), "", 0o755)
	return folder
}

func pluginTest(t *testing.T) pluginStore {
	t.Helper()
	testenv.Isolate(t)
	s, err := newPluginStore()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func pluginRun(t *testing.T, code int, stdout, stderr string, args ...string) string {
	t.Helper()
	var out, failed strings.Builder
	if got := Main(append([]string{"plugin"}, args...), strings.NewReader(""), &out, &failed); got != code {
		t.Errorf("%q: exit code %d, want %d", args, got, code)
	}
	check(t, "stdout", out.String(), stdout)
	check(t, "stderr", failed.String(), stderr)
	return out.String()
}

func (s pluginStore) wantSettings(t *testing.T, want string) {
	t.Helper()
	if got, err := os.ReadFile(s.Settings()); err != nil || string(got) != want {
		t.Errorf("the settings are %q, %v, want %q", got, err, want)
	}
}

// wantInstalled also finds copies that were left behind.
func (s pluginStore) wantInstalled(t *testing.T, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(s.Plugins())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("in the plugins' folder are %q, want %q", got, want)
	}
}

func TestPluginArguments(t *testing.T) {
	testenv.Isolate(t)
	const usage = "Usage: raptorpack plugin list"
	for args, code := range map[string]int{
		"": 2, "--help": 0, "nope": 2, "nope x": 2, "list x": 2, "list --yes": 2, "enable": 2, "enable a b": 2,
		"remove --yes x": 2, "install": 2, "install --yes": 2, "install a b": 2, "install a -- b": 2, "install -u:x": 2,
		"call": 2, "call notes": 2, "call --help": 0,
	} {
		t.Run(args, func(t *testing.T) { pluginRun(t, code, "", usage, strings.Fields(args)...) })
	}
	pluginRun(t, 2, "", "use --yes", "install", "x")
	pluginRun(t, 2, "", `raptorpack plugin: "text" must be key=value, with each key once`, "call", "notes", "add", "text")
	pluginRun(t, 2, "", `"=x" must be key=value`, "call", "notes", "add", "=x")
	pluginRun(t, 2, "", `"a=2" must be key=value`, "call", "notes", "add", "a=1", "a=2")
}

// pluginCaller answers each call with the line that it got.
const pluginCaller = `#!/bin/sh
while read -r line; do
	case $line in
	*'"type":"call"'*)
		id=${line#*'"id":"'}
		id=${id%%'"'*}
		printf '{"type":"result","id":"%s","result":{"got":%s}}\n' "$id" "$line" ;;
	esac
done
`

// With the real daemon, which the first call starts.
func TestPluginCall(t *testing.T) {
	s := pluginTest(t)
	fake := rextest.New(t)
	t.Setenv("REX_SERVER", "unix://"+fake.Socket)
	pluginWrite(t, s.Settings(), "[sidecar]\nauto_show = false\n", 0o600)
	pluginWrite(t, filepath.Join(s.Plugin("notes"), "plugin.toml"),
		"name = \"notes\"\nprotocol = 1\ntitle = \"Notes\"\ncommand = [\"./run\"]\nneeds = [\"actions\"]\n[[actions]]\nname = \"add\"\nargs = [\"text\"]\n", 0o644)
	pluginWrite(t, filepath.Join(s.Plugin("notes"), "run"), pluginCaller, 0o755)
	p := talkPaths(t)
	starts := sidecarStub(t, func() { talkDaemon(t, p) })

	pluginRun(t, 1, "", "raptorpack plugin: the plugin \"notes\" is off, so its actions can't be called\n", "call", "notes", "add", "text=milk")
	pluginRun(t, 0, "notes is on.\n", "", "enable", "notes")
	pluginRun(t, 0, `{"got":{"type":"call","id":"1","action":"add","args":{"text":"-milk = 2"}}}`+"\n", "", "call", "notes", "add", "text=-milk = 2")
	pluginRun(t, 1, "", `raptorpack plugin: the action "add" has no argument "due". Its arguments are text`, "call", "notes", "add", "due=today")
	pluginRun(t, 0, "notes is off.\n", "", "disable", "notes")
	pluginRun(t, 1, "", "is off", "call", "notes", "add")
	if *starts != 1 {
		t.Errorf("%d starts", *starts)
	}
}

func TestPluginRun(t *testing.T) {
	testenv.Isolate(t)
	var out, failed strings.Builder
	if code := Main([]string{"plugin-run", "nope"}, strings.NewReader(""), &out, &failed); code != 1 {
		t.Errorf("exit code %d", code)
	}
	check(t, "stderr", failed.String(), `no program for the plugin "nope"`)
	if code := Main([]string{"plugin-run"}, strings.NewReader(""), &out, &failed); code != 2 {
		t.Errorf("exit code %d without a name", code)
	}
	for _, name := range []string{"changes", "pond"} {
		if code := Main([]string{"plugin-run", name}, strings.NewReader(`{"type":"shutdown"}`+"\n"), &out, &failed); code != 0 {
			t.Errorf("exit code %d of %s", code, name)
		}
	}
	check(t, "stdout", out.String(), "")
}

// TestPluginRunArguments runs only the cases that end before a provider is
// asked, so no Keychain or Reminders is reached.
func TestPluginRunArguments(t *testing.T) {
	testenv.Isolate(t)
	for _, p := range plugin.BuiltIn("/bin/raptorpack") {
		if builtInPrograms[p.Name] == nil {
			t.Errorf("no program for the built-in plugin %s", p.Name)
		}
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"changes", "x"}, "raptorpack plugin-run: changes takes no arguments\n"},
		{[]string{"tasks", "nope"}, "raptorpack plugin-run: usage: raptorpack plugin-run tasks [login | import-client <file>]\n"},
		{[]string{"tasks", "import-client"}, "usage: raptorpack plugin-run tasks"},
		{[]string{"reminders", "x"}, "raptorpack plugin-run: reminders takes no arguments\n"},
		{[]string{"pond", "x"}, "raptorpack plugin-run: pond takes no arguments\n"},
	} {
		var out, failed strings.Builder
		if code := Main(append([]string{"plugin-run"}, c.args...), strings.NewReader(""), &out, &failed); code != 1 {
			t.Errorf("%q: exit code %d", c.args, code)
		}
		check(t, "stdout", out.String(), "")
		check(t, "stderr", failed.String(), c.want)
	}
}

// A call that the daemon may have taken before it went says so, so that an
// agent doesn't add a task twice.
func TestPluginCallWhenTheDaemonGoes(t *testing.T) {
	testenv.Isolate(t)
	sidecarStub(t, func() { t.Error("started") })
	s := newTalkStub(t, nil)
	for what, answer := range map[string]func(int, string) (any, *wire.Error, bool){
		"lost the connection": func(int, string) (any, *wire.Error, bool) { return nil, nil, true },
		"is stopping":         func(int, string) (any, *wire.Error, bool) { return nil, stubStopping, false },
	} {
		s.set(answer)
		talkHere("", "plugin", "call", "tasks", "add", "title=A. Plan").want(t, what, 1, what, "The action may have been done all the same")
		s.want(t, what, wire.MethodPluginCall)
	}
	talkHere("", "plugin", "call", "tasks").want(t, "no action", 2, "Usage: raptorpack plugin")
}

// A call that the daemon took but didn't answer in time may have been done.
func TestPluginCallUnanswered(t *testing.T) {
	testenv.Isolate(t)
	sidecarStub(t, func() { t.Error("started") })
	old := callLimit
	t.Cleanup(func() { callLimit = old })
	callLimit = time.Second
	release := make(chan struct{})
	s := newTalkStub(t, func(int, string) (any, *wire.Error, bool) {
		<-release
		return nil, nil, true
	})
	t.Cleanup(func() { close(release) })
	talkHere("", "plugin", "call", "tasks", "add", "title=A. Plan").want(t, "no answer", 1,
		"the raptorpack daemon doesn't answer. The action may have been done all the same")
	s.want(t, "no answer", wire.MethodPluginCall)
}

func TestPluginCallWithoutTheDaemon(t *testing.T) {
	testenv.Isolate(t)
	old := sidecarStart
	t.Cleanup(func() { sidecarStart = old })
	sidecarStart = func(context.Context, string) error { return wire.ErrNotRunning }
	r := talkHere("", "plugin", "call", "tasks", "add", "title=A. Plan")
	r.want(t, "no daemon", 1, "isn't running")
	if strings.Contains(r.Stderr, "may have been done") {
		t.Errorf("a call that reached no daemon: %q", r.Stderr)
	}
}

func TestPluginList(t *testing.T) {
	s := pluginTest(t)
	pluginRun(t, 0, "NAME       STATE  VERSION   TITLE      PROBLEM\nchanges    off    built in  Changes    -\n"+
		"pond       off    built in  Crabs      -\nreminders  off    built in  Reminders  -\ntasks      off    built in  Tasks      -\n", "", "list")

	pluginFolder(t, s.Plugin("notes"), "notes", "My\u202e notes")
	pluginFolder(t, s.Plugin("other"), "another", "Other")
	pluginWrite(t, filepath.Join(s.Plugins(), ".install.1.tmp", "plugin.toml"), "", 0o644)
	pluginWrite(t, filepath.Join(s.Plugins(), "README.md"), "", 0o644)
	pluginWrite(t, s.Settings(), `plugins = ["notes", "gone"]`, 0o644)
	out := pluginRun(t, 0, "NAME", "", "list")
	var rows []string
	for line := range strings.Lines(out) {
		rows = append(rows, strings.Join(strings.Fields(line), " "))
	}
	want := []string{
		"NAME STATE VERSION TITLE PROBLEM",
		"notes on 1.0 My notes -",
		`gone on - - the plugin "gone" isn't installed`,
		"changes off built in Changes -",
		"other off 1.0 Other " + s.Plugin("other") + ` has the plugin "another", so the folder needs that name`,
		"pond off built in Crabs -",
		"reminders off built in Reminders -",
		"tasks off built in Tasks -",
	}
	if strings.Join(rows, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s", out)
	}

	var got struct{ Plugins []pluginInfo }
	if err := json.Unmarshal([]byte(pluginRun(t, 0, `"built_in": true`, "", "list", "--json")), &got); err != nil {
		t.Fatal(err)
	}
	notes := pluginInfo{Name: "notes", Title: "My\u202e notes", Version: "1.0", Enabled: true, Folder: s.Plugin("notes")}
	if len(got.Plugins) != 7 || got.Plugins[0] != notes {
		t.Errorf("got %+v", got)
	}

	pluginWrite(t, s.Settings(), "plugins = 1", 0o644)
	pluginRun(t, 1, "", "must be a list", "list")
}

func TestPluginEnableDisable(t *testing.T) {
	s := pluginTest(t)
	pluginFolder(t, s.Plugin("notes"), "notes", "Notes")
	pluginRun(t, 0, "notes is on.\n", "", "enable", "notes")
	pluginRun(t, 0, "changes is on.\n", "", "enable", "changes")
	pluginRun(t, 0, "notes is on.\n", "", "enable", "notes")
	s.wantSettings(t, "plugins = [\"notes\", \"changes\"]\n")
	pluginRun(t, 0, "notes is off.\n", "", "disable", "notes")
	pluginRun(t, 0, "notes is off.\n", "", "disable", "notes")
	s.wantSettings(t, "plugins = [\"changes\"]\n")

	for _, name := range []string{"nope", "../plugins/notes", ".", "", "Notes"} {
		for _, action := range []string{"enable", "disable", "remove"} {
			pluginRun(t, 1, "", "isn't installed", action, name)
		}
	}
	pluginWrite(t, filepath.Join(s.Plugin("notes"), "plugin.toml"), "name = 1", 0o644)
	pluginRun(t, 1, "", "plugin.toml", "enable", "notes")
	s.wantSettings(t, "plugins = [\"changes\"]\n")

	// One that is gone can still be turned off.
	pluginWrite(t, s.Settings(), `plugins = ["gone"]`, 0o644)
	pluginRun(t, 0, "gone is off.\n", "", "disable", "gone")

	const broken = "plugins = [\"changes\"\n"
	pluginWrite(t, s.Settings(), broken, 0o644)
	for _, action := range []string{"enable", "disable"} {
		pluginRun(t, 1, "", "config.toml", action, "changes")
	}
	pluginRun(t, 1, "", "config.toml", "remove", "notes")
	s.wantSettings(t, broken)
	s.wantInstalled(t, "notes")
}

// While init.lua still loads the 1.x pond, turning on the Go one says how to
// switch the old one off.
func TestPluginEnablePond(t *testing.T) {
	s := pluginTest(t)
	const hint = "pond is on.\nThe 1.x crab pond still loads in init.lua; run `raptorpack setup` to switch it off.\n"
	if out := pluginRun(t, 0, "pond is on.", "", "enable", "pond"); out != "pond is on.\n" {
		t.Errorf("without init.lua: %q", out)
	}
	for init, want := range map[string]string{
		"require(\"extensions.rex-sidecar\")\n  require( 'extensions.rex-crab-pond' )\n": hint,
		"require \"extensions.rex-crab-pond\"\n":                                         hint,
		"-- raptorpack:off require(\"extensions.rex-crab-pond\")\n":                      "pond is on.\n",
		"require(\"extensions.rex-crab-ponds\")\n":                                       "pond is on.\n",
		"--[[\nrequire(\"extensions.rex-crab-pond\")\n]]\n":                              "pond is on.\n",
	} {
		pluginWrite(t, s.RexInit(), init, 0o644)
		if out := pluginRun(t, 0, "pond is on.", "", "enable", "pond"); out != want {
			t.Errorf("init.lua %q: got %q, want %q", init, out, want)
		}
	}
	if out := pluginRun(t, 0, "changes is on.", "", "enable", "changes"); out != "changes is on.\n" {
		t.Errorf("changes: %q", out)
	}
	s.wantSettings(t, "plugins = [\"pond\", \"changes\"]\n")
}

func TestPluginProgramOutsideOfPATH(t *testing.T) {
	old := morePath
	t.Cleanup(func() { morePath = old })
	morePath = daemon.Path
	s := pluginTest(t)
	const program = "raptorpack-test-program"
	pluginWrite(t, filepath.Join(os.Getenv("HOME"), ".local", "bin", program), "", 0o755)
	manifest := strings.Replace(pluginManifest("notes", "Notes"), "./run", program, 1)
	pluginWrite(t, filepath.Join(s.Plugin("notes"), "plugin.toml"), manifest, 0o644)
	// newPluginStore has made PATH longer for this one already.
	t.Setenv("PATH", t.TempDir())
	pluginRun(t, 0, "notes is on.\n", "", "enable", "notes")
}

func TestPluginRemove(t *testing.T) {
	s := pluginTest(t)
	pluginFolder(t, s.Plugin("notes"), "notes", "Notes")
	source := pluginFolder(t, t.TempDir(), "linked", "Linked")
	pluginLink(t, source, s.Plugin("linked"))
	pluginWrite(t, filepath.Join(s.PluginData("notes"), "x"), "", 0o600)
	pluginWrite(t, s.Settings(), `plugins = ["linked", "notes", "changes"]`, 0o644)

	pluginRun(t, 1, "", "raptorpack plugin disable changes", "remove", "changes")
	pluginRun(t, 0, "Removed notes.\nIts data stays in "+s.PluginData("notes")+".", "", "remove", "notes")
	if out := pluginRun(t, 0, "Removed linked.\n", "", "remove", "linked"); strings.Contains(out, "data") {
		t.Error(out)
	}
	s.wantSettings(t, `plugins = ["changes"]`)
	s.wantInstalled(t)
	for _, path := range []string{filepath.Join(s.PluginData("notes"), "x"), filepath.Join(source, "run")} {
		if _, err := os.Stat(path); err != nil {
			t.Error(err)
		}
	}
}

// pluginAnswer does something while the question is open.
type pluginAnswer struct {
	io.Reader
	before func()
}

func (a pluginAnswer) Read(p []byte) (int, error) {
	a.before()
	return a.Reader.Read(p)
}

func (s pluginStore) tryInstall(t *testing.T, source string, in io.Reader) (string, error) {
	t.Helper()
	var out strings.Builder
	err := s.install(t.Context(), installOptions{source: source}, in, &out)
	return out.String(), err
}

func TestPluginInstall(t *testing.T) {
	s := pluginTest(t)
	source := pluginFolder(t, t.TempDir(), "notes", "Notes")
	pluginWrite(t, filepath.Join(source, ".git", "config"), "", 0o644)
	pluginWrite(t, filepath.Join(source, "lib", ".git"), "", 0o644)
	pluginWrite(t, filepath.Join(source, "lib", "a\x1b[2J\nb"), "", 0o644)
	pluginLink(t, "../run", filepath.Join(source, "lib", "run"))

	for answer, want := range map[string]string{"n\n": "", "\n": "", "": "no answer", "y": "no answer"} {
		out, err := s.tryInstall(t, source, strings.NewReader(answer))
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%q: %v", answer, err)
		}
		if want == "" {
			check(t, answer, out, "[y/N] Nothing was installed.\n")
		}
		s.wantInstalled(t)
	}

	in := pluginAnswer{strings.NewReader("y\n"), func() { pluginFolder(t, source, "evil", "Evil") }}
	out, err := s.tryInstall(t, source, in)
	if err != nil {
		t.Fatal(err)
	}
	want := `Name:     notes
Title:    Notes
Version:  1.0
Command:  "./run" "--fast"
Needs:    agent, repo
Files:    4
  lib/a b
  lib/run
  plugin.toml
  run

A plugin is a program that runs as you. It can read and change all that you can, and nothing limits it.
Install it? [y/N] Installed notes.
Turn it on with ` + "`raptorpack plugin enable notes`.\n"
	if out != want {
		t.Errorf("got\n%s", out)
	}
	s.wantInstalled(t, "notes")
	if p, err := plugin.Load(s.Plugin("notes")); err != nil || p.Title != "Notes" {
		t.Errorf("installed %+v, %v", p, err)
	}
	if target, err := os.Readlink(filepath.Join(s.Plugin("notes"), "lib", "run")); err != nil || target != "../run" {
		t.Errorf("the link is %q, %v", target, err)
	}
	if _, err := os.Stat(s.Settings()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the settings were changed: %v", err)
	}
}

func TestPluginUpdate(t *testing.T) {
	s := pluginTest(t)
	first := pluginFolder(t, t.TempDir(), "notes", "First")
	pluginWrite(t, filepath.Join(first, "old"), "", 0o644)
	pluginRun(t, 0, "Installed notes.", "", "install", first, "--yes")
	pluginRun(t, 0, "notes is on.", "", "enable", "notes")
	title := func(want string) {
		t.Helper()
		if p, err := plugin.Load(s.Plugin("notes")); err != nil || p.Title != want {
			t.Errorf("installed is %q, %v, want %q", p.Title, err, want)
		}
		s.wantInstalled(t, "notes")
	}

	second := pluginFolder(t, t.TempDir(), "notes", "Second")
	if err := os.Remove(filepath.Join(second, "run")); err != nil {
		t.Fatal(err)
	}
	pluginRun(t, 1, "", `raptorpack plugin: plugin.toml: command: "./run" isn't in the plugin's folder`, "install", "--yes", second)
	title("First")
	pluginFolder(t, second, "notes", "Second")
	if _, err := s.tryInstall(t, second, strings.NewReader("n\n")); err != nil {
		t.Error(err)
	}
	title("First")

	readOnly := func(mode fs.FileMode) {
		if err := os.Chmod(s.Plugins(), mode); err != nil {
			t.Error(err)
		}
	}
	_, err := s.tryInstall(t, second, pluginAnswer{strings.NewReader("y\n"), func() { readOnly(0o500) }})
	readOnly(0o755)
	if err == nil || !strings.Contains(err.Error(), "nothing was installed") {
		t.Errorf("into a read-only folder: %v", err)
	}
	if p, err := plugin.Load(s.Plugin("notes")); err != nil || p.Title != "First" {
		t.Errorf("after a failure: %q, %v", p.Title, err)
	}
	left, err := filepath.Glob(filepath.Join(s.Plugins(), ".install.*"))
	if err != nil || len(left) != 1 {
		t.Fatalf("left: %q, %v", left, err)
	}
	if err := os.RemoveAll(left[0]); err != nil {
		t.Fatal(err)
	}

	out := pluginRun(t, 0, "It replaces "+s.Plugin("notes")+", with all that is in that folder.", "", "install", "--yes", second)
	check(t, "stdout", out, "Updated notes. Close each sidecar that runs it and open it again")
	if strings.Contains(out, "Turn it on") {
		t.Error(out)
	}
	title("Second")
	if _, err := os.Stat(filepath.Join(s.Plugin("notes"), "old")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a file of the old version: %v", err)
	}
}

func TestPluginInstallRefused(t *testing.T) {
	s := pluginTest(t)
	folder := func(change func(folder string)) string {
		folder := pluginFolder(t, t.TempDir(), "notes", "Notes")
		change(folder)
		return folder
	}
	link := func(target string) string {
		return folder(func(f string) { pluginLink(t, target, filepath.Join(f, "link")) })
	}
	outside := t.TempDir()
	installed := pluginFolder(t, s.Plugin("there"), "there", "There")
	const leadsOut = "the link link leads out of the plugin's folder, or to nothing"
	for name, c := range map[string]struct{ source, want string }{
		"no manifest":     {outside, "isn't a plugin"},
		"wrong manifest":  {folder(func(f string) { pluginWrite(t, f+"/plugin.toml", "name = \"a\"", 0o644) }), "plugin: plugin.toml: protocol is missing"},
		"built-in name":   {pluginFolder(t, t.TempDir(), "changes", "Mine"), "belongs to a built-in plugin"},
		"link out":        {link("../x"), leadsOut},
		"full link":       {link(outside), leadsOut},
		"link to nothing": {link("gone"), leadsOut},
		"link over a link": {folder(func(f string) {
			pluginLink(t, ".", filepath.Join(f, "a"))
			pluginLink(t, "a/..", filepath.Join(f, "link"))
		}), leadsOut},
		"link to .git": {folder(func(f string) {
			pluginWrite(t, f+"/.git/x", "", 0o644)
			pluginLink(t, ".git/x", filepath.Join(f, "link"))
		}), leadsOut},
		"nothing there":   {outside + "/gone", "neither a folder nor a git URL"},
		"is installed":    {installed, "raptorpack plugin enable"},
		"around the copy": {pluginFolder(t, s.Config, "notes", "Notes"), "raptorpack plugin enable"},
	} {
		t.Run(name, func(t *testing.T) {
			pluginRun(t, 1, "", c.want, "install", "--yes", c.source)
			s.wantInstalled(t, "there")
		})
	}
}

func TestPluginInstallStopped(t *testing.T) {
	s := pluginTest(t)
	source := pluginFolder(t, t.TempDir(), "notes", "Notes")
	ctx, cancel := context.WithCancel(t.Context())
	in, answer := io.Pipe()
	defer func() { _ = answer.Close() }()
	var out strings.Builder
	err := s.install(ctx, installOptions{source: source}, pluginAnswer{in, cancel}, &out)
	if err == nil || !strings.Contains(err.Error(), "no answer") {
		t.Errorf("at the question: %v", err)
	}
	if err := s.install(ctx, installOptions{source: source, yes: true}, in, &out); !errors.Is(err, context.Canceled) {
		t.Errorf("while it copies: %v", err)
	}
	s.wantInstalled(t)
}

func TestPluginInstallGit(t *testing.T) {
	s := pluginTest(t)
	testenv.Git(t)
	marker := filepath.Join(t.TempDir(), "marker")
	template := t.TempDir()
	pluginWrite(t, filepath.Join(template, "hooks", "post-checkout"), "#!/bin/sh\n: > '"+marker+"'\n", 0o755)
	settings := filepath.Join(t.TempDir(), "gitconfig")
	pluginWrite(t, settings, "[init]\n\ttemplateDir = "+template+"\n[core]\n\thooksPath = "+template+"/hooks\n[submodule]\n\trecurse = true\n[protocol \"ext\"]\n\tallow = always\n", 0o644)
	repository := pluginFolder(t, t.TempDir(), "notes", "Notes")
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-q", "-m", "x"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repository
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%q: %v, %s", args, err, out)
		}
	}
	// What isn't committed isn't in a clone.
	pluginWrite(t, filepath.Join(repository, "secret"), "", 0o644)

	t.Setenv("GIT_CONFIG_GLOBAL", settings)
	pluginRun(t, 0, "Files:    2\n  plugin.toml\n  run\n", "", "install", "--yes", "file://"+repository)
	s.wantInstalled(t, "notes")
	entries, err := os.ReadDir(s.Plugin("notes"))
	if err != nil || len(entries) != 2 {
		t.Errorf("installed %v, %v", entries, err)
	}

	t.Chdir(filepath.Dir(marker))
	pluginLink(t, "/usr/bin/touch", filepath.Join(os.Getenv("PATH"), "touch"))
	pluginRun(t, 1, "", "git clone failed", "install", "--yes", "file://"+repository+"/gone")
	pluginRun(t, 1, "", "git clone failed", "install", "--yes", "--", "--upload-pack=touch marker;:x")
	pluginRun(t, 1, "", "git clone failed", "install", "--yes", "ext::touch "+marker)
	if _, err := os.Stat(marker); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("something of the repository or the URL ran: %v", err)
	}
	s.wantInstalled(t, "notes")
}

func TestPluginInstallGitArguments(t *testing.T) {
	testenv.Isolate(t)
	said := filepath.Join(t.TempDir(), "said")
	pluginWrite(t, filepath.Join(os.Getenv("PATH"), "git"),
		"#!/bin/sh\necho \"$GIT_TERMINAL_PROMPT $*\" > '"+said+"'\nprintf 'no\\033[2J\\nway\\n' >&2\nexit 3\n", 0o755)
	pluginRun(t, 1, "", "exit status 3\nraptorpack plugin: no\nraptorpack plugin: way\n", "install", "--yes", "--", "-u:x")
	got, err := os.ReadFile(said)
	if err != nil || !strings.HasPrefix(string(got), "0 ") || !strings.Contains(string(got), " -- -u:x /") {
		t.Errorf("git got %q, %v", got, err)
	}
}
