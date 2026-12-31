// Package config reads the settings file.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

type Config struct {
	Log       Log       `toml:"log"`
	Sidecar   Sidecar   `toml:"sidecar"`
	Plugins   Plugins   `toml:"plugins"`
	Dashboard Dashboard `toml:"dashboard"`
	Pond      Pond      `toml:"pond"`
	Resume    Resume    `toml:"resume"`
	Prompts   Prompts   `toml:"prompts"`
	Autopilot Autopilot `toml:"autopilot"`
}

type Log struct {
	Level Level `toml:"level"`
}

// Level is info by default, the zero value of slog.Level.
type Level struct{ slog.Level }

func (l *Level) UnmarshalText(text []byte) error {
	switch string(text) {
	case "debug":
		l.Level = slog.LevelDebug
	case "info":
		l.Level = slog.LevelInfo
	case "warn":
		l.Level = slog.LevelWarn
	case "error":
		l.Level = slog.LevelError
	default:
		return fmt.Errorf("must be debug, info, warn or error, not %q", text)
	}
	return nil
}

type Sidecar struct {
	AutoShow bool  `toml:"auto_show"` // in each tab where an agent starts
	Width    Width `toml:"width"`
}

// Width is a percentage of the tab's width.
type Width int

const (
	MinWidth = 10
	MaxWidth = 90
)

func (w *Width) UnmarshalTOML(value any) error {
	percent, err := wholeNumber(value, MinWidth, MaxWidth)
	*w = Width(percent)
	return err
}

func wholeNumber(value any, low, high int64) (int64, error) {
	n, ok := value.(int64)
	if !ok || n < low || n > high {
		return 0, fmt.Errorf("must be a whole number from %d to %d, not %v", low, high, value)
	}
	return n, nil
}

type Pond struct {
	AutoShow bool `toml:"auto_show"` // its strip, in each tab where an agent starts
}

type Resume struct {
	Enabled bool       `toml:"enabled"` // after a restart of Rex Server
	Mode    ResumeMode `toml:"mode"`    // which programs, and whether with their arguments
}

// ResumeMode tells which programs come back after a restart of Rex Server.
type ResumeMode string

const (
	AllowFull ResumeMode = "allow_full"
	AllowName ResumeMode = "allow_name"
	AnyFull   ResumeMode = "any_full"
)

// ResumeModes are the modes, the default first.
var ResumeModes = []string{string(AllowFull), string(AllowName), string(AnyFull)}

func (m *ResumeMode) UnmarshalText(text []byte) error {
	if !slices.Contains(ResumeModes, string(text)) {
		return fmt.Errorf("must be %s, not %q", strings.Join(ResumeModes, ", "), text)
	}
	*m = ResumeMode(text)
	return nil
}

type Dashboard struct {
	Open Open `toml:"open"` // when the command says neither --tab nor --float
}

// Open is where the Dashboard opens.
type Open string

const (
	Float Open = "float"
	Tab   Open = "tab"
)

func (o *Open) UnmarshalText(text []byte) error {
	switch open := Open(text); open {
	case Float, Tab:
		*o = open
		return nil
	}
	return fmt.Errorf("must be float or tab, not %q", text)
}

type Prompts struct {
	Storage Storage `toml:"storage"`
}

// Storage is where the Prompts tab keeps its prompts.
type Storage string

const (
	SQLite Storage = "sqlite"
	Notes  Storage = "notes" // the folder Prompts in Apple Notes
)

func (s *Storage) UnmarshalText(text []byte) error {
	switch storage := Storage(text); storage {
	case SQLite, Notes:
		*s = storage
		return nil
	}
	return fmt.Errorf("must be sqlite or notes, not %q", text)
}

// Autopilot answers Claude's questions with what Claude recommends.
type Autopilot struct {
	All     bool    `toml:"all"`     // for each agent the user didn't switch
	Seconds Seconds `toml:"seconds"` // before it answers
}

type Seconds int

const (
	MinSeconds = 3
	MaxSeconds = 600
)

func (s *Seconds) UnmarshalTOML(value any) error {
	n, err := wholeNumber(value, MinSeconds, MaxSeconds)
	*s = Seconds(n)
	return err
}

// Plugins are the names of the sidecar's plugins, in the order of their tabs.
type Plugins []string

var pluginName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

func (p *Plugins) UnmarshalTOML(value any) error {
	list, ok := value.([]any)
	if !ok {
		return fmt.Errorf("must be a list of names, not %v", value)
	}
	names := make(Plugins, 0, len(list))
	for _, item := range list {
		name, _ := item.(string)
		if !pluginName.MatchString(name) {
			return fmt.Errorf("must have names of a-z, 0-9 and -, not %#v", item)
		}
		if slices.Contains(names, name) {
			return fmt.Errorf("has %q twice", name)
		}
		names = append(names, name)
	}
	*p = names
	return nil
}

// Defaults are the settings of a missing file.
func Defaults() Config {
	return Config{
		Sidecar: Sidecar{AutoShow: true, Width: 30}, Dashboard: Dashboard{Open: Float}, Pond: Pond{AutoShow: true},
		Resume: Resume{Enabled: true, Mode: AllowFull}, Prompts: Prompts{Storage: SQLite},
		Autopilot: Autopilot{Seconds: 10},
	}
}

// Load reads the settings at path. A missing file gives the defaults, and so
// does every error.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Defaults(), nil
	}
	if err != nil {
		return Defaults(), err
	}
	c, _, err := parse(string(data))
	if err != nil {
		return Defaults(), fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Keys tells which keys the settings have, in lower case, since Load takes any
// letter case. It refuses what Load refuses.
func Keys(data string) (map[string]bool, error) {
	_, md, err := parse(data)
	if err != nil {
		return nil, err
	}
	keys := map[string]bool{}
	for _, key := range md.Keys() {
		keys[strings.ToLower(key.String())] = true
	}
	return keys, nil
}

func parse(data string) (Config, toml.MetaData, error) {
	c := Defaults()
	md, err := toml.Decode(data, &c)
	if err != nil {
		return Config{}, md, err
	}
	if unknown := md.Undecoded(); len(unknown) > 0 {
		return Config{}, md, unknownKeyError(data, unknown[0])
	}
	return c, md, nil
}

type unknownKey struct{}

func (*unknownKey) UnmarshalTOML(any) error { return errors.New("unknown key") }

// The toml package tells a key's line only in the error of a failed decode, so
// this decodes the key into a type that always fails.
func unknownKeyError(data string, key toml.Key) error {
	var table map[string]toml.Primitive
	md, err := toml.Decode(data, &table)
	if err != nil {
		return err
	}
	last := len(key) - 1
	for _, name := range key[:last] {
		var next map[string]toml.Primitive
		if err := md.PrimitiveDecode(table[name], &next); err != nil {
			return err
		}
		table = next
	}
	return md.PrimitiveDecode(table[key[last]], &unknownKey{})
}
