package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"sync"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/files"
)

// uiState is ui.json: what has to outlive the daemon. Panes and closed sidecars and
// ponds belong to one Rex server, whose instance_id every call about them names. The
// first change under another one forgets them. After a failed save the change
// still counts, and the next one saves both.
type uiState struct {
	path string

	mu      sync.Mutex
	data    uiData
	earlier map[string]uiPane // Panes of the Rex Server before, once data belongs to this one
}

type uiData struct {
	Instance string            `json:"instance_id"`
	Panes    map[string]uiPane `json:"panes"`           // ours, by block ID
	Closed   []string          `json:"closed_sidecars"` // tabs where the user closed it
	Ponds    []string          `json:"closed_ponds,omitempty"`
	Switches []uiSwitch        `json:"autopilot,omitempty"`
}

// uiSwitch is whether the user has Autopilot on or off for one agent's process.
type uiSwitch struct {
	Block   string     `json:"block_id"`
	Agent   agent.Kind `json:"agent"`
	PID     int        `json:"pid"`
	Started int64      `json:"started"`
	On      bool       `json:"on"`
}

func (s uiSwitch) process() process {
	return process{Block: s.Block, Agent: agent.Identity{Kind: s.Agent, PID: s.PID, Started: s.Started}}
}

type uiPane struct {
	Session string `json:"session_id"`
	Tab     string `json:"tab_id"` // where it was opened
	Label   string `json:"label"`
	Flavor  string `json:"flavor,omitempty"` // of a block that runs no program of ours

	StartTab string `json:"start_tab,omitempty"` // a Dashboard's tab to select first
	Stays    bool   `json:"stays,omitempty"`     // a pond that doesn't close without an agent
}

// loadUI always returns a usable state, an empty one with an error.
func loadUI(path string) (*uiState, error) {
	u := &uiState{path: path}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return u, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &u.data)
	}
	if err != nil {
		u.data = uiData{}
		return u, fmt.Errorf("%s not used: %w", path, err)
	}
	return u, nil
}

// panes are the ones we opened in this Rex server, by block ID.
func (u *uiState) panes(instance string) map[string]uiPane {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.data.Instance != instance {
		return nil
	}
	return maps.Clone(u.data.Panes)
}

// earlierPanes are the ones we opened in the Rex Server before this one, as far as
// this daemon knows: none once ui.json belonged to this one when it started.
func (u *uiState) earlierPanes(instance string) map[string]uiPane {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.data.Instance == instance {
		return maps.Clone(u.earlier)
	}
	return maps.Clone(u.data.Panes)
}

func (u *uiState) addPane(instance, block string, p uiPane) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.follow(instance)
	if u.data.Panes == nil {
		u.data.Panes = map[string]uiPane{}
	}
	u.data.Panes[block] = p
	return u.save()
}

func (u *uiState) removePane(instance, block string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if _, ours := u.data.Panes[block]; !ours || u.data.Instance != instance {
		return nil
	}
	delete(u.data.Panes, block)
	return u.save()
}

func (u *uiState) sidecarClosed(instance, tab string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.data.Instance == instance && slices.Contains(u.data.Closed, tab)
}

func (u *uiState) closedSidecars(instance string) []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.data.Instance != instance {
		return nil
	}
	return slices.Clone(u.data.Closed)
}

func (u *uiState) setSidecarClosed(instance, tab string, closed bool) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.follow(instance)
	return u.set(&u.data.Closed, tab, closed)
}

func (u *uiState) pondClosed(instance, tab string) bool {
	return slices.Contains(u.closedPonds(instance), tab)
}

func (u *uiState) closedPonds(instance string) []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.data.Instance != instance {
		return nil
	}
	return slices.Clone(u.data.Ponds)
}

func (u *uiState) setPondClosed(instance, tab string, closed bool) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.follow(instance)
	return u.set(&u.data.Ponds, tab, closed)
}

// autopilot is the user's switch for this agent, if there is one.
func (u *uiState) autopilot(instance string, who process) (on, switched bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.data.Instance != instance {
		return false, false
	}
	i := slices.IndexFunc(u.data.Switches, func(s uiSwitch) bool { return s.process() == who })
	return i >= 0 && u.data.Switches[i].On, i >= 0
}

// setAutopilot removes the switch with nil, and always those of the agents that have ended.
func (u *uiState) setAutopilot(instance string, who process, on *bool) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.follow(instance)
	u.data.Switches = slices.DeleteFunc(u.data.Switches, func(s uiSwitch) bool { return s.process() == who || ended(s.process()) })
	if on != nil {
		u.data.Switches = append(u.data.Switches, uiSwitch{who.Block, who.Agent.Kind, who.Agent.PID, who.Agent.Started, *on})
	}
	return u.save()
}

func (u *uiState) follow(instance string) {
	if u.data.Instance != instance {
		u.earlier = u.data.Panes
		u.data = uiData{Instance: instance}
	}
}

func (u *uiState) set(list *[]string, name string, on bool) error {
	i := slices.Index(*list, name)
	switch {
	case on == (i >= 0):
		return nil
	case on:
		*list = append(*list, name)
	default:
		*list = slices.Delete(*list, i, i+1)
	}
	return u.save()
}

func (u *uiState) save() error {
	data, err := json.MarshalIndent(u.data, "", "  ")
	if err != nil {
		return err
	}
	return files.Replace(u.path, data)
}
