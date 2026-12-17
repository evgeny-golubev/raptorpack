package changes

import (
	"cmp"
	"fmt"
	"hash/fnv"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// Click IDs. The other ones are those of the items.
const (
	treeID      = "tree"   // list or tree
	scopePrefix = "scope:" // before a scope
)

// maxItems keeps a render well inside plugin.MaxLine, where Encode would drop
// the last rows.
const maxItems = 1000

// The protocol's style names. They stand in for the colours of ui, so that its
// boxes can be drawn here and sent as rows of the protocol.
const (
	inkAccent ui.Colour = "accent"
	inkAdd    ui.Colour = "add"
	inkDel    ui.Colour = "del"
	inkWarn   ui.Colour = "warn"
	inkError  ui.Colour = "error"
)

var (
	dim   = ui.Style{Dim: true}
	short = map[scope]string{lastTurn: "Turn", uncommitted: "Local"}
	// The marks that aren't here are inkWarn.
	markColours = map[string]ui.Colour{"A": inkAdd, "D": inkDel, "R": inkAccent, "C": inkAccent, "U": inkError}
)

// view is what the tab shows, and how.
type view struct {
	listing
	title    string // the branch, or the folder's name outside git
	tree     bool
	folded   map[string]bool // by the path of a folder in the tree
	selected string          // the ID of an item
}

// item is a file or a folder that can be selected.
type item struct {
	id     string // also its click ID; the same in every render
	row    row    // of a file
	folder string // the path of a folder, or empty for a file
	name   string // of a folder
	files  int    // in the folder, at any depth
	depth  int    // in the tree
}

// draw gives the tab's content, and the items in it from top to bottom.
func (v view) draw(cols int) (plugin.Render, []item) {
	rows := append(v.header(cols), nil)
	pinned := len(rows)
	groups := v.groups
	if v.tree && len(v.merged) > 0 {
		groups = []group{{"Changed", v.merged}}
	}
	if v.problem != "" || len(groups) == 0 {
		for line := range strings.SplitSeq(ansi.Wrap(ui.Clean(cmp.Or(v.problem, v.note)), cols, ""), "\n") {
			rows = append(rows, text(line, dim).Clip(cols))
		}
		groups = nil
	}
	var shown []item
	for i, g := range groups {
		if i > 0 {
			rows = append(rows, nil)
		}
		items := v.items(g)
		fit := items[:min(len(items), maxItems-len(shown))]
		shown = append(shown, fit...)
		rows = append(rows, v.box(g, fit, len(items)-len(fit), cols)...)
	}

	out := plugin.Render{Pinned: pinned}
	for i, r := range rows {
		out.Rows = append(out.Rows, protocolRow(r))
		if v.selected != "" && slices.ContainsFunc(r, func(s ui.Span) bool { return s.ID == v.selected }) {
			out.Selected = &[2]int{i, i}
		}
	}
	return out, shown
}

// header has the branch, the totals and the list or tree switch, and the scopes.
// It is 3 rows at every width.
func (v view) header(cols int) []ui.Row {
	var right ui.Row
	if v.added > 0 || v.removed > 0 {
		right = ui.Row{
			ui.Text(fmt.Sprintf("+%d", v.added), ui.Style{Colour: inkAdd}), ui.Text(" ", ui.Style{}),
			ui.Text(fmt.Sprintf("−%d", v.removed), ui.Style{Colour: inkDel}), ui.Text("  ", ui.Style{}),
		}
	}
	style := dim
	if v.tree {
		style = ui.Style{Colour: inkAccent}
	}
	right = append(right, text("≣", style).WithID(treeID)...)

	if cols < ui.BoxMin {
		title := text(v.title, ui.Style{Colour: inkAccent, Bold: true})
		return []ui.Row{ends(title, slices.Concat(text(" ", ui.Style{}), right), cols), nil, v.scopeBar(cols)}
	}
	box := ui.Box{Title: v.title, Right: right, Ink: ui.Ink{Colour: inkAccent}}
	return box.Rows(cols, func(cols int) []ui.Row { return []ui.Row{v.scopeBar(cols)} })
}

// scopeBar has short names when the full ones don't fit.
func (v view) scopeBar(cols int) ui.Row {
	bar := func(names map[scope]string) ui.Row {
		var out ui.Row
		for i, s := range v.scopes {
			if i > 0 {
				out = append(out, ui.Text(" ", ui.Style{}))
			}
			label := text(" "+cmp.Or(names[s], string(s))+" ", ui.Style{Dim: s != v.scope, Reverse: s == v.scope})
			out = append(out, label.WithID(scopePrefix+string(s))...)
		}
		return out
	}
	if full := bar(nil); full.Width() <= cols {
		return full
	}
	return bar(short).Clip(cols)
}

// box is a group with the items that fit, and how many don't.
func (v view) box(g group, items []item, more, cols int) []ui.Row {
	box := ui.Box{Ink: ui.Ink{Colour: inkAccent}, Styled: ui.Row{
		ui.Text(g.title, ui.Style{Colour: inkAccent, Bold: true}),
		ui.Text(fmt.Sprintf(" %d", len(g.rows)), dim),
	}}
	if v.versus != "" {
		box.Right = text("vs "+v.versus, dim)
	}
	return box.Rows(cols, func(cols int) []ui.Row {
		var out []ui.Row
		for _, it := range items {
			out = append(out, v.itemRow(it, cols).WithID(it.id))
		}
		if more > 0 {
			out = append(out, text(fmt.Sprintf("  … %d more", more), dim))
		}
		return out
	})
}

func (v view) itemRow(it item, cols int) ui.Row {
	left := text("  ", ui.Style{})
	if it.id == v.selected {
		left = text("› ", ui.Style{Colour: inkAccent})
	}
	left = append(left, ui.Text(strings.Repeat("  ", it.depth), ui.Style{}))
	if it.folder != "" {
		if !v.folded[it.folder] {
			return append(left, ui.Text("▾ "+it.name, dim)).Clip(cols)
		}
		count := text(fmt.Sprintf(" (%d)", it.files), dim)
		return append(append(left, ui.Text("▸ "+it.name, dim)).Clip(cols-count.Width()), count...)
	}

	// git ends the path of a repository inside this one with a slash.
	folder, name := path.Split(strings.TrimSuffix(it.row.path, "/"))
	mark := ui.Text(it.row.mark, ui.Style{Colour: cmp.Or(markColours[it.row.mark], inkWarn), Bold: true})
	var right ui.Row
	if it.row.turn.Cut {
		right = text(" cut", ui.Style{Colour: inkWarn})
	}
	if v.tree {
		left = append(left, ui.Text(name, ui.Style{}))
		right = append(right, ui.Text(" ", ui.Style{}), mark)
	} else {
		left = append(left, mark, ui.Text(" "+name, ui.Style{}))
		if folder != "" {
			left = append(left, ui.Text("  "+cmp.Or(strings.TrimSuffix(folder, "/"), "/"), dim))
		}
	}
	return ends(left, right, cols)
}

// items are the group's files, and in the tree also the folders, without what is
// in a folded one.
func (v view) items(g group) []item {
	var out []item
	if v.tree {
		out = v.branches(nil, g, g.rows, "", 0)
	} else {
		for _, r := range g.rows {
			out = append(out, fileItem(g, r, 0))
		}
	}
	// After git rm --cached a path is there twice, as deleted and as untracked.
	seen := map[string]bool{}
	for i := range out {
		for seen[out[i].id] {
			out[i].id += "+"
		}
		seen[out[i].id] = true
	}
	return out
}

// branches adds the rows to out, which are all in the folder parent: its folders
// first, then its files.
func (v view) branches(out []item, g group, rows []row, parent string, depth int) []item {
	inside := map[string][]row{}
	var files []row
	for _, r := range rows {
		if name := firstFolder(r.path[len(parent):]); name != "" {
			inside[name] = append(inside[name], r)
		} else {
			files = append(files, r)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(inside)) {
		folder := parent + name
		out = append(out, item{
			id: itemID("folder", folder), folder: folder, name: name, files: len(inside[name]), depth: depth,
		})
		if !v.folded[folder] {
			out = v.branches(out, g, inside[name], folder+"/", depth+1)
		}
	}
	slices.SortStableFunc(files, func(a, b row) int { return cmp.Compare(a.path, b.path) })
	for _, r := range files {
		out = append(out, fileItem(g, r, depth))
	}
	return out
}

// firstFolder is empty for a path without one. A slash at either end of the path
// belongs to the name beside it.
func firstFolder(path string) string {
	for i := 1; i < len(path)-1; i++ {
		if path[i] == '/' {
			return path[:i]
		}
	}
	return ""
}

func fileItem(g group, r row, depth int) item {
	// Without the mode, which git add changes while the user has the file selected.
	return item{id: itemID("file", g.title, r.path), row: r, depth: depth}
}

// itemID is a hash, since a path can be long, and JSON changes one that isn't
// UTF-8.
func itemID(kind string, parts ...string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(strings.Join(parts, "\x00")))
	return fmt.Sprintf("%s:%x", kind, h.Sum64())
}

func text(s string, style ui.Style) ui.Row { return ui.Row{ui.Text(s, style)} }

// ends puts right at the end of a row of cols columns, and cuts left to make
// room for it.
func ends(left, right ui.Row, cols int) ui.Row {
	return slices.Concat(left.Pad(cols-right.Width()), right).Clip(cols)
}

// protocolRow joins the spans that differ in nothing but their text.
func protocolRow(r ui.Row) plugin.Row {
	out := plugin.Row{}
	for _, s := range r {
		span := plugin.Span{Text: s.Text(), Style: styleNames(s.Style), ID: s.ID}
		last := len(out) - 1
		switch {
		case span.Text == "":
		case last >= 0 && out[last].Style == span.Style && out[last].ID == span.ID:
			out[last].Text += span.Text
		default:
			out = append(out, span)
		}
	}
	return out
}

func styleNames(s ui.Style) string {
	names := string(s.Colour)
	if s.Bold {
		names += " bold"
	}
	if s.Dim {
		names += " dim"
	}
	if s.Reverse {
		names += " reverse"
	}
	return strings.TrimSpace(names)
}
