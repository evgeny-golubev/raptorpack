// Package raptorpack holds the Lua plugin and the Claude Code plugins that
// setup installs.
package raptorpack

import (
	"embed"
	"io/fs"
	"path"
	"strings"
)

//go:embed lua/raptorpack/*.lua all:plugins .claude-plugin/marketplace.json
var files embed.FS

// LuaFiles returns the Lua plugin's files by name, without its tests.
func LuaFiles() map[string][]byte {
	out := map[string][]byte{}
	for p, data := range read("lua/raptorpack") {
		if name := path.Base(p); !strings.HasPrefix(name, "test_") {
			out[name] = data
		}
	}
	return out
}

// PluginFiles returns the Claude Code marketplace's files by their path under
// its root, without tests and Go files. embed.FS has no file modes: a file
// that starts with "#!" is a program.
func PluginFiles() map[string][]byte {
	out := read(".claude-plugin")
	for p, data := range read("plugins") {
		if !leftOut(p) {
			out[p] = data
		}
	}
	return out
}

func leftOut(p string) bool {
	name := path.Base(p)
	ext := path.Ext(name)
	return name == "test.sh" || name == ".DS_Store" || ext == ".go" || ext == ".tmp"
}

func read(root string) map[string][]byte {
	out := map[string][]byte{}
	err := fs.WalkDir(files, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		out[p], err = files.ReadFile(p)
		return err
	})
	if err != nil {
		panic(err) // the files are in the binary
	}
	return out
}
