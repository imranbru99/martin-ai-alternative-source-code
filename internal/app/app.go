package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/imranbru99/martin-ai-alternative-source-code/internal/agent"
	"github.com/imranbru99/martin-ai-alternative-source-code/internal/ics"
	"github.com/imranbru99/martin-ai-alternative-source-code/internal/platform"
)

type (
	// Row is a database record.
	Row = platform.Row
	ctx = platform.Ctx
)

// Everything in these tables belongs to one person. Every query has to name the user.
const schema = `
CREATE TABLE IF NOT EXISTS prefs(workspace_id INTEGER NOT NULL, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, brief_at TEXT NOT NULL DEFAULT '07:30', brief_days TEXT NOT NULL DEFAULT 'every_day', brief_mail INTEGER NOT NULL DEFAULT 0, lead INTEGER NOT NULL DEFAULT 15, pause INTEGER NOT NULL DEFAULT 10, day_from TEXT NOT NULL DEFAULT '09:00', day_to TEXT NOT NULL DEFAULT '17:00', mine TEXT NOT NULL DEFAULT '', intoken TEXT NOT NULL UNIQUE, tg_token TEXT NOT NULL DEFAULT '', tg_hook TEXT NOT NULL DEFAULT '', tg_secret TEXT NOT NULL DEFAULT '', tg_code TEXT NOT NULL DEFAULT '', tg_chat INTEGER NOT NULL DEFAULT 0, tg_name TEXT NOT NULL DEFAULT '', PRIMARY KEY(workspace_id,user_id));
CREATE INDEX IF NOT EXISTS ix_prefs_hook ON prefs(tg_hook) WHERE tg_hook<>'';
CREATE TABLE IF NOT EXISTS calendars(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, name TEXT NOT NULL, kind TEXT NOT NULL, address TEXT NOT NULL DEFAULT '', host TEXT NOT NULL DEFAULT '', etag TEXT NOT NULL DEFAULT '', raw TEXT NOT NULL DEFAULT '', zone TEXT NOT NULL DEFAULT '', read_day TEXT NOT NULL DEFAULT '', next_at INTEGER NOT NULL DEFAULT 0, claim INTEGER NOT NULL DEFAULT 0, synced_at INTEGER NOT NULL DEFAULT 0, problem TEXT NOT NULL DEFAULT '', notes TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ix_calendars ON calendars(user_id,workspace_id);
CREATE TABLE IF NOT EXISTS occasions(key TEXT PRIMARY KEY, calendar_id INTEGER NOT NULL REFERENCES calendars(id) ON DELETE CASCADE, workspace_id INTEGER NOT NULL, user_id INTEGER NOT NULL, uid TEXT NOT NULL, start INTEGER NOT NULL, stop INTEGER NOT NULL, allday INTEGER NOT NULL DEFAULT 0, free INTEGER NOT NULL DEFAULT 0, title TEXT NOT NULL, place TEXT NOT NULL DEFAULT '', about TEXT NOT NULL DEFAULT '', url TEXT NOT NULL DEFAULT '', people TEXT NOT NULL DEFAULT '[]', gen INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS ix_occasions ON occasions(user_id,workspace_id,start);
CREATE INDEX IF NOT EXISTS ix_occasions_cal ON occasions(calendar_id,gen);
CREATE TABLE IF NOT EXISTS people(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, name TEXT NOT NULL, email TEXT NOT NULL DEFAULT '', about TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL);
CREATE UNIQUE INDEX IF NOT EXISTS ix_people_mail ON people(user_id,workspace_id,email) WHERE email<>'';
CREATE TABLE IF NOT EXISTS papers(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, kind TEXT NOT NULL, meeting TEXT NOT NULL DEFAULT '', series TEXT NOT NULL DEFAULT '', person_id INTEGER REFERENCES people(id) ON DELETE SET NULL, title TEXT NOT NULL, text TEXT NOT NULL, via TEXT NOT NULL DEFAULT 'web', done INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ix_papers ON papers(user_id,workspace_id,id);
CREATE TABLE IF NOT EXISTS promises(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, person_id INTEGER REFERENCES people(id) ON DELETE SET NULL, paper_id INTEGER REFERENCES papers(id) ON DELETE SET NULL, mine INTEGER NOT NULL, text TEXT NOT NULL, quote TEXT NOT NULL DEFAULT '', due TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'found', created_at INTEGER NOT NULL, done_at INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS ix_promises ON promises(user_id,workspace_id,status,due);
CREATE TABLE IF NOT EXISTS drafts(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, paper_id INTEGER NOT NULL REFERENCES papers(id) ON DELETE CASCADE, email TEXT NOT NULL, subject TEXT NOT NULL, text TEXT NOT NULL, engine TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'draft', created_at INTEGER NOT NULL, sent_at INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS ix_drafts ON drafts(user_id,workspace_id,status);
CREATE TABLE IF NOT EXISTS reminders(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, text TEXT NOT NULL, at INTEGER NOT NULL, again TEXT NOT NULL DEFAULT 'once', status TEXT NOT NULL DEFAULT 'waiting', created_at INTEGER NOT NULL, sent_at INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS ix_reminders ON reminders(status,at);
CREATE TABLE IF NOT EXISTS says(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, role TEXT NOT NULL, text TEXT NOT NULL, via TEXT NOT NULL DEFAULT 'web', created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ix_says ON says(user_id,workspace_id,id);
CREATE TABLE IF NOT EXISTS delivered(workspace_id INTEGER NOT NULL, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, key TEXT NOT NULL, created_at INTEGER NOT NULL, PRIMARY KEY(user_id,workspace_id,key));
CREATE TABLE IF NOT EXISTS outbox(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, way TEXT NOT NULL, title TEXT NOT NULL, text TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'waiting', tries INTEGER NOT NULL DEFAULT 0, next_at INTEGER NOT NULL DEFAULT 0, problem TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ix_outbox ON outbox(next_at) WHERE status='waiting';
`

// private lists the tables that are exported and erased for one person.
var private = []string{"calendars", "occasions", "people", "papers", "promises", "drafts", "reminders", "says"}

type service struct {
	a        *platform.App
	telegram string // address of the Telegram service
}

// Setup registers modules, pages and background work.
func Setup(bg context.Context, a *platform.App) error {
	s := newService(a)
	for _, m := range s.modules() {
		if err := a.AddResource(m); err != nil {
			return err
		}
	}
	if _, err := a.DB.Exec(schema); err != nil {
		return err
	}
	// a message that was on its way during a stop may have arrived, so it is not sent twice
	if _, err := a.DB.Exec("UPDATE outbox SET status='unknown',text='',problem='The server stopped while this was sent.' WHERE status='sending'"); err != nil {
		return err
	}
	if _, err := a.DB.Exec("UPDATE drafts SET status='draft' WHERE status='sending'"); err != nil {
		return err
	}
	s.routes()
	a.Dashboard = s.dayPage
	a.Starter = s.starter
	for range 3 { // separate loops, so that one slow calendar does not hold up the others
		a.Every(bg, 2*time.Second, s.syncDue)
		a.Every(bg, time.Second, s.sendDue)
	}
	a.Every(bg, 5*time.Second, func(context.Context) { s.tick(time.Now()) })
	return nil
}

func (s *service) modules() []*platform.Resource {
	return []*platform.Resource{
		{Key: "places", Title: "Places", Singular: "place", Order: "name", Desc: "Addresses and how long it takes to get there. Shared with the workspace, so that everybody sees when to leave.", Fields: []platform.Field{
			{Name: "name", Label: "Name", Type: "text", Required: true, List: true},
			{Name: "words", Label: "Words in the calendar", Type: "text", List: true, Help: "Separate with commas. A meeting is at this place when its location contains one of them. The name always counts."},
			{Name: "minutes", Label: "Minutes to get there", Type: "number", Default: "20", List: true},
			{Name: "notes", Label: "Good to know", Type: "textarea", Help: "Entrance, parking, who to call at the door."},
		}, Check: func(_ *ctx, r Row) error {
			if n := r.I("minutes"); n < 0 || n > 600 {
				return platform.UserError("The way takes 0 to 600 minutes.")
			}
			return nil
		}},
		{Key: "guides", Title: "Meeting guides", Singular: "guide", Order: "name", Desc: "What to have ready for a kind of meeting. Shared with the workspace and shown in the brief.", Fields: []platform.Field{
			{Name: "name", Label: "Name", Type: "text", Required: true, List: true},
			{Name: "words", Label: "Words in the title", Type: "text", Required: true, List: true, Help: "Separate with commas. The guide is used when the title of a meeting contains one of them."},
			{Name: "points", Label: "Points, one per line", Type: "textarea", Required: true},
			{Name: "lead", Label: "Brief this many minutes before", Type: "number", Default: "0", List: true, Help: "0 uses the time each person has chosen."},
			{Name: "status", Label: "Status", Type: "select", Options: []string{"active", "draft"}, Default: "active", List: true},
		}, Check: func(_ *ctx, r Row) error {
			if n := r.I("lead"); n < 0 || n > 1440 {
				return platform.UserError("Choose 0 to 1440 minutes.")
			}
			return nil
		}},
	}
}

func (s *service) starter(ws, owner int64) error {
	for _, g := range [][3]string{
		{"One-to-one", "1:1, one-to-one, catch-up", "What went well since last time?\nWhat is in the way?\nWhich promises are still open on both sides?"},
		{"Client meeting", "client, kickoff, review, proposal", "What does the client want to decide today?\nNumbers: budget, dates, open invoices\nOne question to ask before leaving"},
		{"Interview", "interview, candidate", "Read the application again\nThree questions about real work\nSay when the person will hear from you"},
	} {
		if _, err := s.a.DB.Insert("guides", Row{"workspace_id": ws, "created_by": owner, "created_at": platform.Now(), "name": g[0], "words": g[1], "points": g[2], "lead": 0, "status": "active"}); err != nil {
			return err
		}
	}
	return nil
}

// self is the person the work is done for. All personal data is read through it.
type self struct {
	ws, uid     int64
	user, pref  Row
	loc         *time.Location
	now         time.Time
	name, first string
}

func (s *service) self(ws, uid int64, now time.Time) (*self, error) {
	db := s.a.DB
	u, err := db.One("SELECT u.* FROM users u JOIN members m ON m.user_id=u.id AND m.workspace_id=? WHERE u.id=? AND u.status='active'", ws, uid)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, platform.ErrForbidden
	}
	const q = "SELECT * FROM prefs WHERE workspace_id=? AND user_id=?"
	p, err := db.One(q, ws, uid)
	if err == nil && p == nil {
		if _, err = db.Exec("INSERT INTO prefs(workspace_id,user_id,intoken) VALUES(?,?,?) ON CONFLICT DO NOTHING", ws, uid, platform.Token(20)); err == nil {
			p, err = db.One(q, ws, uid)
		}
	}
	if err != nil {
		return nil, err
	}
	loc, err := time.LoadLocation(u.S("timezone"))
	if err != nil {
		loc = time.UTC
	}
	first, _, _ := strings.Cut(u.S("name"), " ")
	return &self{ws: ws, uid: uid, user: u, pref: p, loc: loc, now: now.In(loc), name: u.S("name"), first: first}, nil
}

func (s *service) me(c *ctx) (*self, error) { return s.self(c.WSID(), c.UID(), time.Now()) }

// own reads one record of the person.
func (s *service) own(u *self, table string, id int64) (Row, error) {
	r, err := s.a.DB.One("SELECT * FROM "+table+" WHERE id=? AND user_id=? AND workspace_id=?", id, u.uid, u.ws)
	if err == nil && r == nil {
		err = platform.ErrNotFound
	}
	return r, err
}

// isMe reports whether an address belongs to the person.
func (u *self) isMe(email string) bool {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == strings.ToLower(u.user.S("email")) {
		return true
	}
	for _, m := range strings.FieldsFunc(strings.ToLower(u.pref.S("mine")), func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
		if m == email {
			return true
		}
	}
	return false
}

func (s *service) model(ws int64) agent.Model {
	t := .3
	w, _ := s.a.DB.One("SELECT * FROM workspaces WHERE id=?", ws)
	if w.S("llm_base") != "" && w.S("llm_model") != "" {
		return agent.Model{Base: w.S("llm_base"), Name: w.S("llm_model"), Key: s.a.Open(w.S("llm_key")), AllowPrivate: s.a.Cfg.AllowPrivateNet, Temperature: &t, MaxTokens: 1500}
	}
	return agent.Model{Base: s.a.Cfg.LLMBase, Name: s.a.Cfg.LLMModel, Key: s.a.Cfg.LLMKey, AllowPrivate: true, Temperature: &t, MaxTokens: 1500}
}

var clockTime = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

// deliver sends something once for each key. The notes in the database are written
// together, so a restart can neither lose nor repeat a message. also may change the record it came from.
func (s *service) deliver(u *self, key, title, text, href string, mail bool, also func(exec func(string, ...any) error) error) (bool, error) {
	tx, err := s.a.DB.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	run := func(q string, args ...any) error { _, err := tx.Exec(q, args...); return err }
	res, err := tx.Exec("INSERT INTO delivered(workspace_id,user_id,key,created_at) VALUES(?,?,?,?) ON CONFLICT DO NOTHING", u.ws, u.uid, key, platform.Now())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n > 0 {
		if err := run("INSERT INTO notifications(user_id,title,href,created_at) VALUES(?,?,?,?)", u.uid, platform.Trunc(200, title), href, platform.Now()); err != nil {
			return false, err
		}
		if u.pref.I("tg_chat") != 0 {
			if err := run("INSERT INTO outbox(workspace_id,user_id,way,title,text,created_at) VALUES(?,?,'telegram',?,?,?)", u.ws, u.uid, title, text, platform.Now()); err != nil {
				return false, err
			}
		}
		if mail && s.a.Cfg.SMTPHost != "" {
			if err := run("INSERT INTO outbox(workspace_id,user_id,way,title,text,created_at) VALUES(?,?,'mail',?,?,?)", u.ws, u.uid, title, text, platform.Now()); err != nil {
				return false, err
			}
		}
	}
	if also != nil {
		if err := also(run); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if n > 0 {
		s.a.Hub.Publish(fmt.Sprintf("user:%d", u.uid), "notification", Row{"title": title, "href": href})
	}
	return n > 0, nil
}

// tick finds reminders, meetings and daily briefs that are due.
func (s *service) tick(now time.Time) {
	db := s.a.DB
	fail := func(what string, err error) { slog.Error("due work", "what", what, "err", err) }
	rs, err := db.All("SELECT * FROM reminders WHERE status='waiting' AND at<=? ORDER BY at LIMIT 200", now.Unix())
	if err != nil {
		fail("reminders", err)
	}
	for _, r := range rs {
		u, err := s.self(r.I("workspace_id"), r.I("user_id"), now)
		if errors.Is(err, platform.ErrForbidden) { // no longer a member
			_, _ = db.Run("UPDATE reminders SET status='stopped' WHERE id=?", r.I("id"))
			continue
		}
		if err != nil {
			fail("reminder", err)
			continue
		}
		at := time.Unix(r.I("at"), 0).In(u.loc)
		text := "Reminder: " + r.S("text")
		if now.Sub(at) > 10*time.Minute {
			text += "\n(It was due " + u.say(at) + ". The server was not running then.)"
		}
		next := nextTime(at, now.In(u.loc), r.S("again"))
		if _, err := s.deliver(u, fmt.Sprintf("reminder:%d:%d", r.I("id"), r.I("at")), "Reminder: "+r.S("text"), text, "/app/reminders", false, func(exec func(string, ...any) error) error {
			if next.IsZero() {
				return exec("UPDATE reminders SET status='sent',sent_at=? WHERE id=? AND at=?", now.Unix(), r.I("id"), r.I("at"))
			}
			return exec("UPDATE reminders SET at=?,sent_at=? WHERE id=? AND at=?", next.Unix(), now.Unix(), r.I("id"), r.I("at"))
		}); err != nil {
			fail("reminder", err)
		}
	}
	ps, err := db.All("SELECT p.workspace_id,p.user_id FROM prefs p JOIN members m ON m.user_id=p.user_id AND m.workspace_id=p.workspace_id JOIN users x ON x.id=p.user_id AND x.status='active' JOIN workspaces w ON w.id=p.workspace_id AND w.status='active'")
	if err != nil {
		fail("people", err)
	}
	for _, p := range ps {
		u, err := s.self(p.I("workspace_id"), p.I("user_id"), now)
		if err != nil {
			fail("person", err)
			continue
		}
		if err := s.dailyBrief(u); err != nil {
			fail("daily brief", err)
		}
		if err := s.meetingBriefs(u); err != nil {
			fail("meeting brief", err)
		}
	}
	if _, err := db.Run("DELETE FROM delivered WHERE created_at<?", now.Unix()-60*86400); err != nil {
		fail("clean up", err)
	}
	if _, err := db.Run("DELETE FROM outbox WHERE status<>'waiting' AND created_at<?", now.Unix()-14*86400); err != nil {
		fail("clean up", err)
	}
}

// nextTime keeps the clock time of a repeating reminder, also when the clocks change.
func nextTime(at, now time.Time, again string) time.Time {
	step := map[string]int{"daily": 1, "weekdays": 1, "weekly": 7}[again]
	if step == 0 {
		return time.Time{}
	}
	for t, i := at, 1; ; i++ {
		if t = clock(at.AddDate(0, 0, i*step), at.Hour(), at.Minute()); !t.After(now) || (again == "weekdays" && (t.Weekday() == time.Saturday || t.Weekday() == time.Sunday)) {
			continue
		}
		return t
	}
}

func (s *service) dailyBrief(u *self) error {
	day := u.now.Format("2006-01-02")
	h, m := hm(u.pref.S("brief_at"))
	at := clock(u.now, h, m)
	weekend := u.now.Weekday() == time.Saturday || u.now.Weekday() == time.Sunday
	if u.pref.S("brief_days") == "never" || (u.pref.S("brief_days") == "weekdays" && weekend) || u.now.Before(at) || u.now.Sub(at) > 3*time.Hour {
		return nil
	}
	if s.a.DB.Int("SELECT COUNT(*) FROM delivered WHERE user_id=? AND workspace_id=? AND key=?", u.uid, u.ws, "day:"+day) > 0 {
		return nil
	}
	text, err := s.dayText(u, u.now)
	if err != nil {
		return err
	}
	_, err = s.deliver(u, "day:"+day, "Your brief for "+u.now.Format("Monday, 2 January"), text, "/app?day="+day, u.pref.B("brief_mail"), nil)
	return err
}

func (s *service) meetingBriefs(u *self) error {
	guides, err := s.a.DB.All("SELECT * FROM guides WHERE workspace_id=? AND status='active'", u.ws)
	if err != nil {
		return err
	}
	most := u.pref.I("lead")
	for _, g := range guides {
		most = max(most, g.I("lead"))
	}
	if most == 0 {
		return nil
	}
	ms, err := s.a.DB.All("SELECT * FROM occasions WHERE user_id=? AND workspace_id=? AND allday=0 AND free=0 AND start>? AND start<=?", u.uid, u.ws, u.now.Unix(), u.now.Unix()+most*60)
	if err != nil {
		return err
	}
	for _, m := range ms {
		lead := u.pref.I("lead")
		if g := pickGuide(guides, m.S("title")); g != nil && g.I("lead") > 0 {
			lead = g.I("lead")
		}
		if lead == 0 || m.I("start") > u.now.Unix()+lead*60 {
			continue
		}
		key := fmt.Sprintf("meeting:%s:%d", m.S("key"), m.I("start"))
		if s.a.DB.Int("SELECT COUNT(*) FROM delivered WHERE user_id=? AND workspace_id=? AND key=?", u.uid, u.ws, key) > 0 {
			continue
		}
		b, err := s.brief(u, m)
		if err != nil {
			return err
		}
		if _, err := s.deliver(u, key, u.clock(m.I("start"))+" "+m.S("title"), briefText(u, b), "/app/meetings/"+m.S("key"), false, nil); err != nil {
			return err
		}
	}
	return nil
}

func hm(s string) (int, int) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 9, 0
	}
	return t.Hour(), t.Minute()
}

func (u *self) clock(unix int64) string { return time.Unix(unix, 0).In(u.loc).Format("15:04") }

// say writes a moment the way people do.
func (u *self) say(t time.Time) string {
	t = t.In(u.loc)
	return u.sayDay(t) + " at " + t.Format("15:04")
}

func (u *self) sayDay(t time.Time) string {
	t = t.In(u.loc)
	switch days := daysBetween(u.now, t); {
	case days == 0:
		return "today"
	case days == 1:
		return "tomorrow"
	case days == -1:
		return "yesterday"
	case days > 0 && days < 7:
		return "on " + t.Format("Monday")
	case t.Year() == u.now.Year():
		return "on " + t.Format("Monday, 2 January")
	}
	return "on " + t.Format("2 January 2006")
}

func daysBetween(a, b time.Time) int {
	x := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.UTC)
	y := time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, time.UTC)
	return int(y.Sub(x).Hours() / 24)
}

// sayDue writes a date such as 2026-03-27 relative to today.
func (u *self) sayDue(due string) string {
	t, err := time.ParseInLocation("2006-01-02", due, u.loc)
	if err != nil {
		return ""
	}
	if d := daysBetween(u.now, t); d < -1 {
		return fmt.Sprintf("%d days late", -d)
	} else if d == -1 {
		return "since yesterday"
	}
	return strings.TrimPrefix(u.sayDay(t), "on ")
}

func guests(m Row) []ics.Person {
	out := []ics.Person{}
	_ = json.Unmarshal([]byte(m.S("people")), &out)
	return out
}

func lines(s string) []string {
	out := []string{}
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// mentions reports whether text contains one of the words, which are separated by commas.
func mentions(text, words string) bool {
	text = " " + strings.ToLower(text) + " "
	for _, w := range strings.Split(strings.ToLower(words), ",") {
		w = strings.TrimSpace(w)
		if w == "" {
			continue
		}
		for from := 0; ; {
			i := strings.Index(text[from:], w)
			if i < 0 {
				break
			}
			i += from
			if !letter(text[i-1]) && !letter(text[i+len(w)]) {
				return true
			}
			from = i + 1
		}
	}
	return false
}

func letter(b byte) bool {
	return b >= 0x80 || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}

func pickGuide(gs []Row, title string) Row {
	for _, g := range gs {
		if mentions(title, g.S("words")) {
			return g
		}
	}
	return nil
}
