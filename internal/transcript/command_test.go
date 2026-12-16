package transcript

import (
	"slices"
	"strings"
	"testing"
)

func TestCommandLine(t *testing.T) {
	checkText(t, "commandLine", commandLine, []textCase{
		{"cd '/a/My App' && git diff", "git diff"},
		{"cd '/a'/sub && git show HEAD:x", "git show HEAD:x"},
		{"cd /a; ls", "cd /a; ls"},
		{"cd /a &&", "cd /a &&"},
		{"\n  go \t vet\v./...\nls", "go vet ./..."},
		{"", ""},
	})
}

func TestDisplayCommand(t *testing.T) {
	t.Setenv("HOME", "/Users/me")
	for _, c := range []struct{ cmd, root, want string }{
		{"d=~/out/2026; python3 run.py", "", "python3 run.py"},
		{"a=1; b=$(date); ls", "", "ls"},
		{"a=1;", "", "a=1;"},
		{"rm -rf '/src/app/.tmp'", "/src/app", "rm -rf '.tmp'"},
		{"cp /Users/me/a /Users/me", "", "cp ~/a ~"},
		{"ls /Users/me2 /Users/me.old; ls '/Users/me'", "", "ls /Users/me2 /Users/me.old; ls '~'"},
		// No part of a quoted value is left without its name.
		{`TOKEN="one;two" ; ./run`, "", "./run"},
		{`TOKEN="one;t\"wo"; ./run`, "", "./run"},
		{`TOKEN='one;two'; ./run`, "", "./run"},
		{"TOKEN=\"one;\ntwo\"; ./run", "", `TOKEN="one;`},
	} {
		if got := displayCommand(c.cmd, c.root); got != c.want {
			t.Errorf("%q: got %q, want %q", c.cmd, got, c.want)
		}
	}
}

func TestMask(t *testing.T) {
	long := strings.Repeat("aB3_", 8)
	checkText(t, "Mask", Mask, []textCase{
		// From the Lua tests.
		{"TOKEN=abc123 run --password hunter2 ok", "TOKEN=••• run --password ••• ok"},
		{"git push origin main", "git push origin main"},
		{"curl -H 'Authorization: Bearer abc' x", "curl -H 'Authorization: Bearer ••• x"},
		{"TOKEN=abc ./batch.sh all", "TOKEN=••• ./batch.sh all"},
		{"Explain TOKEN=abc123", "Explain TOKEN=•••"},
		{"Done: all good TOKEN=abc123", "Done: all good TOKEN=•••"},

		// Names and separators.
		{"--api-key=abc AWS_SECRET_ACCESS_KEY=a=b= my.auth:x", "--api-key=••• AWS_SECRET_ACCESS_KEY=••• my.auth:•••"},
		{"Cookie:a=1;b=2 x", "Cookie:••• x"},
		{"curl -u me:pw -U me:pw x", "curl -u ••• -U ••• x"},
		{"TOKEN= ls", "TOKEN= ls"},
		{"--password", "--password"},
		{"--token --password x y", "--token ••• x y"},
		{"NAME=abc --name abc", "NAME=abc --name abc"},

		// Long runs of key-like characters.
		{"echo " + long + " x", "echo ••• x"},
		{"echo '" + long + "'; x", "echo ••• x"},
		{"echo " + long[1:], "echo " + long[1:]},
		{"cat /a/" + long, "cat /a/" + long},

		// A quoted value is hidden up to its closing quote.
		{`TOKEN="one two" run`, "TOKEN=••• run"},
		{`TOKEN='one two'; run`, "TOKEN=••• run"},
		{`--password "one two  three" run`, "--password ••• run"},
		{`PASSWORD="one \" two" run`, "PASSWORD=••• run"},
		{`PASSWORD='one'\'' two' run`, "PASSWORD=••• run"},
		{`PASSWORD="it's" run`, "PASSWORD=••• run"},
		{`A_KEY="one two" B_KEY='three four' --secret "five six" run`, "A_KEY=••• B_KEY=••• --secret ••• run"},
		{`TOKEN="one two`, "TOKEN=•••"},

		// Several lines, and spaces that the shell doesn't split at.
		{"TOKEN=\"one\ntwo\"\nrun", "TOKEN=•••\nrun"},
		{"run \\\n\t--password \\\n x", "run \\\n\t--password •••\n x"},
		{"--password\nabc\nTOKEN=abc\r\nls", "--password\n•••\nTOKEN=•••\r\nls"},
		{"TOKEN=one two run", "TOKEN=••• run"},
		{"TOKEN=one\xfftwo\vrun", "TOKEN=•••\vrun"},

		{"", ""},
		{"  é  TOKEN=é  ", "  é  TOKEN=•••"},
	})
}

func TestMaskDisplayCommand(t *testing.T) {
	shown := func(cmd string) string { return Mask(displayCommand(cmd, "/src/app")) }
	checkText(t, "shown", shown, []textCase{
		{`cd /src && TOKEN="one;two three"; ./run`, "./run"},
		{`TOKEN="one;two three" ./run`, "TOKEN=••• ./run"},
		{"TOKEN=\"one;two three\nfour\"; ./run", "TOKEN=•••"},
		{"run --key /src/app/one", "run --key •••"},
	})
}

func TestTestCommand(t *testing.T) {
	checkText(t, "testCommand", testCommand, []textCase{
		{"cd /a && xcodebuild -scheme X test | tail", "xcodebuild -scheme X test"},
		{"FOO=1 npm test", "FOO=1 npm test"},
		{"grep test x", ""},
		{`rex do -e "TEST=true"`, ""},

		{"/a/bin/pytest -q", "/a/bin/pytest -q"},
		{"rex do rex-sidecar/test.lua", "rex do rex-sidecar/test.lua"},
		{"node a/Foo.Spec.js", "node a/Foo.Spec.js"},
		{"python3 tests/run", ""},
		{"NODE_ENV=ci npm test", "NODE_ENV=ci npm test"},
		{"./gradlew test", "./gradlew test"},
		{"go test ./... 2>&1 | tail", "go test ./..."},
		{"npm run build\nnpm test", ""},
		{"A=1", ""},
		{"", ""},
	})
}

func TestSplitSegments(t *testing.T) {
	for in, want := range map[string][]string{
		"":                             nil,
		" ; ;":                         nil,
		"a;b && c||d | e":              {"a", "b", "c", "d", "e"},
		"a & b":                        {"a & b"},
		`a ';' "|" \; "\"&&" '\' ; b`:  {`a ';' "|" \; "\"&&" '\'`, "b"},
		"echo 'é;' ; echo é; \"open; ": {"echo 'é;'", "echo é", "\"open;"},
		`a \`:                          {`a \`},
	} {
		if got := splitSegments(in); !slices.Equal(got, want) {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestIsReadCommand(t *testing.T) {
	for cmd, want := range map[string]bool{
		"git -C /src status": true,
		"which codex":        false,
		"cd '/Users/me/My App' 2>/dev/null && ls; grep -rn 'a|b' . 2>/dev/null | head -5": true,
		"uptime; echo; sysctl -n hw.ncpu; df -h / 2>/dev/null":                            true,
		`ls /a | sed -E 's/.*\.//' | sort | uniq -c`:                                      true,
		"sed -i '' 's/a/b/' file.txt":                                                     false,
		"test -e /a/.mcp && echo yes || echo no":                                          true,
		`for f in ~/.mcp.json ~/a/.mcp.json; do [ -f "$f" ] && grep -l sentry "$f"; done`: true,
		"git -C '/a/b' rev-parse --show-toplevel 2>&1":                                    true,
		"pgrep -lf gopls; kill 123":                                                       false,
		"cat a.txt > b.txt":                                                               false,
		"cat >> out.md <<'EOF'\nhi\nEOF":                                                  false,

		"":                                 false,
		"echo hi":                          false,
		"/bin/ls":                          true,
		"LC_ALL=C sort a":                  true,
		"A=1 B=$(rm x)":                    false,
		"files=$(ls)":                      true,
		"files=$(rm x)":                    false,
		"files=`rm x`":                     false,
		"for f in $(rm x); do ls; done":    false,
		"if test -f a; then cat a; fi":     false,
		"sed --in-place s/a/b/ f":          false,
		"sed -n -i s/a/b/ f":               false,
		`git -C "/a b" -C c push`:          false,
		`git -C "/a b" -C c log --oneline`: true,
		"git":                              false,
	} {
		if got := isReadCommand(cmd); got != want {
			t.Errorf("%q: got %v, want %v", cmd, got, want)
		}
	}
}
