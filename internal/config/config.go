// Package config reads the settings file.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"

	"github.com/BurntSushi/toml"
)

type Config struct {
	Log Log `toml:"log"`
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

// Load reads the settings at path. A missing file gives the defaults.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, err
	}
	c, err := parse(string(data))
	if err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

func parse(data string) (Config, error) {
	var c Config
	md, err := toml.Decode(data, &c)
	if err != nil {
		return Config{}, err
	}
	if unknown := md.Undecoded(); len(unknown) > 0 {
		return Config{}, unknownKeyError(data, unknown[0])
	}
	return c, nil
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
