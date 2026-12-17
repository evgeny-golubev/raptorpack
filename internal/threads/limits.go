package threads

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	maxHops    = 3
	maxRecent  = 30 // new requests a minute per sender
	maxOpen    = 20 // open requests per sender
	maxWakeups = 30 // an hour per agent
	MaxPost    = 200_000
	expireIn   = 24 * time.Hour
)

func checkText(text string) error {
	if strings.TrimSpace(text) == "" {
		return errors.New("the text is empty")
	}
	if len(text) > MaxPost {
		return fmt.Errorf("the text has %d bytes, and a post can have %d at most", len(text), MaxPost)
	}
	return nil
}

// checkRequests fails when the sender can't have this many new requests now. An agent
// is a sender of its own. The user and unknown callers count per tab.
func checkRequests(ctx context.Context, tx *sql.Tx, who Caller, tab int64, count int, now time.Time) error {
	var recent, open int
	err := tx.QueryRowContext(ctx, `
		SELECT count(*) FILTER (WHERE p.created_at > ?1), count(*) FILTER (WHERE r.state IN `+openStates+`)
		FROM requests r JOIN posts p ON p.id = r.post_id JOIN threads t ON t.id = p.thread_id
		WHERE p.author = ?2 AND (p.member_id = ?3 OR p.member_id IS NULL AND t.tab_id = ?4)`,
		now.Add(-time.Minute).Unix(), who.Author, who.Member, tab).Scan(&recent, &open)
	switch {
	case err != nil:
		return err
	case open+count > maxOpen:
		return fmt.Errorf("at most %d requests can be open at once, and you have %d: wait for answers or cancel some", maxOpen, open)
	case recent+count > maxRecent:
		return fmt.Errorf("at most %d requests a minute, and you made %d: try again in a minute", maxRecent, recent)
	}
	return nil
}

// nextHop counts one more than the request that the caller works on. An unknown caller
// can be any agent of its tab, such as a plain Codex, which runs commands outside its pane.
func nextHop(ctx context.Context, tx *sql.Tx, who Caller, own int64) (int, error) {
	var hop int
	err := tx.QueryRowContext(ctx, `
		SELECT coalesce(max(r.hops), 0) + 1 FROM requests r JOIN members m ON m.id = r.member_id
		WHERE r.state = 'delivered' AND (m.id = ?1 OR ?2 AND m.tab_id = ?3)`,
		who.Member, who.Author == Unknown, own).Scan(&hop)
	if err == nil && hop > maxHops {
		err = fmt.Errorf("an ask can lead to another one, but only %d in a row: answer the open request first", maxHops)
	}
	return hop, err
}

// Wake counts a wake-up of an agent. It's false, and counts nothing, when the agent had
// all that it can have in an hour.
func (t *Threads) Wake(ctx context.Context, member int64, now time.Time) (bool, error) {
	var woken int64
	err := t.store.Tx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `INSERT INTO wakeups (member_id, at) SELECT ?1, ?2
			WHERE (SELECT count(*) FROM wakeups WHERE member_id = ?1 AND at > ?3) < ?4`,
			member, now.Unix(), now.Add(-time.Hour).Unix(), maxWakeups)
		if err != nil {
			return err
		}
		woken, err = result.RowsAffected()
		return err
	})
	return woken == 1, err
}
