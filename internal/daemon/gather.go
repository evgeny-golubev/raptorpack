package daemon

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
)

const (
	processesEvery = 2 * time.Second
	gitAgain       = 30 * time.Second // after git found no branch
)

// sources is what the followers read from. The daemon has one, since the
// adapters and ps are shared.
type sources struct {
	adapters  map[agent.Kind]agent.Adapter
	git       func(ctx context.Context, folder string) (string, error)
	processes func(context.Context, int) (map[int]agent.Process, error)

	mu      sync.Mutex
	at      time.Time // of the last ps
	running map[int]agent.Process
	err     error
}

func newSources(p paths.Paths) *sources {
	return &sources{adapters: agent.Adapters(p), git: gitRevParse, processes: agent.Processes}
}

// allProcesses are at most 2 seconds old, so that many panes share one ps.
func (s *sources) allProcesses(ctx context.Context) (map[int]agent.Process, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.at.IsZero() || time.Since(s.at) >= processesEvery {
		at := time.Now()
		running, err := s.processes(ctx, 0)
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil, ctx.Err() // only this pane has gone
		}
		s.at, s.running, s.err = at, running, err
	}
	return s.running, s.err
}

// gitState is what git tells about a folder.
type gitState struct {
	folder string
	root   string // the folder itself outside a repository
	dir    string
	common string // the folder that all its worktrees share
	branch string
	// Of a linked worktree: its folder's name and its repository's.
	worktree, repo string
	at             time.Time
}

func gitRevParse(ctx context.Context, folder string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", "-C", folder, "rev-parse", "--path-format=absolute",
		"--show-toplevel", "--git-dir", "--git-common-dir", "--abbrev-ref", "HEAD").Output()
	return string(out), err
}

// gitState runs git only for a new folder. After that the branch comes from HEAD.
func (s *sources) gitState(ctx context.Context, old gitState, folder string) gitState {
	if folder == old.folder {
		if branch := gitHead(old.dir); branch != "" {
			old.branch = branch
			return old
		}
		if time.Since(old.at) < gitAgain {
			return old
		}
	}
	g := gitState{folder: folder, root: folder, at: time.Now()}
	out, _ := s.git(ctx, folder) // also fails without commits, after all 4 lines
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 4 {
		return g
	}
	g.root, g.dir, g.common, g.branch = lines[0], lines[1], lines[2], lines[3]
	if g.common != g.dir {
		g.worktree = filepath.Base(g.root)
		g.repo = filepath.Base(strings.TrimSuffix(g.common, "/.git"))
	}
	return g
}

// gitHead is the branch in a git folder's HEAD, "HEAD" without one as git says
// it, or empty when git has to be asked.
func gitHead(dir string) string {
	if dir == "" {
		return ""
	}
	data, _ := os.ReadFile(filepath.Join(dir, "HEAD"))
	head := strings.TrimSpace(string(data))
	ref, isRef := strings.CutPrefix(head, "ref:")
	if !isRef && head != "" {
		return "HEAD"
	}
	branch, _ := strings.CutPrefix(strings.TrimSpace(ref), "refs/heads/")
	if branch == ".invalid" { // with reftables HEAD only has this
		return ""
	}
	return branch
}
