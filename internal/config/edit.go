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
)

// Set changes one key, such as "log.level", in the settings file at path, or
// adds it. Everything else in the file stays. A file that can't be changed this
// way, or that Load would refuse afterwards, is left as it is.
func Set[T string | bool | int](path, key string, value T) error {
	target, mode, err := editTarget(path)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(target)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	edited, err := editText(string(data), key, value)
	if err == nil {
		_, err = parse(edited)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if edited == string(data) {
		return nil
	}
	return editWrite(target, edited, mode)
}

// editTarget follows links, so that a rename replaces the file and not its link.
func editTarget(path string) (string, fs.FileMode, error) {
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return path, 0o644, nil
	}
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", 0, err
	}
	info, err := os.Stat(target)
	if err != nil {
		return "", 0, err
	}
	// A rename would replace a read-only file without any error.
	const write = 2
	if err := syscall.Access(target, write); err != nil {
		return "", 0, fmt.Errorf("%s can't be changed: %w", path, err)
	}
	return target, info.Mode().Perm(), nil
}

func editWrite(path, data string, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	_, err = temp.WriteString(data)
	if err == nil {
		err = temp.Chmod(mode)
	}
	if err == nil {
		err = temp.Sync()
	}
	if err = errors.Join(err, temp.Close()); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

var (
	editValueLine  = regexp.MustCompile(`(?m)^[^=#\n]+=[ \t]*("(?:[^"\\\n]|\\.)*"|'[^'\n]*'|[^\s"'#\[{]+)[ \t]*(?:#.*)?\r?$`)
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

	if exists {
		_, text, _ := strings.Cut(line, " = ")
		for _, at := range editValueLine.FindAllStringSubmatchIndex(data, -1) {
			if edited := data[:at[2]] + text + data[at[3]:]; right(edited) {
				return edited, nil
			}
		}
		return "", fmt.Errorf("%q can't be changed where it is, change it by hand", key)
	}

	eol := "\n"
	if strings.Contains(data, "\r\n") {
		eol = "\r\n"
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
