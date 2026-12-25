package ics

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

type weekday struct {
	nth int // 0 means every
	day time.Weekday
}

type rule struct {
	freq          string
	every, count  int
	until         string
	days          []weekday
	months, mdays []int
	positions     []int
	weekStart     time.Weekday
}

var dayNames = map[string]time.Weekday{"SU": 0, "MO": 1, "TU": 2, "WE": 3, "TH": 4, "FR": 5, "SA": 6}

var errRule = errors.New("A repeating entry uses a rule that is not supported, so only its first date is shown.")
var errSteps = errors.New("The calendar repeats too often to be read completely.")

func numbers(v string, low, high int) ([]int, error) {
	out := []int{}
	for x := range strings.SplitSeq(v, ",") {
		n, err := strconv.Atoi(x)
		if err != nil || n == 0 || n < low || n > high || len(out) >= 400 {
			return nil, errRule
		}
		out = append(out, n)
	}
	return out, nil
}

func parseRule(s string) (rule, error) {
	r := rule{every: 1, weekStart: time.Monday}
	var err error
	for part := range strings.SplitSeq(strings.ToUpper(strings.TrimSpace(s)), ";") {
		k, v, _ := strings.Cut(part, "=")
		switch k {
		case "":
		case "FREQ":
			r.freq = v
		case "INTERVAL":
			if r.every, err = strconv.Atoi(v); err != nil || r.every < 1 || r.every > 10000 {
				return r, errRule
			}
		case "COUNT":
			if r.count, err = strconv.Atoi(v); err != nil || r.count < 1 {
				return r, errRule
			}
		case "UNTIL":
			r.until = v
		case "WKST":
			d, ok := dayNames[v]
			if !ok {
				return r, errRule
			}
			r.weekStart = d
		case "BYMONTH":
			if r.months, err = numbers(v, 1, 12); err != nil {
				return r, err
			}
		case "BYMONTHDAY":
			if r.mdays, err = numbers(v, -31, 31); err != nil {
				return r, err
			}
		case "BYSETPOS":
			if r.positions, err = numbers(v, -366, 366); err != nil {
				return r, err
			}
		case "BYDAY":
			for x := range strings.SplitSeq(v, ",") {
				if len(x) < 2 || len(r.days) > 60 {
					return r, errRule
				}
				d, ok := dayNames[x[len(x)-2:]]
				n := 0
				if a := x[:len(x)-2]; a != "" {
					if n, err = strconv.Atoi(a); err != nil || n == 0 || n < -53 || n > 53 {
						return r, errRule
					}
				}
				if !ok {
					return r, errRule
				}
				r.days = append(r.days, weekday{n, d})
			}
		default:
			if strings.HasPrefix(k, "BY") {
				return r, errRule
			}
		}
	}
	if !slices.Contains([]string{"DAILY", "WEEKLY", "MONTHLY", "YEARLY"}, r.freq) {
		return r, errRule
	}
	return r, nil
}

// repeat returns the clock times of a repeating event inside the wanted time.
func (r *reader) repeat(e *event) ([]time.Time, error) {
	ru, err := parseRule(e.rule)
	if err != nil {
		return nil, err
	}
	days, d := e.length()
	low := e.start.z.wallOf(r.from).Add(-d).AddDate(0, 0, -days-1)
	high := e.start.z.wallOf(r.to).AddDate(0, 0, 1)
	past := func(time.Time) bool { return false }
	if ru.until != "" {
		if t, err := time.Parse("20060102T150405Z", ru.until); err == nil && !e.start.date {
			past = func(w time.Time) bool { return e.start.z.at(w).After(t) }
		} else if t, err := time.Parse("20060102T150405", strings.TrimSuffix(ru.until, "Z")); err == nil {
			past = func(w time.Time) bool { return w.After(t) }
		} else if t, err := time.Parse("20060102", ru.until); err == nil {
			past = func(w time.Time) bool { return !w.Before(t.AddDate(0, 0, 1)) }
		} else {
			return nil, errRule
		}
	}
	s := e.start.wall
	day0 := time.Date(s.Year(), s.Month(), s.Day(), 0, 0, 0, 0, time.UTC)
	clock := s.Sub(day0)
	week0 := day0.AddDate(0, 0, -((int(day0.Weekday()) - int(ru.weekStart) + 7) % 7))
	month0 := time.Date(s.Year(), s.Month(), 1, 0, 0, 0, 0, time.UTC)
	year0 := time.Date(s.Year(), 1, 1, 0, 0, 0, 0, time.UTC)
	period := func(i int) time.Time {
		switch ru.freq {
		case "DAILY":
			return day0.AddDate(0, 0, i*ru.every)
		case "WEEKLY":
			return week0.AddDate(0, 0, 7*i*ru.every)
		case "MONTHLY":
			return month0.AddDate(0, i*ru.every, 0)
		}
		return year0.AddDate(i*ru.every, 0, 0)
	}
	i := 0
	if ru.count == 0 && low.After(s) { // jump close to the wanted time
		gap := int(low.Sub(s).Hours() / 24)
		switch ru.freq {
		case "DAILY":
			i = gap / ru.every
		case "WEEKLY":
			i = gap / 7 / ru.every
		case "MONTHLY":
			i = gap / 31 / ru.every
		default:
			i = gap / 366 / ru.every
		}
		i = max(0, i-1)
	}
	out, n := []time.Time{}, 0
	emit := func(w time.Time) bool { // false ends the series
		n++
		if (ru.count > 0 && n > ru.count) || past(w) || w.After(high) {
			return false
		}
		if !w.Before(low) && len(out) <= maxOut {
			out = append(out, w)
		}
		return true
	}
	if i == 0 && !emit(s) {
		return out, nil
	}
	for ; ; i++ {
		p := period(i)
		if p.After(high) || p.Year() > 2400 {
			return out, nil
		}
		set := ru.inside(p, day0)
		r.steps -= len(set) + 1
		switch ru.freq { // the days that were looked at
		case "MONTHLY":
			r.steps -= 31
		case "YEARLY":
			r.steps -= 366
		}
		if r.steps < 0 {
			return nil, errSteps
		}
		for _, x := range set {
			if w := x.Add(clock); w.After(s) && !emit(w) {
				return out, nil
			}
		}
	}
}

// inside returns the days of one period in order.
func (ru rule) inside(p, first time.Time) []time.Time {
	out := []time.Time{}
	monthOK := func(d time.Time) bool { return len(ru.months) == 0 || slices.Contains(ru.months, int(d.Month())) }
	dayOK := func(d time.Time) bool {
		return len(ru.days) == 0 || slices.ContainsFunc(ru.days, func(x weekday) bool { return x.day == d.Weekday() })
	}
	switch ru.freq {
	case "DAILY":
		if monthOK(p) && dayOK(p) && ru.dateOK(p) {
			return append(out, p)
		}
		return out
	case "WEEKLY":
		for i := range 7 {
			d := p.AddDate(0, 0, i)
			if len(ru.days) == 0 && d.Weekday() != first.Weekday() {
				continue
			}
			if monthOK(d) && dayOK(d) && ru.dateOK(d) {
				out = append(out, d)
			}
		}
	case "MONTHLY":
		if monthOK(p) {
			out = ru.month(p, first.Day())
		}
	case "YEARLY":
		switch {
		case len(ru.months) == 0 && len(ru.days) > 0 && len(ru.mdays) == 0:
			out = pick(p, p.AddDate(1, 0, 0), ru.days)
		case len(ru.months) == 0 && len(ru.mdays) == 0:
			out = ru.month(time.Date(p.Year(), first.Month(), 1, 0, 0, 0, 0, time.UTC), first.Day())
		default:
			for m := time.January; m <= time.December; m++ {
				if d := time.Date(p.Year(), m, 1, 0, 0, 0, 0, time.UTC); monthOK(d) {
					out = append(out, ru.month(d, first.Day())...)
				}
			}
		}
	}
	slices.SortFunc(out, func(a, b time.Time) int { return a.Compare(b) })
	out = slices.CompactFunc(out, func(a, b time.Time) bool { return a.Equal(b) })
	if len(ru.positions) > 0 {
		at := []time.Time{}
		for i := range out {
			if slices.Contains(ru.positions, i+1) || slices.Contains(ru.positions, i-len(out)) {
				at = append(at, out[i])
			}
		}
		out = at
	}
	return out
}

func (ru rule) dateOK(d time.Time) bool {
	if len(ru.mdays) == 0 {
		return true
	}
	last := time.Date(d.Year(), d.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	return slices.Contains(ru.mdays, d.Day()) || slices.Contains(ru.mdays, d.Day()-last-1)
}

func (ru rule) month(m time.Time, day int) []time.Time {
	end := m.AddDate(0, 1, 0)
	out := []time.Time{}
	if len(ru.days) > 0 {
		for _, d := range pick(m, end, ru.days) {
			if ru.dateOK(d) {
				out = append(out, d)
			}
		}
		return out
	}
	for d := m; d.Before(end); d = d.AddDate(0, 0, 1) {
		if (len(ru.mdays) > 0 && ru.dateOK(d)) || (len(ru.mdays) == 0 && d.Day() == day) {
			out = append(out, d)
		}
	}
	return out
}

// pick returns the wanted weekdays between two dates, such as the last Friday.
func pick(from, to time.Time, days []weekday) []time.Time {
	out := []time.Time{}
	for _, w := range days {
		all := []time.Time{}
		for d := from.AddDate(0, 0, (int(w.day)-int(from.Weekday())+7)%7); d.Before(to); d = d.AddDate(0, 0, 7) {
			all = append(all, d)
		}
		switch {
		case w.nth == 0:
			out = append(out, all...)
		case w.nth > 0 && w.nth <= len(all):
			out = append(out, all[w.nth-1])
		case w.nth < 0 && -w.nth <= len(all):
			out = append(out, all[len(all)+w.nth])
		}
	}
	return out
}
