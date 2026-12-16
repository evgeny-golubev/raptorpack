package transcript

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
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
		{"curl -H 'Authorization: Bearer abc' x", "curl -H 'Authorization: Bearer •••' x"},
		{"TOKEN=abc ./batch.sh all", "TOKEN=••• ./batch.sh all"},
		{"Explain TOKEN=abc123", "Explain TOKEN=•••"},
		{"Done: all good TOKEN=abc123", "Done: all good TOKEN=•••"},

		// Names and separators.
		{"--api-key=abc AWS_SECRET_ACCESS_KEY=a=b= my.auth:x", "--api-key=••• AWS_SECRET_ACCESS_KEY=••• my.auth:•••"},
		{"Set-Cookie:a=1;b=2 x", "Set-Cookie:•••"},
		{"curl -u me:pw -U me:pw x", "curl -u ••• -U ••• x"},
		{"TOKEN= ls", "TOKEN= ls"},
		{"--password", "--password"},
		{"--no-auth --password x y", "--no-auth ••• y"},
		{"NAME=abc --name abc", "NAME=abc --name abc"},

		// Long runs of key-like characters.
		{"echo " + long + " x", "echo ••• x"},
		{"echo '" + long + "'; x", "echo ••• x"},
		{"pw:abc,TOKEN=" + long + " x", "••• x"},
		{`{"tokens":5,"token":"` + long + `"} x`, "••• x"},
		{"echo " + long[1:], "echo " + long[1:]},
		{"cat /a/" + long, "cat /a/" + long},

		// A quoted value is hidden up to its closing quote.
		{`TOKEN="one two" run`, "TOKEN=••• run"},
		{`TOKEN='one two'; run`, "TOKEN=••• run"},
		{`--password "one two  three" run`, "--password ••• run"},
		{`PASSWORD="one \" two" run`, "PASSWORD=••• run"},
		{`PASSWORD='one'\'' two' run`, "PASSWORD=•••"},
		{`PASSWORD="it's" run`, "PASSWORD=••• run"},
		{`A_KEY="one two" B_KEY='three four' --secret "five six" run`, "A_KEY=••• B_KEY=••• --secret ••• run"},
		{`TOKEN="one two`, "TOKEN=•••"},

		// Several lines, and spaces that the shell doesn't split at.
		{"TOKEN=\"one\ntwo\"\nrun", "TOKEN=•••\nrun"},
		{"run \\\n\t--password \\\n x", "run \\\n\t--password •••"},
		{"--password\nabc\nTOKEN=abc\r\nls", "--password\n•••\nTOKEN=•••\r\nls"},
		{"TOKEN=one two run", "TOKEN=••• run"},
		{"TOKEN=one\xfftwo\vrun", "TOKEN=•••\vrun"},

		{"", ""},
		{"  é  TOKEN=é  ", "  é  TOKEN=•••"},
	})
}

func TestMaskForms(t *testing.T) {
	checkText(t, "Mask", Mask, []textCase{
		// Punctuation around the name.
		{`"TOKEN=abc" x`, `"TOKEN=••• x`},
		{`{"token":"abc"}`, `{"token":•••`},
		{`{"token": "abc", "n": 1}`, `{"token": ••• "n": 1}`},
		{`{"user":"me","token":"a b"} x`, `{"user":"me","token":••• x`},
		{`'password': 'a b' x`, `'password': ••• x`},
		{`{\"token\":\"abc\"} x`, `{\"token\":••• x`},
		{`{\"token\": \"a b\"} x`, `{\"token\": ••• x`},
		{`bash -c "TOKEN=\"a b\" run" x`, `bash -c "TOKEN=••• run" x`},
		{`env["api_key"] = "a b" x`, `env["api_key"] = ••• x`},
		{`["--password", "a b"] x`, `["--password", ••• x`},
		{"https://a.example/?token=abc x", "https://a.example/?token=••• x"},

		// The value after a space.
		{"X-Api-Key: abc x", "X-Api-Key: ••• x"},
		{"password: abc", "password: •••"},
		{`curl -H "X-Api-Key: abc" -H "Accept: a/b" x`, `curl -H "X-Api-Key: ••• -H "Accept: a/b" x`},
		{"api_key = abc x", "api_key = ••• x"},
		{"token := `a b` x", "token := ••• x"},
		{"--password = abc x", "--password = ••• x"},
		{"**Token:** abc x", "**Token:** ••• x"},
		{"- **API key**: `abc` x", "- **API key**: ••• x"},
		{"password:\nabc x", "password:\n••• x"},
		{"keys:\n  - abc\n", "keys:\n  - •••"},
		{"key: |\n  abc\nx", "key: |\n  •••\nx"},

		// Auth schemes.
		{"bearer abc x", "bearer ••• x"},
		{`"Bearer abc" x`, `"Bearer ••• x`},
		{"Bearer:abc x", "Bearer:••• x"},
		{"bearer:abc x", "bearer:••• x"},
		{"Bearer: abc x", "Bearer: ••• x"},
		{"Authorization: Basic abc x", "Authorization: Basic •••"},
		{"Authorization:Bearer abc x", "Authorization:•••"},
		{"--auth-header Bearer abc x", "--auth-header ••• x"},
		{"Authorization: token abc x", "Authorization: token •••"},
		{"Auth:\n--password abc x", "Auth:\n--password ••• x"},
		{"AUTH=token --password abc x", "AUTH=••• x"},
		{"Author: --password abc x", "Author: --password ••• x"},
		{`{"Authorization": "Bearer abc", "a": "b"}`, `{"Authorization": ••• "a": "b"}`},

		// Headers are hidden whole.
		{`curl -H "Cookie: a=x; b=y" https://a.example`, `curl -H "Cookie: •••" https://a.example`},
		{"Authorization: ApiKey abc", "Authorization: •••"},
		{"> Proxy-Authorization: ApiKey abc\n> Host: x", "> Proxy-Authorization: •••\n> Host: x"},
		{`-H 'Authorization: Digest username="a", nonce="b c", response="d"' x`, `-H 'Authorization: Digest •••' x`},
		{`-d "{\"Cookie: a=\\\"x y\\\"; b=y\"}" x`, `-d "{\"Cookie: •••"}" x`},
		{`["Authorization: ApiKey abc", "x"]`, `["Authorization: •••", "x"]`},
		{`-H 'Authorization: ApiKey '"$a b" x`, `-H 'Authorization: •••'•••`},
		{"curl -H Cookie:a \\\n -u \\\n abc\nx", "curl -H Cookie:•••\nx"},
		{"Cookie: a -u\nabc\nx", "Cookie: •••\nx"},
		{"Cookie: \"a\nb\" x\ny", "Cookie: •••\ny"},
		{`-H "Cookie: a=x; b=y`, `-H "Cookie: •••`},
		{"'Authorization': ApiKey abc\n'Host': x", "'Authorization': •••\n'Host': x"},
		{`-H 'Authorization: '"$a b" x`, `-H 'Authorization: '•••`},

		// A quoted name with a quoted value next to it.
		{`'password='"abc" x`, `'password='••• x`},
		{`"token="'a b' x`, `"token="••• x`},

		// Logins in URLs.
		{"git clone https://user:pass@host/x y", "git clone https://•••@host/x y"},
		{"https://abc123@host", "https://•••@host"},
		{"postgres://me:p/w@host:5432/db", "postgres://•••@host:5432/db"},
		{"redis://:p@ss@host", "redis://•••@host"},
		{"https://x.example/a?token=abc&b=1 x", "https://x.example/a?token=•••&b=1 x"},
		{`curl "https://x.example/cb?a=1&client_secret=abc&b=1#access_token=abc" -H "a: b"`,
			`curl "https://x.example/cb?a=1&client_secret=•••&b=1#access_token=••• -H "a: b"`},
		{"https://me:pw@x.example/a?api_key=abc#frag", "https://•••@x.example/a?api_key=•••"},
		{`curl https://x.example/a?key=abc\&b=1`, `curl https://x.example/a?key=•••\&b=1`},
		{"TOKEN=https://x.example/a?key=abc&b=1 x", "TOKEN=••• x"},
		{"ftp://me:12/3@host/x ssh://git@host/x", "ftp://•••@host/x ssh://git@host/x"},

		// Quotes later in the value, and escapes.
		{`TOKEN=x"a b" y`, "TOKEN=••• y"},
		{`TOKEN=x'a b' y`, "TOKEN=••• y"},
		{`TOKEN=$'a b' y`, "TOKEN=••• y"},
		{`TOKEN=$'a b`, "TOKEN=•••"},
		{`TOKEN=a\ b y`, "TOKEN=••• y"},
		{`curl -u me:"a b" y`, "curl -u ••• y"},

		// A quoted part that goes on with another quote hides all the rest.
		{`TOKEN="a"'b c'"d e" y`, "TOKEN=•••"},
		{`PASSWORD='ab'"'"' cd ef' run`, "PASSWORD=•••"},
		{`TOKEN="ab"'; cd ef' run`, "TOKEN=•••"},
		{`TOKEN="ab"" cd ef" run`, "TOKEN=•••"},
		{`TOKEN="ab"\"" cd ef" run`, "TOKEN=•••"},
		{`bash -c "TOKEN=\"a\"\"b c\" run"`, `bash -c "TOKEN=•••`},
		{`-H 'Cookie: a'\''b c' x`, `-H 'Cookie: •••'•••`},
		{"TOKEN=a\\\nb y", "TOKEN=••• y"},
	})
}

func TestMaskProse(t *testing.T) {
	for _, text := range []string{
		"the token count: 5 files",
		"tokens: 1200",
		"input_tokens: 1,200 of 2k",
		`{"max_tokens":4096}`,
		"a basic token for a token basic check",
		"it needs a bearer token here",
		"don't open it, it's the user's key",
		"Author: Ann Smith",
		"see internal/auth/token.go:42 and http://auth.local:3000/x",
		"the `Authorization:` header isn't sent, nor is `--token` here",
		"TOKEN= ls",
	} {
		if got := Mask(text); got != text {
			t.Errorf("got %q, want %q", got, text)
		}
	}
	checkText(t, "Mask", Mask, []textCase{
		{"password: don't tell, it's ours", "password: ••• tell, it's ours"},
		{"don't set TOKEN=abc, it's old", "don't set TOKEN=••• it's old"},
		{"Run `TOKEN=abc` and `make`, it's fine", "Run `TOKEN=••• and `make`, it's fine"},
	})
}

func TestMaskTwice(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	parts := strings.Split("TOKEN token key: : = := == --password -u Bearer bearer Basic Authorization: \" ' ` \\ \\\" abc x don't 12 tokens: , } { - | https://a:b@c ://a:b/c@d ?key=1&b=2 /a.key:1 count author: Cookie: \"Cookie: \"Cookie\": 'Authorization: "+strings.Repeat("k", 32), " ")
	for range 50000 {
		var b strings.Builder
		for range 1 + r.IntN(10) {
			b.WriteString(parts[r.IntN(len(parts))])
			b.WriteString([]string{"", " ", " ", "\n"}[r.IntN(4)])
		}
		once := Mask(b.String())
		if twice := Mask(once); twice != once {
			t.Fatalf("%q: got %q, then %q", b.String(), once, twice)
		}
	}
}

func TestMaskLongText(t *testing.T) {
	const size = 1 << 18
	for _, part := range []string{
		"a", " ", "\\", "'", "\"", "key", "key ", "key=", "key: ", "key:x ", "key=x'a ", "key=x\"a ", "key=\\\"a ",
		"--key ", "bearer ", "bearer token ", "tokens: 1 ", "://a:", "://a:b,/key:1,", "https://a:b@", "https://a", "-u ", "key=\\\n",
		"?key=a&", "key=a&", "Cookie: a\n", "'Cookie: a ", "'Cookie: a'b ", "key='a''b' ", "\"key\":1,", strings.Repeat("k", 31) + ".",
	} {
		text := strings.Repeat(part, size/len(part))
		start := time.Now()
		Mask(text)
		// Takes milliseconds, and a scan that is quadratic much longer than this.
		if took := time.Since(start); took > 3*time.Second {
			t.Errorf("%q: took %v", part, took)
		}
	}
}

func TestLongCommands(t *testing.T) {
	const size = 1 << 18
	for name, cmd := range map[string]string{
		"assignments":   strings.Repeat("A=1; ", size/5) + "ls",
		"environment":   strings.Repeat("A=1 ", size/4) + "ls",
		"substitutions": strings.Repeat("A=$(", size/5) + "ls" + strings.Repeat(")", size/5),
		"git folders":   "git " + strings.Repeat("-C a ", size/5) + "log",
		"spaces":        "A=1;" + strings.Repeat(" ", size) + "ls",
	} {
		start := time.Now()
		s := NewState("test")
		s.commandRan(commandRun{Command: cmd})
		// Takes milliseconds, and a scan that is quadratic much longer than this.
		if took := time.Since(start); took > 3*time.Second {
			t.Errorf("%s: took %v", name, took)
		}
	}
	equal(t, "what is shown", displayCommand(strings.Repeat("A=1; ", 1000)+"ls -l", ""), "ls -l")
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
