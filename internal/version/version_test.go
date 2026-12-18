package version

import "testing"

func TestText(t *testing.T) {
	for _, c := range []struct {
		version, commit, want string
	}{
		{"dev", "", "dev"},
		{"dev", "153ff0a", "dev+153ff0a"},
		{"2.0.0", "", "2.0.0"},
	} {
		if got := text(c.version, c.commit); got != c.want {
			t.Errorf("text(%q, %q) = %q, want %q", c.version, c.commit, got, c.want)
		}
	}
}

func TestStringWithoutBuildFlags(t *testing.T) {
	if got := String(); got != "dev" {
		t.Errorf("String() = %q, want dev", got)
	}
}
