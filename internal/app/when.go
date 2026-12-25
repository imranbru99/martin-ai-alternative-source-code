package app

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/imranbru99/martin-ai-alternative-source-code/internal/ics"
)

// moment is a date found in a sentence. Timed tells whether a clock time was named.
type moment struct {
	T     time.Time
	Timed bool
}

const lead = `(?:\b(?:by|on|before|until|till|from|due|no later than|starting)\s+)?`
const monthNames = `jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|june?|july?|aug(?:ust)?|sept?(?:ember)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?`
const numWords = `\d{1,3}|an?|one|two|three|four|five|six|ten`

var (
	reISO     = regexp.MustCompile(`(?i)` + lead + `\b(\d{4})-(\d{2})-(\d{2})\b`)
	reIn      = regexp.MustCompile(`(?i)\b(?:with)?in (half an|` + numWords + `) (minutes?|mins?|hours?|days?|weeks?|months?)\b`)
	reNear    = regexp.MustCompile(`(?i)` + lead + `\b(today|tonight|the day after tomorrow|day after tomorrow|tomorrow)\b`)
	reWeekday = regexp.MustCompile(`(?i)` + lead + `\b(?:(this|next) )?(monday|tuesday|wednesday|thursday|friday|saturday|sunday)\b`)
	reShort   = regexp.MustCompile(`(?i)\b(?:by|on|before|until|next|this) (mon|tues?|wed|thu(?:rs?)?|fri|sat|sun)\b`)
	reDayMon  = regexp.MustCompile(`(?i)` + lead + `(?:the )?\b(\d{1,2})(?:st|nd|rd|th)?\.? (?:of )?(` + monthNames + `)\b(?:,? (\d{4})\b)?`)
	reMonDay  = regexp.MustCompile(`(?i)` + lead + `\b(` + monthNames + `) (\d{1,2})(?:st|nd|rd|th)?\b(?:,? (\d{4})\b)?`)
	reEnd     = regexp.MustCompile(`(?i)` + lead + `\b(?:the )?end of (?:the |this )?(day|week|month)\b`)
	reNext    = regexp.MustCompile(`(?i)` + lead + `\bnext (week|month)\b`)
	reClock   = regexp.MustCompile(`(?i)(?:\b(?:at|from|by|before|around)\s+)?\b(\d{1,2})[:.](\d{2})(?:\s*(am|pm)\b|\b)`)
	reHour    = regexp.MustCompile(`(?i)(?:\b(?:at|from|by|before|around)\s+)?\b(\d{1,2})\s*(am|pm)\b`)
	reAt      = regexp.MustCompile(`(?i)\bat (\d{1,2})\b(?: o['’]clock)?`)
	reNamed   = regexp.MustCompile(`(?i)(?:\b(?:at|by|before|in the|this|around)\s+)?\b(noon|midday|midnight|morning|afternoon|evening)\b`)
	spaces    = regexp.MustCompile(`\s+`)
)

var weekdays = map[string]time.Weekday{"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6}
var months = map[string]time.Month{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12}
var words = map[string]int{"a": 1, "an": 1, "one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "ten": 10}

func count(s string) int {
	if n, ok := words[strings.ToLower(s)]; ok {
		return n
	}
	n, _ := strconv.Atoi(s)
	return n
}

func dayOf(t time.Time) time.Time {
	return ics.At(time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), t.Location())
}

func clock(day time.Time, h, m int) time.Time {
	return ics.At(time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, time.UTC), day.Location())
}

// findWhen reads the first date and the first clock time of a sentence. It returns
// the sentence without them. now decides the time zone and what "Friday" means.
func findWhen(s string, now time.Time) (moment, string, bool) {
	today := dayOf(now)
	var day time.Time
	exact := false
	cut := func(at []int) { s = s[:at[0]] + " " + s[at[1]:] }
	group := func(at []int, i int) string {
		if at[2*i] < 0 {
			return ""
		}
		return s[at[2*i]:at[2*i+1]]
	}
	valid := func(y int, m time.Month, d int) bool {
		day = clock(time.Date(y, m, d, 0, 0, 0, 0, now.Location()), 0, 0)
		if day.Day() != d || day.Month() != m || y < 2000 || y > 2200 {
			day = time.Time{}
		}
		return !day.IsZero()
	}
	date := func(m, d, y string) bool {
		n, _ := strconv.Atoi(d)
		mo := months[strings.ToLower(m)[:3]]
		if y != "" {
			yy, _ := strconv.Atoi(y)
			return valid(yy, mo, n)
		}
		if !valid(now.Year(), mo, n) {
			return false
		}
		if day.Before(today.AddDate(0, 0, -30)) { // a date long past means next year
			return valid(now.Year()+1, mo, n)
		}
		return true
	}
	dayName := func(which string, w time.Weekday) {
		n := (int(w) - int(now.Weekday()) + 7) % 7
		if which == "next" { // the week after this one, which starts on Monday
			n = 7 - (int(now.Weekday())+6)%7 + (int(w)+6)%7
		} else if n == 0 && which != "this" {
			n = 7
		}
		day = clock(today.AddDate(0, 0, n), 0, 0)
	}
	if at := reISO.FindStringSubmatchIndex(s); at != nil {
		y, _ := strconv.Atoi(group(at, 1))
		m, _ := strconv.Atoi(group(at, 2))
		d, _ := strconv.Atoi(group(at, 3))
		if valid(y, time.Month(m), d) {
			cut(at)
		}
	} else if at := reIn.FindStringSubmatchIndex(s); at != nil {
		n, unit := group(at, 1), strings.ToLower(group(at, 2))
		half := strings.EqualFold(n, "half an")
		switch {
		case half && strings.HasPrefix(unit, "hour"):
			day, exact = now.Add(30*time.Minute), true
		case half:
		case strings.HasPrefix(unit, "min"):
			day, exact = now.Add(time.Duration(count(n))*time.Minute), true
		case strings.HasPrefix(unit, "hour"):
			day, exact = now.Add(time.Duration(count(n))*time.Hour), true
		case strings.HasPrefix(unit, "day"):
			day = clock(today.AddDate(0, 0, count(n)), 0, 0)
		case strings.HasPrefix(unit, "week"):
			day = clock(today.AddDate(0, 0, 7*count(n)), 0, 0)
		default:
			day = clock(today.AddDate(0, count(n), 0), 0, 0)
		}
		if !day.IsZero() {
			cut(at)
		}
	} else if at := reNear.FindStringSubmatchIndex(s); at != nil {
		w := strings.ToLower(group(at, 1))
		n := 0
		if strings.HasSuffix(w, "after tomorrow") {
			n = 2
		} else if w == "tomorrow" {
			n = 1
		}
		day = clock(today.AddDate(0, 0, n), 0, 0)
		if w == "tonight" {
			s = s[:at[1]] + " evening" + s[at[1]:]
		}
		cut(at)
	} else if at := reDayMon.FindStringSubmatchIndex(s); at != nil && date(group(at, 2), group(at, 1), group(at, 3)) {
		cut(at)
	} else if at := reMonDay.FindStringSubmatchIndex(s); at != nil && date(group(at, 1), group(at, 2), group(at, 3)) {
		cut(at)
	} else if at := reWeekday.FindStringSubmatchIndex(s); at != nil {
		dayName(strings.ToLower(group(at, 1)), weekdays[strings.ToLower(group(at, 2))[:3]])
		cut(at)
	} else if at := reShort.FindStringSubmatchIndex(s); at != nil {
		which, _, _ := strings.Cut(strings.ToLower(s[at[0]:at[1]]), " ")
		dayName(which, weekdays[strings.ToLower(group(at, 1))[:3]])
		cut(at)
	} else if at := reEnd.FindStringSubmatchIndex(s); at != nil {
		switch strings.ToLower(group(at, 1)) {
		case "day":
			day = today
		case "week": // Friday, or today at the weekend
			n := (int(time.Friday) - int(now.Weekday()) + 7) % 7
			if now.Weekday() == time.Saturday || now.Weekday() == time.Sunday {
				n = 0
			}
			day = clock(today.AddDate(0, 0, n), 0, 0)
		default:
			day = clock(time.Date(now.Year(), now.Month()+1, 0, 0, 0, 0, 0, now.Location()), 0, 0)
		}
		cut(at)
	} else if at := reNext.FindStringSubmatchIndex(s); at != nil {
		if strings.EqualFold(group(at, 1), "week") {
			dayName("next", time.Monday)
		} else {
			day = clock(time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, now.Location()), 0, 0)
		}
		cut(at)
	}
	h, m, timed := 0, 0, false
	if !exact {
		half := func(h int, ap string) (int, bool) {
			switch strings.ToLower(ap) {
			case "pm":
				if h < 1 || h > 12 {
					return 0, false
				}
				return h%12 + 12, true
			case "am":
				if h < 1 || h > 12 {
					return 0, false
				}
				return h % 12, true
			}
			return h, h < 24
		}
		if at := reClock.FindStringSubmatchIndex(s); at != nil {
			h, _ = strconv.Atoi(group(at, 1))
			m, _ = strconv.Atoi(group(at, 2))
			if h, timed = half(h, group(at, 3)); timed && m < 60 {
				cut(at)
			} else {
				timed = false
			}
		} else if at := reHour.FindStringSubmatchIndex(s); at != nil {
			h, _ = strconv.Atoi(group(at, 1))
			if h, timed = half(h, group(at, 2)); timed {
				cut(at)
			}
		} else if at := reAt.FindStringSubmatchIndex(s); at != nil {
			h, _ = strconv.Atoi(group(at, 1))
			if timed = h < 24; timed {
				if h >= 1 && h <= 6 { // "at 3" is said about the afternoon
					h += 12
				}
				cut(at)
			}
		} else if at := reNamed.FindStringSubmatchIndex(s); at != nil && (!day.IsZero() || strings.Contains(s[at[0]:at[1]], " ")) {
			h, timed = map[string]int{"noon": 12, "midday": 12, "midnight": 0, "morning": 9, "afternoon": 14, "evening": 19}[strings.ToLower(group(at, 1))], true
			if strings.EqualFold(group(at, 1), "midnight") && !day.IsZero() {
				day = clock(day.AddDate(0, 0, 1), 0, 0)
			}
			cut(at)
		}
	}
	if day.IsZero() && !timed {
		return moment{}, s, false
	}
	if day.IsZero() {
		day = clock(today, h, m)
		if !day.After(now) {
			day = clock(today.AddDate(0, 0, 1), h, m)
		}
	} else if timed {
		day = clock(day, h, m)
	}
	s = strings.Trim(spaces.ReplaceAllString(s, " "), " ,;:-–")
	return moment{day, timed || exact}, s, true
}
