package ics

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// zone turns clock time into a moment. It is a known zone, or one defined in the file.
type zone struct {
	loc *time.Location
	def *custom
}

// at reads a clock time. A time that is skipped in spring moves forward by the
// length of the gap, and a time that happens twice in autumn means the first one.
func (z zone) at(w time.Time) time.Time {
	if z.def != nil {
		return z.def.at(w)
	}
	return At(w, z.loc)
}

func (z zone) wallOf(t time.Time) time.Time {
	off := 0
	if z.def != nil {
		// the offset hardly ever changes within a day, so one correction is enough
		off = z.def.offset(t)
		off = z.def.offset(t.Add(time.Duration(off) * time.Second))
	} else {
		_, off = t.In(z.loc).Zone()
	}
	return t.UTC().Add(time.Duration(off) * time.Second)
}

// At reads the clock time w (its zone is ignored) in loc.
func At(w time.Time, loc *time.Location) time.Time {
	u := time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), w.Second(), 0, time.UTC)
	_, before := u.Add(-24 * time.Hour).In(loc).Zone()
	_, after := u.Add(24 * time.Hour).In(loc).Zone()
	first := u.Add(-time.Duration(before) * time.Second)
	for _, off := range []int{before, after} {
		t := u.Add(-time.Duration(off) * time.Second)
		if _, o := t.In(loc).Zone(); o == off {
			return t.In(loc)
		}
	}
	return first.In(loc)
}

type observance struct {
	start    time.Time
	from, to int
	rule     string
	extra    []time.Time
}

type onset struct {
	at  time.Time
	off int
}

type custom struct {
	first  int
	onsets []onset
}

func (c *custom) offset(w time.Time) int {
	i, found := slices.BinarySearchFunc(c.onsets, w, func(o onset, t time.Time) int { return o.at.Compare(t) })
	if found {
		return c.onsets[i].off
	}
	if i == 0 {
		return c.first
	}
	return c.onsets[i-1].off
}

func (c *custom) at(w time.Time) time.Time {
	return w.Add(-time.Duration(c.offset(w)) * time.Second)
}

var offsetRe = regexp.MustCompile(`^([+-])(\d{2})(\d{2})(\d{2})?$`)

func offset(s string) (int, bool) {
	m := offsetRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, false
	}
	h, _ := strconv.Atoi(m[2])
	mi, _ := strconv.Atoi(m[3])
	sec, _ := strconv.Atoi(m[4])
	n := h*3600 + mi*60 + sec
	if m[1] == "-" {
		n = -n
	}
	return n, n > -86400 && n < 86400
}

// readZones collects the zone definitions of a file. They are used only for
// names that this program does not know.
func (r *reader) readZones(ls []string) {
	in, id := false, ""
	var o *observance
	for _, l := range ls {
		n, p := split(l)
		up := strings.ToUpper(strings.TrimSpace(p.value))
		switch {
		case n == "BEGIN" && up == "VTIMEZONE":
			in, id, o = true, "", nil
		case n == "END" && up == "VTIMEZONE":
			in = false
		case !in:
		case n == "TZID" && o == nil:
			id = p.value
		case n == "BEGIN" && (up == "STANDARD" || up == "DAYLIGHT"):
			o = &observance{}
		case n == "END" && o != nil:
			if !o.start.IsZero() && len(r.defs) < 500 && len(r.defs[id]) < 200 {
				r.defs[id] = append(r.defs[id], o)
			}
			o = nil
		case o == nil:
		case n == "DTSTART":
			if t, err := time.Parse("20060102T150405", strings.TrimSuffix(up, "Z")); err == nil && t.Year() >= 1000 {
				o.start = t
			}
		case n == "TZOFFSETFROM":
			o.from, _ = offset(p.value)
		case n == "TZOFFSETTO":
			o.to, _ = offset(p.value)
		case n == "RRULE":
			o.rule = p.value
		case n == "RDATE":
			for v := range strings.SplitSeq(up, ",") {
				if t, err := time.Parse("20060102T150405", v); err == nil && len(o.extra) < 500 {
					o.extra = append(o.extra, t)
				}
			}
		}
	}
}

func (r *reader) zone(id string) zone {
	if z, ok := r.zones[id]; ok {
		return z
	}
	z := zone{loc: known(id)}
	if z.loc == nil {
		if ds := r.defs[id]; len(ds) > 0 {
			z.def = r.define(ds)
		} else {
			z.loc = r.home
			r.note("The time zone “" + text(id, 60) + "” is unknown. Your own zone was used.")
		}
	}
	r.zones[id] = z
	return z
}

func (r *reader) define(ds []*observance) *custom {
	c := &custom{first: ds[0].from}
	early := ds[0].start
	for _, o := range ds {
		if o.start.Before(early) {
			early, c.first = o.start, o.from
		}
		c.onsets = append(c.onsets, onset{o.start, o.to})
		for _, t := range o.extra {
			c.onsets = append(c.onsets, onset{t, o.to})
		}
		if o.rule != "" {
			e := &event{start: stamp{wall: o.start, z: zone{loc: time.UTC}}, rule: o.rule}
			if e.start.wall.Year() < 1900 { // some files start their rules in the year 1601
				e.start.wall = e.start.wall.AddDate((1970-e.start.wall.Year())/28*28, 0, 0)
			}
			keep := r.from
			r.from = r.from.AddDate(-2, 0, 0)
			ws, err := r.repeat(e)
			r.from = keep
			if err == nil {
				for _, w := range ws {
					c.onsets = append(c.onsets, onset{w, o.to})
				}
			}
		}
	}
	slices.SortStableFunc(c.onsets, func(a, b onset) int { return a.at.Compare(b.at) })
	return c
}

func known(id string) *time.Location {
	id = strings.TrimSpace(id)
	if n := windows[id]; n != "" {
		id = n
	}
	if id == "" || strings.EqualFold(id, "local") {
		return nil
	}
	if l, err := time.LoadLocation(id); err == nil {
		return l
	}
	// for example /mozilla.org/20050126_1/Europe/Berlin
	ps := strings.Split(strings.Trim(id, "/"), "/")
	for n := 3; n >= 2; n-- {
		if len(ps) > n {
			if l, err := time.LoadLocation(strings.Join(ps[len(ps)-n:], "/")); err == nil {
				return l
			}
		}
	}
	return nil
}

// Names used by Outlook and Exchange.
var windows = map[string]string{
	"GMT Standard Time": "Europe/London", "Greenwich Standard Time": "Atlantic/Reykjavik", "W. Europe Standard Time": "Europe/Berlin", "Central Europe Standard Time": "Europe/Budapest", "Romance Standard Time": "Europe/Paris", "Central European Standard Time": "Europe/Warsaw", "E. Europe Standard Time": "Europe/Chisinau", "FLE Standard Time": "Europe/Kyiv", "GTB Standard Time": "Europe/Bucharest", "Turkey Standard Time": "Europe/Istanbul", "Russian Standard Time": "Europe/Moscow",
	"Eastern Standard Time": "America/New_York", "Central Standard Time": "America/Chicago", "Mountain Standard Time": "America/Denver", "US Mountain Standard Time": "America/Phoenix", "Pacific Standard Time": "America/Los_Angeles", "Alaskan Standard Time": "America/Anchorage", "Hawaiian Standard Time": "Pacific/Honolulu", "Atlantic Standard Time": "America/Halifax", "Newfoundland Standard Time": "America/St_Johns", "SA Pacific Standard Time": "America/Bogota", "E. South America Standard Time": "America/Sao_Paulo", "Argentina Standard Time": "America/Argentina/Buenos_Aires", "Central Standard Time (Mexico)": "America/Mexico_City",
	"India Standard Time": "Asia/Kolkata", "Bangladesh Standard Time": "Asia/Dhaka", "Pakistan Standard Time": "Asia/Karachi", "Sri Lanka Standard Time": "Asia/Colombo", "Nepal Standard Time": "Asia/Kathmandu", "Arabian Standard Time": "Asia/Dubai", "Arab Standard Time": "Asia/Riyadh", "Iran Standard Time": "Asia/Tehran", "Israel Standard Time": "Asia/Jerusalem", "SE Asia Standard Time": "Asia/Bangkok", "Singapore Standard Time": "Asia/Singapore", "China Standard Time": "Asia/Shanghai", "Taipei Standard Time": "Asia/Taipei", "Tokyo Standard Time": "Asia/Tokyo", "Korea Standard Time": "Asia/Seoul",
	"AUS Eastern Standard Time": "Australia/Sydney", "E. Australia Standard Time": "Australia/Brisbane", "Cen. Australia Standard Time": "Australia/Adelaide", "W. Australia Standard Time": "Australia/Perth", "New Zealand Standard Time": "Pacific/Auckland", "Egypt Standard Time": "Africa/Cairo", "South Africa Standard Time": "Africa/Johannesburg", "W. Central Africa Standard Time": "Africa/Lagos", "E. Africa Standard Time": "Africa/Nairobi", "Morocco Standard Time": "Africa/Casablanca",
}
