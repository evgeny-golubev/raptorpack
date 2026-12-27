// Package prompts keeps the Prompts tab's prompts, in a database of their own or in
// Apple Notes.
package prompts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
)

// MaxText is in bytes, as a prompt has to fit on a command line.
const MaxText = 100_000

type Prompt struct {
	ID    string `json:"id"`
	Title string `json:"title"` // one line
	Text  string `json:"text"`
}

// View is what the tab draws.
type View struct {
	Storage config.Storage `json:"storage"`
	Prompts []Prompt       `json:"prompts"` // by title
	Loading bool           `json:"loading,omitempty"`
	Problem string         `json:"problem,omitempty"` // of the last refresh, while Prompts are older
}

type store interface {
	list(ctx context.Context) ([]Prompt, error)
	add(ctx context.Context, title, text string) error
	edit(ctx context.Context, p Prompt) error
	remove(ctx context.Context, id string) error
}

// Prompts are those of one storage.
type Prompts struct {
	storage config.Storage
	folder  string
	store   store
}

// New takes the plugin's data folder, which is made when it's needed.
func New(storage config.Storage, folder string) *Prompts {
	p := &Prompts{storage: storage, folder: folder, store: database{folder}}
	if storage == config.Notes {
		p.store = notes{folder}
	}
	return p
}

func (p *Prompts) List(ctx context.Context) (View, error) {
	all, err := p.store.list(ctx)
	return p.view(all), err
}

func (p *Prompts) view(all []Prompt) View {
	all = append([]Prompt{}, all...)
	slices.SortStableFunc(all, func(a, b Prompt) int {
		return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
	})
	return View{Storage: p.storage, Prompts: all}
}

// Find takes an ID, or the title of one prompt in any case.
func (v View) Find(name string) (Prompt, error) {
	var found []Prompt
	for _, p := range v.Prompts {
		if p.ID == name {
			return p, nil
		}
		if strings.EqualFold(p.Title, strings.TrimSpace(name)) {
			found = append(found, p)
		}
	}
	switch len(found) {
	case 0:
		return Prompt{}, fmt.Errorf("there is no prompt %q", name)
	case 1:
		return found[0], nil
	}
	return Prompt{}, fmt.Errorf("%d prompts have the title %q: name one by its ID", len(found), name)
}

func (p *Prompts) Add(ctx context.Context, title, text string) error {
	title, text, err := checked(title, text)
	if err != nil {
		return err
	}
	return p.store.add(ctx, title, text)
}

func (p *Prompts) Edit(ctx context.Context, changed Prompt) error {
	var err error
	if changed.Title, changed.Text, err = checked(changed.Title, changed.Text); err != nil {
		return err
	}
	return p.store.edit(ctx, changed)
}

func (p *Prompts) Delete(ctx context.Context, id string) error { return p.store.remove(ctx, id) }

func checked(title, text string) (string, string, error) {
	title = strings.Join(strings.Fields(hub.Plain(title)), " ")
	text = strings.Trim(hub.Plain(text), "\n")
	switch {
	case title == "":
		return "", "", errors.New("a prompt needs a title")
	case strings.TrimSpace(text) == "":
		return "", "", errors.New("a prompt needs a text")
	case len(title)+len(text) > MaxText:
		return "", "", fmt.Errorf("the prompt has %d bytes, and it can have %d at most", len(title)+len(text), MaxText)
	}
	return title, text, nil
}

func errGone(id string) error { return fmt.Errorf("there is no prompt %q any more", id) }
