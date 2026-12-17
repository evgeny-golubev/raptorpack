package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"syscall"

	"github.com/BurntSushi/toml"

	"github.com/evgeny-golubev/raptorpack/internal/files"
)

var errChanged = errors.New("it was changed by another program at the same moment, so nothing was saved. Try again")

// Set changes one key, such as "log.level", in the settings file at path, or
// adds it. Everything else in the file stays. A file that can't be changed this
// way, or that Load would refuse afterwards, is left as it is. Comments inside a
// changed list come first in the new one.
func Set[T string | bool | int | []string](path, key string, value T) error {
	f, err := editOpen(path)
	if err != nil {
		return err
	}
	edited, err := editText(f.data, key, value)
	if err == nil {
		_, err = parse(edited)
	}
	if err == nil && edited != f.data {
		err = f.write(path, edited)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// editFile is the settings file as it was read.
type editFile struct {
	target string // behind links, so that a rename replaces the file and not its link
	exists bool
	mode   fs.FileMode
	data   string
}

func editOpen(path string) (editFile, error) {
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return editFile{target: path, mode: 0o644}, nil
	}
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return editFile{}, err
	}
	info, err := os.Stat(target)
	if err != nil {
		return editFile{}, err
	}
	// A rename would replace a read-only file without any error.
	const write = 2
	if err := syscall.Access(target, write); err != nil {
		return editFile{}, fmt.Errorf("%s can't be changed: %w", path, err)
	}
	data, err := os.ReadFile(target)
	return editFile{target, true, info.Mode().Perm(), string(data)}, err
}

// write replaces the file, unless it's no longer as f has it: an editor may have
// saved in the meantime.
func (f editFile) write(path, data string) error {
	if err := os.MkdirAll(filepath.Dir(f.target), 0o755); err != nil {
		return err
	}
	temp, err := files.WriteTemp(f.target, []byte(data), f.mode)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp) }()
	if now, err := editOpen(path); err != nil || now != f {
		return errors.Join(errChanged, err)
	}
	return os.Rename(temp, f.target)
}

var (
	editValueLine = regexp.MustCompile(`(?m)^[^=#\n]+=[ \t]*("(?:[^"\\\n]|\\.)*"|'[^'\n]*'|[^\s"'#\[{]+)[ \t]*(?:#.*)?\r?$`)
	// A list without another one in it, also over several lines.
	editList       = regexp.MustCompile(`(?m)^[^=#\n]+=[ \t]*(\[(?:[^\[\]"'#]|"(?:[^"\\\n]|\\.)*"|'[^'\n]*'|#.*\n)*\])[ \t]*(?:#.*)?\r?$`)
	editListToken  = regexp.MustCompile(`"(?:[^"\\\n]|\\.)*"|'[^'\n]*'|#[^\r\n]*`)
	editHeaderLine = regexp.MustCompile(`(?m)^([ \t]*\[.*?)\r?$`)
)

// editText tries the few places where the key can be, and takes the first
// result that means the same as data with only this key changed.
func editText(data, key string, value any) (string, error) {
	var want map[string]any
	if _, err := toml.Decode(data, &want); err != nil {
		return "", err
	}
	if want == nil {
		want = map[string]any{}
	}

	names := strings.Split(key, ".")
	last := len(names) - 1
	table := want
	newTable := false
	for i := range names {
		name, err := editName(table, names[i])
		if err != nil {
			return "", err
		}
		names[i] = name
		if i == last {
			break
		}
		if table[name] == nil {
			table[name] = map[string]any{}
			newTable = true
		}
		next, ok := table[name].(map[string]any)
		if !ok {
			return "", fmt.Errorf("%q is not a table", strings.Join(names[:i+1], "."))
		}
		table = next
	}

	line, newValue, err := editLine(names[last], value)
	if err != nil {
		return "", err
	}
	old, exists := table[names[last]]
	if exists && reflect.DeepEqual(old, newValue) {
		return data, nil
	}
	table[names[last]] = newValue
	right := func(edited string) bool {
		var got map[string]any
		_, err := toml.Decode(edited, &got)
		return err == nil && reflect.DeepEqual(got, want)
	}

	eol := "\n"
	if strings.Contains(data, "\r\n") {
		eol = "\r\n"
	}
	if exists {
		_, text, _ := strings.Cut(line, " = ")
		for _, at := range editValueLine.FindAllStringSubmatchIndex(data, -1) {
			if edited := data[:at[2]] + text + data[at[3]:]; right(edited) {
				return edited, nil
			}
		}
		for _, at := range editList.FindAllStringSubmatchIndex(data, -1) {
			if edited := data[:at[2]] + editLayout(data[at[2]:at[3]], text, eol) + data[at[3]:]; right(edited) {
				return edited, nil
			}
		}
		return "", fmt.Errorf("%q can't be changed where it is, change it by hand", key)
	}
	for _, at := range editHeaderLine.FindAllStringSubmatchIndex(data, -1) {
		if edited := data[:at[3]] + eol + line + data[at[3]:]; right(edited) {
			return edited, nil
		}
	}
	var edited string
	if newTable {
		before := data
		if before != "" {
			before = strings.TrimSuffix(before, eol) + eol + eol
		}
		edited = before + "[" + strings.Join(names[:last], ".") + "]" + eol + line + eol
	} else {
		// TOML forbids a header for a table made by "log.level = ...", though the
		// toml package would take it.
		edited = strings.Join(append(names[:last], line), ".") + eol + data
	}
	if right(edited) {
		return edited, nil
	}
	return "", fmt.Errorf("%q can't be added, add it by hand", key)
}

// editLayout writes the list next over several lines when old is, and keeps
// old's comments.
func editLayout(old, next, eol string) string {
	if !strings.Contains(old, "\n") {
		return next
	}
	var comments, items string
	for _, token := range editListToken.FindAllString(old, -1) {
		if token[0] == '#' {
			comments += "  " + token + eol
		}
	}
	for _, token := range editListToken.FindAllString(next, -1) {
		items += "  " + token + "," + eol
	}
	return "[" + eol + comments + items + "]"
}

// editName returns the name as the table has it, since Load takes any letter case.
func editName(table map[string]any, name string) (string, error) {
	found := ""
	for have := range table {
		if !strings.EqualFold(have, name) {
			continue
		}
		if found != "" {
			return "", fmt.Errorf("%q is there twice, in different letter case", name)
		}
		found = have
	}
	if found == "" {
		return name, nil
	}
	return found, nil
}

// editLine returns "name = value" and the value as it is read back.
func editLine(name string, value any) (line string, read any, err error) {
	if list, ok := value.([]string); ok && list == nil {
		value = []string{} // a nil list would be left out
	}
	text, err := toml.Marshal(map[string]any{name: value})
	if err != nil {
		return "", nil, err
	}
	var table map[string]any
	if err := toml.Unmarshal(text, &table); err != nil {
		return "", nil, err
	}
	return strings.TrimSuffix(string(text), "\n"), table[name], nil
}
