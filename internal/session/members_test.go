package session

import "testing"

func TestSelect(t *testing.T) {
	members := []Member{{Block: "a"}, {Block: "b"}, {Block: "hub"}}
	for _, c := range []struct{ name, pinned, focused, last, want string }{
		{"the focused one", "", "b", "a", "b"},
		{"a shell in focus keeps the last one", "", "shell", "b", "b"},
		{"the pinned one wins", "hub", "b", "a", "hub"},
		{"a pinned one that left", "gone", "b", "a", "b"},
		{"else the first", "gone", "self", "gone", "a"},
		{"nothing known", "", "", "", "a"},
	} {
		equal(t, c.name, Select(members, c.pinned, c.focused, c.last), c.want)
	}
	equal(t, "no members", Select(nil, "a", "a", "a"), "")
}
