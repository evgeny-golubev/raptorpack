package tasks

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Days are "YYYY-MM-DD" strings, as providers and the state file keep them.
// Their arithmetic is done in UTC, where every day has 24 hours.
const dateLayout = "2006-01-02"

var (
	plusDaysPattern  = regexp.MustCompile(`^\+(\d+)d?$`)
	isoDatePattern   = regexp.MustCompile(`^\d{4}-\d{1,2}-\d{1,2}$`)
	hoursMinPattern  = regexp.MustCompile(`^(\d+)h(\d+)m?$`)
	hoursPattern     = regexp.MustCompile(`^(\d+)h$`)
	fracHoursPattern = regexp.MustCompile(`^(\d*\.\d+)h$`)
	minutesPattern   = regexp.MustCompile(`^(\d+)m?$`)
	ratingPattern    = regexp.MustCompile(`(?s)^([ABC])\.\s+(.*)$`)
	estimatePattern  = regexp.MustCompile(`(?s)^(.*?)\s*\(([\d.]+[hm][\dm]*)\)\s*$`)
	lastWordPattern  = regexp.MustCompile(`(?s)^(.*?)\s+(\S+)$`)
	spacesPattern    = regexp.MustCompile(`\s+`)
)

// Directional marks, which phone numbers often carry, take no column.
var directionalMarks = strings.NewReplacer(
	"\u200e", "", "\u200f", "",
	"\u202a", "", "\u202b", "", "\u202c", "", "\u202d", "", "\u202e", "",
	"\u2066", "", "\u2067", "", "\u2068", "", "\u2069", "",
)

var weekdays = []string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"}

// title is a task's title in parts: rating "A", "B", "C" or "", and estimate
// in minutes or 0.
type title struct {
	rating   string
	name     string
	estimate int
}

// day is t's calendar day in t's own location.
func day(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func parseDay(date string) (time.Time, bool) {
	t, err := time.Parse(dateLayout, date)
	return t, err == nil
}

// addDays is "" when date isn't a day.
func addDays(date string, n int) string {
	t, ok := parseDay(date)
	if !ok {
		return ""
	}
	return t.AddDate(0, 0, n).Format(dateLayout)
}

// daysBetween is negative when to is earlier, and 0 when either isn't a day.
func daysBetween(from, to string) int {
	f, ok1 := parseDay(from)
	t, ok2 := parseDay(to)
	if !ok1 || !ok2 {
		return 0
	}
	return int(t.Sub(f).Hours() / 24)
}

// dayText is "Mon 23", or with month "Mon 23 Nov".
func dayText(date string, month bool) string {
	t, ok := parseDay(date)
	if !ok {
		return ""
	}
	if month {
		return t.Format("Mon 2 Jan")
	}
	return t.Format("Mon 2")
}

// parseDate reads a typed day: "today", "tomorrow", a weekday or its first
// three letters (the next such day after today), "+N" days, or YYYY-MM-DD.
// Empty text gives "", which clears a date; ok is false when the text isn't
// understood.
func parseDate(text string, today time.Time) (string, bool) {
	text = strings.ToLower(strings.TrimSpace(text))
	d := day(today)
	switch text {
	case "":
		return "", true
	case "today":
		return d.Format(dateLayout), true
	case "tomorrow":
		return d.AddDate(0, 0, 1).Format(dateLayout), true
	}
	if m := plusDaysPattern.FindStringSubmatch(text); m != nil {
		n, err := strconv.Atoi(m[1])
		if err != nil {
			return "", false
		}
		return d.AddDate(0, 0, n).Format(dateLayout), true
	}
	if isoDatePattern.MatchString(text) {
		t, err := time.Parse("2006-1-2", text)
		if err != nil {
			return "", false
		}
		return t.Format(dateLayout), true
	}
	if len(text) >= 3 {
		for i, name := range weekdays {
			if strings.HasPrefix(name, text) {
				return d.AddDate(0, 0, (i-int(d.Weekday())+6)%7+1).Format(dateLayout), true
			}
		}
	}
	return "", false
}

// parseEstimate reads minutes: "15m", "1h", "1h30", "1.5h" or a bare number of
// minutes. It is 0 when not understood or not above zero.
func parseEstimate(text string) int {
	text = strings.ToLower(strings.Join(strings.Fields(text), ""))
	number := func(s string) float64 {
		n, _ := strconv.ParseFloat(s, 64)
		return n
	}
	minutes := 0.0
	if m := hoursMinPattern.FindStringSubmatch(text); m != nil {
		minutes = number(m[1])*60 + number(m[2])
	} else if m := hoursPattern.FindStringSubmatch(text); m != nil {
		minutes = number(m[1]) * 60
	} else if m := fracHoursPattern.FindStringSubmatch(text); m != nil {
		minutes = math.Floor(number(m[1])*60 + 0.5)
	} else if m := minutesPattern.FindStringSubmatch(text); m != nil {
		minutes = number(m[1])
	}
	if minutes < 1 || minutes > math.MaxInt32 {
		return 0
	}
	return int(minutes)
}

// formatMinutes writes minutes as in a title: "45m", "2h" or "1h30".
func formatMinutes(n int) string {
	if n < 60 {
		return fmt.Sprintf("%dm", n)
	}
	if n%60 == 0 {
		return fmt.Sprintf("%dh", n/60)
	}
	return fmt.Sprintf("%dh%02d", n/60, n%60)
}

// parseTitle splits "A. Name (1h30)". An estimate needs a unit, so
// "Taxes (2025)" keeps its year.
func parseTitle(s string) title {
	s = directionalMarks.Replace(s)
	var t title
	rest := s
	if m := ratingPattern.FindStringSubmatch(s); m != nil {
		t.rating, rest = m[1], m[2]
	}
	name := rest
	if m := estimatePattern.FindStringSubmatch(rest); m != nil {
		if minutes := parseEstimate(m[2]); minutes > 0 {
			name, t.estimate = m[1], minutes
		}
	}
	t.name = strings.TrimSpace(name)
	return t
}

func composeTitle(rating, name string, estimate int) string {
	s := name
	if rating != "" {
		s = rating + ". " + s
	}
	if estimate > 0 {
		s += " (" + formatMinutes(estimate) + ")"
	}
	return s
}

// normalTitle is a title without rating and estimate, in lower case, to
// compare titles.
func normalTitle(s string) string {
	return spacesPattern.ReplaceAllString(strings.ToLower(parseTitle(s).name), " ")
}

// parseEntry reads a typed task, "A. Title (20m) fri": its title, and its due
// day when the last word is a date, else "". A title of one word keeps that
// word.
func parseEntry(text string, today time.Time) (string, string) {
	text = strings.TrimSpace(text)
	due := ""
	if m := lastWordPattern.FindStringSubmatch(text); m != nil && strings.TrimSpace(m[1]) != "" {
		if date, ok := parseDate(m[2], today); ok && date != "" {
			due, text = date, strings.TrimSpace(m[1])
		}
	}
	t := parseTitle(text)
	return composeTitle(t.rating, t.name, t.estimate), due
}

// dueLabel shows a due day: "today", "tomorrow", "Mon 23" within a week,
// "30 Nov" later, or "2d past" with late true. It is "" without a due day.
func dueLabel(due string, today time.Time) (label string, late bool) {
	t, ok := parseDay(due)
	if !ok {
		return "", false
	}
	n := int(t.Sub(day(today)).Hours() / 24)
	switch {
	case n < 0:
		return fmt.Sprintf("%dd past", -n), true
	case n == 0:
		return "today", false
	case n == 1:
		return "tomorrow", false
	case n < 7:
		return t.Format("Mon 2"), false
	}
	return t.Format("2 Jan"), false
}
