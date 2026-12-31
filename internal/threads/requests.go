package threads

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"
)

type RequestState string

const (
	Pending   RequestState = "pending"
	Delivered RequestState = "delivered"
	Held      RequestState = "held" // until the user decides
	Answered  RequestState = "answered"
	Failed    RequestState = "failed" // its agent never comes back
	Expired   RequestState = "expired"
	Cancelled RequestState = "cancelled"
)

// ErrNoRequest is for a number that no request has, such as that of one cleaned after 30 days.
var ErrNoRequest = errors.New("there is no request")

const openStates = `('pending', 'delivered', 'held')`

// Open tells that it can still be answered.
func (s RequestState) Open() bool { return s == Pending || s == Delivered || s == Held }

// Request is the question of a post to one agent. The times are in seconds since 1970.
type Request struct {
	ID      int64
	Thread  int64
	Post    int64   // that asks
	From    Speaker // the asker
	Member  int64   // who is asked
	Name    string  // of who is asked, as the reader calls it
	State   RequestState
	Changed int64 // when it got this state
	Expires int64
	Closed  bool // the agent asked isn't running. A Hub agent that still has to start isn't closed
	Report  bool // a routine asks, and wants a report
}

// Waiting is a request to an agent that is in its pane, with what its delivery needs.
type Waiting struct {
	Request // as the agent asked calls the names. Not pending when only Enter is missing
	To      Member
	Text    string
	Pasted  int64 // when the doorbell was pasted into this process and still needs Enter, else 0
}

// An away agent without a PID ended with its tab or Rex, or is a Hub agent that has to
// start.
const closed = `(m.state = 'gone' OR m.state = 'away' AND (m.pid <> 0 OR m.role = 'plain' OR mt.ended_at IS NOT NULL))`

const needsEnter = `(r.sent_at IS NULL AND r.pasted_pid = m.pid AND r.pasted_started = m.started)`

// Ask adds one post with a request to each agent, or nothing at all when one can't be
// asked. Thread 0 starts a new one. The agents can be away.
func (t *Threads) Ask(ctx context.Context, who Caller, thread int64, agents []string, text string, now time.Time) (Post, error) {
	var post Post
	if err := checkText(text); err != nil {
		return post, err
	}
	err := t.store.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := refresh(ctx, tx, now); err != nil {
			return err
		}
		tab, err := threadTab(ctx, tx, who, thread)
		if err != nil {
			return err
		}
		own := cmp.Or(who.Tab, tab)
		asked, err := findAsked(ctx, tx, who, own, agents)
		if err != nil {
			return err
		}
		hop, err := nextHop(ctx, tx, who, own)
		if err != nil {
			return err
		}
		if err := checkRequests(ctx, tx, who, tab, len(asked), now); err != nil {
			return err
		}
		if thread == 0 {
			if thread, err = addThread(ctx, tx, tab); err != nil {
				return err
			}
		}
		if post, err = addPost(ctx, tx, who, Post{Thread: thread, Kind: KindAsk, Text: text}, now); err != nil {
			return err
		}
		for _, m := range asked {
			if _, err := tx.ExecContext(ctx, `INSERT INTO requests (post_id, member_id, changed_at, hops, expires_at)
				VALUES (?, ?, ?, ?, ?)`, post.ID, m.ID, now.Unix(), hop, now.Add(expireIn).Unix()); err != nil {
				return err
			}
			if m.Tab == tab {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO thread_guests (thread_id, member_id) VALUES (?, ?)`,
				thread, m.ID); err != nil {
				return err
			}
		}
		if post.Requests, err = requestsFor(ctx, tx, who.Tab, "r.post_id = ?", post.ID); err != nil || who.Run == 0 {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE routine_runs SET request_id = ? WHERE id = ?`, post.Requests[0].ID, who.Run)
		return err
	})
	if err != nil {
		return Post{}, err
	}
	return post, nil
}

// findAsked leaves out an agent that is named twice.
func findAsked(ctx context.Context, tx *sql.Tx, who Caller, own int64, agents []string) ([]Member, error) {
	var asked []Member
	for _, address := range agents {
		m, err := findMember(ctx, tx, own, address)
		if err != nil {
			return nil, err
		}
		if m.ID == who.Member {
			return nil, fmt.Errorf("you are %s, and you can't ask yourself", m.Name)
		}
		if !slices.Contains(asked, m) {
			asked = append(asked, m)
		}
	}
	if asked == nil {
		return nil, errors.New("no agent is named to ask")
	}
	return asked, nil
}

// Answer is for the agent asked and the user.
func (t *Threads) Answer(ctx context.Context, who Caller, request int64, text string, now time.Time) (Post, error) {
	return t.reply(ctx, who, request, KindAnswer, Answered, text, now)
}

// Hold leaves the request to the user, and is for the same as Answer.
func (t *Threads) Hold(ctx context.Context, who Caller, request int64, why string, now time.Time) (Post, error) {
	return t.reply(ctx, who, request, KindHold, Held, why, now)
}

func (t *Threads) reply(
	ctx context.Context, who Caller, request int64, kind PostKind, state RequestState, text string, now time.Time,
) (Post, error) {
	var post Post
	if err := checkText(text); err != nil {
		return post, err
	}
	err := t.change(ctx, request, now, func(tx *sql.Tx, r Request) error {
		if who.Author == Agent && who.Member != r.Member {
			return fmt.Errorf("request %d is for another agent, so you can't %s it", r.ID, kind)
		}
		if !r.State.Open() || r.State == state {
			return fmt.Errorf("request %d is already %s, so nothing was saved. Thread t%d still takes a note: say --thread t%d",
				r.ID, r.State, r.Thread, r.Thread)
		}
		var err error
		if post, err = addPost(ctx, tx, who, Post{Thread: r.Thread, Kind: kind, Request: r.ID, Text: text}, now); err != nil {
			return err
		}
		return setState(ctx, tx, r.ID, state, now)
	})
	return post, err
}

// Cancel is for the asker and the user.
func (t *Threads) Cancel(ctx context.Context, who Caller, request int64, now time.Time) error {
	return t.change(ctx, request, now, func(tx *sql.Tx, r Request) error {
		if who.Author != User && (who.Author != r.From.Author || who.Member != r.From.Member) {
			return fmt.Errorf("someone else made request %d, so you can't cancel it", r.ID)
		}
		if !r.State.Open() {
			return fmt.Errorf("request %d is already %s", r.ID, r.State)
		}
		return setState(ctx, tx, r.ID, Cancelled, now)
	})
}

// MarkDelivered is true only for the first that delivers a request, and false when it's
// no longer pending.
func (t *Threads) MarkDelivered(ctx context.Context, request int64, now time.Time) (bool, error) {
	first := false
	err := t.change(ctx, request, now, func(tx *sql.Tx, r Request) error {
		if r.State != Pending {
			return nil
		}
		first = true
		return setState(ctx, tx, r.ID, Delivered, now)
	})
	return first && err == nil, err
}

// MarkPasted saves the doorbell's first step. A request that ended just before still has
// its line in the pane, which needs Enter. It's false when this process of the agent has
// the line already, or the request's line got its Enter.
func (t *Threads) MarkPasted(ctx context.Context, request int64, pid int, started int64, now time.Time) (bool, error) {
	var pasted int64
	err := t.change(ctx, request, now, func(tx *sql.Tx, r Request) error {
		result, err := tx.ExecContext(ctx, `UPDATE requests SET pasted_at = ?1, pasted_pid = ?2, pasted_started = ?3, sent_at = NULL
			WHERE id = ?4 AND sent_at IS NULL AND NOT (pasted_pid IS ?2 AND pasted_started IS ?3)`,
			now.Unix(), pid, started, r.ID)
		if err != nil {
			return err
		}
		pasted, err = result.RowsAffected()
		return err
	})
	return pasted == 1 && err == nil, err
}

// MarkSent saves the second step, Enter, which delivers the request. The result is as
// that of MarkDelivered.
func (t *Threads) MarkSent(ctx context.Context, request int64, now time.Time) (bool, error) {
	first := false
	err := t.change(ctx, request, now, func(tx *sql.Tx, r Request) error {
		result, err := tx.ExecContext(ctx, `UPDATE requests SET sent_at = ? WHERE id = ? AND pasted_at IS NOT NULL AND sent_at IS NULL`,
			now.Unix(), r.ID)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n == 0 || r.State != Pending {
			return err
		}
		first = true
		return setState(ctx, tx, r.ID, Delivered, now)
	})
	return first && err == nil, err
}

// Waiting gives the pending requests of all agents that are in their panes, and those
// whose pasted line still needs Enter, the oldest first.
func (t *Threads) Waiting(ctx context.Context, now time.Time) ([]Waiting, error) {
	var waiting []Waiting
	err := t.store.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := refresh(ctx, tx, now); err != nil {
			return err
		}
		const here = `m.state = 'here' AND (r.state = 'pending' OR ` + needsEnter + `)`
		requests, err := loadRequests(ctx, tx, here)
		if err != nil {
			return err
		}
		waiting, err = load(ctx, tx, func(w *Waiting) []any { return []any{&w.Text, &w.Pasted} }, `
			SELECT p.text, CASE WHEN `+needsEnter+` THEN r.pasted_at ELSE 0 END
			FROM requests r JOIN posts p ON p.id = r.post_id JOIN members m ON m.id = r.member_id
			WHERE `+here+` ORDER BY r.id`)
		if err != nil {
			return err
		}
		names, err := loadNames(ctx, tx)
		for i := range waiting {
			w := &waiting[i]
			w.To = names.members[requests[i].Member]
			names.fill(requests[i:i+1], w.To.Tab)
			w.Request = requests[i]
		}
		return err
	})
	return waiting, err
}

// Requests gives these requests as they are now, such as those of one ask.
func (t *Threads) Requests(ctx context.Context, who Caller, ids ...int64) ([]Request, error) {
	var found []Request
	err := t.store.Tx(ctx, func(tx *sql.Tx) error {
		for _, id := range ids {
			r, err := findRequest(ctx, tx, id)
			if err != nil {
				return err
			}
			if err := mayRead(ctx, tx, who, r.Thread); err != nil {
				return err
			}
		}
		var err error
		found, err = requestsFor(ctx, tx, who.Tab, "r.id IN (SELECT value FROM json_each(?))", list(ids))
		return err
	})
	return found, err
}

// RequestsIn gives all requests of a thread.
func (t *Threads) RequestsIn(ctx context.Context, who Caller, thread int64) ([]Request, error) {
	var found []Request
	err := t.store.Tx(ctx, func(tx *sql.Tx) (err error) {
		if err := mayRead(ctx, tx, who, thread); err != nil {
			return err
		}
		found, err = requestsFor(ctx, tx, who.Tab, "p.thread_id = ?", thread)
		return err
	})
	return found, err
}

// OpenRequests gives the open requests to a tab's agents, also those from other tabs.
func (t *Threads) OpenRequests(ctx context.Context, tab int64) ([]Request, error) {
	var found []Request
	err := t.store.Tx(ctx, func(tx *sql.Tx) (err error) {
		found, err = requestsFor(ctx, tx, tab, "m.tab_id = ? AND r.state IN "+openStates, tab)
		return err
	})
	return found, err
}

// Refresh lets requests expire, and tells the askers of those and of agents that closed.
// It's true when it changed something.
func (t *Threads) Refresh(ctx context.Context, now time.Time) (bool, error) {
	var changed bool
	err := t.store.Tx(ctx, func(tx *sql.Tx) (err error) {
		changed, err = refresh(ctx, tx, now)
		return err
	})
	return changed && err == nil, err
}

// refresh adds only one note about a closed agent to a request. Nothing else adds notes
// to an open one. A note is raptorpack's word, so it has no tab's label, which can say
// anything.
func refresh(ctx context.Context, tx *sql.Tx, now time.Time) (bool, error) {
	type row struct {
		id, thread    int64
		name          string
		expired, gone bool
	}
	rows, err := load(ctx, tx, func(r *row) []any { return []any{&r.id, &r.thread, &r.name, &r.expired, &r.gone} }, `
		SELECT r.id, p.thread_id, m.name || CASE WHEN m.tab_id = t.tab_id THEN '' ELSE ' of another tab' END,
			r.expires_at <= ?1, m.state = 'gone'
		FROM requests r JOIN posts p ON p.id = r.post_id JOIN threads t ON t.id = p.thread_id JOIN members m ON m.id = r.member_id JOIN tabs mt ON mt.id = m.tab_id
		WHERE r.state IN `+openStates+` AND (r.expires_at <= ?1 OR m.state = 'gone' OR `+closed+`
			AND NOT EXISTS (SELECT 1 FROM posts WHERE request_id = r.id AND kind = 'note'))
		ORDER BY r.id`, now.Unix())
	if err != nil {
		return false, err
	}
	for _, r := range rows {
		var state RequestState
		text := fmt.Sprintf("%s isn't running. Request %d stays open until it expires, in case it comes back.", r.name, r.id)
		switch {
		case r.expired:
			state, text = Expired, fmt.Sprintf("Request %d to %s expired without an answer.", r.id, r.name)
		case r.gone:
			state, text = Failed, fmt.Sprintf("Request %d failed: %s ended and won't come back.", r.id, r.name)
		}
		if state != "" {
			if err := setState(ctx, tx, r.id, state, now); err != nil {
				return false, err
			}
		}
		note := Post{Thread: r.thread, Kind: KindNote, Request: r.id, Text: text}
		if _, err := addPost(ctx, tx, Caller{Author: Raptorpack}, note, now); err != nil {
			return false, err
		}
	}
	return len(rows) > 0, nil
}

// change refreshes first, so that a late call finds its request expired whether or not
// the daemon's own Refresh came before it.
func (t *Threads) change(ctx context.Context, request int64, now time.Time, do func(*sql.Tx, Request) error) error {
	return t.store.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := refresh(ctx, tx, now); err != nil {
			return err
		}
		r, err := findRequest(ctx, tx, request)
		if err != nil {
			return err
		}
		return do(tx, r)
	})
}

func setState(ctx context.Context, tx *sql.Tx, request int64, state RequestState, now time.Time) error {
	_, err := tx.ExecContext(ctx, `UPDATE requests SET state = ?, changed_at = ? WHERE id = ?`, state, now.Unix(), request)
	return err
}

// findRequest leaves the names out.
func findRequest(ctx context.Context, tx *sql.Tx, id int64) (Request, error) {
	found, err := loadRequests(ctx, tx, "r.id = ?", id)
	if err != nil {
		return Request{}, err
	}
	if len(found) == 0 {
		return Request{}, fmt.Errorf("%w %d", ErrNoRequest, id)
	}
	return found[0], nil
}

// requestsFor has the names as the tab own says them.
func requestsFor(ctx context.Context, tx *sql.Tx, own int64, where string, args ...any) ([]Request, error) {
	requests, err := loadRequests(ctx, tx, where, args...)
	if err != nil {
		return nil, err
	}
	names, err := loadNames(ctx, tx)
	names.fill(requests, own)
	return requests, err
}

// loadRequests takes a condition on requests r, their posts p and the agents asked m,
// and leaves the names out.
func loadRequests(ctx context.Context, tx *sql.Tx, where string, args ...any) ([]Request, error) {
	return load(ctx, tx, func(r *Request) []any {
		return []any{
			&r.ID, &r.Thread, &r.Post, &r.From.Author, &r.From.Member, &r.Member, &r.State, &r.Changed, &r.Expires, &r.Closed,
			&r.Report,
		}
	}, `SELECT r.id, p.thread_id, r.post_id, p.author, coalesce(p.member_id, 0), r.member_id, r.state, r.changed_at, r.expires_at,
			`+closed+`, p.author = 'raptorpack' AND EXISTS (SELECT 1 FROM routine_runs WHERE request_id = r.id AND reported)
		FROM requests r JOIN posts p ON p.id = r.post_id JOIN members m ON m.id = r.member_id JOIN tabs mt ON mt.id = m.tab_id
		WHERE `+where+` ORDER BY r.id`, args...)
}
