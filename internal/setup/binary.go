package setup

import (
	"os"
	"path/filepath"
)

// LastingPath returns the path of the binary that stays right after an update.
// Under Homebrew that is the link in its bin, since the cask's versioned folder
// goes away with the next upgrade. Otherwise it is the path as given.
func LastingPath(binary string) string {
	if prefix, ok := homebrewPrefix(binary); ok {
		return homebrewLink(prefix)
	}
	return binary
}

func homebrewLink(prefix string) string { return filepath.Join(prefix, "bin", "raptorpack") }

// bin is the binary's path for the items' files. It doesn't depend on whether
// setup was called through the link of bin-link, whose target it is.
func (env Env) bin() string {
	return LastingPath(env.behindBinLink())
}

func (env Env) behindBinLink() string {
	path := env.binLinkPath()
	target, err := os.Readlink(path)
	if err != nil || !leadsThrough(env.Binary, path) {
		return env.Binary
	}
	return realLinkTarget(path, target)
}

// realLinkTarget is linkTarget for a link whose folder may be behind a link: a
// relative target counts from the real folder.
func realLinkTarget(path, target string) string {
	if real, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		path = filepath.Join(real, filepath.Base(path))
	}
	return linkTarget(path, target)
}

// leadsThrough tells whether path is link, or a link that leads there.
func leadsThrough(path, link string) bool {
	folder, statErr := os.Stat(filepath.Dir(link))
	for range 40 { // more than macOS follows
		if path == link || statErr == nil && filepath.Base(path) == filepath.Base(link) && sameFile(filepath.Dir(path), folder) {
			return true
		}
		target, err := os.Readlink(path)
		if err != nil {
			return false
		}
		path = realLinkTarget(path, target)
	}
	return false
}

// homebrewPrefix finds Homebrew's folder when binary is the cask's, in
// <prefix>/Caskroom/raptorpack/<version>/raptorpack, and <prefix>/bin/raptorpack
// leads there.
func homebrewPrefix(binary string) (string, bool) {
	real, err := filepath.EvalSymlinks(binary)
	if err != nil {
		return "", false
	}
	cask := filepath.Dir(filepath.Dir(real))
	caskroom := filepath.Dir(cask)
	if filepath.Base(real) != "raptorpack" || filepath.Base(cask) != "raptorpack" || filepath.Base(caskroom) != "Caskroom" {
		return "", false
	}
	prefix := filepath.Dir(caskroom)
	linked, err := filepath.EvalSymlinks(homebrewLink(prefix))
	if err != nil || filepath.Dir(filepath.Dir(linked)) != cask {
		return "", false
	}
	return prefix, true
}
