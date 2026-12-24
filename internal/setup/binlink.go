package setup

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

func (env Env) binLinkPath() string {
	return filepath.Join(env.Paths.Home, ".local", "bin", "raptorpack")
}

// binLink is the link in ~/.local/bin, for a login shell that doesn't find this
// binary. There is no item when the shell finds it, or when that is unknown.
func binLink(env Env) []Item {
	path := env.binLinkPath()
	it := Item{ID: idBinLink, Title: "Command link"}
	if env.Paths.Moved() {
		it.unavailable = notInTrial
		return []Item{it}
	}
	r, err := loadRecord(env.Paths.Home, env.Paths.Installed())
	recorded := err == nil && r.lists(idBinLink) // withRecord reports the error
	link := managedLink(path, env.bin())
	link.overLink = true
	it.changes = []change{link}
	if env.removing {
		if !recorded {
			return nil
		}
		return []Item{it}
	}

	binary, err := os.Stat(env.Binary)
	inPlace := err == nil && sameFile(path, binary)
	if inPlace && !recorded {
		if target, err := os.Readlink(path); err == nil {
			it.changes = []change{managedLink(path, target)} // the user's own
		} else if data, err := os.ReadFile(path); err == nil {
			it.changes, it.byHand = []change{wholeFile(path, data)}, true
		}
	}
	login, known := env.LoginPath()
	needed := err == nil && known && !sameFile(findProgram(login, "raptorpack"), binary)
	if !recorded && !inPlace && !needed {
		return nil
	}
	if folder := filepath.Dir(path); known && !slices.Contains(filepath.SplitList(login), folder) {
		it.Note = fmt.Sprintf("Your login shell doesn't look for programs in %s. Add that folder to PATH in the shell's startup file.", folder)
	}
	return []Item{it}
}

func sameFile(path string, file os.FileInfo) bool {
	info, err := os.Stat(path)
	return err == nil && os.SameFile(info, file)
}

// findProgram returns the program that a shell with this PATH runs, or "".
func findProgram(path, name string) string {
	for _, folder := range filepath.SplitList(path) {
		program := filepath.Join(folder, name)
		if info, err := os.Stat(program); err == nil && filepath.IsAbs(folder) && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return program
		}
	}
	return ""
}
