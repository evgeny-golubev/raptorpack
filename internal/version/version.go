// Package version holds raptorpack's version, which the build sets with -ldflags -X.
package version

// A release gets Version from its tag; make build sets Commit.
var (
	Version = "dev"
	Commit  string
)

// String returns the version, with the commit when there is one: "dev+153ff0a".
func String() string {
	return text(Version, Commit)
}

func text(version, commit string) string {
	if commit == "" {
		return version
	}
	return version + "+" + commit
}
