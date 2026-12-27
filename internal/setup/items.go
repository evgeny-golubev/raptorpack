package setup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
)

// The IDs of the items, for --only and installed.json.
const (
	idSwitch         = "switch-from-1x"
	idRexPlugin      = "rex-plugin"
	idClaudeHooks    = "hooks-claude"
	idCodexHooks     = "hooks-codex"
	idAgyHooks       = "hooks-agy"
	idPiPlugin       = "hooks-pi"
	idOpenCodePlugin = "hooks-opencode"

	idClaudeStatusline = "statusline-claude"
	idAgyStatusline    = "statusline-agy"

	idPiStatus = "pi-status"

	idCodexSkills    = "skills-codex"
	idAgySkills      = "skills-agy"
	idPiSkills       = "skills-pi"
	idOpenCodeSkills = "skills-opencode"
	idGrokHooks      = "hooks-grok"
	idCursorSkills   = "skills-cursor" // up to 2.7
	idGrokSkills     = "skills-grok"

	idBinLink      = "bin-link"
	idClaudePlugin = "claude-plugin"
)

// settingOf has the setting that each item of 2.0 without files turned on.
var settingOf = map[string]string{
	"plugin-changes":   "plugins.changes",
	"plugin-tasks":     "plugins.tasks",
	"plugin-reminders": "plugins.reminders",
	"plugin-pond":      "pond.auto_show",
}

// Env is what items need to know about this machine.
type Env struct {
	Paths  paths.Paths
	Binary string // raptorpack's own full path
	Getenv func(name string) string
	// Version returns what `<program> --version` prints. The error is
	// exec.ErrNotFound when the program isn't on PATH.
	Version func(program string) (string, error)
	// LoginPath returns the PATH of the user's login shell. It is false when that
	// is unknown. The shell runs once, on the first call.
	LoginPath func() (string, bool)
	// RexRevision returns the API revision of the Rex Server that runs. It asks
	// once, on the first call.
	RexRevision func() (int, error)

	removing bool // for uninstall, which takes out what is there anyway
	// dev is the Lua folder of the checkout that setup links to, or "" for the
	// plugin's files. When nil, it stays as installed.json has it.
	dev *string
}

func NewEnv(p paths.Paths, binary string) Env {
	return Env{
		Paths: p, Binary: binary, Getenv: os.Getenv, Version: programVersion,
		LoginPath:   sync.OnceValues(func() (string, bool) { return loginPath(os.Getenv("SHELL"), loginPathLimit) }),
		RexRevision: sync.OnceValues(func() (int, error) { return rexRevision(os.Getenv, p.Home) }),
	}
}

func rexRevision(getenv func(string) string, home string) (int, error) {
	c, err := dialRex(getenv, home)
	if err != nil {
		return 0, err
	}
	defer c.Close()
	revision := c.State().Revision
	if revision == 0 {
		return 0, errors.New("the server doesn't tell its API revision")
	}
	return revision, nil
}

func dialRex(getenv func(string) string, home string) (*rex.Client, error) {
	socket, err := rex.Endpoint(getenv, home)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), doctorTimeout)
	defer cancel()
	return rex.Dial(ctx, socket)
}

// Items returns every item, in the order in which setup applies them.
func Items(env Env) ([]Item, error) {
	// The switches go first, so that uninstall puts the older lines back last.
	items := append(switchFrom1x(env),
		rexPlugin(env), claudeHooks(env), codexHooks(env), agyHooks(env), piPlugin(env), openCodePlugin(env), grokHooks(env),
		claudeStatusline(env), agyStatusline(env),
		piStatus(env),
		codexSkills(env), agySkills(env), piSkills(env), openCodeSkills(env), grokSkills(env),
	)
	items = append(items, cursorSkills(env)...)
	items = append(items, binLink(env)...)
	items, err := withRecord(env.Paths, append(items, claudePluginItem(env)))
	if err != nil {
		return nil, err
	}
	statuslinesForget(env.Paths.Home, items[0].record)
	at := func(id string) int { return slices.IndexFunc(items, func(it Item) bool { return it.ID == id }) }
	if i := at(idPiStatus); slices.ContainsFunc(items[i].changes, func(c change) bool { return items[i].goesAway(c.path) }) {
		status, plugin := items[i], &items[at(idRexPlugin)]
		if !env.removing && len(plugin.changes) > 0 {
			// Also without Pi, or the link would lead nowhere once Pi is there.
			plugin.Needs, status.unavailable = append(plugin.Needs, idPiStatus), nil
		}
		items = slices.Insert(slices.Delete(items, i, i+1), at(idRexPlugin), status)
	}
	return items, nil
}

func withRecord(p paths.Paths, items []Item) ([]Item, error) {
	r, err := loadRecord(p.Home, p.Installed())
	if err != nil {
		return nil, err
	}
	for i := range items {
		items[i].home, items[i].record = p.Home, r
		if c := items[i].claude; c != nil {
			c.recorded = r.ClaudeFolder
		}
		for j, c := range items[i].changes {
			items[i].changes[j].path = r.knownPath(items[i].ID, c.path)
		}
	}
	return items, nil
}

// versionOnce runs each program only once, and only when it's asked for.
func versionOnce(version func(string) (string, error)) func(string) (string, error) {
	var mu sync.Mutex
	known := map[string]func() (string, error){}
	return func(program string) (string, error) {
		mu.Lock()
		once := known[program]
		if once == nil {
			once = sync.OnceValues(func() (string, error) { return version(program) })
			known[program] = once
		}
		mu.Unlock()
		return once()
	}
}

func programVersion(program string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, "--version")
	cmd.WaitDelay = time.Second // a child of the program may hold its output open
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s --version: %w", program, err)
	}
	return strings.TrimSpace(string(out)), nil
}
