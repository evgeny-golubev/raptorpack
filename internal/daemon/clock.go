package daemon

import (
	"os"
	"sync"
	"time"
)

// localClock is time.Now in the zone that the link names now, as /etc/localtime. Go itself
// reads the Mac's zone only once.
func localClock(link string) func() time.Time {
	if _, fixed := os.LookupEnv("TZ"); fixed {
		return time.Now
	}
	var mu sync.Mutex
	last, zone := "", time.Local
	return func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		if target, err := os.Readlink(link); err == nil && target != last {
			data, _ := os.ReadFile(link)
			if found, err := time.LoadLocationFromTZData(target, data); err == nil {
				last, zone = target, found
			}
		}
		return time.Now().In(zone)
	}
}
