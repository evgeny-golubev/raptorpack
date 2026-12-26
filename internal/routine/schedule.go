// Package routine holds saved prompts that start on a schedule or by hand.
package routine

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

const onceLayout = "2006-01-02 15:04"

var (
	cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

	dayWords = map[string]string{
		"*": "every day", "1-5": "weekdays", "mon-fri": "weekdays",
		"0": "Sun", "1": "Mon", "2": "Tue", "3": "Wed", "4": "Thu", "5": "Fri", "6": "Sat",
		"sun": "Sun", "mon": "Mon", "tue": "Tue", "wed": "Wed", "thu": "Thu", "fri": "Fri", "sat": "Sat",
	}
)

// Schedule says when a routine starts: by a cron line, or once.
type Schedule struct {
	line string
	cron cron.Schedule // nil for one start
	once time.Time     // the clock reading, in UTC
}

// Parse reads a cron line of five fields, or YYYY-MM-DD HH:MM for one start.
func Parse(text string) (Schedule, error) {
	fields := strings.Fields(text)
	line := strings.Join(fields, " ")
	switch len(fields) {
	case 2:
		once, err := time.Parse(onceLayout, line)
		if err != nil {
			reason := ""
			if parseErr, ok := errors.AsType[*time.ParseError](err); ok {
				reason = parseErr.Message
			}
			return Schedule{}, fmt.Errorf("%q isn't a time as YYYY-MM-DD HH:MM%s", line, reason)
		}
		return Schedule{line: line, once: once}, nil
	case 5:
		spec, err := cronParser.Parse(line)
		if err != nil {
			return Schedule{}, fmt.Errorf("%q isn't a cron line: %w", line, err)
		}
		return Schedule{line: line, cron: spec}, nil
	}
	return Schedule{}, fmt.Errorf("%q isn't a schedule: give five cron fields (minute hour day month weekday) or YYYY-MM-DD HH:MM", line)
}

// Next is the first start after the given moment by the clocks of zone, or the
// zero time when there is none. A time that a clock change leaves out starts
// as much later as the clocks jump, and one that comes twice starts once.
func (s Schedule) Next(after time.Time, zone *time.Location) time.Time {
	if s.cron == nil {
		if start := atClock(s.once, zone); start.After(after) {
			return start
		}
		return time.Time{}
	}
	// The cron library skips a left-out time and repeats a double one, so it
	// only sees clock readings, in UTC. Going back covers starts that a clock
	// change moved past their reading.
	clock := clockOf(after.In(zone)).Add(-3 * time.Hour)
	for {
		clock = s.cron.Next(clock)
		if clock.IsZero() {
			return time.Time{}
		}
		if start := atClock(clock, zone); start.After(after) {
			return start
		}
	}
}

// moved is a start that was saved by the clocks of the zone from, as the clocks of now's
// zone have it. One that is due already stays, unless it's the only one.
func (s Schedule) moved(start time.Time, from string, now time.Time) time.Time {
	zone := now.Location()
	switch {
	case s.cron == nil:
		return atClock(s.once, zone)
	case start.After(now) && zone.String() != from: // in the same zone, a clock set back would repeat a start
		return s.Next(now, zone)
	}
	return start
}

// Words says the schedule in short words, or is the cron line when it has none.
func (s Schedule) Words() string {
	if s.cron == nil {
		return s.once.Format("once 2 Jan 15:04")
	}
	fields := strings.Fields(s.line)
	minute, minuteErr := strconv.Atoi(fields[0])
	hour, hourErr := strconv.Atoi(fields[1])
	day, ok := dayWords[strings.ToLower(fields[4])]
	if minuteErr != nil || hourErr != nil || fields[2] != "*" || fields[3] != "*" || !ok {
		return s.line
	}
	return fmt.Sprintf("%s %02d:%02d", day, hour, minute)
}

// When is a moment as clocks in now's zone show it, in words that change only at midnight.
func When(at int64, now time.Time) string {
	then := time.Unix(at, 0).In(now.Location())
	for days, word := range map[int]string{-1: "yesterday", 0: "today", 1: "tomorrow"} {
		if then.Format(time.DateOnly) == now.AddDate(0, 0, days).Format(time.DateOnly) {
			return word + then.Format(" 15:04")
		}
	}
	if then.Year() != now.Year() {
		return then.Format("2 Jan 2006 15:04")
	}
	return then.Format("Mon 2 Jan 15:04")
}

// clockOf is what the clocks show at t, as a time in UTC.
func clockOf(t time.Time) time.Time {
	return inZone(t, time.UTC)
}

// atClock is the moment when the clocks of zone show the reading.
func atClock(clock time.Time, zone *time.Location) time.Time {
	t := inZone(clock, zone)
	// For a left-out time, time.Date goes back in some zones and forward in others.
	return t.Add(max(0, clock.Sub(clockOf(t))))
}

func inZone(t time.Time, zone *time.Location) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), zone)
}
