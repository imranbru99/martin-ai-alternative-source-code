package app

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/imranbru99/martin-ai-alternative-source-code/internal/ics"
	"github.com/imranbru99/martin-ai-alternative-source-code/internal/platform"
)

// flag is something about a day that needs attention.
type flag struct{ Kind, Text, Key string }

// meet is one meeting of a day, ready to be shown.
type meet struct {
	Key, Title, From, Till, Place, URL string
	Start, Stop                        time.Time
	Way                                int64 // minutes to get there
	Leave                              string
	People                             []ics.Person
	Flagged, Past, Now, Thin           bool
	Top, Height, Left, Width           float64
	raw                                Row
}

type day struct {
	Date    time.Time
	Whole   []Row // whole-day entries
	Free    []Row // entries that do not take time, and declined ones
	Meets   []meet
	Flags   []flag
	Hours   []Row
	Line    float64 // current time in the picture
	hasLine bool
}

func (s *service) between(u *self, from, to time.Time) ([]Row, error) {
	return s.a.DB.All("SELECT * FROM occasions WHERE user_id=? AND workspace_id=? AND start<? AND (stop>? OR (stop=start AND start>=?)) ORDER BY start,stop DESC,title LIMIT 400", u.uid, u.ws, to.Unix(), from.Unix(), from.Unix())
}

var online = regexp.MustCompile(`(?i)https?://|\b(?:zoom|google meet|microsoft teams|teams|webex|online|phone|call|video)\b`)

func pickPlace(ps []Row, where string) Row {
	if where == "" {
		return nil
	}
	for _, p := range ps {
		if mentions(where, p.S("words")+","+p.S("name")) {
			return p
		}
	}
	return nil
}

func (s *service) day(u *self, date time.Time) (*day, error) {
	from := dayOf(date.In(u.loc))
	to := clock(from.AddDate(0, 0, 1), 0, 0)
	rs, err := s.between(u, from, to)
	if err != nil {
		return nil, err
	}
	places, err := s.a.DB.All("SELECT * FROM places WHERE workspace_id=?", u.ws)
	if err != nil {
		return nil, err
	}
	d := &day{Date: from}
	for _, r := range rs {
		switch {
		case r.B("allday"):
			d.Whole = append(d.Whole, r)
			continue
		case r.B("free"):
			r["from"] = u.clock(r.I("start"))
			d.Free = append(d.Free, r)
			continue
		}
		m := meet{Key: r.S("key"), Title: r.S("title"), Place: r.S("place"), URL: r.S("url"), Start: time.Unix(r.I("start"), 0).In(u.loc), Stop: time.Unix(r.I("stop"), 0).In(u.loc), People: guests(r), raw: r}
		m.Thin = m.Stop.Sub(m.Start) < 40*time.Minute
		m.From, m.Till = m.Start.Format("15:04"), m.Stop.Format("15:04")
		if m.Start.Before(from) {
			m.From = "00:00"
		}
		if !m.Stop.Before(to) {
			m.Till = "24:00"
		}
		if p := pickPlace(places, m.Place); p != nil {
			m.Way = p.I("minutes")
		}
		m.Past, m.Now = m.Stop.Before(u.now), !m.Start.After(u.now) && m.Stop.After(u.now)
		d.Meets = append(d.Meets, m)
	}
	d.Flags = check(d.Meets, places, u.pref.I("pause"))
	d.draw(u, from, to)
	return d, nil
}

// check looks for clashes, missing breaks and ways that take longer than the gap.
func check(ms []meet, places []Row, pause int64) []flag {
	out := []flag{}
	last := -1 // the meeting that ends latest so far
	streak := 0
	for i := range ms {
		m := &ms[i]
		if last >= 0 && m.Start.Before(ms[last].Stop) {
			m.Flagged, ms[last].Flagged = true, true
			end := ms[last].Stop
			if m.Stop.Before(end) {
				end = m.Stop
			}
			out = append(out, flag{"clash", fmt.Sprintf("“%s” and “%s” overlap by %s.", ms[last].Title, m.Title, span(end.Sub(m.Start))), m.Key})
		} else if last >= 0 {
			p := &ms[last]
			gap := int64(m.Start.Sub(p.Stop).Minutes())
			here, there := pickPlace(places, p.Place), pickPlace(places, m.Place)
			moved := there != nil && (here == nil || here.I("id") != there.I("id"))
			switch {
			case moved && gap < there.I("minutes"):
				m.Flagged = true
				out = append(out, flag{"way", fmt.Sprintf("The way to “%s” takes %s, but only %s are free after “%s”.", there.S("name"), span(time.Duration(there.I("minutes"))*time.Minute), span(time.Duration(gap)*time.Minute), p.Title), m.Key})
			case here == nil && there == nil && physical(m.Place) && physical(p.Place) && !strings.EqualFold(m.Place, p.Place) && gap < 15:
				m.Flagged = true
				out = append(out, flag{"way", fmt.Sprintf("“%s” is at another address and starts %s after “%s”.", m.Title, span(time.Duration(gap)*time.Minute), p.Title), m.Key})
			}
		}
		// a row of meetings without a real pause
		if last < 0 || int64(m.Start.Sub(ms[last].Stop).Minutes()) >= pause {
			streak = i
		}
		if last < 0 || m.Stop.After(ms[last].Stop) {
			last = i
		}
		next := i+1 < len(ms) && int64(ms[i+1].Start.Sub(ms[last].Stop).Minutes()) < pause
		if length := ms[last].Stop.Sub(ms[streak].Start); pause > 0 && !next && i > streak && length >= 2*time.Hour {
			out = append(out, flag{"pause", fmt.Sprintf("No break of %d minutes between %s and %s.", pause, ms[streak].Start.Format("15:04"), ms[last].Stop.Format("15:04")), ms[streak].Key})
		}
		if m.Way > 0 {
			m.Leave = m.Start.Add(-time.Duration(m.Way) * time.Minute).Format("15:04")
		}
	}
	return out
}

func physical(place string) bool { return strings.TrimSpace(place) != "" && !online.MatchString(place) }

func span(d time.Duration) string {
	m := int(math.Round(d.Minutes()))
	switch {
	case m == 1:
		return "1 minute"
	case m < 60:
		return fmt.Sprintf("%d minutes", m)
	case m%60 == 0 && m == 60:
		return "1 hour"
	case m%60 == 0:
		return fmt.Sprintf("%d hours", m/60)
	}
	return fmt.Sprintf("%d h %02d min", m/60, m%60)
}

// draw places the meetings in a picture of the day.
func (d *day) draw(u *self, from, to time.Time) {
	low, high := 8, 19
	at := func(t time.Time) float64 {
		if !t.After(from) {
			return 0
		}
		if !t.Before(to) {
			return 24
		}
		return float64(t.Hour()) + float64(t.Minute())/60
	}
	for _, m := range d.Meets {
		low, high = min(low, int(at(m.Start))), max(high, int(math.Ceil(at(m.Stop))))
	}
	total := float64(high - low)
	pct := func(h float64) float64 { return math.Round((h-float64(low))/total*100000) / 1000 }
	for h := low; h <= high; h++ {
		d.Hours = append(d.Hours, Row{"label": fmt.Sprintf("%02d", h%24), "top": pct(float64(h))})
	}
	// meetings at the same time stand side by side
	for i := 0; i < len(d.Meets); {
		end, j := d.Meets[i].Stop, i+1
		for j < len(d.Meets) && d.Meets[j].Start.Before(end) {
			if d.Meets[j].Stop.After(end) {
				end = d.Meets[j].Stop
			}
			j++
		}
		lanes := []time.Time{}
		in := make([]int, j-i)
		for k := i; k < j; k++ {
			lane := -1
			for l, free := range lanes {
				if !d.Meets[k].Start.Before(free) {
					lane = l
					break
				}
			}
			if lane < 0 {
				lane = len(lanes)
				lanes = append(lanes, time.Time{})
			}
			lanes[lane], in[k-i] = d.Meets[k].Stop, lane
		}
		for k := i; k < j; k++ {
			m := &d.Meets[k]
			a, b := at(m.Start), at(m.Stop)
			m.Top, m.Height = pct(a), max(pct(b)-pct(a), 100/total*.42)
			m.Width = math.Round(100000/float64(len(lanes))) / 1000
			m.Left = float64(in[k-i]) * m.Width
		}
		i = j
	}
	if h := at(u.now); !u.now.Before(from) && u.now.Before(to) && h >= float64(low) && h <= float64(high) {
		d.Line, d.hasLine = pct(h), true
	}
}

// slots lists free time inside the working hours.
func (s *service) slots(u *self, date time.Time) ([]string, error) {
	d, err := s.day(u, date)
	if err != nil {
		return nil, err
	}
	h1, m1 := hm(u.pref.S("day_from"))
	h2, m2 := hm(u.pref.S("day_to"))
	at, end := clock(d.Date, h1, m1), clock(d.Date, h2, m2)
	if at.Before(u.now) && daysBetween(u.now, d.Date) == 0 {
		at = u.now.Truncate(15 * time.Minute).Add(15 * time.Minute)
	}
	out := []string{}
	add := func(a, b time.Time) {
		if b.After(end) {
			b = end
		}
		if b.Sub(a) >= 30*time.Minute {
			out = append(out, a.Format("15:04")+" to "+b.Format("15:04"))
		}
	}
	for _, m := range d.Meets {
		add(at, m.Start.Add(-time.Duration(m.Way)*time.Minute))
		if m.Stop.After(at) {
			at = m.Stop
		}
	}
	add(at, end)
	return out, nil
}

const promiseList = "SELECT p.*,x.name AS person,x.email AS email FROM promises p LEFT JOIN people x ON x.id=p.person_id WHERE p.user_id=? AND p.workspace_id=? "

func (s *service) promises(u *self, where string, args ...any) ([]Row, error) {
	rs, err := s.a.DB.All(promiseList+where, append([]any{u.uid, u.ws}, args...)...)
	today := u.now.Format("2006-01-02")
	for _, r := range rs {
		r["when"], r["late"] = u.sayDue(r.S("due")), r.S("due") != "" && r.S("due") < today
	}
	return rs, err
}

// dayText is the daily brief in words.
func (s *service) dayText(u *self, date time.Time) (string, error) {
	d, err := s.day(u, date)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n", d.Date.Format("Monday, 2 January"))
	for _, w := range d.Whole {
		fmt.Fprintf(&b, "All day: %s\n", w.S("title"))
	}
	if len(d.Meets) == 0 {
		b.WriteString("No meetings.\n")
	}
	for _, m := range d.Meets {
		fmt.Fprintf(&b, "%s to %s  %s", m.From, m.Till, m.Title)
		if m.Place != "" {
			b.WriteString(", " + strings.ReplaceAll(m.Place, "\n", " "))
		}
		if m.Leave != "" {
			b.WriteString(" (leave at " + m.Leave + ")")
		}
		b.WriteString("\n")
	}
	if len(d.Flags) > 0 {
		b.WriteString("\nTake care:\n")
		for _, f := range d.Flags {
			b.WriteString("- " + f.Text + "\n")
		}
	}
	key := d.Date.Format("2006-01-02")
	ps, err := s.promises(u, "AND p.status='open' AND p.due<>'' AND p.due<=? ORDER BY p.due,p.id LIMIT 15", key)
	if err != nil {
		return "", err
	}
	for i, mine := range []bool{true, false} {
		head := false
		for _, p := range ps {
			if p.B("mine") != mine {
				continue
			}
			if !head {
				b.WriteString([]string{"\nYou promised:\n", "\nOthers promised you:\n"}[i])
				head = true
			}
			b.WriteString("- " + promiseLine(p) + "\n")
		}
	}
	rs, err := s.a.DB.All("SELECT * FROM reminders WHERE user_id=? AND workspace_id=? AND status='waiting' AND at>=? AND at<? ORDER BY at LIMIT 15", u.uid, u.ws, d.Date.Unix(), d.Date.AddDate(0, 0, 1).Unix())
	if err != nil {
		return "", err
	}
	if len(rs) > 0 {
		b.WriteString("\nReminders:\n")
		for _, r := range rs {
			b.WriteString("- " + u.clock(r.I("at")) + " " + r.S("text") + "\n")
		}
	}
	if n := s.a.DB.Int("SELECT COUNT(*) FROM promises WHERE user_id=? AND workspace_id=? AND status='found'", u.uid, u.ws); n > 0 {
		fmt.Fprintf(&b, "\n%s to confirm.\n", plural(n, "possible promise waits", "possible promises wait"))
	}
	return strings.TrimSpace(b.String()), nil
}

func plural(n int64, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func promiseLine(p Row) string {
	t := p.S("text")
	if p.S("person") != "" {
		if p.B("mine") {
			t += " (for " + p.S("person") + ")"
		} else {
			t = p.S("person") + ": " + t
		}
	}
	if p.S("when") != "" {
		t += ", " + p.S("when")
	}
	return t
}

// brief collects what to know before a meeting.
func (s *service) brief(u *self, m Row) (Row, error) {
	db := s.a.DB
	start := time.Unix(m.I("start"), 0).In(u.loc)
	b := Row{"M": m, "Start": start, "Long": span(time.Duration(m.I("stop")-m.I("start")) * time.Second)}
	places, err := db.All("SELECT * FROM places WHERE workspace_id=?", u.ws)
	if err != nil {
		return nil, err
	}
	if p := pickPlace(places, m.S("place")); p != nil {
		b["Place"] = p
		if p.I("minutes") > 0 && !m.B("allday") {
			b["Leave"] = start.Add(-time.Duration(p.I("minutes")) * time.Minute).Format("15:04")
		}
	}
	guides, err := db.All("SELECT * FROM guides WHERE workspace_id=? AND status='active' ORDER BY name", u.ws)
	if err != nil {
		return nil, err
	}
	if g := pickGuide(guides, m.S("title")); g != nil {
		b["Guide"], b["Points"] = g, lines(g.S("points"))
	}
	who := []Row{}
	ids := []any{}
	all := guests(m)
	for i, g := range all {
		if i == 12 {
			b["More"] = len(all) - 12
			break
		}
		x := Row{"name": or(g.Name, g.Email), "email": g.Email, "status": g.Status}
		var p Row
		if g.Email != "" {
			p, err = db.One("SELECT * FROM people WHERE user_id=? AND workspace_id=? AND email=?", u.uid, u.ws, g.Email)
		} else {
			p, err = db.One("SELECT * FROM people WHERE user_id=? AND workspace_id=? AND name=? COLLATE NOCASE ORDER BY id LIMIT 1", u.uid, u.ws, g.Name)
		}
		if err != nil {
			return nil, err
		}
		if p != nil {
			x["id"], x["name"], x["about"] = p.I("id"), p.S("name"), p.S("about")
			ids = append(ids, p.I("id"))
			l, err := s.lastMet(u, p.S("email"), m.I("start"))
			if err != nil {
				return nil, err
			}
			if l != nil {
				x["last"], x["lastkey"] = l.S("title")+" "+u.sayDay(time.Unix(l.I("start"), 0)), l.S("key")
			}
		}
		who = append(who, x)
	}
	b["People"] = who
	marks := "0" + strings.Repeat(",?", len(ids))
	if b["Open"], err = s.promises(u, "AND p.status='open' AND p.person_id IN("+marks+") ORDER BY p.due='',p.due,p.id LIMIT 30", ids...); err != nil {
		return nil, err
	}
	// notes of the same series, or with one of the people
	args := append([]any{u.uid, u.ws, m.S("key"), m.S("uid")}, ids...)
	last, err := db.All("SELECT * FROM papers WHERE user_id=? AND workspace_id=? AND meeting<>? AND ((series<>'' AND series=?) OR person_id IN("+marks+")) ORDER BY id DESC LIMIT 3", args...)
	if err != nil {
		return nil, err
	}
	for _, p := range last {
		p["day"] = u.sayDay(time.Unix(p.I("created_at"), 0))
		if p["promises"], err = s.promises(u, "AND p.paper_id=? AND p.status IN('open','done') ORDER BY p.id", p.I("id")); err != nil {
			return nil, err
		}
	}
	b["Last"] = last
	b["Notes"], err = db.All("SELECT * FROM papers WHERE user_id=? AND workspace_id=? AND meeting=? ORDER BY id", u.uid, u.ws, m.S("key"))
	return b, err
}

func (s *service) lastMet(u *self, email string, before int64) (Row, error) {
	if email == "" {
		return nil, nil
	}
	return s.a.DB.One("SELECT * FROM occasions WHERE user_id=? AND workspace_id=? AND start<? AND free=0 AND instr(people,?)>0 ORDER BY start DESC LIMIT 1", u.uid, u.ws, before, `"email":"`+email+`"`)
}

func briefText(u *self, b Row) string {
	m := b["M"].(Row)
	var t strings.Builder
	start := b["Start"].(time.Time)
	fmt.Fprintf(&t, "%s, %s\n", m.S("title"), u.say(start))
	if p := m.S("place"); p != "" {
		t.WriteString("Where: " + strings.ReplaceAll(p, "\n", " "))
		if l := b.S("Leave"); l != "" {
			t.WriteString(", leave at " + l)
		}
		t.WriteString("\n")
	}
	if ps := b["People"].([]Row); len(ps) > 0 {
		t.WriteString("\nWho comes:\n")
		for _, p := range ps {
			t.WriteString("- " + p.S("name"))
			if a := lines(p.S("about")); len(a) > 0 {
				t.WriteString(", " + a[0])
			}
			if p.S("last") != "" {
				t.WriteString(". Last seen: " + p.S("last"))
			}
			t.WriteString("\n")
		}
	}
	if ps := b["Open"].([]Row); len(ps) > 0 {
		t.WriteString("\nStill open:\n")
		for _, p := range ps {
			t.WriteString("- " + map[bool]string{true: "You: ", false: ""}[p.B("mine")] + promiseLine(p) + "\n")
		}
	}
	if ps := b["Last"].([]Row); len(ps) > 0 {
		t.WriteString("\nLast time (" + ps[0].S("day") + "):\n" + platform.Trunc(500, ownWords(ps[0].S("text"))) + "\n")
	}
	if ps, _ := b["Points"].([]string); len(ps) > 0 {
		t.WriteString("\nHave ready:\n- " + strings.Join(ps, "\n- ") + "\n")
	}
	return strings.TrimSpace(t.String())
}
