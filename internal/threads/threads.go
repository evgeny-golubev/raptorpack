package threads

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
)

type (
	Author   string
	PostKind string
)

const (
	Agent      Author = "agent"
	User       Author = "user"       // only from a raptorpack pane
	Unknown    Author = "unknown"    // everyone else
	Raptorpack Author = "raptorpack" // also for what the user's routines ask
	Routine    Author = "routine"    // an agent that a routine started, for its answer

	KindAsk    PostKind = "ask"
	KindSay    PostKind = "say"
	KindAnswer PostKind = "answer"
	KindHold   PostKind = "hold"
	KindNote   PostKind = "note" // raptorpack's own
)

// Caller is who speaks or reads. Only this decides what it may do.
//
// An unknown caller may read every thread, and answer and hold every request: its tab is
// only what it says, and it can be the agent that was asked. A plain Codex runs its
// commands outside its pane.
type Caller struct {
	Author Author // Raptorpack and Routine only within the daemon
	Member int64  // only an agent's
	Tab    int64  // an agent's is the one of its member. 0 when the caller has none
	Run    int64  // of a routine, which Ask gives the request in one transaction with the post
}

// Speaker is who wrote a post or asked.
type Speaker struct {
	Author Author
	Member int64  // only an agent's
	Name   string // only an agent's, as the reader calls it: claude-1, or backend/claude-1 in another tab
}

type Post struct {
	ID       int64
	Thread   int64
	From     Speaker
	Kind     PostKind
	Request  int64 // what an answer, a hold or a note is about, else 0
	Text     string
	At       int64     // in seconds since 1970
	Requests []Request // of an ask, one for each agent asked
}

type Thread struct {
	ID    int64
	Posts []Post // the oldest first
}

var errNoTab = errors.New("the tab of this call isn't known, so name it with --tab")

// Say adds a note for all who can read the thread. Thread 0 starts a new one.
func (t *Threads) Say(ctx context.Context, who Caller, thread int64, text string, now time.Time) (Post, error) {
	var post Post
	if err := checkText(text); err != nil {
		return post, err
	}
	err := t.store.Tx(ctx, func(tx *sql.Tx) error {
		tab, err := threadTab(ctx, tx, who, thread)
		if err != nil {
			return err
		}
		if thread == 0 {
			if thread, err = addThread(ctx, tx, tab); err != nil {
				return err
			}
		}
		post, err = addPost(ctx, tx, who, Post{Thread: thread, Kind: KindSay, Text: text}, now)
		return err
	})
	return post, err
}

// Read gives a thread with its posts after the post since.
func (t *Threads) Read(ctx context.Context, who Caller, thread, since int64) (Thread, error) {
	found := Thread{ID: thread}
	err := t.store.Tx(ctx, func(tx *sql.Tx) (err error) {
		if err := mayRead(ctx, tx, who, thread); err != nil {
			return err
		}
		found.Posts, err = loadPosts(ctx, tx, who.Tab, "p.thread_id = ? AND p.id > ?", thread, since)
		return err
	})
	return found, err
}

// ReadRequest gives only the post that asks and those about this request.
func (t *Threads) ReadRequest(ctx context.Context, who Caller, request int64) (Thread, error) {
	var found Thread
	err := t.store.Tx(ctx, func(tx *sql.Tx) error {
		r, err := findRequest(ctx, tx, request)
		if err != nil {
			return err
		}
		if err := mayRead(ctx, tx, who, r.Thread); err != nil {
			return err
		}
		found.ID = r.Thread
		found.Posts, err = loadPosts(ctx, tx, who.Tab, "p.id = ? OR p.request_id = ?", r.Post, request)
		return err
	})
	return found, err
}

// Latest gives the threads of the caller's tab, and those of other tabs that it was asked
// in, with their posts after the post since. The one with the newest post comes first.
func (t *Threads) Latest(ctx context.Context, who Caller, since int64, limit int) ([]Thread, error) {
	if who.Tab == 0 {
		return nil, errNoTab
	}
	var threads []Thread
	err := t.store.Tx(ctx, func(tx *sql.Tx) error {
		ids, err := load(ctx, tx, func(id *int64) []any { return []any{id} }, `
			SELECT t.id FROM threads t JOIN posts p ON p.thread_id = t.id
			WHERE (t.tab_id = ?1 OR t.id IN (SELECT thread_id FROM thread_guests WHERE member_id = ?2)) AND p.id > ?3
			GROUP BY t.id ORDER BY max(p.id) DESC LIMIT ?4`, who.Tab, who.Member, since, limit)
		if err != nil {
			return err
		}
		posts, err := loadPosts(ctx, tx, who.Tab, "p.thread_id IN (SELECT value FROM json_each(?)) AND p.id > ?", list(ids), since)
		for _, id := range ids {
			threads = append(threads, Thread{ID: id})
		}
		for _, p := range posts {
			thread := &threads[slices.Index(ids, p.Thread)]
			thread.Posts = append(thread.Posts, p)
		}
		return err
	})
	return threads, err
}

// list is for json_each.
func list(ids []int64) string {
	text, _ := json.Marshal(ids)
	return string(text)
}

// threadTab is the tab of a thread that the caller may go on in, or with thread 0 of a
// new one.
func threadTab(ctx context.Context, tx *sql.Tx, who Caller, thread int64) (int64, error) {
	if thread == 0 {
		if who.Tab == 0 {
			return 0, errNoTab
		}
		return who.Tab, nil
	}
	if err := mayRead(ctx, tx, who, thread); err != nil {
		return 0, err
	}
	var tab int64
	err := tx.QueryRowContext(ctx, `SELECT tab_id FROM threads WHERE id = ?`, thread).Scan(&tab)
	return tab, err
}

func mayRead(ctx context.Context, tx *sql.Tx, who Caller, thread int64) error {
	var inside bool
	err := tx.QueryRowContext(ctx, `SELECT tab_id = ? OR EXISTS (
		SELECT 1 FROM thread_guests WHERE thread_id = threads.id AND member_id = ?) FROM threads WHERE id = ?`,
		who.Tab, who.Member, thread).Scan(&inside)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("there is no thread t%d", thread)
	case err != nil:
		return err
	case inside || who.Author == User || who.Author == Unknown:
		return nil
	}
	return fmt.Errorf("thread t%d belongs to another tab, and nobody asked you in it", thread)
}

func addThread(ctx context.Context, tx *sql.Tx, tab int64) (int64, error) {
	result, err := tx.ExecContext(ctx, `INSERT INTO threads (tab_id) VALUES (?)`, tab)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

// addPost gives the post back with its ID, its time and who wrote it.
func addPost(ctx context.Context, tx *sql.Tx, who Caller, p Post, now time.Time) (Post, error) {
	result, err := tx.ExecContext(ctx, `INSERT INTO posts (thread_id, author, by_routine, member_id, kind, request_id, text, created_at)
		VALUES (?1, iif(?2 = 'routine', 'unknown', ?2), ?2 = 'routine', nullif(?3, 0), ?4, nullif(?5, 0), ?6, ?7)`,
		p.Thread, who.Author, who.Member, p.Kind, p.Request, p.Text, now.Unix())
	if err != nil {
		return Post{}, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return Post{}, err
	}
	posts, err := loadPosts(ctx, tx, who.Tab, "p.id = ?", id)
	if err != nil {
		return Post{}, err
	}
	return posts[0], nil
}

// loadPosts takes a condition on posts p, and gives the names as the tab own says them.
func loadPosts(ctx context.Context, tx *sql.Tx, own int64, where string, args ...any) ([]Post, error) {
	posts, err := load(ctx, tx, func(p *Post) []any {
		return []any{&p.ID, &p.Thread, &p.From.Author, &p.From.Member, &p.Kind, &p.Request, &p.Text, &p.At}
	}, `SELECT id, thread_id, iif(by_routine, 'routine', author), coalesce(member_id, 0), kind, coalesce(request_id, 0), text, created_at
		FROM posts p WHERE `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	requests, err := loadRequests(ctx, tx, "r.post_id IN (SELECT p.id FROM posts p WHERE "+where+")", args...)
	if err != nil {
		return nil, err
	}
	names, err := loadNames(ctx, tx)
	if err != nil {
		return nil, err
	}
	names.fill(requests, own)
	for i := range posts {
		p := &posts[i]
		p.From.Name = names.of(p.From.Member, own)
		for _, r := range requests {
			if r.Post == p.ID {
				p.Requests = append(p.Requests, r)
			}
		}
	}
	return posts, nil
}

type names struct {
	members map[int64]Member
	tabs    map[int64]string // the addresses
}

func loadNames(ctx context.Context, tx *sql.Tx) (names, error) {
	n := names{map[int64]Member{}, map[int64]string{}}
	members, err := loadMembers(ctx, tx, "")
	if err != nil {
		return n, err
	}
	for _, m := range members {
		n.members[m.ID] = m
	}
	rows, err := loadTabs(ctx, tx)
	if err != nil {
		return n, err
	}
	for _, row := range rows {
		n.tabs[row.id] = row.label
	}
	open, err := openTabs(ctx, tx)
	for _, tab := range open {
		n.tabs[tab.ID] = tab.Address
	}
	return n, err
}

// of is empty for who is no agent.
func (n names) of(member, own int64) string {
	m := n.members[member]
	if m.ID == 0 || m.Tab == own {
		return m.Name
	}
	return n.tabs[m.Tab] + "/" + m.Name
}

func (n names) fill(requests []Request, own int64) {
	for i := range requests {
		r := &requests[i]
		r.From.Name, r.Name = n.of(r.From.Member, own), n.of(r.Member, own)
	}
}
