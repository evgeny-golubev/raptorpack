package setup

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The Lua stubs that replace 1.x show the commands that setup shows, and
// stopV1Watchers stops only the sidecar and rex-flow watchers that 1.x starts,
// and the sh loops around them.
func TestStopV1Watchers(t *testing.T) {
	for _, file := range []string{"rex-sidecar/init.lua", "rex-flow/init.lua", "rex-hub/init.lua", "rex-sidecar/panel.lua", "tools/stubs-test.lua"} {
		data, err := os.ReadFile(filepath.Join("..", "..", file))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), stopV1Watchers) {
			t.Errorf("%s doesn't have stopV1Watchers", file)
		}
	}
	for _, file := range []string{"rex-crab-pond/init.lua", "rex-crab-pond/pond.lua", "tools/stubs-test.lua"} {
		data, err := os.ReadFile(filepath.Join("..", "..", file))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), stopV1Pond) {
			t.Errorf("%s doesn't have stopV1Pond", file)
		}
	}

	pattern, ok := strings.CutPrefix(stopV1Watchers, "pkill -f '")
	pattern, ok2 := strings.CutSuffix(pattern, "'")
	if !ok || !ok2 || strings.Contains(pattern, "'") {
		t.Fatalf("stopV1Watchers isn't pkill -f '<pattern>': %s", stopV1Watchers)
	}
	// pkill reads an extended regexp, which RE2 reads the same way here.
	re := regexp.MustCompile(pattern)

	// As ps shows them, from rex.exec.start in the init.lua of v1.10.0.
	const rex = "/Users/me/Library/Application Support/com.superlogical.rex/RexServer/Versions/Current/Rex Server.app/Contents/MacOS/rex"
	commands := func(extension, log string) []string {
		process := rex + " --autostart=false do --all /Users/me/.config/rex/extensions/" + extension + "/watcher.lua"
		loop := `/bin/sh -c mkdir -p ~/.config/rex/state; for i in 1 2 3 4 5 6 7 8 9 10; do "$@" && break; sleep 1; done 2>>~/.config/rex/state/` +
			log + ".log sh " + process
		return []string{process, loop}
	}
	for _, c := range []struct {
		extension, log string
		stopped        bool
	}{
		{"rex-sidecar", "rex-sidecar", true},
		{"rex-flow", "rex-flow", true},
		{"rex-resume", "sessions", false},
		{"rex-crab-pond", "rex-crab-pond", false},
	} {
		for _, command := range commands(c.extension, c.log) {
			if re.MatchString(command) != c.stopped {
				t.Errorf("stopped %v, want %v: %s", !c.stopped, c.stopped, command)
			}
		}
	}
	if daemon := "/opt/homebrew/bin/raptorpack daemon"; re.MatchString(daemon) {
		t.Errorf("stopped: %s", daemon)
	}
}
