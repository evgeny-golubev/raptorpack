package setup

import "path/filepath"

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

// bin is the binary's path for the items' files.
func (env Env) bin() string {
	return LastingPath(env.Binary)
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
