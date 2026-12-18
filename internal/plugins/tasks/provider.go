package tasks

import (
	"context"
	"errors"
	"fmt"
)

// A task's status, in the words of Google Tasks, which Reminders uses too.
const (
	statusOpen      = "needsAction"
	statusCompleted = "completed"
)

// The errors of a Provider, found with errors.Is. A provider may wrap one with a
// detail, such as errSignInExpired.
var (
	ErrSignIn        = errors.New("sign-in needed")
	ErrNotSetUp      = errors.New("not set up")
	errSignInExpired = fmt.Errorf("%w: sign-in expired", ErrSignIn)
)

// refused marks the provider's own refusal: Google's HTTP 4xx answers and the
// errors that the Reminders script reports. An add refused so added nothing.
type refused struct{ error }

func (r refused) Unwrap() error { return r.error }

// list is a provider's list: its open tasks in the user's order, then the
// completed ones that were asked for.
type list struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Tasks []task `json:"tasks"`
}

// task is a task as a provider gives it. Due and Completed are days, or "".
type task struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Due       string `json:"due"`
	Notes     string `json:"notes"`
	Parent    string `json:"parent"`    // the task that this step belongs to, or ""
	Status    string `json:"status"`    // statusOpen or statusCompleted
	Completed string `json:"completed"` // the local day it was completed
	Recurring bool   `json:"recurring"` // when the provider knows that it repeats
	Priority  string `json:"priority"`  // "A", "B", "C" or "", from Reminders' Priority field
	Pending   bool   `json:"-"`         // shown, but not yet saved by the provider
}

// change holds the fields that Update sets; nil ones stay. An empty Due clears
// the due day, and an empty Priority the priority.
type change struct {
	Title, Due, Notes, Status, Priority *string
}

// Provider keeps the tasks: Google Tasks or Reminders.
type Provider interface {
	// Tasks gives every list with its open tasks, and with the tasks completed
	// on or after the day since unless that is "".
	Tasks(ctx context.Context, since string) ([]list, error)
	// Add saves t's title, due day, notes and priority in a list, as a step of
	// t.Parent when that is set, and after the task previous unless that is "".
	// It gives the new task's ID.
	Add(ctx context.Context, listID string, t task, previous string) (string, error)
	Update(ctx context.Context, listID, id string, c change) error
	// Move gives the task's new ID.
	Move(ctx context.Context, listID, id, toListID string) (string, error)
	Delete(ctx context.Context, listID, id string) error
	// Login asks the user, and may wait minutes for the answer.
	Login(ctx context.Context) error
}
