package tasks

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/files"
)

// The state files in data_dir have the names and fields of 1.x, so that stage 7
// can copy them.
const (
	googleStateFile    = "tasks_state.json"
	remindersStateFile = "reminders_state.json"
)

// stateLockLimit keeps a sidecar waiting for others, but never so long that the
// app ends the plugin.
const stateLockLimit = time.Second

// movingLimit keeps a moving task's records under its old ID, longer than a
// move with its state writes can take.
const movingLimit = 2 * time.Minute

// savedState is a source's state file, which every sidecar and the agents'
// actions share.
type savedState struct {
	Review      reviewRecord
	Prompted    string            // the day the review prompt was shown
	Snoozed     map[string]string // Attention key → the day it was hidden
	Dues        map[string]string // open task's ID → its due day at the last fetch
	Moves       map[string]int    // open task's ID → its due-day changes
	Proposals   map[string]string // task's ID → the note of an agent's report
	Moving      map[string]int64  // task's ID → when its move to another list started, in seconds since 1970
	HiddenLists map[string]bool
	DefaultList string
	ChangedAt   int64 // seconds since 1970 of the last change of tasks, by an agent or a tab, so tabs fetch at once

	others map[string]json.RawMessage // fields of the file that this version doesn't know
}

type stateProposal struct {
	Note string `json:"note"`
}

// UnmarshalJSON takes a field of the wrong type as missing, as 1.x does: its
// encoder may write an empty table as [].
func (s *savedState) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	var proposals map[string]stateProposal
	decodeStateField(fields, "review", &s.Review)
	decodeStateField(fields, "prompted", &s.Prompted)
	decodeStateField(fields, "snoozed", &s.Snoozed)
	decodeStateField(fields, "dues", &s.Dues)
	decodeStateField(fields, "moves", &s.Moves)
	decodeStateField(fields, "proposals", &proposals)
	decodeStateField(fields, "moving", &s.Moving)
	decodeStateField(fields, "hidden_lists", &s.HiddenLists)
	decodeStateField(fields, "default_list", &s.DefaultList)
	decodeStateField(fields, "changed_at", &s.ChangedAt)
	s.Proposals = map[string]string{}
	for id, p := range proposals {
		s.Proposals[id] = p.Note
	}
	s.others = fields
	s.fill()
	return nil
}

// decodeStateField takes the field out of fields, and leaves into as it is when
// the field has another type.
func decodeStateField[T any](fields map[string]json.RawMessage, name string, into *T) {
	raw, ok := fields[name]
	if !ok {
		return
	}
	delete(fields, name)
	var v T
	if json.Unmarshal(raw, &v) == nil {
		*into = v
	}
}

func (s savedState) MarshalJSON() ([]byte, error) {
	fields := map[string]any{}
	for name, raw := range s.others {
		fields[name] = raw
	}
	s.fill()
	proposals := map[string]stateProposal{}
	for id, note := range s.Proposals {
		proposals[id] = stateProposal{note}
	}
	fields["review"], fields["snoozed"], fields["dues"] = s.Review, s.Snoozed, s.Dues
	fields["moves"], fields["proposals"] = s.Moves, proposals
	if s.Prompted != "" {
		fields["prompted"] = s.Prompted
	}
	if len(s.Moving) > 0 {
		fields["moving"] = s.Moving
	}
	if len(s.HiddenLists) > 0 {
		fields["hidden_lists"] = s.HiddenLists
	}
	if s.DefaultList != "" {
		fields["default_list"] = s.DefaultList
	}
	if s.ChangedAt != 0 {
		fields["changed_at"] = s.ChangedAt
	}
	return json.Marshal(fields)
}

// fill makes the maps that callers change.
func (s *savedState) fill() {
	if s.Snoozed == nil {
		s.Snoozed = map[string]string{}
	}
	if s.Dues == nil {
		s.Dues = map[string]string{}
	}
	if s.Moves == nil {
		s.Moves = map[string]int{}
	}
	if s.Proposals == nil {
		s.Proposals = map[string]string{}
	}
	if s.Moving == nil {
		s.Moving = map[string]int64{}
	}
}

// readState reads a state file without the lock, which is safe as every change
// replaces it whole. A missing, unreadable or broken file reads as empty.
func readState(path string) savedState {
	s, _, _ := readStateFile(path)
	return s
}

// readStateFile tells a file that isn't a JSON object by broken, and a file it
// can't read by err.
func readStateFile(path string) (s savedState, broken bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if err == nil && data != nil && json.Unmarshal(data, &s) != nil {
		s, broken = savedState{}, true
	}
	s.fill()
	return s, broken, err
}

// changeState reads the file again under the lock, as other sidecars and the
// agents' actions write it too, applies update and writes it back. A broken file
// is kept aside as <file>.broken, replacing an earlier one.
func changeState(path string, update func(*savedState)) (savedState, error) {
	unlock, err := stateLock(filepath.Dir(path))
	if err != nil {
		return savedState{}, files.Briefly(path, err)
	}
	defer unlock()
	s, broken, err := readStateFile(path)
	if err != nil {
		return savedState{}, files.Briefly(path, err)
	}
	if broken {
		if err := os.Rename(path, path+".broken"); err != nil {
			return savedState{}, files.Briefly(path, err)
		}
	}
	update(&s)
	data, err := json.MarshalIndent(s, "", "  ")
	if err == nil {
		err = files.Replace(path, append(data, '\n'))
	}
	if err != nil {
		return savedState{}, files.Briefly(path, err)
	}
	return s, nil
}

// stateLock locks the folder itself, which a rename of the file doesn't replace,
// and which needs no lock file beside the state files.
func stateLock(folder string) (unlock func(), err error) {
	f, err := os.Open(folder)
	if err != nil {
		return nil, err
	}
	for end := time.Now().Add(stateLockLimit); ; time.Sleep(5 * time.Millisecond) {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) || time.Now().After(end) {
			_ = f.Close()
			return nil, err
		}
	}
}

// noteMoves counts the due-day changes of open tasks since the last fetch, and
// forgets closed tasks, their reports and the snoozes of earlier days. A task
// that another process is moving keeps its records under its old ID until it
// moves them to the new one, though its list in Reminders may lack it already.
func (s *savedState) noteMoves(lists []list, today time.Time) {
	open := map[string]bool{}
	for id, started := range s.Moving {
		if today.Sub(time.Unix(started, 0)) < movingLimit {
			open[id] = true
		} else {
			delete(s.Moving, id)
		}
	}
	for _, l := range lists {
		for _, t := range l.Tasks {
			if t.Status == statusCompleted {
				continue
			}
			// A first due day isn't a move, and neither is a cleared one.
			if before := s.Dues[t.ID]; before != "" && t.Due != "" && before != t.Due {
				s.Moves[t.ID]++
			}
			s.Dues[t.ID], open[t.ID] = t.Due, true
		}
	}
	for id := range s.Dues {
		if !open[id] {
			delete(s.Dues, id)
		}
	}
	for id := range s.Moves {
		if !open[id] {
			delete(s.Moves, id)
		}
	}
	for id := range s.Proposals {
		if !open[id] {
			delete(s.Proposals, id)
		}
	}
	d := today.Format(dateLayout)
	for key, day := range s.Snoozed {
		if day != d {
			delete(s.Snoozed, key)
		}
	}
}

// markChanged sets changed_at, which tells every tab to fetch. It always
// changes it, so a tab that saw the old value fetches even in the same second.
func (s *savedState) markChanged(now time.Time) {
	s.ChangedAt = max(now.Unix(), s.ChangedAt+1)
}

// rekey moves a task's records to its new ID: a moved task's in Reminders, or
// one that was added while the tab showed it.
func (s *savedState) rekey(old, next string) {
	for _, m := range []map[string]string{s.Dues, s.Proposals} {
		if v, ok := m[old]; ok {
			m[next] = v
			delete(m, old)
		}
	}
	if v, ok := s.Moves[old]; ok {
		s.Moves[next] = v
		delete(s.Moves, old)
	}
	for key, day := range s.Snoozed {
		if kind, id, ok := strings.Cut(key, " "); ok && id == old {
			s.Snoozed[kind+" "+next] = day
			delete(s.Snoozed, key)
		}
	}
}
