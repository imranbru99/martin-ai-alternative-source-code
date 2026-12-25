// Package ics reads calendar files (RFC 5545): time zones, repeating events and
// changed or cancelled dates. Every step is bounded, because files come from outside.
package ics

import (
	"errors"
	"net/mail"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits for one file.
const (
	MaxBytes  = 3 << 20
	maxEvents = 20000
	maxOut    = 5000
	maxSteps  = 1500000
	maxPeople = 200
)

// Person takes part in an event.
type Person struct {
	Name   string `json:"name"`
	Email  string `json:"email"`
	Status string `json:"status,omitempty"`
}

// Event is one date of an event. Repeating events give one Event for each date.
type Event struct {
	UID, Key, Title, Place, About, URL string
	Start, Stop                        time.Time
	AllDay, Free                       bool
	Organizer                          Person
	People                             []Person
}

// Result is everything found between two dates.
type Result struct {
	Name   string
	Events []Event
	Notes  []string // what could not be read
}

type prop struct {
	params map[string]string
	value  string
}

type stamp struct {
	wall time.Time // clock time, written as if it were UTC
	date bool
	z    zone
}

func (s stamp) time() time.Time { return s.z.at(s.wall) }

type event struct {
	uid, title, place, about, url string
	start, stop                   stamp
	duration                      string
	hasStop, free, cancelled      bool
	seq                           int
	rule                          string
	except, extra                 []stamp
	original                      *stamp
	organizer                     Person
	people                        []Person
	bad                           bool
}

var errFormat = errors.New("this is not a calendar file")

// Read returns the events of a file that touch the time from..to. Times without a
// zone, and whole days, are read in home.
func Read(data []byte, from, to time.Time, home *time.Location) (Result, error) {
	res := Result{}
	if len(data) > MaxBytes {
		return res, errors.New("the calendar is larger than 3 MB")
	}
	s := strings.TrimSpace(strings.TrimPrefix(strings.ToValidUTF8(string(data), "\uFFFD"), "\uFEFF"))
	if len(s) < 15 || !strings.EqualFold(s[:15], "BEGIN:VCALENDAR") {
		return res, errFormat
	}
	r := &reader{home: home, zones: map[string]zone{}, defs: map[string][]*observance{}, from: from, to: to, notes: map[string]bool{}, steps: maxSteps}
	ls := unfold(s)
	r.readZones(ls)
	es := r.readEvents(ls)
	res.Name = r.name
	res.Events = r.dates(es)
	for n := range r.notes {
		res.Notes = append(res.Notes, n)
	}
	slices.Sort(res.Notes)
	return res, nil
}

type reader struct {
	home     *time.Location
	zones    map[string]zone
	defs     map[string][]*observance
	from, to time.Time
	name     string
	notes    map[string]bool
	steps    int
}

func (r *reader) note(s string) { r.notes[s] = true }

func unfold(s string) []string {
	out := []string{}
	var b strings.Builder
	for l := range strings.SplitSeq(s, "\n") {
		l = strings.TrimSuffix(l, "\r")
		if l != "" && (l[0] == ' ' || l[0] == '\t') {
			if b.Len() < 100000 {
				b.WriteString(l[1:])
			}
			continue
		}
		if b.Len() > 0 {
			out = append(out, b.String())
		}
		b.Reset()
		b.WriteString(l)
	}
	return append(out, b.String())
}

// split reads NAME;PARAM="a:b";X=1:value
func split(l string) (string, prop) {
	p := prop{params: map[string]string{}}
	quoted, cuts, end := false, []int{}, -1
	for i := 0; i < len(l) && end < 0; i++ {
		switch l[i] {
		case '"':
			quoted = !quoted
		case ';':
			if !quoted {
				cuts = append(cuts, i)
			}
		case ':':
			if !quoted {
				end = i
			}
		}
	}
	if end < 0 {
		return "", p
	}
	p.value = l[end+1:]
	name := l[:end]
	if len(cuts) > 0 {
		name = l[:cuts[0]]
		for i, c := range cuts[:min(len(cuts), 30)] {
			e := end
			if i+1 < len(cuts) {
				e = cuts[i+1]
			}
			k, v, _ := strings.Cut(l[c+1:e], "=")
			p.params[strings.ToUpper(k)] = strings.Trim(v, `"`)
		}
	}
	return strings.ToUpper(strings.TrimSpace(name)), p
}

var unescaper = strings.NewReplacer(`\\`, `\`, `\n`, "\n", `\N`, "\n", `\,`, ",", `\;`, ";")

func text(s string, limit int) string {
	s = strings.TrimSpace(unescaper.Replace(s))
	if len(s) > limit {
		s = s[:limit]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}

func (r *reader) stamp(p prop) (stamp, bool) {
	v := strings.TrimSpace(p.value)
	z := zone{loc: r.home}
	if id := p.params["TZID"]; id != "" {
		z = r.zone(id)
	}
	if t, err := time.Parse("20060102T150405Z", v); err == nil {
		return stamp{wall: t, z: zone{loc: time.UTC}}, sane(t)
	}
	if t, err := time.Parse("20060102T150405", v); err == nil {
		return stamp{wall: t, z: z}, sane(t)
	}
	if t, err := time.Parse("20060102", v); err == nil {
		return stamp{wall: t, date: true, z: zone{loc: r.home}}, sane(t)
	}
	return stamp{}, false
}

func sane(t time.Time) bool { return t.Year() >= 1900 && t.Year() <= 2200 }

var mailRe = regexp.MustCompile(`^[^\s"'<>&\\,;()]+@[^\s"'<>&\\,;()]+$`)

func person(p prop) Person {
	v := strings.TrimSpace(p.value)
	if len(v) > 7 && strings.EqualFold(v[:7], "mailto:") {
		v = v[7:]
	}
	x := Person{Name: text(p.params["CN"], 120), Status: strings.ToLower(p.params["PARTSTAT"])}
	if _, err := mail.ParseAddress(v); err == nil && mailRe.MatchString(v) && len(v) < 200 {
		x.Email = strings.ToLower(v)
	}
	if strings.EqualFold(x.Name, x.Email) {
		x.Name = ""
	}
	return x
}

func (r *reader) readEvents(ls []string) []*event {
	out := []*event{}
	var e *event
	depth := 0 // components inside an event, such as alarms
	for _, l := range ls {
		n, p := split(l)
		up := strings.ToUpper(strings.TrimSpace(p.value))
		switch {
		case n == "BEGIN" && e != nil:
			depth++
			continue
		case n == "BEGIN" && up == "VEVENT":
			if len(out) >= maxEvents {
				r.note("Only the first 20,000 entries were read.")
				return out
			}
			e, depth = &event{}, 0
			continue
		case n == "END" && e != nil && depth > 0:
			depth--
			continue
		case n == "END" && up == "VEVENT" && e != nil:
			if e.start.wall.IsZero() || e.bad {
				r.note("Some entries had no readable date and were left out.")
			} else {
				out = append(out, e)
			}
			e = nil
			continue
		case e == nil:
			if n == "X-WR-CALNAME" && r.name == "" {
				r.name = text(p.value, 100)
			}
			continue
		case depth > 0:
			continue
		}
		switch n {
		case "UID":
			e.uid = text(p.value, 300)
		case "SUMMARY":
			e.title = text(p.value, 300)
		case "LOCATION":
			e.place = text(p.value, 300)
		case "DESCRIPTION":
			e.about = text(p.value, 4000)
		case "URL":
			e.url = text(p.value, 600)
		case "DTSTART":
			var ok bool
			if e.start, ok = r.stamp(p); !ok {
				e.bad = true
			}
		case "DTEND":
			e.stop, e.hasStop = r.stamp(p)
		case "DURATION":
			e.duration = p.value
		case "RRULE":
			e.rule = p.value
		case "SEQUENCE":
			e.seq, _ = strconv.Atoi(p.value)
		case "TRANSP":
			e.free = up == "TRANSPARENT"
		case "STATUS":
			e.cancelled = up == "CANCELLED"
		case "EXDATE", "RDATE":
			for v := range strings.SplitSeq(p.value, ",") {
				v, _, _ = strings.Cut(v, "/")
				if x, ok := r.stamp(prop{p.params, v}); ok && len(e.except)+len(e.extra) < 5000 {
					if n == "EXDATE" {
						e.except = append(e.except, x)
					} else {
						e.extra = append(e.extra, x)
					}
				}
			}
		case "RECURRENCE-ID":
			if x, ok := r.stamp(p); ok {
				e.original = &x
			} else {
				e.bad = true
			}
			if p.params["RANGE"] != "" {
				r.note("A change for all following dates was used for one date only.")
			}
		case "ORGANIZER":
			e.organizer = person(p)
		case "ATTENDEE":
			if len(e.people) < maxPeople && !strings.EqualFold(p.params["CUTYPE"], "RESOURCE") && !strings.EqualFold(p.params["CUTYPE"], "ROOM") {
				e.people = append(e.people, person(p))
			}
		}
	}
	return out
}

var durationRe = regexp.MustCompile(`^\+?P(?:(\d{1,3})W)?(?:(\d{1,4})D)?(?:T(?:(\d{1,4})H)?(?:(\d{1,5})M)?(?:(\d{1,6})S)?)?$`)

// length returns whole days (for whole-day events) or an exact duration.
func (e *event) length() (int, time.Duration) {
	if e.hasStop {
		if e.start.date {
			return max(1, int(e.stop.wall.Sub(e.start.wall).Hours()/24)), 0
		}
		return 0, max(0, e.stop.time().Sub(e.start.time()))
	}
	if m := durationRe.FindStringSubmatch(strings.TrimSpace(e.duration)); m != nil {
		n := [6]int{}
		for i := 1; i < 6; i++ {
			n[i], _ = strconv.Atoi(m[i])
		}
		days := n[1]*7 + n[2]
		if e.start.date {
			return max(1, days), 0
		}
		return 0, time.Duration(days)*24*time.Hour + time.Duration(n[3])*time.Hour + time.Duration(n[4])*time.Minute + time.Duration(n[5])*time.Second
	}
	if e.start.date {
		return 1, 0
	}
	return 0, 0
}

func (e *event) on(w time.Time, key string) Event {
	days, d := e.length()
	x := Event{UID: e.uid, Key: key, Title: e.title, Place: e.place, About: e.about, URL: e.url, AllDay: e.start.date, Free: e.free, Organizer: e.organizer, People: e.people}
	x.Start = e.start.z.at(w)
	if e.start.date {
		x.Stop = e.start.z.at(w.AddDate(0, 0, days))
	} else {
		x.Stop = x.Start.Add(d)
	}
	return x
}

func key(s stamp) string {
	if s.date {
		return s.wall.Format("20060102")
	}
	return s.time().UTC().Format("20060102T150405Z")
}

func (r *reader) dates(es []*event) []Event {
	masters, order, changed := map[string]*event{}, []string{}, map[string]map[string]*event{}
	for i, e := range es {
		if e.uid == "" {
			e.uid = "entry-" + key(e.start) + "-" + strconv.Itoa(i)
		}
		if e.original != nil {
			if changed[e.uid] == nil {
				changed[e.uid] = map[string]*event{}
			}
			k := key(*e.original)
			if o := changed[e.uid][k]; o == nil || e.seq >= o.seq {
				changed[e.uid][k] = e
			}
			continue
		}
		if o := masters[e.uid]; o == nil {
			order = append(order, e.uid)
			masters[e.uid] = e
		} else if e.seq >= o.seq {
			masters[e.uid] = e
		}
	}
	out := []Event{}
	add := func(x Event) {
		if x.Start.Before(r.to) && (x.Stop.After(r.from) || (x.Stop.Equal(x.Start) && !x.Start.Before(r.from))) {
			if len(out) < maxOut {
				out = append(out, x)
			} else {
				r.note("Only the first 5,000 dates were kept.")
			}
		}
	}
	for _, uid := range order {
		e := masters[uid]
		if e.cancelled {
			continue
		}
		skip := map[string]bool{}
		for _, x := range e.except {
			skip[key(x)] = true
			if x.date && !e.start.date { // some programs name only the day
				skip["day"+key(x)] = true
			}
		}
		walls := []time.Time{e.start.wall}
		if e.rule != "" {
			ws, err := r.repeat(e)
			if err != nil {
				r.note(err.Error())
			} else {
				walls = ws
			}
		}
		seen := map[string]bool{}
		one := func(s stamp) {
			k := key(s)
			if seen[k] || skip[k] || skip["day"+s.wall.Format("20060102")] || changed[uid][k] != nil {
				return
			}
			seen[k] = true
			add(e.on(s.wall, k))
		}
		for _, w := range walls {
			one(stamp{w, e.start.date, e.start.z})
		}
		for _, x := range e.extra {
			if x.date == e.start.date {
				// an extra date may be written in another zone
				w := x.wall
				if !x.date {
					w = e.start.z.wallOf(x.time())
				}
				one(stamp{w, x.date, e.start.z})
			}
		}
	}
	for _, m := range changed {
		for k, e := range m {
			if !e.cancelled {
				add(e.on(e.start.wall, k))
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Event) int {
		if c := a.Start.Compare(b.Start); c != 0 {
			return c
		}
		return strings.Compare(a.UID+a.Key, b.UID+b.Key)
	})
	return out
}
