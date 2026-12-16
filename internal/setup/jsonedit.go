package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
)

// jsonEntry is one thing of ours in a shared JSON file.
type jsonEntry struct {
	Path  []string
	Item  bool // Value is an item of the array at Path, not the value of the key Path
	Value any
	Mark  string `json:",omitempty"` // a text in an item that stays ours when the rest is edited
}

// jsonParent is an object or array that was missing or empty before jsonAdd.
// An empty Path is the whole document.
type jsonParent struct {
	Path    []string
	Created bool
	Gap     string // the whitespace between the brackets of an empty one, or all of an empty file
}

// jsonAdd adds e after what is there. The caller keeps the parents of all
// entries in a file in one list, and gives that list to each jsonRemove.
func jsonAdd(src []byte, e jsonEntry) ([]byte, []jsonParent, error) {
	text, err := jsonText(e.Value)
	if err != nil {
		return nil, nil, err
	}
	var parents []jsonParent
	doc := src
	if len(bytes.Trim(src, jsonSpace)) == 0 {
		doc = []byte("{}\n")
		parents = append(parents, jsonParent{Created: true, Gap: string(src)})
	}
	root, err := jsonParse(doc)
	if err != nil {
		return nil, nil, err
	}

	nodes := jsonWalk(root, e.Path)
	at, depth := nodes[len(nodes)-1], len(nodes)-1
	missing := e.Path[depth:]
	if len(missing) == 0 && !e.Item {
		return nil, nil, fmt.Errorf("%s is already set", jsonName(e.Path))
	}
	want := byte('{')
	if len(missing) == 0 {
		want = '['
	}
	if doc[at.start] != want {
		return nil, nil, fmt.Errorf("%s is %s, not %s",
			jsonName(e.Path[:depth]), jsonKind(doc[at.start]), jsonKind(want))
	}
	if want == '[' && jsonFind(doc, at, text) >= 0 {
		return nil, nil, fmt.Errorf("%s already has this entry", jsonName(e.Path))
	}

	if len(at.members) == 0 && len(parents) == 0 {
		parents = append(parents, jsonParent{
			Path: slices.Clone(e.Path[:depth]),
			Gap:  string(doc[at.start+1 : at.end-1]),
		})
	}
	containers := len(e.Path)
	if e.Item {
		containers++
	}
	for i := depth + 1; i < containers; i++ {
		parents = append(parents, jsonParent{Path: slices.Clone(e.Path[:i]), Created: true})
	}

	key, value := "", string(text)
	if len(missing) > 0 {
		if e.Item {
			value = "[" + value + "]"
		}
		for _, name := range slices.Backward(missing[1:]) {
			value = "{" + jsonKey(name) + ":" + value + "}"
		}
		key = jsonKey(missing[0])
	}
	out, err := jsonInsert(doc, root, at, key, value)
	if err != nil {
		return nil, nil, err
	}

	before, err := jsonDecode(doc)
	if err != nil {
		return nil, nil, err
	}
	added, err := jsonDecode(text)
	if err != nil {
		return nil, nil, err
	}
	if err := jsonVerify(out, jsonWith(before, e.Path, e.Item, added)); err != nil {
		return nil, nil, err
	}
	return out, parents, nil
}

// jsonRemove takes e out, and then the parents we created that are empty, even
// when e itself is gone or was changed.
func jsonRemove(src []byte, e jsonEntry, parents []jsonParent) ([]byte, error) {
	if len(bytes.Trim(src, jsonSpace)) == 0 {
		return src, nil
	}
	text, err := jsonText(e.Value)
	if err != nil {
		return nil, err
	}
	root, err := jsonParse(src)
	if err != nil {
		return nil, err
	}

	parent := e.Path
	if !e.Item {
		parent = e.Path[:len(e.Path)-1]
	}
	if nodes := jsonWalk(root, e.Path); len(nodes) == len(e.Path)+1 {
		at := nodes[len(nodes)-1]
		index := -1
		if e.Item {
			index = jsonFind(src, at, text)
		} else if jsonSame(at.text(src), text) {
			at = nodes[len(nodes)-2]
			index = at.index(e.Path[len(e.Path)-1])
		}
		if index >= 0 {
			if src, err = jsonCut(src, at, parent, index, parents); err != nil {
				return nil, err
			}
		}
	}

	for depth := len(parent); depth >= 0; depth-- {
		path := parent[:depth]
		if !jsonParentAt(parents, path).Created {
			break
		}
		if root, err = jsonParse(src); err != nil {
			return nil, err
		}
		nodes := jsonWalk(root, path)
		if len(nodes) <= depth {
			continue
		}
		if n := nodes[depth]; len(n.members) > 0 || !strings.ContainsRune("{[", rune(src[n.start])) {
			break
		}
		if depth == 0 {
			return []byte(jsonParentAt(parents, path).Gap), nil
		}
		up := nodes[depth-1]
		if src, err = jsonCut(src, up, path[:depth-1], up.index(path[depth-1]), parents); err != nil {
			return nil, err
		}
	}
	return src, nil
}

func jsonInsert(src []byte, root, at *jsonNode, key, value string) ([]byte, error) {
	unit := jsonUnit(src, at)
	if unit == "" {
		unit = jsonUnit(src, root)
	}
	if unit == "" {
		unit = "  "
	}
	newline := lineEnding(src)

	compact, spaced := value, ""
	if key != "" {
		compact, spaced = key+":"+value, key+": "
	}
	pretty := func(indent string) (string, error) {
		var b bytes.Buffer
		if err := json.Indent(&b, []byte(value), indent, unit); err != nil {
			return "", err
		}
		return spaced + strings.ReplaceAll(b.String(), "\n", newline), nil
	}

	if len(at.members) > 0 {
		last := at.members[len(at.members)-1]
		indent, ownLine := jsonIndent(src, last.from)
		lead, text := ",", compact
		if ownLine || bytes.IndexByte(src[last.from:last.end], '\n') >= 0 {
			lead = ", "
			if ownLine {
				lead = "," + newline + indent
			}
			var err error
			if text, err = pretty(indent); err != nil {
				return nil, err
			}
		}
		return jsonSplice(src, last.end, last.end, lead+text), nil
	}

	inside := compact
	if len(root.members) == 0 || bytes.IndexByte(root.text(src), '\n') >= 0 {
		indent, _ := jsonIndent(src, at.start)
		text, err := pretty(indent + unit)
		if err != nil {
			return nil, err
		}
		inside = newline + indent + unit + text + newline + indent
	}
	return jsonSplice(src, at.start+1, at.end-1, inside), nil
}

// jsonCut undoes what jsonInsert wrote: one member with the comma before it.
func jsonCut(src []byte, at *jsonNode, path []string, index int, parents []jsonParent) ([]byte, error) {
	var out []byte
	m := at.members[index]
	switch {
	case index > 0:
		out = jsonSplice(src, at.members[index-1].end, m.end, "")
	case len(at.members) > 1:
		out = jsonSplice(src, m.from, at.members[1].from, "")
	default:
		out = jsonSplice(src, at.start+1, at.end-1, jsonParentAt(parents, path).Gap)
	}
	want, err := jsonDecode(src)
	if err != nil {
		return nil, err
	}
	return out, jsonVerify(out, jsonWithout(want, path, m.key, index))
}

func jsonParentAt(parents []jsonParent, path []string) jsonParent {
	for _, p := range parents {
		if slices.Equal(p.Path, path) {
			return p
		}
	}
	return jsonParent{}
}

// jsonParentsMerge returns both, with the added one where both have a path.
func jsonParentsMerge(old, added []jsonParent) []jsonParent {
	kept := slices.DeleteFunc(slices.Clone(old), func(p jsonParent) bool {
		return slices.ContainsFunc(added, func(a jsonParent) bool { return slices.Equal(a.Path, p.Path) })
	})
	return append(kept, added...)
}

func jsonSplice(src []byte, from, to int, text string) []byte {
	return slices.Concat(src[:from], []byte(text), src[to:])
}

// jsonIndent returns the indentation of the line that pos is on, and whether
// pos is the first thing on a line after the first.
func jsonIndent(src []byte, pos int) (string, bool) {
	start := bytes.LastIndexByte(src[:pos], '\n') + 1
	line := src[start:pos]
	indent := line[:len(line)-len(bytes.TrimLeft(line, " \t"))]
	return string(indent), start > 0 && len(indent) == len(line)
}

// jsonUnit returns one level of indentation, taken from the first place under n
// that shows it.
func jsonUnit(src []byte, n *jsonNode) string {
	if len(n.members) > 0 {
		outer, _ := jsonIndent(src, n.start)
		inner, ownLine := jsonIndent(src, n.members[0].from)
		if unit, ok := strings.CutPrefix(inner, outer); ok && ownLine && unit != "" {
			return unit
		}
	}
	for _, m := range n.members {
		if unit := jsonUnit(src, m); unit != "" {
			return unit
		}
	}
	return ""
}

func jsonVerify(out []byte, want any) error {
	if _, err := jsonParse(out); err != nil {
		return fmt.Errorf("the edit would break the file: %w", err)
	}
	got, err := jsonDecode(out)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(got, want) {
		return errors.New("the edit would change more than our entry")
	}
	return nil
}

func jsonWith(node any, path []string, item bool, value any) any {
	if len(path) == 0 {
		if !item {
			return value
		}
		items, _ := node.([]any)
		return append(items, value)
	}
	object, ok := node.(map[string]any)
	if !ok {
		object = map[string]any{}
	}
	object[path[0]] = jsonWith(object[path[0]], path[1:], item, value)
	return object
}

func jsonWithout(node any, path []string, key string, index int) any {
	if items, ok := node.([]any); ok {
		return slices.Delete(items, index, index+1)
	}
	object := node.(map[string]any)
	if len(path) == 0 {
		delete(object, key)
	} else {
		object[path[0]] = jsonWithout(object[path[0]], path[1:], key, index)
	}
	return object
}

func jsonDecode(src []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(src))
	d.UseNumber()
	var v any
	err := d.Decode(&v)
	return v, err
}

func jsonSame(a, b []byte) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

// jsonText is json.Marshal without & for the & in a shell command.
func jsonText(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(b.Bytes()), nil
}

func jsonKey(name string) string {
	text, _ := jsonText(name) // a string always encodes
	return string(text)
}

func jsonName(path []string) string {
	if len(path) == 0 {
		return "the file"
	}
	return strings.Join(path, ".")
}

func jsonKind(first byte) string {
	switch first {
	case '{':
		return "an object"
	case '[':
		return "an array"
	case '"':
		return "a string"
	case 't', 'f':
		return "a boolean"
	case 'n':
		return "null"
	}
	return "a number"
}

const jsonSpace = " \t\r\n"

// jsonNode is a value and where it is in the file.
type jsonNode struct {
	key        string
	from       int // the start of its key in an object, else start
	start, end int
	members    []*jsonNode
}

func (n *jsonNode) text(src []byte) []byte { return src[n.start:n.end] }

func (n *jsonNode) index(key string) int {
	return slices.IndexFunc(n.members, func(m *jsonNode) bool { return m.key == key })
}

// jsonFind returns the last item that equals text, since ours was added last.
func jsonFind(src []byte, array *jsonNode, text []byte) int {
	if src[array.start] == '[' {
		for i, m := range slices.Backward(array.members) {
			if jsonSame(m.text(src), text) {
				return i
			}
		}
	}
	return -1
}

// jsonWalk returns the root and each value along path, up to the first that is
// missing.
func jsonWalk(root *jsonNode, path []string) []*jsonNode {
	nodes := []*jsonNode{root}
	for _, key := range path {
		n := nodes[len(nodes)-1]
		i := n.index(key)
		if i < 0 || n.members[i].from == n.members[i].start { // an array's items have no keys
			break
		}
		nodes = append(nodes, n.members[i])
	}
	return nodes
}

func jsonParse(src []byte) (*jsonNode, error) {
	var whole json.RawMessage
	if err := json.Unmarshal(src, &whole); err != nil {
		if syntax, ok := errors.AsType[*json.SyntaxError](err); ok {
			return nil, fmt.Errorf("line %d isn't plain JSON (comments and trailing commas aren't supported): %w",
				jsonLine(src, int(syntax.Offset)), err)
		}
		return nil, err
	}
	p := jsonParser{src: src, dec: json.NewDecoder(bytes.NewReader(src))}
	p.dec.UseNumber()
	return p.value()
}

func jsonLine(src []byte, offset int) int {
	return 1 + bytes.Count(src[:min(offset, len(src))], []byte("\n"))
}

type jsonParser struct {
	src []byte
	dec *json.Decoder
}

// next returns a token and its start. The decoder only knows a token's end.
func (p *jsonParser) next() (json.Token, int, error) {
	rest := p.src[p.dec.InputOffset():]
	start := len(p.src) - len(bytes.TrimLeft(rest, jsonSpace+",:"))
	token, err := p.dec.Token()
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return token, start, err
}

func (p *jsonParser) value() (*jsonNode, error) {
	token, start, err := p.next()
	if err != nil {
		return nil, err
	}
	n := &jsonNode{from: start, start: start}
	if open, ok := token.(json.Delim); ok {
		keys := map[string]bool{}
		for p.dec.More() {
			key, from := "", -1
			if open == '{' {
				if token, from, err = p.next(); err != nil {
					return nil, err
				}
				key = token.(string)
				if keys[key] {
					return nil, fmt.Errorf("line %d: the key %q is there twice", jsonLine(p.src, from), key)
				}
				keys[key] = true
			}
			m, err := p.value()
			if err != nil {
				return nil, err
			}
			if open == '{' {
				m.key, m.from = key, from
			}
			n.members = append(n.members, m)
		}
		if _, _, err := p.next(); err != nil {
			return nil, err
		}
	}
	n.end = int(p.dec.InputOffset())
	return n, nil
}
