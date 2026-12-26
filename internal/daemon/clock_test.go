package daemon

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLocalClockFollowsTheMac(t *testing.T) {
	t.Setenv("TZ", "") // so that it's put back
	uiMust(t, os.Unsetenv("TZ"))
	link := filepath.Join(t.TempDir(), "localtime")
	now := localClock(link)
	for zone, want := range map[string]int{"Asia/Tokyo": 9 * 3600, "Asia/Kolkata": 5*3600 + 1800, "UTC": 0} {
		_ = os.Remove(link)
		now() // between two zones the last one stays
		uiMust(t, os.Symlink(filepath.Join("/usr/share/zoneinfo", zone), link))
		if _, offset := now().Zone(); offset != want {
			t.Errorf("in %s the clock is %d s off UTC, want %d", zone, offset, want)
		}
	}
}
