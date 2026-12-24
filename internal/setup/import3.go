package setup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
)

// The folders of RaptorPack 3, which $RAPTORPACK_HOME doesn't move.
func v3Config(home string) string { return filepath.Join(home, ".config", "raptorpack") }
func v3State(home string) string  { return filepath.Join(home, ".local", "state", "raptorpack") }

func v3Settings(home string) string { return filepath.Join(v3Config(home), "settings.lua") }

const pondAutoShow = "pond.auto_show"

// findV3Settings offers what settings.lua of RaptorPack 3 sets and config.toml
// doesn't, and then its chats.
func (v1 *v1Data) findV3Settings(p paths.Paths) {
	defer v1.findV3Chats(context.Background(), p, time.Now())
	file := v3Settings(p.Home)
	data, err := os.ReadFile(file)
	missing := errors.Is(err, fs.ErrNotExist)
	if _, err := os.Lstat(filepath.Join(v3State(p.Home), "setup.json")); missing && err != nil {
		return
	}
	v1.foundV3 = true
	var fields []luaField
	if err == nil {
		fields, err = readLuaSettings(string(data))
	}
	if err != nil && !missing {
		v1.skip("%s, which can't be read: %v", file, err)
	}

	set, err := settingsSet(p.Settings())
	if err != nil {
		v1.skip("the settings of RaptorPack 3, since %v", err)
		return
	}
	have, err := config.Load(p.Settings())
	if err != nil {
		v1.skip("the settings of RaptorPack 3, since %v", err)
		return
	}
	v1.takenByV3 = map[string]bool{}
	offer := func(key string, value any) {
		v1.takenByV3[key] = true
		to := p.Settings()
		if key == "plugins" {
			to = "plugins in " + to
		}
		v1.parts = append(v1.parts, importPart{
			what: settingText(key, value) + ", to " + to,
			copy: func(*importRun) error { return setIfUnset(p.Settings(), key, value) },
		})
	}
	for _, f := range fields {
		key, known := v3Keys[f.name]
		if !known {
			v1.skip("%s of %s, which RaptorPack has no setting for", f.name, file)
			continue
		}
		if f.value == nil {
			v1.skip("%s of %s, which isn't a plain value", f.name, file)
			continue
		}
		value, ok := v1.v3Value(key, f.value)
		if !ok {
			v1.skip("%s of %s, which has a value that RaptorPack doesn't take", f.name, file)
			continue
		}
		if !set[key] {
			offer(key, value)
			continue
		}
		var now any = []string(have.Plugins)
		if item, ok := config.Get(have, key); ok {
			now = item.Value
		}
		if lost, wins := settingText(key, value), settingText(key, now); lost != wins {
			v1.skip("%s of %s, since %s has %s", lost, file, p.Settings(), wins)
		}
	}
	// It was off by default in RaptorPack 3, and is on by default now.
	if !set[pondAutoShow] && !v1.takenByV3[pondAutoShow] {
		offer(pondAutoShow, false)
	}
}

var v3Keys = map[string]string{
	"auto_show": "sidecar.auto_show", "width": "sidecar.width", "tabs": "plugins",
	"pond_auto_show": pondAutoShow, "dashboard_open": "dashboard.open",
}

// v3Value is a value of settings.lua as config.toml has it for key.
func (v1 *v1Data) v3Value(key string, value any) (any, bool) {
	switch key {
	case "plugins":
		ids, ok := value.([]string)
		plugins := []string{}
		for _, id := range ids {
			switch {
			case slices.Contains(plugins, id):
			case tabTitle(id) == "":
				v1.skip("the tab %q, which RaptorPack has no plugin for", id)
			default:
				plugins = append(plugins, id)
			}
		}
		return plugins, ok
	case "sidecar.width":
		width, ok := value.(float64)
		n := int(width)
		return n, ok && float64(n) == width && n >= config.MinWidth && n <= config.MaxWidth
	case "dashboard.open":
		open, _ := value.(string)
		return open, open == string(config.Float) || open == string(config.Tab)
	default:
		on, ok := value.(bool)
		return on, ok
	}
}

// tabTitle is the title of a plugin's tab, or "".
func tabTitle(plugin string) string {
	for title, name := range v1Tabs {
		if name == plugin {
			return title
		}
	}
	return ""
}

func settingText(key string, value any) string {
	if on, ok := value.(bool); ok {
		value = "off"
		if on {
			value = "on"
		}
	}
	switch key {
	case "plugins":
		var tabs []string
		for _, name := range value.([]string) {
			if title := tabTitle(name); title != "" {
				name = title
			}
			tabs = append(tabs, name)
		}
		if len(tabs) == 0 {
			return "no tab besides Session"
		}
		return "the tabs " + strings.Join(tabs, ", ")
	case "sidecar.width":
		return fmt.Sprintf("the sidecar's width %v", value)
	case "dashboard.open":
		return fmt.Sprintf("the Dashboard in a %v", value)
	case pondAutoShow:
		return fmt.Sprintf("the crab pond's auto-show %v", value)
	default:
		return fmt.Sprintf("auto-show %v", value)
	}
}

func setIfUnset(path, key string, value any) error {
	switch v := value.(type) {
	case bool:
		return config.SetIfUnset(path, key, v)
	case int:
		return config.SetIfUnset(path, key, v)
	case []string:
		return config.SetIfUnset(path, key, v)
	default:
		return config.SetIfUnset(path, key, fmt.Sprint(v))
	}
}

// settingsSet counts what RaptorPack 3 sets too, since it's newer than 1.x.
func (v1 *v1Data) settingsSet(path string) (map[string]bool, error) {
	set, err := settingsSet(path)
	if err == nil {
		maps.Copy(set, v1.takenByV3)
	}
	return set, err
}

// luaField is a field of settings.lua. Its value is a string, float64, bool or
// []string, or nil when it is anything else.
type luaField struct {
	name  string
	value any
}

var (
	luaWord   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*`)
	luaNumber = regexp.MustCompile(`^-?([0-9]+\.?[0-9]*|\.[0-9]+)([eE][+-]?[0-9]+)?`)
	luaLong   = regexp.MustCompile(`^\[(=*)\[`)
)

// readLuaSettings reads `return { … }` without running it. A field that isn't a
// plain value is stepped over. As in Lua, the last of two fields of one name wins.
func readLuaSettings(text string) ([]luaField, error) {
	r := &luaReader{text: text}
	r.space()
	if r.word() != "return" || !r.take('{') {
		return nil, r.fail()
	}
	var fields []luaField
	for !r.take('}') {
		f, err := r.field()
		if err != nil {
			return nil, err
		}
		fields = slices.DeleteFunc(fields, func(old luaField) bool { return old.name == f.name })
		fields = append(fields, f)
		if !r.take(',') {
			r.take(';')
		}
	}
	r.take(';')
	if r.space(); r.at < len(r.text) {
		return nil, r.fail()
	}
	return fields, nil
}

type luaReader struct {
	text string
	at   int
}

func (r *luaReader) fail() error {
	return fmt.Errorf("line %d isn't plain settings, and setup doesn't run the file", 1+strings.Count(r.text[:r.at], "\n"))
}

func (r *luaReader) rest() string { return r.text[r.at:] }

// peek is the next byte, or 0 at the end.
func (r *luaReader) peek() byte {
	if r.at == len(r.text) {
		return 0
	}
	return r.text[r.at]
}

// space steps over blanks and comments.
func (r *luaReader) space() {
	for {
		r.at = len(r.text) - len(strings.TrimLeft(r.rest(), " \t\r\n\v\f"))
		if !strings.HasPrefix(r.rest(), "--") {
			return
		}
		r.at += 2
		if !r.long() {
			line, _, _ := strings.Cut(r.rest(), "\n")
			r.at += len(line)
		}
	}
}

// take steps over c when it comes next.
func (r *luaReader) take(c byte) bool {
	r.space()
	if r.peek() != c {
		return false
	}
	r.at++
	return true
}

func (r *luaReader) word() string {
	word := luaWord.FindString(r.rest())
	r.at += len(word)
	return word
}

// long steps over a long bracket, such as [[…]] or [=[…]=].
func (r *luaReader) long() bool {
	open := luaLong.FindStringSubmatch(r.rest())
	if open == nil {
		return false
	}
	_, after, _ := strings.Cut(r.rest(), "]"+open[1]+"]")
	r.at = len(r.text) - len(after)
	return true
}

// quoted reads a string in quotes. It keeps escapes as they are, since no value
// that setup knows has one.
func (r *luaReader) quoted() (string, bool) {
	quote := r.peek()
	if quote != '"' && quote != '\'' {
		return "", false
	}
	start := r.at + 1
	for i := start; i < len(r.text) && r.text[i] != '\n'; i++ {
		switch r.text[i] {
		case '\\':
			i++
		case quote:
			r.at = i + 1
			return r.text[start:i], true
		}
	}
	return "", false
}

func (r *luaReader) field() (luaField, error) {
	r.space()
	start := r.at
	name, ok := r.key()
	if !ok {
		r.at = start
		err := r.expression()
		return luaField{name: strings.TrimSpace(r.text[start:r.at])}, err
	}
	r.space()
	start = r.at
	value, ok := r.plain()
	if r.space(); !ok || !r.ends() {
		r.at, value = start, nil
		if err := r.expression(); err != nil {
			return luaField{}, err
		}
	}
	return luaField{name: name, value: value}, nil
}

// key reads `name =` or `["name"] =`.
func (r *luaReader) key() (string, bool) {
	name := r.word()
	if name == "" {
		if !r.take('[') {
			return "", false
		}
		r.space()
		var ok bool
		if name, ok = r.quoted(); !ok || !r.take(']') {
			return "", false
		}
	}
	return name, r.take('=') && r.peek() != '='
}

func (r *luaReader) ends() bool {
	c := r.peek()
	return c == ',' || c == ';' || c == '}'
}

func (r *luaReader) plain() (any, bool) {
	if text, ok := r.quoted(); ok {
		return text, true
	}
	if number := luaNumber.FindString(r.rest()); number != "" {
		r.at += len(number)
		n, err := strconv.ParseFloat(number, 64)
		return n, err == nil
	}
	if !r.take('{') {
		word := r.word()
		return word == "true", word == "true" || word == "false"
	}
	list := []string{}
	for !r.take('}') {
		text, ok := r.quoted()
		if r.space(); !ok || !r.ends() {
			return nil, false
		}
		list = append(list, text)
		if !r.take(',') {
			r.take(';')
		}
	}
	return list, true
}

// expression steps over any expression but a function, whose body can have
// commas that don't end the field.
func (r *luaReader) expression() error {
	start, depth := r.at, 0
	for {
		r.space()
		if depth == 0 && r.ends() {
			if r.at == start {
				return r.fail()
			}
			return nil
		}
		switch c := r.peek(); c {
		case 0:
			return r.fail()
		case '"', '\'':
			if _, ok := r.quoted(); !ok {
				return r.fail()
			}
			continue
		case '(', '{', '[':
			if r.long() {
				continue
			}
			depth++
		case ')', '}', ']':
			depth--
		}
		if depth < 0 {
			return r.fail()
		}
		switch r.word() {
		case "function":
			return r.fail()
		case "":
			r.at++
		}
	}
}
