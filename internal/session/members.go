package session

import "slices"

// Select is the block ID of the member that the tab shows: the pinned one, else
// the focused one, else the last one shown, else the first. One that is no longer
// a member doesn't count. It is empty without members.
func Select(members []Member, pinned, focused, last string) string {
	for _, block := range []string{pinned, focused, last} {
		if slices.ContainsFunc(members, func(m Member) bool { return m.Block == block }) {
			return block
		}
	}
	if len(members) == 0 {
		return ""
	}
	return members[0].Block
}
