package app

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/imranbru99/martin-ai-alternative-source-code/internal/ics"
	"github.com/imranbru99/martin-ai-alternative-source-code/internal/platform"
)

func newService(a *platform.App) *service {
	return &service{a: a, telegram: strings.TrimRight(cmp.Or(os.Getenv("TELEGRAM_API"), telegramHome), "/")}
}

// with runs a page for the signed-in person. Every role may use the personal pages:
// they contain only what belongs to that person.
func (s *service) with(pattern string, h func(c *ctx, u *self) error) {
	s.a.Member(pattern, "viewer", func(c *ctx) error {
		u, err := s.me(c)
		if err != nil {
			return err
		}
		return h(c, u)
	})
}

func (s *service) dayPage(c *ctx) (string, Row, error) {
	u, err := s.me(c)
	if err != nil {
		return "", nil, err
	}
	date := u.now
	if t, err := time.ParseInLocation("2006-01-02", c.F("day"), u.loc); err == nil && t.Year() > 1999 && t.Year() < 2200 {
		date = t
	}
	d, err := s.day(u, date)
	if err != nil {
		return "", nil, err
	}
	week := []Row{}
	first := d.Date.AddDate(0, 0, -(int(d.Date.Weekday())+6)%7)
	for i := range 7 {
		x := clock(first.AddDate(0, 0, i), 0, 0)
		o := d
		if !x.Equal(d.Date) {
			if o, err = s.day(u, x); err != nil {
				return "", nil, err
			}
		}
		week = append(week, Row{"date": x.Format("2006-01-02"), "name": x.Format("Mon"), "n": x.Day(), "meets": len(o.Meets), "flags": len(o.Flags), "on": x.Equal(d.Date), "today": daysBetween(u.now, x) == 0})
	}
	key := d.Date.Format("2006-01-02")
	due, err := s.promises(u, "AND p.status='open' AND p.due<>'' AND p.due<=? ORDER BY p.due,p.id LIMIT 12", key)
	if err != nil {
		return "", nil, err
	}
	wait, err := s.promises(u, "AND p.status='found' ORDER BY p.id DESC LIMIT 3")
	if err != nil {
		return "", nil, err
	}
	rs, err := s.a.DB.All("SELECT * FROM reminders WHERE user_id=? AND workspace_id=? AND status='waiting' AND at>=? AND at<? ORDER BY at LIMIT 12", u.uid, u.ws, d.Date.Unix(), clock(d.Date.AddDate(0, 0, 1), 0, 0).Unix())
	if err != nil {
		return "", nil, err
	}
	for _, r := range rs {
		r["clock"] = u.clock(r.I("at"))
	}
	data := Row{"Title": d.Date.Format("Monday, 2 January"), "Day": d, "HasLine": d.hasLine, "Week": week, "Key": key, "Today": daysBetween(u.now, d.Date) == 0, "Due": due, "Wait": wait, "Waiting": s.a.DB.Int("SELECT COUNT(*) FROM promises WHERE user_id=? AND workspace_id=? AND status='found'", u.uid, u.ws), "Reminders": rs,
		"Calendars": s.a.DB.Int("SELECT COUNT(*) FROM calendars WHERE user_id=? AND workspace_id=? AND kind<>'own'", u.uid, u.ws), "Broken": s.a.DB.Int("SELECT COUNT(*) FROM calendars WHERE user_id=? AND workspace_id=? AND problem<>''", u.uid, u.ws),
		"Prev": first.AddDate(0, 0, -7).Format("2006-01-02"), "Next": first.AddDate(0, 0, 7).Format("2006-01-02")}
	if data["Today"].(bool) {
		for i := range d.Meets {
			if m := &d.Meets[i]; m.Start.After(u.now) || m.Now {
				b, err := s.brief(u, m.raw)
				if err != nil {
					return "", nil, err
				}
				data["Up"], data["UpM"] = b, m
				data["In"] = "now"
				if m.Start.After(u.now) {
					data["In"] = "in " + span(m.Start.Sub(u.now).Truncate(time.Minute)+time.Minute)
				}
				break
			}
		}
	}
	return "day", data, nil
}

func (s *service) routes() {
	a, db := s.a, s.a.DB
	a.Mux.HandleFunc("POST /webhooks/telegram/{id}", s.hook)
	a.Mux.HandleFunc("POST /in/{token}", func(w http.ResponseWriter, r *http.Request) {
		c := &ctx{W: w, R: r, App: a}
		if err := s.receive(c); err != nil {
			code := 500
			var ue platform.UserError
			if errors.As(err, &ue) {
				code = 422
			}
			_ = c.JSON(code, Row{"error": said(err)})
		}
	})

	// meetings
	s.with("POST /app/meetings", func(c *ctx, u *self) error {
		at, err := time.ParseInLocation("2006-01-02 15:04", c.F("date")+" "+c.F("from"), u.loc)
		if err != nil || c.F("title") == "" {
			return platform.UserError("Enter a title, a day and a time.")
		}
		at = clock(at, at.Hour(), at.Minute())
		n := (Row{"n": c.F("minutes")}).I("n")
		if n < 5 || n > 1440 {
			return platform.UserError("A meeting lasts 5 to 1440 minutes.")
		}
		with := []ics.Person{}
		for _, p := range strings.FieldsFunc(c.F("people"), func(r rune) bool { return r == ',' || r == '\n' }) {
			if name, email := sender(p); (name != "" || email != "") && len(with) < 30 && !u.isMe(email) {
				if _, err := s.know(u, name, email); err != nil {
					return err
				}
				with = append(with, ics.Person{Name: name, Email: email})
			}
		}
		if _, _, err := s.appointAt(u, platform.Trunc(200, c.F("title")), c.F("place"), at, time.Duration(n)*time.Minute, with); err != nil {
			return err
		}
		return c.Go("/app?day="+at.Format("2006-01-02"), "Meeting added.")
	})
	meeting := func(c *ctx, u *self) (Row, error) {
		m, err := db.One("SELECT o.*,c.name AS calendar,c.kind AS source FROM occasions o JOIN calendars c ON c.id=o.calendar_id WHERE o.key=? AND o.user_id=? AND o.workspace_id=?", c.R.PathValue("key"), u.uid, u.ws)
		if err == nil && m == nil {
			err = platform.ErrNotFound
		}
		return m, err
	}
	s.with("GET /app/meetings/{key}", func(c *ctx, u *self) error {
		m, err := meeting(c, u)
		if err != nil {
			return err
		}
		b, err := s.brief(u, m)
		if err != nil {
			return err
		}
		b["Title"], b["When"] = m.S("title"), u.say(b["Start"].(time.Time))
		if m.B("allday") {
			b["When"], b["Long"] = u.sayDay(b["Start"].(time.Time)), "all day"
		}
		b["Day"], b["Past"] = b["Start"].(time.Time).Format("2006-01-02"), m.I("stop") < u.now.Unix()
		b["Online"] = link(strings.TrimSpace(m.S("place")))
		return c.Render("meeting", b)
	})
	s.with("POST /app/meetings/{key}", func(c *ctx, u *self) error {
		m, err := meeting(c, u)
		if err != nil {
			return err
		}
		if c.F("do") == "delete" {
			if m.S("source") != "own" {
				return platform.UserError("This meeting comes from an outside calendar. Remove it there.")
			}
			if _, err := db.Exec("DELETE FROM occasions WHERE key=? AND user_id=?", m.S("key"), u.uid); err != nil {
				return err
			}
			return c.Go("/app", "Meeting removed.")
		}
		p := paper{Kind: "note", Title: m.S("title"), Text: c.R.FormValue("text"), Meeting: m.S("key"), Series: m.S("uid")}
		if g := guests(m); len(g) == 1 {
			if p.Person, err = s.know(u, g[0].Name, g[0].Email); err != nil {
				return err
			}
		}
		_, fs, err := s.addPaper(u, p)
		if err != nil {
			return err
		}
		msg := "Note kept."
		if len(fs) > 0 {
			msg = "Note kept. Please check " + plural(int64(len(fs)), "possible promise", "possible promises") + "."
			return c.Go("/app/promises?show=found", msg)
		}
		return c.Go("/app/meetings/"+m.S("key"), msg)
	})

	// people
	s.with("GET /app/people", func(c *ctx, u *self) error {
		q := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(c.F("q")) + "%"
		ps, err := db.All(`SELECT p.*,(SELECT COUNT(*) FROM promises x WHERE x.person_id=p.id AND x.status='open' AND x.mine=1) AS mine,(SELECT COUNT(*) FROM promises x WHERE x.person_id=p.id AND x.status='open' AND x.mine=0) AS theirs FROM people p WHERE p.user_id=? AND p.workspace_id=? AND (p.name LIKE ? ESCAPE '\' OR p.email LIKE ? ESCAPE '\' OR p.about LIKE ? ESCAPE '\') ORDER BY mine+theirs DESC,p.name COLLATE NOCASE LIMIT 300`, u.uid, u.ws, q, q, q)
		if err != nil {
			return err
		}
		return c.Render("people", Row{"Title": "People", "Rows": ps, "Q": c.F("q")})
	})
	s.with("POST /app/people", func(c *ctx, u *self) error {
		name, email := sender(c.F("name"))
		if e := c.F("email"); e != "" {
			a, err := mail.ParseAddress(e)
			if err != nil {
				return platform.UserError("Enter a valid email address.")
			}
			email = strings.ToLower(a.Address)
		}
		if name == "" && email == "" {
			return platform.UserError("Enter a name.")
		}
		id, err := s.know(u, name, email)
		if err != nil {
			return err
		}
		return c.Go(fmt.Sprintf("/app/people/%d", id), "Person added.")
	})
	s.with("GET /app/people/{id}", func(c *ctx, u *self) error {
		p, err := s.own(u, "people", c.ID("id"))
		if err != nil {
			return err
		}
		ps, err := s.promises(u, "AND p.person_id=? AND p.status IN('open','found','done') ORDER BY p.status='done',p.due='',p.due,p.id LIMIT 60", p.I("id"))
		if err != nil {
			return err
		}
		as, err := db.All("SELECT * FROM papers WHERE user_id=? AND workspace_id=? AND person_id=? ORDER BY id DESC LIMIT 30", u.uid, u.ws, p.I("id"))
		if err != nil {
			return err
		}
		ms := []Row{}
		if p.S("email") != "" {
			like := `"email":"` + p.S("email") + `"`
			if ms, err = db.All("SELECT * FROM (SELECT * FROM occasions WHERE user_id=?1 AND workspace_id=?2 AND instr(people,?3)>0 AND start>=?4 ORDER BY start LIMIT 4) UNION ALL SELECT * FROM (SELECT * FROM occasions WHERE user_id=?1 AND workspace_id=?2 AND instr(people,?3)>0 AND start<?4 ORDER BY start DESC LIMIT 6)", u.uid, u.ws, like, u.now.Unix()); err != nil {
				return err
			}
			for _, m := range ms {
				m["when"], m["past"] = u.say(time.Unix(m.I("start"), 0)), m.I("start") < u.now.Unix()
			}
		}
		return c.Render("person", Row{"Title": p.S("name"), "P": p, "Promises": ps, "Papers": as, "Meets": ms})
	})
	s.with("POST /app/people/{id}", func(c *ctx, u *self) error {
		p, err := s.own(u, "people", c.ID("id"))
		if err != nil {
			return err
		}
		if c.F("do") == "delete" {
			if _, err := db.Run("DELETE FROM people WHERE id=?", p.I("id")); err != nil {
				return err
			}
			return c.Go("/app/people", "Person removed.")
		}
		name, email := platform.Trunc(120, c.F("name")), strings.ToLower(c.F("email"))
		if name == "" {
			return platform.UserError("Enter a name.")
		}
		if email != "" {
			a, err := mail.ParseAddress(email)
			if err != nil {
				return platform.UserError("Enter a valid email address.")
			}
			email = a.Address
			if db.Int("SELECT COUNT(*) FROM people WHERE user_id=? AND workspace_id=? AND email=? AND id<>?", u.uid, u.ws, email, p.I("id")) > 0 {
				return platform.UserError("Another person has this address already.")
			}
		}
		if _, err := db.Run("UPDATE people SET name=?,email=?,about=? WHERE id=?", name, email, platform.Trunc(4000, c.F("about")), p.I("id")); err != nil {
			return err
		}
		return c.Go(fmt.Sprintf("/app/people/%d", p.I("id")), "Saved.")
	})

	// promises
	s.with("GET /app/promises", func(c *ctx, u *self) error {
		show := c.F("show")
		if !slices.Contains([]string{"open", "found", "done"}, show) {
			show = "open"
		}
		order := "p.due='',p.due,p.id"
		if show != "open" {
			order = "p.id DESC"
		}
		if show == "done" {
			order = "p.done_at DESC"
		}
		ps, err := s.promises(u, "AND p.status=? ORDER BY "+order+" LIMIT 300", show)
		if err != nil {
			return err
		}
		mine, theirs := []Row{}, []Row{}
		for _, p := range ps {
			if p.B("mine") {
				mine = append(mine, p)
			} else {
				theirs = append(theirs, p)
			}
		}
		who, err := db.All("SELECT id,name FROM people WHERE user_id=? AND workspace_id=? ORDER BY name COLLATE NOCASE LIMIT 1000", u.uid, u.ws)
		if err != nil {
			return err
		}
		n := func(st string) int64 {
			return db.Int("SELECT COUNT(*) FROM promises WHERE user_id=? AND workspace_id=? AND status=?", u.uid, u.ws, st)
		}
		return c.Render("promises", Row{"Title": "Promises", "Show": show, "Mine": mine, "Theirs": theirs, "People": who, "Open": n("open"), "Found": n("found"), "Done": n("done")})
	})
	s.with("POST /app/promises", func(c *ctx, u *self) error {
		var who int64
		if c.F("person") != "" {
			var err error
			name, email := sender(c.F("person"))
			if who, err = s.know(u, name, email); err != nil {
				return err
			}
		}
		if _, err := s.promise(u, found{Text: c.F("text"), Due: c.F("due"), Mine: c.F("mine") != "0"}, who, 0, "open"); err != nil {
			return err
		}
		return c.Go("/app/promises", "Promise added.")
	})
	s.with("POST /app/promises/{id}", func(c *ctx, u *self) error {
		p, err := s.own(u, "promises", c.ID("id"))
		if err != nil {
			return err
		}
		to, msg := "/app/promises?show="+p.S("status"), ""
		if b := c.F("back"); strings.HasPrefix(b, "/app") && !strings.ContainsAny(b, "\\\r\n") {
			to = b
		}
		switch c.F("do") {
		case "keep":
			if d := c.F("due"); d != "" {
				if _, err := time.Parse("2006-01-02", d); err != nil {
					return platform.UserError("Choose a valid date.")
				}
			}
			text := platform.Trunc(300, or(c.F("text"), p.S("text")))
			if _, err := db.Run("UPDATE promises SET text=?,due=?,mine=? WHERE id=?", text, c.F("due"), c.F("mine") == "1", p.I("id")); err != nil {
				return err
			}
			err, msg = s.setPromise(u, p.I("id"), "open"), "Confirmed. It counts now."
		case "drop":
			err, msg = s.setPromise(u, p.I("id"), "dropped"), "Dropped."
		case "done":
			err, msg = s.setPromise(u, p.I("id"), "done"), "Done."
		case "reopen":
			err, msg = s.setPromise(u, p.I("id"), "open"), "Open again."
		default:
			return platform.UserError("Choose what to do.")
		}
		if err != nil {
			return err
		}
		return c.Go(to, msg)
	})

	// papers and replies
	s.with("GET /app/papers", func(c *ctx, u *self) error {
		ps, err := s.papers(u, c.F("q"), 200)
		if err != nil {
			return err
		}
		for _, p := range ps {
			p["when"] = u.sayDay(time.Unix(p.I("created_at"), 0))
		}
		ds, err := db.All("SELECT d.*,x.title FROM drafts d JOIN papers x ON x.id=d.paper_id WHERE d.user_id=? AND d.workspace_id=? AND d.status='draft' ORDER BY d.id DESC LIMIT 20", u.uid, u.ws)
		if err != nil {
			return err
		}
		return c.Render("papers", Row{"Title": "Papers", "Rows": ps, "Drafts": ds, "Q": c.F("q")})
	})
	s.with("POST /app/papers", func(c *ctx, u *self) error {
		kind := "message"
		if c.F("kind") == "note" {
			kind = "note"
		}
		id, fs, err := s.addPaper(u, paper{Kind: kind, Title: c.F("title"), Text: c.R.FormValue("text"), From: c.F("from")})
		if err != nil {
			return err
		}
		msg := "Kept. No promise was found in it."
		if len(fs) > 0 {
			msg = "Kept. Please check " + plural(int64(len(fs)), "possible promise", "possible promises") + "."
		}
		return c.Go(fmt.Sprintf("/app/papers/%d", id), msg)
	})
	s.with("GET /app/papers/{id}", func(c *ctx, u *self) error {
		p, err := s.own(u, "papers", c.ID("id"))
		if err != nil {
			return err
		}
		ps, err := s.promises(u, "AND p.paper_id=? AND p.status<>'dropped' ORDER BY p.id", p.I("id"))
		if err != nil {
			return err
		}
		ds, err := db.All("SELECT * FROM drafts WHERE user_id=? AND paper_id=? ORDER BY id DESC", u.uid, p.I("id"))
		if err != nil {
			return err
		}
		who := Row(nil)
		if p.I("person_id") != 0 {
			if who, err = s.own(u, "people", p.I("person_id")); err != nil {
				return err
			}
		}
		meeting, err := db.One("SELECT key,title FROM occasions WHERE key=? AND user_id=?", p.S("meeting"), u.uid)
		if err != nil {
			return err
		}
		return c.Render("paper", Row{"Title": p.S("title"), "P": p, "Who": who, "Promises": ps, "Drafts": ds, "When": u.say(time.Unix(p.I("created_at"), 0)), "Model": s.model(u.ws).Ready(), "Meeting": meeting})
	})
	s.with("POST /app/papers/{id}", func(c *ctx, u *self) error {
		p, err := s.own(u, "papers", c.ID("id"))
		if err != nil {
			return err
		}
		here := fmt.Sprintf("/app/papers/%d", p.I("id"))
		switch c.F("do") {
		case "delete":
			if _, err := db.Run("DELETE FROM papers WHERE id=?", p.I("id")); err != nil {
				return err
			}
			return c.Go("/app/papers", "Removed. Promises from it stay.")
		case "look":
			n, err := s.look(c.R.Context(), u, p)
			if err != nil {
				return err
			}
			if n == 0 {
				return c.Go(here, "The model found nothing new.")
			}
			return c.Go(here, "The model found "+plural(int64(n), "more possible promise", "more possible promises")+".")
		case "draft":
			id, err := s.draft(c.R.Context(), u, p, c.F("hint"))
			if err != nil {
				return err
			}
			return c.Go(fmt.Sprintf("/app/drafts/%d", id), "Draft written. Nothing has been sent.")
		}
		return platform.UserError("Choose what to do.")
	})
	s.with("GET /app/drafts/{id}", func(c *ctx, u *self) error {
		d, err := s.own(u, "drafts", c.ID("id"))
		if err != nil {
			return err
		}
		p, err := s.own(u, "papers", d.I("paper_id"))
		if err != nil {
			return err
		}
		return c.Render("draft", Row{"Title": "Reply", "D": d, "P": p, "Mail": a.Cfg.SMTPHost != "", "From": a.Cfg.MailFrom})
	})
	s.with("POST /app/drafts/{id}", func(c *ctx, u *self) error {
		d, err := s.own(u, "drafts", c.ID("id"))
		if err != nil {
			return err
		}
		if d.S("status") != "draft" {
			return platform.UserError("This reply was sent already.")
		}
		here := fmt.Sprintf("/app/drafts/%d", d.I("id"))
		do := c.F("do")
		if do == "delete" {
			if _, err := db.Run("DELETE FROM drafts WHERE id=? AND status='draft'", d.I("id")); err != nil {
				return err
			}
			return c.Go("/app/papers", "Draft removed.")
		}
		text := strings.TrimSpace(strings.ReplaceAll(c.R.FormValue("text"), "\r", ""))
		if text == "" {
			return platform.UserError("The reply is empty.")
		}
		if _, err := db.Run("UPDATE drafts SET email=?,subject=?,text=? WHERE id=? AND status='draft'", platform.Trunc(200, c.F("email")), platform.Trunc(250, strings.NewReplacer("\r", " ", "\n", " ").Replace(c.F("subject"))), platform.Trunc(20000, text), d.I("id")); err != nil {
			return err
		}
		if do != "send" {
			return c.Go(here, "Draft saved. Nothing has been sent.")
		}
		if err := s.sendDraft(u, d.I("id")); err != nil {
			return c.Fail(here, said(err))
		}
		return c.Go(here, "Sent.")
	})

	// reminders
	s.with("GET /app/reminders", func(c *ctx, u *self) error {
		rs, err := db.All("SELECT * FROM reminders WHERE user_id=? AND workspace_id=? AND status='waiting' ORDER BY at LIMIT 500", u.uid, u.ws)
		if err != nil {
			return err
		}
		old, err := db.All("SELECT * FROM reminders WHERE user_id=? AND workspace_id=? AND status='sent' ORDER BY sent_at DESC LIMIT 20", u.uid, u.ws)
		if err != nil {
			return err
		}
		for _, r := range append(slices.Clone(rs), old...) {
			r["when"] = u.say(time.Unix(r.I("at"), 0))
		}
		return c.Render("reminders", Row{"Title": "Reminders", "Rows": rs, "Old": old, "Zone": u.loc.String(), "Date": u.now.Add(time.Hour).Format("2006-01-02"), "Clock": u.now.Add(time.Hour).Format("15:00")})
	})
	s.with("POST /app/reminders", func(c *ctx, u *self) error {
		if w := c.F("words"); w != "" {
			t, err := s.remind(u, w)
			if err != nil {
				return err
			}
			if !strings.HasPrefix(t, "I will") {
				return c.Fail("/app/reminders", t)
			}
			return c.Go("/app/reminders", t+".")
		}
		at, err := time.ParseInLocation("2006-01-02 15:04", c.F("date")+" "+c.F("time"), u.loc)
		if err != nil {
			return platform.UserError("Choose a day and a time.")
		}
		if _, err := s.addReminder(u, c.F("text"), clock(at, at.Hour(), at.Minute()), or(c.F("again"), "once")); err != nil {
			return err
		}
		return c.Go("/app/reminders", "Reminder set.")
	})
	s.with("POST /app/reminders/{id}", func(c *ctx, u *self) error {
		r, err := s.own(u, "reminders", c.ID("id"))
		if err != nil {
			return err
		}
		if _, err := db.Run("DELETE FROM reminders WHERE id=?", r.I("id")); err != nil {
			return err
		}
		return c.Go("/app/reminders", "Reminder removed.")
	})

	// talk
	s.with("GET /app/talk", func(c *ctx, u *self) error {
		rs, err := db.All("SELECT * FROM (SELECT * FROM says WHERE user_id=? AND workspace_id=? ORDER BY id DESC LIMIT 60) ORDER BY id", u.uid, u.ws)
		if err != nil {
			return err
		}
		return c.Render("talk", Row{"Title": "Talk", "Rows": rs, "Model": s.model(u.ws).Ready()})
	})
	s.with("POST /app/talk", func(c *ctx, u *self) error {
		plain := !strings.Contains(c.R.Header.Get("Accept"), "application/json")
		if c.F("do") == "clear" {
			if _, err := db.Run("DELETE FROM says WHERE user_id=? AND workspace_id=?", u.uid, u.ws); err != nil {
				return err
			}
			return c.Go("/app/talk", "The conversation was removed.")
		}
		r, err := s.hear(c.R.Context(), u, c.R.FormValue("text"), "web")
		if plain {
			if err != nil {
				return err
			}
			http.Redirect(c.W, c.R, "/app/talk", http.StatusSeeOther)
			return nil
		}
		if err != nil {
			return c.JSON(422, Row{"error": said(err)})
		}
		return c.JSON(200, r)
	})
	s.connections()
	s.personalAPI()
}

func (s *service) connections() {
	a, db := s.a, s.a.DB
	const home = "/app/connections"
	s.with("GET /app/connections", func(c *ctx, u *self) error {
		cs, err := db.All("SELECT c.id,c.name,c.kind,c.host,c.problem,c.notes,c.synced_at,(SELECT COUNT(*) FROM occasions o WHERE o.calendar_id=c.id AND o.start>?) AS ahead FROM calendars c WHERE c.user_id=? AND c.workspace_id=? ORDER BY c.id", u.now.Unix(), u.uid, u.ws)
		if err != nil {
			return err
		}
		last, err := db.One("SELECT way,status,problem,created_at FROM outbox WHERE user_id=? AND workspace_id=? ORDER BY id DESC LIMIT 1", u.uid, u.ws)
		if err != nil {
			return err
		}
		p := u.pref
		return c.Render("connections", Row{"Title": "Connections", "Calendars": cs, "Prefs": p, "Address": a.Cfg.BaseURL + "/in/" + p.S("intoken"), "Bot": p.S("tg_name"), "Linked": p.I("tg_chat") != 0, "Code": p.S("tg_code"), "Mail": a.Cfg.SMTPHost != "", "Zone": u.user.S("timezone"), "Email": u.user.S("email"), "Last": last, "HTTPS": strings.HasPrefix(a.Cfg.BaseURL, "https://") || s.telegram != telegramHome})
	})
	s.with("POST /app/connections/calendar", func(c *ctx, u *self) error {
		r := Row{"claim": platform.Now() + 120}
		if f, h, err := c.R.FormFile("file"); err == nil {
			defer f.Close()
			b, err := io.ReadAll(io.LimitReader(f, ics.MaxBytes+1))
			if err != nil {
				return platform.UserError("The file could not be read.")
			}
			res, err := ics.Read(b, u.now, u.now.AddDate(0, 0, 1), u.loc)
			if err != nil {
				return platform.UserError("The file was not added: " + err.Error() + ".")
			}
			r["kind"], r["raw"], r["name"] = "file", strings.ToValidUTF8(string(b), ""), or(c.F("name"), or(res.Name, h.Filename))
		} else {
			address, host, err := cleanAddress(c.F("address"))
			if err != nil {
				return err
			}
			if !a.Allow(fmt.Sprintf("calendar:%d", u.uid), 20, time.Hour) {
				return platform.UserError("Too many tries. Please wait an hour.")
			}
			data, tag, err := s.fetch(c.R.Context(), address, "")
			if err != nil {
				return platform.UserError("The calendar was not added: " + err.Error() + ".")
			}
			res, err := ics.Read([]byte(data), u.now, u.now.AddDate(0, 0, 1), u.loc)
			if err != nil {
				return platform.UserError("The calendar was not added: " + err.Error() + ".")
			}
			r["kind"], r["address"], r["host"], r["raw"], r["etag"], r["name"] = "address", a.Seal(address), host, data, tag, or(c.F("name"), or(res.Name, host))
		}
		r["name"] = platform.Trunc(100, r.S("name"))
		id, err := s.addCalendar(u, r)
		if err != nil {
			return err
		}
		r["id"] = id
		if err := s.readCalendar(u, r, r.S("raw"), r.S("etag")); err != nil {
			return err
		}
		if _, err := db.Run("UPDATE calendars SET claim=0 WHERE id=?", id); err != nil {
			return err
		}
		n := db.Int("SELECT COUNT(*) FROM occasions WHERE calendar_id=? AND start>?", id, u.now.Unix())
		return c.Go(home, "Calendar added with "+plural(n, "date", "dates")+" ahead.")
	})
	s.with("POST /app/connections/calendar/{id}", func(c *ctx, u *self) error {
		r, err := s.own(u, "calendars", c.ID("id"))
		if err != nil {
			return err
		}
		if c.F("do") == "delete" {
			if _, err := db.Run("DELETE FROM calendars WHERE id=?", r.I("id")); err != nil {
				return err
			}
			return c.Go(home, "Calendar removed.")
		}
		if !a.Allow(fmt.Sprintf("calendar:%d", u.uid), 20, time.Hour) {
			return platform.UserError("Too many tries. Please wait an hour.")
		}
		if _, err := db.Run("UPDATE calendars SET next_at=0 WHERE id=?", r.I("id")); err != nil {
			return err
		}
		return c.Go(home, "The calendar is being read again.")
	})
	s.with("POST /app/connections/brief", func(c *ctx, u *self) error {
		num := func(k string, most int64) (int64, error) {
			n := (Row{"n": c.F(k)}).I("n")
			if n < 0 || n > most {
				return 0, platform.UserError(fmt.Sprintf("Choose 0 to %d minutes.", most))
			}
			return n, nil
		}
		lead, err := num("lead", 1440)
		if err != nil {
			return err
		}
		pause, err := num("pause", 120)
		if err != nil {
			return err
		}
		if !clockTime.MatchString(c.F("brief_at")) || !clockTime.MatchString(c.F("day_from")) || !clockTime.MatchString(c.F("day_to")) || c.F("day_from") >= c.F("day_to") {
			return platform.UserError("Check the times. The working day has to end after it starts.")
		}
		if !slices.Contains([]string{"every_day", "weekdays", "never"}, c.F("brief_days")) {
			return platform.UserError("Choose the days of the brief.")
		}
		if _, err := db.Run("UPDATE prefs SET brief_at=?,brief_days=?,brief_mail=?,lead=?,pause=?,day_from=?,day_to=?,mine=? WHERE user_id=? AND workspace_id=?", c.F("brief_at"), c.F("brief_days"), c.F("brief_mail") == "1", lead, pause, c.F("day_from"), c.F("day_to"), platform.Trunc(1000, c.F("mine")), u.uid, u.ws); err != nil {
			return err
		}
		if c.F("mine") != u.pref.S("mine") { // who counts as a guest changes with the own addresses
			if _, err := db.Run("UPDATE calendars SET zone='' WHERE user_id=? AND workspace_id=?", u.uid, u.ws); err != nil {
				return err
			}
		}
		return c.Go(home, "Saved.")
	})
	s.with("POST /app/connections/address", func(c *ctx, u *self) error {
		if _, err := db.Run("UPDATE prefs SET intoken=? WHERE user_id=? AND workspace_id=?", platform.Token(20), u.uid, u.ws); err != nil {
			return err
		}
		return c.Go(home, "New address made. The old one no longer works.")
	})
	s.with("POST /app/connections/telegram", func(c *ctx, u *self) error {
		if c.F("do") == "drop" {
			if err := s.dropBot(c.R.Context(), u, true); err != nil {
				return err
			}
			return c.Go(home, "Telegram is disconnected.")
		}
		if !a.Allow(fmt.Sprintf("bot:%d", u.uid), 10, time.Hour) {
			return platform.UserError("Too many tries. Please wait an hour.")
		}
		if err := s.connectBot(c.R.Context(), u, c.F("token")); err != nil {
			return err
		}
		return c.Go(home, "The bot is connected. Now link your chat.")
	})
	s.with("GET /app/connections/export.json", func(c *ctx, u *self) error {
		out := Row{"exported_at": time.Now().UTC().Format(time.RFC3339)}
		for _, t := range private {
			rs, err := db.All("SELECT * FROM "+t+" WHERE user_id=? AND workspace_id=?", u.uid, u.ws)
			if err != nil {
				return err
			}
			for _, r := range rs {
				for _, k := range []string{"workspace_id", "user_id", "address", "etag", "raw", "gen", "claim", "next_at"} {
					delete(r, k)
				}
				if t == "occasions" {
					r["people"] = guests(r)
				}
			}
			out[t] = rs
		}
		c.W.Header().Set("Content-Type", "application/json; charset=utf-8")
		c.W.Header().Set("Content-Disposition", `attachment; filename="equerry.json"`)
		e := json.NewEncoder(c.W)
		e.SetIndent("", " ")
		return e.Encode(out)
	})
	s.with("POST /app/connections/forget", func(c *ctx, u *self) error {
		if c.F("sure") != "forget" {
			return platform.UserError("Type the word forget to remove everything.")
		}
		if err := s.dropBot(c.R.Context(), u, true); err != nil {
			return err
		}
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		for _, t := range append(slices.Clone(private), "prefs", "outbox", "delivered") {
			if _, err := tx.Exec("DELETE FROM "+t+" WHERE user_id=? AND workspace_id=?", u.uid, u.ws); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("DELETE FROM notifications WHERE user_id=?", u.uid); err != nil {
			return err
		}
		// today's brief would only say that everything is empty
		if _, err := tx.Exec("INSERT INTO delivered(workspace_id,user_id,key,created_at) VALUES(?,?,?,?)", u.ws, u.uid, "day:"+u.now.Format("2006-01-02"), platform.Now()); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		return c.Go(home, "Everything personal was removed.")
	})
}

// personalAPI answers for the person who created the key, as long as they are a member.
func (s *service) personalAPI() {
	api := func(pattern, min string, h func(c *ctx, u *self, in map[string]any) error) {
		s.a.API(pattern, min, func(c *ctx) error {
			if c.User == nil {
				return platform.UserError("The person who made this key no longer has an account.")
			}
			u, err := s.me(c)
			if errors.Is(err, platform.ErrForbidden) {
				return platform.UserError("The person who made this key is no longer in this workspace.")
			} else if err != nil {
				return err
			}
			in := map[string]any{}
			if c.R.Method == "POST" {
				if in, err = body(c); err != nil {
					return platform.UserError("Send a JSON object.")
				}
			}
			return h(c, u, in)
		})
	}
	api("GET /api/v1/day", "viewer", func(c *ctx, u *self, _ map[string]any) error {
		at := u.now
		if v := c.F("date"); v != "" {
			t, err := time.ParseInLocation("2006-01-02", v, u.loc)
			if err != nil {
				return platform.UserError("The date has to look like 2026-03-27.")
			}
			at = t
		}
		d, err := s.day(u, at)
		if err != nil {
			return err
		}
		ms := []Row{}
		for _, m := range d.Meets {
			ms = append(ms, Row{"key": m.Key, "title": m.Title, "start": m.Start.Format(time.RFC3339), "stop": m.Stop.Format(time.RFC3339), "place": m.Place, "leave": m.Leave, "people": m.People})
		}
		fs := []Row{}
		for _, f := range d.Flags {
			fs = append(fs, Row{"kind": f.Kind, "text": f.Text, "meeting": f.Key})
		}
		free, err := s.slots(u, at)
		if err != nil {
			return err
		}
		return c.JSON(200, Row{"date": d.Date.Format("2006-01-02"), "zone": u.loc.String(), "meetings": ms, "flags": fs, "free": free})
	})
	show := func(p Row) Row {
		return Row{"id": p.I("id"), "text": p.S("text"), "mine": p.B("mine"), "person": p.S("person"), "due": p.S("due"), "status": p.S("status")}
	}
	api("GET /api/v1/promises", "viewer", func(c *ctx, u *self, _ map[string]any) error {
		ps, err := s.promises(u, "AND p.status=? ORDER BY p.due='',p.due,p.id LIMIT 500", or(c.F("status"), "open"))
		if err != nil {
			return err
		}
		out := []Row{}
		for _, p := range ps {
			out = append(out, show(p))
		}
		return c.JSON(200, Row{"data": out})
	})
	api("POST /api/v1/promises", "editor", func(c *ctx, u *self, in map[string]any) error {
		var who int64
		if n := field(in, "person"); n != "" {
			name, email := sender(n)
			var err error
			if who, err = s.know(u, name, email); err != nil {
				return err
			}
		}
		mine, ok := in["mine"].(bool)
		id, err := s.promise(u, found{Text: field(in, "text"), Due: field(in, "due"), Mine: mine || !ok}, who, 0, "open")
		if err != nil {
			return err
		}
		return c.JSON(201, Row{"id": id})
	})
	api("POST /api/v1/promises/{id}", "editor", func(c *ctx, u *self, in map[string]any) error {
		st := field(in, "status")
		if !slices.Contains([]string{"open", "done", "dropped"}, st) {
			return platform.UserError("The status is open, done or dropped.")
		}
		if err := s.setPromise(u, c.ID("id"), st); err != nil {
			return err
		}
		return c.JSON(200, Row{"id": c.ID("id"), "status": st})
	})
	api("POST /api/v1/papers", "editor", func(c *ctx, u *self, in map[string]any) error {
		kind := "note"
		if field(in, "from") != "" {
			kind = "message"
		}
		if err := s.a.Spend(u.ws, "requests", 1); err != nil {
			return err
		}
		id, fs, err := s.addPaper(u, paper{Kind: kind, Title: field(in, "title"), Text: field(in, "text"), From: field(in, "from"), Via: "api"})
		if err != nil {
			return err
		}
		if fs == nil {
			fs = []found{}
		}
		return c.JSON(201, Row{"id": id, "found": fs})
	})
	api("POST /api/v1/ask", "editor", func(c *ctx, u *self, in map[string]any) error {
		r, err := s.hear(c.R.Context(), u, field(in, "text"), "api")
		if err != nil {
			return err
		}
		return c.JSON(200, r)
	})
}
