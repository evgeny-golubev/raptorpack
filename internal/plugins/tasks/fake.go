package tasks

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/files"
)

// fakeEnv names the fake provider's file. When it is set, Tasks and Reminders
// both use the file, and the real providers are never built.
const fakeEnv = "RAPTORPACK_TASKS_FAKE"

// fakeFile is the fake provider's file. A missing file is "not set up".
type fakeFile struct {
	Lists   []list `json:"lists"`
	SignIn  bool   `json:"sign_in,omitempty"`
	Default string `json:"default,omitempty"`
	Client  string `json:"client,omitempty"`
}

// fileProvider is a Provider kept in a JSON file, for tests and smokes.
type fileProvider struct{ path string }

// providerFor is the fake provider when fakeEnv is set, else the real one.
func providerFor(forReminders bool) Provider {
	if path := os.Getenv(fakeEnv); path != "" {
		return fileProvider{path}
	}
	if forReminders {
		return reminders{}
	}
	return google{}
}

// storeClient keeps an OAuth client's file: in the fake file when fakeEnv is
// set, else in the Keychain. A new fake file then asks to sign in, as Google does.
func storeClient(ctx context.Context, path string) error {
	fake := os.Getenv(fakeEnv)
	if fake == "" {
		return importClient(ctx, path)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return fileProvider{fake}.change(true, func(f *fakeFile) error {
		f.Client = strings.TrimSpace(string(content))
		return nil
	})
}

// change runs edit on the file under the folder's lock, and writes it back when
// edit succeeds. A missing file is ErrNotSetUp unless create is set, and a file
// that asks to sign in is ErrSignIn unless create is set.
func (p fileProvider) change(create bool, edit func(*fakeFile) error) error {
	unlock, err := files.LockFolder(filepath.Dir(p.path), stateLockLimit)
	if err != nil {
		return err
	}
	defer unlock()
	var f fakeFile
	data, err := os.ReadFile(p.path)
	switch {
	case errors.Is(err, fs.ErrNotExist) && create:
		f.SignIn = true
	case errors.Is(err, fs.ErrNotExist):
		return ErrNotSetUp
	case err != nil:
		return err
	default:
		if err := json.Unmarshal(data, &f); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(p.path), err)
		}
		if f.SignIn && !create {
			return ErrSignIn
		}
	}
	if err := edit(&f); err != nil {
		return err
	}
	out, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return files.Replace(p.path, append(out, '\n'))
}

func (p fileProvider) Tasks(_ context.Context, since string) ([]list, error) {
	var lists []list
	err := p.change(false, func(f *fakeFile) error {
		for _, l := range f.Lists {
			l.Tasks = slices.DeleteFunc(slices.Clone(l.Tasks), func(t task) bool {
				return t.Status == statusCompleted && (since == "" || t.Completed < since)
			})
			lists = append(lists, l)
		}
		return nil
	})
	return lists, err
}

func (p fileProvider) Add(_ context.Context, listID string, t task, previous string) (string, error) {
	var id string
	err := p.change(false, func(f *fakeFile) error {
		l := f.list(listID)
		if l == nil {
			return refused{fmt.Errorf("no list %s", listID)}
		}
		id = f.newID()
		t.ID, t.Status, t.Completed = id, statusOpen, ""
		at := len(l.Tasks)
		if after := cmp.Or(previous, t.Parent); after != "" {
			if i := slices.IndexFunc(l.Tasks, func(x task) bool { return x.ID == after }); i >= 0 {
				at = i + 1
			}
		}
		l.Tasks = slices.Insert(l.Tasks, at, t)
		return nil
	})
	return id, err
}

func (p fileProvider) Update(_ context.Context, listID, id string, c change) error {
	return p.change(false, func(f *fakeFile) error {
		t := f.task(listID, id)
		if t == nil {
			return refused{fmt.Errorf("no task %s in list %s", id, listID)}
		}
		set := func(field *string, v *string) {
			if v != nil {
				*field = *v
			}
		}
		set(&t.Title, c.Title)
		set(&t.Due, c.Due)
		set(&t.Notes, c.Notes)
		set(&t.Priority, c.Priority)
		if c.Status != nil {
			t.Status, t.Completed = *c.Status, ""
			if *c.Status == statusCompleted {
				t.Completed = day(time.Now()).Format(dateLayout)
			}
		}
		return nil
	})
}

func (p fileProvider) Move(_ context.Context, listID, id, toListID string) (string, error) {
	return id, p.change(false, func(f *fakeFile) error {
		from, to := f.list(listID), f.list(toListID)
		t := f.task(listID, id)
		if t == nil || to == nil {
			return refused{fmt.Errorf("can't move task %s from list %s to list %s", id, listID, toListID)}
		}
		moved := *t
		from.Tasks = slices.DeleteFunc(from.Tasks, func(x task) bool { return x.ID == id })
		to.Tasks = append(to.Tasks, moved)
		return nil
	})
}

func (p fileProvider) Delete(_ context.Context, listID, id string) error {
	return p.change(false, func(f *fakeFile) error {
		if f.task(listID, id) == nil {
			return refused{fmt.Errorf("no task %s in list %s", id, listID)}
		}
		l := f.list(listID)
		l.Tasks = slices.DeleteFunc(l.Tasks, func(x task) bool { return x.ID == id })
		return nil
	})
}

// Login clears sign_in; a missing file stays not set up.
func (p fileProvider) Login(context.Context) error {
	if _, err := os.Stat(p.path); errors.Is(err, fs.ErrNotExist) {
		return ErrNotSetUp
	}
	return p.change(true, func(f *fakeFile) error {
		f.SignIn = false
		return nil
	})
}

func (f *fakeFile) list(id string) *list {
	for i := range f.Lists {
		if f.Lists[i].ID == id {
			return &f.Lists[i]
		}
	}
	return nil
}

func (f *fakeFile) task(listID, id string) *task {
	if l := f.list(listID); l != nil {
		for i := range l.Tasks {
			if l.Tasks[i].ID == id {
				return &l.Tasks[i]
			}
		}
	}
	return nil
}

// newID is the first t<N> that no task has.
func (f *fakeFile) newID() string {
	used := map[string]bool{}
	for _, l := range f.Lists {
		for _, t := range l.Tasks {
			used[t.ID] = true
		}
	}
	for n := 1; ; n++ {
		if id := "t" + strconv.Itoa(n); !used[id] {
			return id
		}
	}
}
