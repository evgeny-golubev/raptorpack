// Package threads keeps the agents' conversation: who is in which tab and under
// what name, and what they ask each other.
package threads

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/store"
)

type Threads struct {
	store *store.Store
}

func New(s *store.Store) *Threads { return &Threads{s} }

// Seen is all that Rex has at one moment.
type Seen struct {
	Connected bool   // false while something of it is missing, since what's missing counts as closed
	Instance  string // the Rex Server's
	Tabs      []SeenTab
}

type SeenTab struct {
	ID        string // Rex's
	Label     string
	SessionID string
	Session   string // its label
	Position  int    // in the session
	Panes     []SeenPane
}

// SeenPane is any pane of the tab, in a split or a float, but those that never
// count as an agent's.
type SeenPane struct {
	ID      string
	Folder  string // also without an agent
	Hub     bool   // by its label: its agent has no name unless AddHub gave it one
	Unknown bool   // Rex or ps couldn't tell what runs there, so nothing changes
	Agent   string // an agent.Kind, or empty
	PID     int
	Started int64
}

// Tab is an open tab.
type Tab struct {
	ID      int64  // ours, which outlives a restart of Rex
	RexID   string // only until Rex restarts
	Session string // its label
	Label   string
	Address string // how agents call it: its label, or session/label when others have that too
}

type (
	Role  string
	State string
)

const (
	Plain   Role = "plain"
	Hub     Role = "hub"
	Partner Role = "partner"

	Here State = "here" // in its pane
	Away State = "away" // its name waits for it
	Gone State = "gone" // for good
)

// Member is an agent with its name in a tab. When it's away, its pane, process and
// folder are the last ones.
type Member struct {
	ID      int64
	Tab     int64
	Name    string // such as claude-1
	Agent   string
	Role    Role
	State   State
	Block   string
	PID     int // 0 when it ended with its tab or Rex, or never ran
	Started int64
	Folder  string
}

// lost tells that its pane may come back as another one, after a restart of Rex.
func (m *Member) lost() bool { return m.State == Away && m.Role == Plain && m.PID == 0 }

type tabRow struct {
	id                                          int64
	instance, sessionID, session, window, label string
	position                                    int
	ended                                       int64 // 0 while it's open
	closed                                      bool
}

// Sync brings the tabs and their agents up to date. It writes only what changed, so
// it can be called after every change in Rex.
//
// An agent that ended keeps its name for the next one of its kind in that pane.
// After a restart of Rex a name also goes to another pane, when its own didn't
// come back.
func (t *Threads) Sync(ctx context.Context, seen Seen, now time.Time) error {
	if !seen.Connected {
		return nil
	}
	return t.store.Tx(ctx, func(tx *sql.Tx) error {
		tabs, err := loadTabs(ctx, tx)
		if err != nil {
			return err
		}
		members, err := loadMembers(ctx, tx, "")
		if err != nil {
			return err
		}
		oldTabs, oldMembers := slices.Clone(tabs), slices.Clone(members)

		endTabs(tabs, seen, now.Unix())
		leaveTabs(members, tabs, seen.Instance)
		tabs = bind(tabs, members, seen)
		ids := make([]int64, len(seen.Tabs)) // by the place in seen.Tabs
		for i, row := range tabs {
			if i >= len(oldTabs) || row != oldTabs[i] {
				if row.id, err = saveTab(ctx, tx, row); err != nil {
					return err
				}
			}
			if at := seen.tab(row.window); at >= 0 && row.ended == 0 {
				ids[at] = row.id
			}
		}

		// All that leave come first, since a pane can be in another tab now.
		for i := range members {
			m := &members[i]
			if at := slices.Index(ids, m.Tab); at >= 0 && m.State == Here {
				stay(m, seen.Tabs[at].Panes)
			}
			if *m != oldMembers[i] {
				if err := saveMember(ctx, tx, *m); err != nil {
					return err
				}
			}
		}
		for i, tab := range seen.Tabs {
			if err := join(ctx, tx, ids[i], tab.Panes, members); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s Seen) tab(id string) int {
	return slices.IndexFunc(s.Tabs, func(t SeenTab) bool { return t.ID == id })
}

// endTabs ends what Rex no longer has. A tab that went without its session was
// closed. One that went with it, or with Rex, can come back.
func endTabs(tabs []tabRow, seen Seen, now int64) {
	for i := range tabs {
		row := &tabs[i]
		current := row.instance == seen.Instance
		if row.ended != 0 || current && seen.tab(row.window) >= 0 {
			continue
		}
		row.ended = now
		row.closed = current && slices.ContainsFunc(seen.Tabs, func(t SeenTab) bool { return t.SessionID == row.sessionID })
	}
}

// leaveTabs lets the agents of ended tabs leave. Hub runs don't come back after a
// restart of Rex, except for partners.
func leaveTabs(members []Member, tabs []tabRow, instance string) {
	for i := range members {
		m := &members[i]
		row := tabs[slices.IndexFunc(tabs, func(r tabRow) bool { return r.id == m.Tab })]
		switch {
		case row.instance != instance && m.Role == Hub && m.State != Gone:
			m.State, m.PID, m.Started = Gone, 0, 0
		case row.ended != 0 && m.State == Here:
			m.State, m.PID, m.Started = Away, 0, 0
		}
	}
}

// bind puts each tab that Rex has into its row: the one it had, one from before a
// restart of Rex, or a new one at the end.
func bind(tabs []tabRow, members []Member, seen Seen) []tabRow {
	rows := make([]int, len(seen.Tabs))
	for i, tab := range seen.Tabs {
		rows[i] = slices.IndexFunc(tabs, func(r tabRow) bool { return r.instance == seen.Instance && r.window == tab.ID })
	}
	match(rows, tabs, members, seen)
	for i, tab := range seen.Tabs {
		if rows[i] < 0 {
			rows[i] = len(tabs)
			tabs = append(tabs, tabRow{})
		}
		tabs[rows[i]] = tabRow{
			id: tabs[rows[i]].id, instance: seen.Instance, sessionID: tab.SessionID, session: tab.Session,
			window: tab.ID, label: tab.Label, position: tab.Position,
		}
	}
	return tabs
}

// match finds the rows from before a restart of Rex for the tabs that have none. The
// best fit of all comes first, so that a tab doesn't take the row of its twin. Rex
// gives a pane its old ID again, so a known pane says more than the labels.
func match(rows []int, tabs []tabRow, members []Member, seen Seen) {
	type fit struct {
		tab, row, panes, folders int
		ended                    int64
		samePlace                int
	}
	var fits []fit
	for i, tab := range seen.Tabs {
		if rows[i] >= 0 {
			continue
		}
		for j, row := range tabs {
			if row.closed || row.instance == seen.Instance {
				continue
			}
			f := fit{tab: i, row: j, ended: row.ended}
			f.panes, f.folders = known(tab.Panes, members, row.id)
			if row.position == tab.Position {
				f.samePlace = 1
			}
			name := ownLabel(tab.Label)
			sameLabels := row.session == tab.Session && ownLabel(row.label) == name
			if f.panes > 0 || sameLabels && (name != "" || f.folders > 0 || f.samePlace > 0) {
				fits = append(fits, f)
			}
		}
	}
	slices.SortFunc(fits, func(a, b fit) int {
		return cmp.Or(cmp.Compare(b.panes, a.panes), cmp.Compare(b.folders, a.folders), cmp.Compare(b.ended, a.ended),
			cmp.Compare(b.samePlace, a.samePlace), cmp.Compare(a.tab, b.tab), cmp.Compare(a.row, b.row))
	})
	for _, f := range fits {
		if rows[f.tab] < 0 && !slices.Contains(rows, f.row) {
			rows[f.tab] = f.row
		}
	}
}

// known counts the panes and folders of a row's last agents that are in the tab.
func known(panes []SeenPane, members []Member, row int64) (blocks, folders int) {
	found := map[string]bool{}
	for _, m := range members {
		if m.Tab != row || m.PID != 0 {
			continue
		}
		if paneIn(panes, m.Block) != nil {
			blocks++
		}
		if m.Folder != "" && !found[m.Folder] &&
			slices.ContainsFunc(panes, func(p SeenPane) bool { return p.Folder == m.Folder }) {
			found[m.Folder] = true
			folders++
		}
	}
	return blocks, folders
}

var defaultLabel = regexp.MustCompile(`^Window [0-9A-Fa-f]+$`)

// ownLabel is empty for a label that Rex made up.
func ownLabel(label string) string {
	if defaultLabel.MatchString(label) {
		return ""
	}
	return label
}

func paneIn(panes []SeenPane, id string) *SeenPane {
	i := slices.IndexFunc(panes, func(p SeenPane) bool { return p.ID == id })
	if i < 0 {
		return nil
	}
	return &panes[i]
}

// stay updates a member that is still in its pane, or lets it leave.
func stay(m *Member, panes []SeenPane) {
	p := paneIn(panes, m.Block)
	switch {
	case p == nil:
		m.State = Away
	case p.Unknown || p.Agent == "" && m.Role != Plain: // a Hub agent ends with its pane
	case p.Agent != m.Agent:
		m.State = Away
	default:
		m.enter(*p)
	}
}

func (m *Member) enter(p SeenPane) {
	m.State, m.Block, m.PID, m.Started = Here, p.ID, p.PID, p.Started
	m.Folder = cmp.Or(p.Folder, m.Folder)
}

// join gives the agents in a tab that aren't members yet their name.
func join(ctx context.Context, tx *sql.Tx, tab int64, panes []SeenPane, members []Member) error {
	var waiting []SeenPane
	for _, p := range panes {
		if p.Agent != "" && !p.Unknown &&
			!slices.ContainsFunc(members, func(m Member) bool { return m.State == Here && m.Block == p.ID }) {
			waiting = append(waiting, p)
		}
	}
	// Each rule goes through all panes before the next one, so that no agent takes the
	// name of one that fits better.
	for _, its := range []func(*Member, SeenPane) bool{
		func(m *Member, p SeenPane) bool { return m.State == Away && m.Block == p.ID },
		func(m *Member, p SeenPane) bool {
			return !p.Hub && m.lost() && paneIn(panes, m.Block) == nil && m.Folder == p.Folder
		},
		func(m *Member, p SeenPane) bool { return !p.Hub && m.lost() && paneIn(panes, m.Block) == nil },
	} {
		var left []SeenPane
		for _, p := range waiting {
			i := slices.IndexFunc(members, func(m Member) bool { return m.Tab == tab && m.Agent == p.Agent && its(&m, p) })
			if i < 0 {
				left = append(left, p)
				continue
			}
			members[i].enter(p)
			if err := saveMember(ctx, tx, members[i]); err != nil {
				return err
			}
		}
		waiting = left
	}
	for _, p := range waiting {
		m := Member{Tab: tab, Agent: p.Agent, Role: Plain}
		if p.Hub {
			// It has a name only when it comes from another tab.
			i := slices.IndexFunc(members, func(m Member) bool {
				return m.Block == p.ID && m.Agent == p.Agent && m.Role != Plain && m.State != Gone
			})
			if i < 0 {
				continue
			}
			m.Role = members[i].Role
		}
		m.enter(p)
		if _, err := addMember(ctx, tx, m); err != nil {
			return err
		}
	}
	return nil
}

// AddHub gives a new Hub agent its name, before it has a pane.
func (t *Threads) AddHub(ctx context.Context, tab int64, agent string, role Role, folder string) (Member, error) {
	m := Member{Tab: tab, Agent: agent, Role: role, State: Away, Folder: folder}
	err := t.store.Tx(ctx, func(tx *sql.Tx) (err error) {
		m, err = addMember(ctx, tx, m)
		return err
	})
	return m, err
}

// SetPane tells the pane that was opened for a Hub agent, also for a partner that
// comes back. The next Sync that finds the agent there has it here.
func (t *Threads) SetPane(ctx context.Context, member int64, block string) error {
	return t.store.Tx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE members SET state = 'away', block_id = ?, pid = 0, started = 0
			WHERE id = ? AND role <> 'plain' AND state <> 'gone'`, block, member)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n == 1 {
			return err
		}
		return fmt.Errorf("no Hub agent %d that can come back", member)
	})
}

// TabOf is the open tab with Rex's ID, or the zero tab.
func (t *Threads) TabOf(ctx context.Context, rexID string) (Tab, error) {
	var found Tab
	err := t.store.Tx(ctx, func(tx *sql.Tx) error {
		tabs, err := openTabs(ctx, tx)
		if i := slices.IndexFunc(tabs, func(tab Tab) bool { return tab.RexID == rexID }); i >= 0 {
			found = tabs[i]
		}
		return err
	})
	return found, err
}

// MemberIn is the agent here in a pane, or the zero member.
func (t *Threads) MemberIn(ctx context.Context, block string) (Member, error) {
	var found Member
	err := t.store.Tx(ctx, func(tx *sql.Tx) error {
		members, err := loadMembers(ctx, tx, "WHERE state = 'here' AND block_id = ?", block)
		if len(members) > 0 {
			found = members[0]
		}
		return err
	})
	return found, err
}

// Members are a tab's, also those that are away, in the order in which they came.
func (t *Threads) Members(ctx context.Context, tab int64) ([]Member, error) {
	var members []Member
	err := t.store.Tx(ctx, func(tx *sql.Tx) (err error) {
		members, err = membersOf(ctx, tx, tab)
		return err
	})
	return members, err
}

func (t *Threads) FindTab(ctx context.Context, address string) (Tab, error) {
	var found Tab
	err := t.store.Tx(ctx, func(tx *sql.Tx) (err error) {
		found, err = findTab(ctx, tx, address)
		return err
	})
	return found, err
}

// FindMember takes a name in the caller's own tab, such as codex-1, or one with
// another tab's address before it, such as backend/codex-1.
func (t *Threads) FindMember(ctx context.Context, own int64, address string) (Member, error) {
	var found Member
	err := t.store.Tx(ctx, func(tx *sql.Tx) (err error) {
		found, err = findMember(ctx, tx, own, address)
		return err
	})
	return found, err
}

func findTab(ctx context.Context, tx *sql.Tx, address string) (Tab, error) {
	tabs, err := openTabs(ctx, tx)
	if err != nil {
		return Tab{}, err
	}
	var full, short []Tab
	for _, t := range tabs {
		if t.Session+"/"+t.Label == address {
			full = append(full, t)
		}
		if t.Label == address {
			short = append(short, t)
		}
	}
	found := full
	if full == nil { // a label can look like another tab's session/label
		found = short
	}
	if len(found) == 1 {
		return found[0], nil
	}
	possible := found
	if found == nil {
		possible = tabs
	}
	var addresses []string
	for _, t := range possible {
		addresses = append(addresses, fmt.Sprintf("%q", t.Address))
	}
	slices.Sort(addresses)
	addresses = slices.Compact(addresses)
	switch {
	case len(tabs) == 0:
		return Tab{}, errors.New("no tab is known yet")
	case found == nil:
		return Tab{}, fmt.Errorf("no tab %q, only %s", address, strings.Join(addresses, ", "))
	case len(addresses) == 1:
		return Tab{}, fmt.Errorf("%d tabs are called %s, so one needs another label", len(found), addresses[0])
	}
	return Tab{}, fmt.Errorf("%d tabs are called %q: %s", len(found), address, strings.Join(addresses, ", "))
}

func findMember(ctx context.Context, tx *sql.Tx, own int64, address string) (Member, error) {
	name, where := address, "this tab"
	if i := strings.LastIndex(address, "/"); i >= 0 {
		tab, err := findTab(ctx, tx, address[:i])
		if err != nil {
			return Member{}, err
		}
		own, name, where = tab.ID, address[i+1:], fmt.Sprintf("the tab %q", tab.Address)
	}
	members, err := membersOf(ctx, tx, own)
	if err != nil {
		return Member{}, err
	}
	var here []string
	for _, m := range members {
		if m.Name == name {
			return m, nil
		}
		if m.State == Here {
			here = append(here, m.Name)
		}
	}
	if here == nil {
		return Member{}, fmt.Errorf("no agent %q in %s, which has none now", name, where)
	}
	return Member{}, fmt.Errorf("no agent %q in %s, only %s", name, where, strings.Join(here, ", "))
}

func openTabs(ctx context.Context, tx *sql.Tx) ([]Tab, error) {
	rows, err := loadTabs(ctx, tx)
	if err != nil {
		return nil, err
	}
	var tabs []Tab
	for _, r := range rows {
		if r.ended == 0 {
			tabs = append(tabs, Tab{ID: r.id, RexID: r.window, Session: r.session, Label: r.label})
		}
	}
	for i := range tabs {
		t := &tabs[i]
		t.Address = t.Label
		if slices.ContainsFunc(tabs, func(other Tab) bool {
			return other.ID != t.ID && (other.Label == t.Label || other.Session+"/"+other.Label == t.Label)
		}) {
			t.Address = t.Session + "/" + t.Label
		}
	}
	return tabs, nil
}

func membersOf(ctx context.Context, tx *sql.Tx, tab int64) ([]Member, error) {
	return loadMembers(ctx, tx, "WHERE tab_id = ? AND state <> 'gone'", tab)
}

func loadTabs(ctx context.Context, tx *sql.Tx) ([]tabRow, error) {
	return load(ctx, tx, func(r *tabRow) []any {
		return []any{&r.id, &r.instance, &r.sessionID, &r.session, &r.window, &r.label, &r.position, &r.ended, &r.closed}
	}, `SELECT id, instance_id, session_id, session_label, window_id, label, position, coalesce(ended_at, 0), closed
		FROM tabs ORDER BY id`)
}

func loadMembers(ctx context.Context, tx *sql.Tx, where string, args ...any) ([]Member, error) {
	return load(ctx, tx, func(m *Member) []any {
		return []any{&m.ID, &m.Tab, &m.Name, &m.Agent, &m.Role, &m.State, &m.Block, &m.PID, &m.Started, &m.Folder}
	}, `SELECT id, tab_id, name, agent, role, state, block_id, pid, started, folder FROM members `+where+` ORDER BY id`, args...)
}

func load[T any](ctx context.Context, tx *sql.Tx, fields func(*T) []any, query string, args ...any) ([]T, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var all []T
	for rows.Next() {
		var one T
		if err := rows.Scan(fields(&one)...); err != nil {
			return nil, err
		}
		all = append(all, one)
	}
	return all, rows.Err()
}

// saveTab adds a row without an ID, and gives the ID.
func saveTab(ctx context.Context, tx *sql.Tx, r tabRow) (int64, error) {
	if r.id == 0 {
		result, err := tx.ExecContext(ctx, `INSERT INTO tabs (instance_id, session_id, session_label, window_id, label, position)
			VALUES (?, ?, ?, ?, ?, ?)`, r.instance, r.sessionID, r.session, r.window, r.label, r.position)
		if err != nil {
			return 0, err
		}
		return result.LastInsertId()
	}
	_, err := tx.ExecContext(ctx, `UPDATE tabs SET instance_id = ?, session_id = ?, session_label = ?, window_id = ?,
		label = ?, position = ?, ended_at = nullif(?, 0), closed = ? WHERE id = ?`,
		r.instance, r.sessionID, r.session, r.window, r.label, r.position, r.ended, r.closed, r.id)
	return r.id, err
}

func saveMember(ctx context.Context, tx *sql.Tx, m Member) error {
	_, err := tx.ExecContext(ctx, `UPDATE members SET state = ?, block_id = ?, pid = ?, started = ?, folder = ? WHERE id = ?`,
		m.State, m.Block, m.PID, m.Started, m.Folder, m.ID)
	return err
}

// addMember gives a new agent its tab's next number.
func addMember(ctx context.Context, tx *sql.Tx, m Member) (Member, error) {
	err := tx.QueryRowContext(ctx, `INSERT INTO members (tab_id, agent, number, role, state, block_id, pid, started, folder)
		SELECT ?1, ?2, coalesce(max(number), 0) + 1, ?3, ?4, ?5, ?6, ?7, ?8 FROM members WHERE tab_id = ?1 AND agent = ?2
		RETURNING id, name`, m.Tab, m.Agent, m.Role, m.State, m.Block, m.PID, m.Started, m.Folder).Scan(&m.ID, &m.Name)
	return m, err
}
