package changes

import "context"

// maxFiles is how many files of one scope go into the snapshot.
const maxFiles = 300

// Data is what the Changes tab shows of one agent.
type Data struct {
	Root   string  `json:"root"`
	Branch string  `json:"branch"`          // empty outside a repository
	Error  string  `json:"error,omitempty"` // when git can't tell
	Scopes []Scope `json:"scopes"`
}

// Scope is one of the lists that the tab switches between.
type Scope struct {
	ID      string `json:"id"` // turn, uncommitted, branch or pr
	Name    string `json:"name"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Note    string `json:"note,omitempty"`    // for when there are no files
	Problem string `json:"problem,omitempty"` // why there are no files, or why they may be old
	Versus  string `json:"versus,omitempty"`
	Files   []File `json:"files"`
	More    int    `json:"more,omitempty"` // files left out
	Base    string `json:"-"`              // the commit for files with the mode "base"
}

// File is one changed file of a scope.
type File struct {
	Path  string `json:"path"` // from the top of the repository, if it's in there
	Mark  string `json:"mark"` // git's letter for the change
	From  string `json:"from,omitempty"`
	Mode  string `json:"-"`
	Patch string `json:"-"` // only in Last Turn
}

var scopeIDs = map[scope]string{lastTurn: "turn", uncommitted: "uncommitted", onBranch: "branch", onPR: "pr"}

// Read lists every scope there is for c. pr is the last Read's lookup, which it
// returns asked again when due. It asks gh, so it can take a while.
func Read(ctx context.Context, c Context, pr Lookup) (Data, Lookup) {
	folder := folderOf(c)
	d := Data{Root: folder}
	s, err := readStatus(ctx, folder)
	if err != nil {
		d.Error = err.Error()
	}
	d.Branch = s.branch

	at := place{folder, s.branch}
	if pr.place != at {
		pr = Lookup{}
	}
	if pr.due(s) {
		pr = pr.again(ctx, at)
	}

	turn, err := list(ctx, c, s, pr.found, lastTurn)
	d.Scopes = append(d.Scopes, scopeOf(turn, err))
	for _, want := range turn.scopes[1:] {
		l, err := list(ctx, c, s, pr.found, want)
		d.Scopes = append(d.Scopes, scopeOf(l, err))
	}
	return d, pr
}

func scopeOf(l listing, err error) Scope {
	out := Scope{
		ID: scopeIDs[l.scope], Name: string(l.scope), Added: l.added, Removed: l.removed,
		Problem: l.problem, Versus: l.versus, Base: l.base,
	}
	if err != nil {
		out.Problem = err.Error()
	}
	rows := l.merged
	if rows == nil {
		for _, g := range l.groups {
			rows = append(rows, g.rows...)
		}
	}
	if len(rows) == 0 {
		out.Note = l.note
	}
	if len(rows) > maxFiles {
		out.More = len(rows) - maxFiles
		rows = rows[:maxFiles]
	}
	out.Files = make([]File, 0, len(rows))
	for _, r := range rows {
		out.Files = append(out.Files, File{Path: r.path, Mark: r.mark, From: r.from, Mode: r.mode, Patch: r.turn.Patch})
	}
	return out
}
