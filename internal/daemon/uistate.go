package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"sync"

	"github.com/evgeny-golubev/raptorpack/internal/files"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// uiState is ui.json: what has to outlive the daemon. Panes, closed sidecars and
// strips, and LeafAsked belong to one Rex server, whose instance_id every call about
// the first three names. The first change under another one forgets them. After a failed save the change
// still counts, and the next one saves both.
type uiState struct {
	path string

	mu      sync.Mutex
	data    uiData
	earlier map[string]uiPane // Panes of the Rex server before, once data belongs to this one
}

type uiData struct {
	Instance string            `json:"instance_id"`
	Panes    map[string]uiPane `json:"panes"`                   // ours, by block ID
	Closed   []string          `json:"closed_sidecars"`         // tabs where the user closed it
	Strips   []string          `json:"closed_strips,omitempty"` // by stripKey, where the user closed one
	Folded   []string          `json:"folded"`                  // boxes

	LeafAsked []string `json:"leaf_asked"` // tabs where a float offered to install leaf
	LeafNever bool     `json:"leaf_never"` // "Don't ask again"
}

type uiPane struct {
	Session string `json:"session_id"`
	Tab     string `json:"tab_id"` // where it was opened
	Label   string `json:"label"`
	Plugin  string `json:"plugin,omitempty"` // the pane plugin of a strip
	Stays   bool   `json:"stays,omitempty"`  // a strip that doesn't close with the tab's last agent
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

// earlierPanes are the ones we opened in the Rex server before this one.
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

func (u *uiState) stripClosed(instance, key string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.data.Instance == instance && slices.Contains(u.data.Strips, key)
}

func (u *uiState) closedStrips(instance string) []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.data.Instance != instance {
		return nil
	}
	return slices.Clone(u.data.Strips)
}

func (u *uiState) setStripClosed(instance, key string, closed bool) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.follow(instance)
	return u.set(&u.data.Strips, key, closed)
}

func (u *uiState) folded() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.data.Folded)
}

func (u *uiState) setFolded(box string, folded bool) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.set(&u.data.Folded, box, folded)
}

// offerLeaf tells whether our float may offer to install leaf, and then counts it
// as asked in its tab, so that two floats don't ask both.
func (u *uiState) offerLeaf(block string) (ask bool, err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	p, ours := u.data.Panes[block]
	if !ours || u.data.LeafNever || slices.Contains(u.data.LeafAsked, p.Tab) {
		return false, nil
	}
	return true, u.set(&u.data.LeafAsked, p.Tab, true)
}

func (u *uiState) setLeafNever(never bool) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.data.LeafNever == never {
		return nil
	}
	u.data.LeafNever = never
	return u.save()
}

// handleLeaf adds the methods about leaf.
func (u *uiState) handleLeaf(to *server) {
	note := func(err error) {
		if err != nil {
			to.log.Warn("ui.json not saved", "err", err)
		}
	}
	to.handle(wire.MethodLeafOffer, func(_ context.Context, hello wire.Hello, _ json.RawMessage) (any, *wire.Error) {
		ask, err := u.offerLeaf(hello.Block)
		note(err)
		return wire.LeafOffer{Ask: ask}, nil
	})
	to.handle(wire.MethodLeafNever, func(_ context.Context, _ wire.Hello, params json.RawMessage) (any, *wire.Error) {
		var p wire.LeafNever
		if json.Unmarshal(params, &p) != nil {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "on must be true or false"}
		}
		note(u.setLeafNever(p.On))
		return nil, nil
	})
}

func (u *uiState) follow(instance string) {
	if u.data.Instance != instance {
		u.earlier = u.data.Panes
		u.data.Instance, u.data.Panes, u.data.Closed, u.data.Strips, u.data.LeafAsked = instance, nil, nil, nil, nil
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
