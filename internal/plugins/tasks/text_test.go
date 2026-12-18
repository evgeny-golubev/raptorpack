package tasks

import (
	"testing"
	"time"
	_ "time/tzdata" // the clock-change cases don't depend on the machine's zone files
)

func berlin(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func at(t *testing.T, date string, hour, minute int) time.Time {
	t.Helper()
	d, err := time.Parse(dateLayout, date)
	if err != nil {
		t.Fatal(err)
	}
	return time.Date(d.Year(), d.Month(), d.Day(), hour, minute, 0, 0, berlin(t))
}

func TestClockChangesAreReal(t *testing.T) {
	for date, hours := range map[string]float64{"2026-03-29": 23, "2026-10-25": 25} {
		start := at(t, date, 0, 0)
		if got := start.AddDate(0, 0, 1).Sub(start).Hours(); got != hours {
			t.Errorf("%s in Berlin has %v hours, want %v", date, got, hours)
		}
	}
}

func TestParseDate(t *testing.T) {
	cases := []struct {
		name, today  string
		hour, minute int
		text, want   string
		ok           bool
	}{
		{"next Monday", "2026-11-21", 15, 0, "mon", "2026-11-23", true},
		{"same weekday is next week", "2026-11-21", 15, 0, "saturday", "2026-11-28", true},
		{"tomorrow", "2026-11-21", 15, 0, "tomorrow", "2026-11-22", true},
		{"plus days across a month", "2026-11-21", 15, 0, "+10", "2026-12-01", true},
		{"ISO date", "2026-11-21", 15, 0, "2026-12-01", "2026-12-01", true},
		{"impossible date", "2026-11-21", 15, 0, "2026-02-30", "", false},
		{"empty clears", "2026-11-21", 15, 0, "", "", true},
		{"not a date", "2026-11-21", 15, 0, "soon", "", false},
		{"today", "2026-11-21", 15, 0, "TODAY", "2026-11-21", true},
		{"spaces and case", "2026-11-21", 15, 0, "  MON ", "2026-11-23", true},
		{"part of a weekday", "2026-11-21", 15, 0, "satur", "2026-11-28", true},
		{"two letters are too few", "2026-11-21", 15, 0, "mo", "", false},
		{"plus days with d", "2026-11-21", 15, 0, "+10d", "2026-12-01", true},
		{"plus nothing", "2026-11-21", 15, 0, "+0", "2026-11-21", true},
		{"minus days", "2026-11-21", 15, 0, "-1", "", false},
		{"short ISO date", "2026-11-21", 15, 0, "2026-1-5", "2026-01-05", true},
		{"month 13", "2026-11-21", 15, 0, "2026-13-01", "", false},
		{"day 31 in April", "2026-11-21", 15, 0, "2026-04-31", "", false},
		{"leap day", "2026-11-21", 15, 0, "2028-02-29", "2028-02-29", true},
		{"no leap day", "2026-11-21", 15, 0, "2026-02-29", "", false},

		{"end of January", "2026-01-31", 12, 0, "tomorrow", "2026-02-01", true},
		{"end of February", "2026-02-28", 12, 0, "+1", "2026-03-01", true},
		{"end of February in a leap year", "2028-02-28", 12, 0, "tomorrow", "2028-02-29", true},
		{"end of the year", "2026-12-31", 12, 0, "tomorrow", "2027-01-01", true},
		{"weekday in the next year", "2026-12-31", 12, 0, "fri", "2027-01-01", true},
		{"own weekday in the next year", "2026-12-31", 12, 0, "thu", "2027-01-07", true},

		{"late before summer time", "2026-03-28", 23, 30, "tomorrow", "2026-03-29", true},
		{"two days over summer time", "2026-03-28", 23, 30, "+2", "2026-03-30", true},
		{"Sunday of summer time", "2026-03-28", 23, 30, "sun", "2026-03-29", true},
		{"early on summer time", "2026-03-29", 0, 30, "today", "2026-03-29", true},
		{"after summer time", "2026-03-29", 0, 30, "tomorrow", "2026-03-30", true},
		{"own weekday on summer time", "2026-03-29", 0, 30, "sun", "2026-04-05", true},
		{"late on summer time", "2026-03-29", 23, 30, "tomorrow", "2026-03-30", true},
		{"late before winter time", "2026-10-24", 23, 30, "+1", "2026-10-25", true},
		{"Monday over winter time", "2026-10-24", 23, 30, "mon", "2026-10-26", true},
		{"early on winter time", "2026-10-25", 0, 30, "today", "2026-10-25", true},
		{"late on winter time", "2026-10-25", 23, 30, "tomorrow", "2026-10-26", true},
	}
	for _, c := range cases {
		got, ok := parseDate(c.text, at(t, c.today, c.hour, c.minute))
		if got != c.want || ok != c.ok {
			t.Errorf("%s: parseDate(%q) = %q, %v; want %q, %v", c.name, c.text, got, ok, c.want, c.ok)
		}
	}
}

func TestTodayIsInItsOwnLocation(t *testing.T) {
	early := at(t, "2026-03-29", 0, 30)
	if got, _ := parseDate("today", early); got != "2026-03-29" {
		t.Errorf("today in Berlin = %q", got)
	}
	if got, _ := parseDate("today", early.UTC()); got != "2026-03-28" {
		t.Errorf("today in UTC = %q", got)
	}
}

func TestDays(t *testing.T) {
	adds := []struct {
		date string
		n    int
		want string
	}{
		{"2026-03-28", 1, "2026-03-29"},
		{"2026-03-29", 1, "2026-03-30"},
		{"2026-10-25", 1, "2026-10-26"},
		{"2026-10-26", -2, "2026-10-24"},
		{"2026-12-31", 1, "2027-01-01"},
		{"2028-03-01", -1, "2028-02-29"},
		{"soon", 1, ""},
	}
	for _, c := range adds {
		if got := addDays(c.date, c.n); got != c.want {
			t.Errorf("addDays(%q, %d) = %q, want %q", c.date, c.n, got, c.want)
		}
	}
	betweens := []struct {
		from, to string
		want     int
	}{
		{"2026-03-28", "2026-03-30", 2},
		{"2026-03-29", "2026-03-30", 1},
		{"2026-10-25", "2026-10-26", 1},
		{"2026-10-26", "2026-10-24", -2},
		{"2026-02-28", "2026-03-01", 1},
		{"2028-02-28", "2028-03-01", 2},
		{"2026-12-31", "2027-01-01", 1},
		{"2026-11-21", "soon", 0},
	}
	for _, c := range betweens {
		if got := daysBetween(c.from, c.to); got != c.want {
			t.Errorf("daysBetween(%q, %q) = %d, want %d", c.from, c.to, got, c.want)
		}
	}
	if got := dayText("2026-11-23", false); got != "Mon 23" {
		t.Errorf("dayText = %q", got)
	}
	if got := dayText("2026-11-23", true); got != "Mon 23 Nov" {
		t.Errorf("dayText with month = %q", got)
	}
}

func TestParseEstimate(t *testing.T) {
	cases := map[string]int{
		"1h30":                  90,
		"1.5h":                  90,
		"45":                    45,
		"0m":                    0,
		"soon":                  0,
		"1h30m":                 90,
		"2h":                    120,
		"2H":                    120,
		".5h":                   30,
		"1 h 30":                90,
		"15m":                   15,
		"1.5":                   0,
		"h":                     0,
		"":                      0,
		"99999999999999999999h": 0,
		".001h":                 0,
	}
	for text, want := range cases {
		if got := parseEstimate(text); got != want {
			t.Errorf("parseEstimate(%q) = %d, want %d", text, got, want)
		}
	}
}

func TestFormatMinutes(t *testing.T) {
	cases := map[int]string{85: "1h25", 120: "2h", 45: "45m", 60: "1h", 65: "1h05"}
	for n, want := range cases {
		if got := formatMinutes(n); got != want {
			t.Errorf("formatMinutes(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestParseTitle(t *testing.T) {
	cases := []struct {
		name, text string
		want       title
	}{
		{"rating, name and estimate", "A. Write the report (1h30)", title{"A", "Write the report", 90}},
		{"a year is not an estimate", "Taxes (2025)", title{"", "Taxes (2025)", 0}},
		{"minutes suffix", "C. Walk (30m)", title{"C", "Walk", 30}},
		{"directional marks removed", "Call \u202a123 4567\u202c", title{"", "Call 123 4567", 0}},
		{"other directional marks", "\u200eCall\u2066 me\u2069\u200f", title{"", "Call me", 0}},
		{"no rating D", "D. Walk", title{"", "D. Walk", 0}},
		{"a rating needs a space", "A.Walk", title{"", "A.Walk", 0}},
		{"units are lower case", "Walk (2H)", title{"", "Walk (2H)", 0}},
		{"a zero estimate stays", "X (0m)", title{"", "X (0m)", 0}},
		{"estimate written out", "B. Walk (90m)", title{"B", "Walk", 90}},
		{"estimate without a space", "Walk(30m)", title{"", "Walk", 30}},
		{"a name over two lines", "A. Line\nmore (1h)", title{"A", "Line\nmore", 60}},
	}
	for _, c := range cases {
		if got := parseTitle(c.text); got != c.want {
			t.Errorf("%s: parseTitle(%q) = %+v, want %+v", c.name, c.text, got, c.want)
		}
	}
}

func TestComposeTitle(t *testing.T) {
	cases := []struct {
		t    title
		want string
	}{
		{title{"B", "Walk", 120}, "B. Walk (2h)"},
		{title{"", "Walk", 0}, "Walk"},
		{title{"A", "Walk", 90}, "A. Walk (1h30)"},
	}
	for _, c := range cases {
		if got := composeTitle(c.t.rating, c.t.name, c.t.estimate); got != c.want {
			t.Errorf("composeTitle(%+v) = %q, want %q", c.t, got, c.want)
		}
	}
}

func TestNormalTitle(t *testing.T) {
	cases := map[string]string{
		"A. Swim (1h)":              "swim",
		"C. Morning \t Run (30m)":   "morning run",
		"Taxes (2025)":              "taxes (2025)",
		"\u202aCall\u202c Bob (5m)": "call bob",
	}
	for text, want := range cases {
		if got := normalTitle(text); got != want {
			t.Errorf("normalTitle(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestParseEntry(t *testing.T) {
	today := at(t, "2026-11-21", 15, 0)
	cases := []struct {
		name, text, title, due string
	}{
		{"title and date", "A. Call the bank (20m) fri", "A. Call the bank (20m)", "2026-11-27"},
		{"a one-word entry keeps its word", "Friday", "Friday", ""},
		{"estimate written again", "Pay rent (90m) +3", "Pay rent (1h30)", "2026-11-24"},
		{"today", "Meet Anna today", "Meet Anna", "2026-11-21"},
		{"no date", "Buy milk", "Buy milk", ""},
		{"spaces around", "  Buy milk  ", "Buy milk", ""},
		{"impossible date stays", "Plan 2026-02-30", "Plan 2026-02-30", ""},
		{"weekday written out", "Call Bob (20m) monday", "Call Bob (20m)", "2026-11-23"},
		{"rating without date", "A. Ship it", "A. Ship it", ""},
		{"empty", "", "", ""},
	}
	for _, c := range cases {
		title, due := parseEntry(c.text, today)
		if title != c.title || due != c.due {
			t.Errorf("%s: parseEntry(%q) = %q, %q; want %q, %q", c.name, c.text, title, due, c.title, c.due)
		}
	}
}

func TestDueLabel(t *testing.T) {
	cases := []struct {
		name, today  string
		hour, minute int
		due, want    string
		late         bool
	}{
		{"past due", "2026-11-21", 15, 0, "2026-11-19", "2d past", true},
		{"weekday", "2026-11-21", 15, 0, "2026-11-23", "Mon 23", false},
		{"far", "2026-11-21", 15, 0, "2026-12-10", "10 Dec", false},
		{"no due day", "2026-11-21", 15, 0, "", "", false},
		{"not a day", "2026-11-21", 15, 0, "soon", "", false},
		{"today", "2026-11-21", 15, 0, "2026-11-21", "today", false},
		{"tomorrow", "2026-11-21", 15, 0, "2026-11-22", "tomorrow", false},
		{"one day past", "2026-11-21", 15, 0, "2026-11-20", "1d past", true},
		{"six days", "2026-11-21", 15, 0, "2026-11-27", "Fri 27", false},
		{"seven days", "2026-11-21", 15, 0, "2026-11-28", "28 Nov", false},
		{"next year", "2026-11-21", 15, 0, "2027-01-05", "5 Jan", false},

		{"tomorrow over a month's end", "2026-11-30", 12, 0, "2026-12-01", "tomorrow", false},
		{"weekday over a month's end", "2026-11-30", 12, 0, "2026-12-03", "Thu 3", false},
		{"past over a year's end", "2027-01-01", 12, 0, "2026-12-30", "2d past", true},

		{"tomorrow is summer time", "2026-03-28", 23, 30, "2026-03-29", "tomorrow", false},
		{"weekday over summer time", "2026-03-28", 23, 30, "2026-04-03", "Fri 3", false},
		{"early on summer time, today", "2026-03-29", 0, 30, "2026-03-29", "today", false},
		{"early on summer time, past", "2026-03-29", 0, 30, "2026-03-28", "1d past", true},
		{"late on summer time", "2026-03-29", 23, 30, "2026-03-30", "tomorrow", false},
		{"early on winter time, past", "2026-10-25", 0, 30, "2026-10-24", "1d past", true},
		{"late on winter time, today", "2026-10-25", 23, 30, "2026-10-25", "today", false},
		{"late on winter time, tomorrow", "2026-10-25", 23, 30, "2026-10-26", "tomorrow", false},
		{"a week over winter time", "2026-10-25", 23, 30, "2026-11-01", "1 Nov", false},
	}
	for _, c := range cases {
		got, late := dueLabel(c.due, at(t, c.today, c.hour, c.minute))
		if got != c.want || late != c.late {
			t.Errorf("%s: dueLabel(%q) = %q, %v; want %q, %v", c.name, c.due, got, late, c.want, c.late)
		}
	}
}
