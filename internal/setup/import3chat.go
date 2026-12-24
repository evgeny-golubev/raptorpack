package setup

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/store"
)

func v3Chat(home, file string) string { return filepath.Join(v3State(home), "chat", file) }

// v3Tab is a line of tabs.jsonl. Its key is the instance and window that it had
// first, such as i1/w1, and stays when Rex restarts.
type v3Tab struct {
	Key       string          `json:"key"`
	Instance  string          `json:"instance"`
	SessionID string          `json:"session_id"`
	Session   string          `json:"session"`
	Window    string          `json:"window_id"`
	Label     string          `json:"label"`
	Position  float64         `json:"position"`
	Ended     float64         `json:"ended"`
	Closed    bool            `json:"closed"`
	Members   json.RawMessage `json:"members"` // an empty list may be {}
}

type v3Member struct {
	Name   string `json:"name"`
	Role   string `json:"role"`
	State  string `json:"state"`
	Block  string `json:"block"`
	Folder string `json:"folder"`
}

// v3Post is a line of posts.jsonl.
type v3Post struct {
	N      float64 `json:"n"`
	Thread float64 `json:"thread"`
	Tab    string  `json:"tab"`
	Kind   string  `json:"kind"`
	From   struct {
		Author string `json:"author"`
		Tab    string `json:"tab"`
		Name   string `json:"name"`
	} `json:"from"`
	Text string  `json:"text"`
	At   float64 `json:"at"`
	Part string  `json:"part"` // v1/WORKSPACE/THREAD or v2/ID, in the posts that RaptorPack 3 imported
}

// findV3Chats offers the threads of RaptorPack 3, by tab.
func (v1 *v1Data) findV3Chats(ctx context.Context, p paths.Paths, now time.Time) {
	tabs, ok := readV3Chat(v1, v3Chat(p.Home, "tabs.jsonl"), func(t v3Tab) string { return t.Key })
	if !ok {
		return
	}
	posts, ok := readV3Chat(v1, v3Chat(p.Home, "posts.jsonl"), func(post v3Post) float64 {
		if post.Thread < 1 {
			return 0
		}
		return post.N
	})
	if !ok || len(posts) == 0 {
		return
	}
	byID, imported, err := store.Threads(ctx, p.Database())
	if err != nil {
		v1.skip("the chats of RaptorPack 3, since %v", err)
		return
	}

	threads, parts := map[int][]v3Post{}, map[int]string{}
	for _, n := range slices.Sorted(maps.Keys(posts)) {
		post := posts[n]
		id := int(post.Thread)
		parts[id] = cmp.Or(parts[id], post.Part)
		if post.Kind != "note" {
			threads[id] = append(threads[id], post)
		}
	}
	v1.v3Threads = map[string]bool{}
	old := map[string]*store.OldTab{}
	var order []*store.OldTab
	for _, id := range slices.Sorted(maps.Keys(threads)) {
		posts, key := threads[id], fmt.Sprintf("v3/%d", id)
		if _, there := imported[key]; there {
			continue
		}
		// Of a thread that is there already, only what was said in RaptorPack 3 is new.
		v1Key, fromV1 := strings.CutPrefix(parts[id], "v1/")
		switch times, there := imported[v1Key]; {
		case fromV1 && !there:
			key = v1Key
		case fromV1: // an earlier import may have taken what is new too
			posts = slices.DeleteFunc(posts, func(p v3Post) bool { return p.Part != "" || slices.Contains(times, int64(p.At)) })
		case in20(parts[id], posts, byID):
			posts = slices.DeleteFunc(posts, func(p v3Post) bool { return p.Part != "" })
		}
		if len(posts) == 0 {
			continue
		}
		name := posts[0].Tab
		tab := old[name]
		if tab == nil {
			made, ok := v3OldTab(tabs[name], now)
			if !ok && fromV1 {
				workspace, _, _ := strings.Cut(v1Key, "/")
				made, ok = v1TabOf(p.Home, workspace, now)
			}
			if !ok {
				instance, window, _ := strings.Cut(name, "/")
				made = store.OldTab{Instance: instance, Window: window, Label: window, Ended: now.Unix(), Closed: true}
			}
			tab = &made
			old[name], order = tab, append(order, tab)
		}
		addV3Thread(tab, key, posts)
		v1.v3Threads[key] = true
	}
	for _, tab := range order {
		v1.offerChat(p, len(tab.Threads), *tab)
	}
}

// in20 tells whether the thread that RaptorPack 3 imported as part, v2/ID, is still
// in the database. A database made since can have another thread with that number.
func in20(part string, posts []v3Post, byID map[int][]int64) bool {
	number, _ := strings.CutPrefix(part, "v2/")
	id, err := strconv.Atoi(number)
	return err == nil && slices.ContainsFunc(posts, func(p v3Post) bool { return p.Part != "" && slices.Contains(byID[id], int64(p.At)) })
}

// readV3Chat gives the last record of each key. One without a key is broken. A
// cut last line isn't: RaptorPack 3 may be writing it. It tells whether the file
// could be read, or is missing.
func readV3Chat[K cmp.Ordered, T any](v1 *v1Data, path string, key func(T) K) (map[K]T, bool) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, true
	}
	v1.foundV3 = true
	if err != nil {
		v1.skip("%s, which can't be read: %v", path, err)
		return nil, false
	}
	records, bad := map[K]T{}, 0
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var record T
		var none K
		if json.Unmarshal([]byte(line), &record) == nil && key(record) > none {
			records[key(record)] = record
		} else if i < len(lines)-1 {
			bad++
		}
	}
	if bad > 0 {
		v1.skip("%d broken %s of %s", bad, plural(bad, "line"), path)
	}
	return records, true
}

// v3OldTab has the names wait for their agents, as v1Tab does.
func v3OldTab(t v3Tab, now time.Time) (store.OldTab, bool) {
	tab := store.OldTab{
		Instance: t.Instance, SessionID: t.SessionID, Session: t.Session, Window: t.Window, Label: t.Label,
		Position: int(t.Position), Ended: cmp.Or(int64(t.Ended), now.Unix()), Closed: t.Closed,
	}
	members, _ := v1Value[[]v3Member](t.Members)
	for _, m := range members {
		agent, number, ok := splitName(m.Name)
		if !ok || hasMember(tab, agent, number) {
			continue
		}
		role, state := oldRole(m.Role)
		if m.State == "gone" {
			state = "gone"
		}
		tab.Members = append(tab.Members, store.OldMember{
			Agent: agent, Number: number, Role: role, State: state, Block: m.Block, Folder: m.Folder,
		})
	}
	return tab, tab.Instance != "" && tab.Window != ""
}

// v1TabOf is the tab that 1.x has for a workspace. RaptorPack 3 has none for the
// chats that it imported from there.
func v1TabOf(home, workspace string, now time.Time) (store.OldTab, bool) {
	state, _ := new(v1Data).readObject(filepath.Join(v1Flow(home), "workspaces.json"))
	return v1Tab(v1Object[map[string]json.RawMessage](state["workspaces"])[workspace], now)
}

func splitName(name string) (agent string, number int, ok bool) {
	match := v1Name.FindStringSubmatch(name)
	if match == nil {
		return "", 0, false
	}
	number, _ = strconv.Atoi(match[2])
	return match[1], number, true
}

// addV3Thread keeps the name of an author who isn't an agent of this tab in front
// of the text, since another tab can have an agent of the same name.
func addV3Thread(tab *store.OldTab, key string, posts []v3Post) {
	thread := store.OldThread{Key: key}
	for _, p := range posts {
		post := store.OldPost{Text: p.Text, At: int64(p.At)}
		agent, number, ok := splitName(p.From.Name)
		switch {
		case p.From.Author == "user":
			post.Text = "user: " + p.Text
		case p.From.Author != "agent":
		case p.From.Tab != p.Tab:
			post.Text = p.From.Name + " of another tab: " + p.Text
		case !ok:
			post.Text = cmp.Or(p.From.Name, "?") + ": " + p.Text
		default:
			post.Agent, post.Number = agent, number
			if !hasMember(*tab, agent, number) {
				tab.Members = append(tab.Members, store.OldMember{Agent: agent, Number: number, Role: "plain", State: "gone"})
			}
		}
		thread.Posts = append(thread.Posts, post)
	}
	tab.Threads = append(tab.Threads, thread)
}
