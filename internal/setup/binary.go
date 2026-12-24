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
	target, err := os.Readlink(env.Binary)
	if err != nil || filepath.Base(env.Binary) != filepath.Base(env.binLinkPath()) {
		return env.Binary
	}
	folder, err := os.Stat(filepath.Dir(env.Binary))
	if err != nil || !sameFile(filepath.Dir(env.binLinkPath()), folder) {
		return env.Binary
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(env.Binary), target)
	}
	return target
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
