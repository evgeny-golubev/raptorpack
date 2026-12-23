package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// useFake points the fake provider at a file in the test's folder, written
// from f unless f is nil, and gives the file's path.
func useFake(t *testing.T, f *fakeFile) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tasks-fake.json")
	t.Setenv(fakeEnv, path)
	if f != nil {
		data, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func readFake(t *testing.T, path string) fakeFile {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f fakeFile
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestFileProviderChanges(t *testing.T) {
	ctx := context.Background()
	path := useFake(t, &fakeFile{Lists: []list{{ID: "L", Title: "Inbox", Tasks: []task{{ID: "t1", Title: "Old", Status: statusOpen}}}, {ID: "M", Title: "Work"}}})
	p := providerFor(false)

	id, err := p.Add(ctx, "L", task{Title: "New", Due: "2026-12-24"}, "")
	if err != nil || id != "t2" {
		t.Fatalf("Add = %q, %v", id, err)
	}
	step, err := p.Add(ctx, "L", task{Title: "Step", Parent: "t1"}, "")
	if err != nil || step != "t3" {
		t.Fatalf("Add step = %q, %v", step, err)
	}
	if got := readFake(t, path).Lists[0].Tasks; len(got) != 3 || got[1].ID != "t3" || got[2].ID != "t2" {
		t.Fatalf("tasks after Add = %+v", got)
	}

	title := "Renamed"
	if err := p.Update(ctx, "L", "t2", change{Title: &title}); err != nil {
		t.Fatal(err)
	}
	done := statusCompleted
	if err := p.Update(ctx, "L", "t1", change{Status: &done}); err != nil {
		t.Fatal(err)
	}
	lists, err := p.Tasks(ctx, day(time.Now()).Format(dateLayout))
	if err != nil {
		t.Fatal(err)
	}
	got := lists[0].Tasks
	if got[0].Status != statusCompleted || got[0].Completed != day(time.Now()).Format(dateLayout) || got[2].Title != "Renamed" {
		t.Fatalf("tasks after Update = %+v", got)
	}
	if lists, _ := p.Tasks(ctx, ""); len(lists[0].Tasks) != 2 {
		t.Errorf("Tasks without since kept the completed task: %+v", lists[0].Tasks)
	}

	if moved, err := p.Move(ctx, "L", "t2", "M"); err != nil || moved != "t2" {
		t.Fatalf("Move = %q, %v", moved, err)
	}
	if err := p.Delete(ctx, "L", "t3"); err != nil {
		t.Fatal(err)
	}
	f := readFake(t, path)
	if len(f.Lists[0].Tasks) != 1 || len(f.Lists[1].Tasks) != 1 || f.Lists[1].Tasks[0].ID != "t2" {
		t.Fatalf("lists after Move and Delete = %+v", f.Lists)
	}
	if err := p.Delete(ctx, "L", "t9"); err == nil {
		t.Error("Delete of a missing task succeeded")
	}
	if _, err := p.Add(ctx, "X", task{Title: "x"}, ""); err == nil {
		t.Error("Add to a missing list succeeded")
	}
}

func TestFileProviderProblems(t *testing.T) {
	ctx := context.Background()
	useFake(t, nil)
	p := providerFor(true)
	if _, err := p.Tasks(ctx, ""); !errors.Is(err, ErrNotSetUp) {
		t.Errorf("Tasks of a missing file: %v", err)
	}
	if err := p.Login(ctx); !errors.Is(err, ErrNotSetUp) {
		t.Errorf("Login of a missing file: %v", err)
	}

	path := useFake(t, &fakeFile{SignIn: true, Lists: []list{{ID: "L"}}})
	p = providerFor(true)
	if _, err := p.Tasks(ctx, ""); !errors.Is(err, ErrSignIn) {
		t.Errorf("Tasks with sign_in: %v", err)
	}
	if _, err := p.Add(ctx, "L", task{Title: "x"}, ""); !errors.Is(err, ErrSignIn) {
		t.Errorf("Add with sign_in: %v", err)
	}
	if err := p.Login(ctx); err != nil {
		t.Fatal(err)
	}
	if readFake(t, path).SignIn {
		t.Error("Login left sign_in")
	}
	if _, err := p.Tasks(ctx, ""); err != nil {
		t.Errorf("Tasks after Login: %v", err)
	}
}

func TestProviderForIsFakeWhileSet(t *testing.T) {
	path := useFake(t, nil)
	for _, r := range []bool{false, true} {
		if p, ok := providerFor(r).(fileProvider); !ok || p.path != path {
			t.Errorf("providerFor(%v) = %#v", r, providerFor(r))
		}
	}
	t.Setenv(fakeEnv, "")
	if _, ok := providerFor(false).(google); !ok {
		t.Error("providerFor(false) without the fake isn't google")
	}
	if _, ok := providerFor(true).(reminders); !ok {
		t.Error("providerFor(true) without the fake isn't reminders")
	}
}

func TestStoreClientUnderFake(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	stub := filepath.Join(dir, "security")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	old := security
	security = stub
	t.Cleanup(func() { security = old })

	client := filepath.Join(dir, "client.json")
	if err := os.WriteFile(client, []byte(`{"installed":{"client_id":"id"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := useFake(t, nil)
	if err := storeClient(context.Background(), client); err != nil {
		t.Fatal(err)
	}
	if f := readFake(t, path); f.Client != `{"installed":{"client_id":"id"}}` || !f.SignIn {
		t.Errorf("fake file = %+v", f)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("storeClient ran security")
	}
	if _, err := providerFor(false).Tasks(context.Background(), ""); !errors.Is(err, ErrSignIn) {
		t.Errorf("Tasks after storeClient: %v", err)
	}
}
