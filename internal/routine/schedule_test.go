package routine

import (
	"slices"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // the clock-change cases don't depend on the machine's zone files
)

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func parse(t *testing.T, text string) Schedule {
	t.Helper()
	s, err := Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func moment(t *testing.T, text string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, text)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func TestParseErrors(t *testing.T) {
	for text, want := range map[string]string{
		"":                    "five cron fields",
		"2026-12-24":          "YYYY-MM-DD HH:MM",
		"0 7 * *":             "five cron fields",
		"0 0 7 * * *":         "five cron fields",
		"@daily":              "five cron fields",
		"@every 1h":           "YYYY-MM-DD HH:MM",
		"@every 1 2 3 4":      "descriptors",
		"TZ=UTC 0 7 * * *":    "five cron fields",
		"TZ=UTC\t0\t7\t*\t*":  "isn't a cron line",
		"CRON_TZ=UTC 0 7 * *": "isn't a cron line",
		"60 7 * * *":          "above maximum (59)",
		"0 25 * * *":          "above maximum (23)",
		"0 7 0 * *":           "below minimum (1)",
		"0 7 * * someday":     "someday",
		"tomorrow 09:00":      "YYYY-MM-DD HH:MM",
		"2026-02-30 09:00":    "day out of range",
		"2026-12-24 25:00":    "hour out of range",
		"2026-12-24 09:00:30": "YYYY-MM-DD HH:MM",
	} {
		if _, err := Parse(text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Parse(%q) says %v, want %q in it", text, err, want)
		}
	}
}

func TestWords(t *testing.T) {
	for text, want := range map[string]string{
		"0 7 * * *":          "every day 07:00",
		"0 7 * * 1-5":        "weekdays 07:00",
		"05 18 * * MON-FRI":  "weekdays 18:05",
		"0 6 * * 1":          "Mon 06:00",
		"0 6 * * sun":        "Sun 06:00",
		" 2026-12-24  09:00": "once 24 Dec 09:00",
		"*/15 * * * *":       "*/15 * * * *",
		"0 7,19 * * *":       "0 7,19 * * *",
		"0  7 1 * *":         "0 7 1 * *",
		"0 7 * 6 *":          "0 7 * 6 *",
		"0 7 * * 1,3":        "0 7 * * 1,3",
	} {
		if got := parse(t, text).Words(); got != want {
			t.Errorf("Words of %q are %q, want %q", text, got, want)
		}
	}
}

func TestNext(t *testing.T) {
	berlin := zone(t, "Europe/Berlin")
	cases := []struct{ name, text, after, want string }{
		{"later today", "0 7 * * *", "2026-12-24T06:59:59+01:00", "2026-12-24T07:00:00+01:00"},
		{"not the same moment again", "0 7 * * *", "2026-12-24T07:00:00+01:00", "2026-12-25T07:00:00+01:00"},
		{"within the minute", "0 7 * * *", "2026-12-24T07:00:00.5+01:00", "2026-12-25T07:00:00+01:00"},
		{"asked in another zone", "0 7 * * *", "2026-12-24T23:30:00-08:00", "2026-12-26T07:00:00+01:00"},
		{"over the weekend", "0 7 * * 1-5", "2026-12-25T08:00:00+01:00", "2026-12-28T07:00:00+01:00"},
		{"weekly", "0 6 * * 1", "2026-12-28T06:00:00+01:00", "2027-01-04T06:00:00+01:00"},
		{"every quarter of an hour", "*/15 * * * *", "2026-12-31T23:50:00+01:00", "2027-01-01T00:00:00+01:00"},
		{"short months have no 31st", "0 9 31 * *", "2026-08-31T09:00:00+02:00", "2026-10-31T09:00:00+01:00"},
		{"the last day of a month", "0 9 * * *", "2026-04-30T09:00:00+02:00", "2026-05-01T09:00:00+02:00"},
		{"29 February", "0 9 29 2 *", "2026-01-01T00:00:00+01:00", "2028-02-29T09:00:00+01:00"},
		{"30 February", "0 9 30 2 *", "2026-01-01T00:00:00+01:00", ""},
		{"once", "2026-12-24 09:00", "2026-12-01T00:00:00+01:00", "2026-12-24T09:00:00+01:00"},
		{"once, now", "2026-12-24 09:00", "2026-12-24T09:00:00+01:00", ""},
		{"once, passed", "2026-12-24 09:00", "2026-12-25T00:00:00+01:00", ""},
		{"once, at a time left out", "2026-03-29 02:30", "2026-03-01T00:00:00+01:00", "2026-03-29T03:30:00+02:00"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := parse(t, c.text).Next(moment(t, c.after), berlin)
			if c.want == "" {
				if !got.IsZero() {
					t.Errorf("got %v, want none", got)
				}
				return
			}
			if !got.Equal(moment(t, c.want)) {
				t.Errorf("got %v, want %s", got, c.want)
			}
		})
	}
}

// The clock is asked at every start and also in between, as after a restart.
func TestClockChanges(t *testing.T) {
	cases := []struct {
		name, zone, text, from, to string
		want                       []string
	}{
		{
			"left out in Berlin", "Europe/Berlin", "30 2 * * *",
			"2026-03-28T00:00:00+01:00", "2026-03-31T00:00:00+02:00",
			[]string{"03-28 02:30 CET", "03-29 03:30 CEST", "03-30 02:30 CEST"},
		},
		{
			"left out in New York", "America/New_York", "30 2 * * *",
			"2026-03-07T00:00:00-05:00", "2026-03-10T00:00:00-04:00",
			[]string{"03-07 02:30 EST", "03-08 03:30 EDT", "03-09 02:30 EDT"},
		},
		{
			"several left out", "Europe/Berlin", "*/20 2 * * *",
			"2026-03-29T00:00:00+01:00", "2026-03-30T00:00:00+02:00",
			[]string{"03-29 03:00 CEST", "03-29 03:20 CEST", "03-29 03:40 CEST"},
		},
		{
			"every hour in spring", "Europe/Berlin", "0 * * * *",
			"2026-03-29T00:30:00+01:00", "2026-03-29T04:30:00+02:00",
			[]string{"03-29 01:00 CET", "03-29 03:00 CEST", "03-29 04:00 CEST"},
		},
		{
			"twice in Berlin", "Europe/Berlin", "30 2 * * *",
			"2026-10-24T00:00:00+02:00", "2026-10-27T00:00:00+01:00",
			[]string{"10-24 02:30 CEST", "10-25 02:30 CET", "10-26 02:30 CET"},
		},
		{
			"twice in New York", "America/New_York", "30 1 * * *",
			"2026-10-31T00:00:00-04:00", "2026-11-03T00:00:00-05:00",
			[]string{"10-31 01:30 EDT", "11-01 01:30 EDT", "11-02 01:30 EST"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, loc := parse(t, c.text), zone(t, c.zone)
			end := moment(t, c.to)
			var got []string
			for now := moment(t, c.from); now.Before(end); now = now.Add(10 * time.Minute) {
				next := s.Next(now, loc)
				if !next.After(now) {
					t.Fatalf("the next start after %v is %v", now, next)
				}
				text := next.Format("01-02 15:04 MST")
				if next.Before(end) && !slices.Contains(got, text) {
					got = append(got, text)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("starts %q, want %q", got, c.want)
			}
		})
	}
}

func TestNextFollowsTheZone(t *testing.T) {
	after := moment(t, "2026-12-24T00:00:00Z")
	for _, text := range []string{"0 7 * * *", "2026-12-24 07:00"} {
		s := parse(t, text)
		for name, want := range map[string]string{
			"Europe/Berlin":    "2026-12-24T06:00:00Z",
			"America/New_York": "2026-12-24T12:00:00Z",
		} {
			if got := s.Next(after, zone(t, name)); !got.Equal(moment(t, want)) {
				t.Errorf("%q in %s starts at %v, want %s", text, name, got.UTC(), want)
			}
		}
	}
}

func TestWhen(t *testing.T) {
	zone := time.FixedZone("test", -5*3600)
	now := time.Date(2027, 1, 1, 23, 30, 0, 0, zone)
	at := func(day, hour int) int64 { return time.Date(2027, 1, day, hour, 5, 0, 0, zone).Unix() }
	for _, c := range []struct {
		at   int64
		want string
	}{
		{at(1, 0), "today 00:05"},
		{at(0, 9), "yesterday 09:05"},
		{at(2, 0), "tomorrow 00:05"},
		{at(3, 9), "Sun 3 Jan 09:05"},
		{at(-1, 9), "30 Dec 2026 09:05"},
	} {
		if got := When(c.at, now); got != c.want {
			t.Errorf("%d: %q, want %q", c.at, got, c.want)
		}
	}
}
