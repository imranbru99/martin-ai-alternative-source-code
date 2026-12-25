package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/imranbru99/martin-ai-alternative-source-code/internal/agent"
	"github.com/imranbru99/martin-ai-alternative-source-code/internal/ics"
	"github.com/imranbru99/martin-ai-alternative-source-code/internal/platform"
)

const syncEvery = 15 * 60

// cleanAddress checks a calendar address. Calendar programs also write webcal://.
func cleanAddress(s string) (string, string, error) {
	s = strings.TrimSpace(s)
	if len(s) > 9 && strings.EqualFold(s[:9], "webcal://") {
		s = "https://" + s[9:]
	}
	p, err := url.Parse(s)
	if err != nil || (p.Scheme != "https" && p.Scheme != "http") || p.Hostname() == "" || p.User != nil || len(s) > 2000 {
		return "", "", platform.UserError("Enter the full calendar address. It starts with https:// or webcal://.")
	}
	return s, p.Hostname(), nil
}

// fetch reads a calendar address. Its errors can be shown: they never contain the
// address, because a calendar address works like a password.
func (s *service) fetch(x context.Context, address, etag string) (string, string, error) {
	rq, err := http.NewRequestWithContext(x, "GET", address, nil)
	if err != nil {
		return "", "", errors.New("the address is not valid")
	}
	rq.Header.Set("User-Agent", "Equerry/1.0")
	rq.Header.Set("Accept", "text/calendar, */*;q=0.5")
	if etag != "" {
		rq.Header.Set("If-None-Match", etag)
	}
	rs, err := agent.Client(s.a.Cfg.AllowPrivateNet, 25*time.Second).Do(rq)
	if err != nil {
		return "", "", plain(err, "the calendar server")
	}
	defer rs.Body.Close()
	switch {
	case rs.StatusCode == http.StatusNotModified && etag != "":
		return "", etag, nil
	case rs.StatusCode == 401 || rs.StatusCode == 403:
		return "", "", errors.New("the calendar server refused access: copy the secret address of the calendar again")
	case rs.StatusCode == 404 || rs.StatusCode == 410:
		return "", "", errors.New("the calendar server does not know this address any more")
	case rs.StatusCode != 200:
		return "", "", errors.New("the calendar server answered with status " + Row{"n": rs.StatusCode}.S("n"))
	}
	b, err := io.ReadAll(io.LimitReader(rs.Body, ics.MaxBytes+1))
	if err != nil {
		return "", "", errors.New("the calendar could not be read to the end")
	}
	if len(b) > ics.MaxBytes {
		return "", "", errors.New("the calendar is larger than 3 MB")
	}
	return string(b), platform.Trunc(200, rs.Header.Get("ETag")), nil
}

// plain describes a network problem without the address, which may hold a secret.
func plain(err error, who string) error {
	var ne net.Error
	var de *net.DNSError
	switch {
	case strings.Contains(err.Error(), "private and local addresses are blocked"):
		return errors.New("the address is private, and this server does not allow private addresses")
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout():
		return errors.New(who + " did not answer in time")
	case errors.As(err, &de):
		return errors.New(who + " was not found")
	}
	return errors.New(who + " could not be reached")
}

// syncDue reads one calendar that is due.
func (s *service) syncDue(x context.Context) {
	for x.Err() == nil {
		// a calendar is claimed for two minutes, so that no other loop takes it
		rs, err := s.a.DB.All("UPDATE calendars SET claim=?1+120 WHERE id=(SELECT c.id FROM calendars c JOIN members m ON m.user_id=c.user_id AND m.workspace_id=c.workspace_id JOIN users u ON u.id=c.user_id AND u.status='active' JOIN workspaces w ON w.id=c.workspace_id AND w.status='active' WHERE c.kind<>'own' AND c.claim<=?1 AND (c.next_at<=?1 OR (c.zone<>u.timezone AND c.raw<>'')) ORDER BY c.next_at LIMIT 1) RETURNING *", platform.Now())
		if err != nil {
			slog.Error("calendars", "err", err)
			return
		}
		if len(rs) == 0 {
			return
		}
		if err := s.sync(x, rs[0]); err != nil {
			slog.Error("calendar", "id", rs[0].I("id"), "err", err)
		}
	}
}

func (s *service) sync(x context.Context, c Row) error {
	defer func() { _, _ = s.a.DB.Exec("UPDATE calendars SET claim=0 WHERE id=?", c.I("id")) }()
	u, err := s.self(c.I("workspace_id"), c.I("user_id"), time.Now())
	if err != nil {
		return err
	}
	raw, etag := c.S("raw"), c.S("etag")
	moved := c.S("zone") != u.user.S("timezone") && raw != ""
	if c.S("kind") == "address" && !(moved && c.I("next_at") > platform.Now()) {
		data, tag, err := s.fetch(x, s.a.Open(c.S("address")), etag)
		if err != nil {
			// the last good state stays, and the next try comes later
			if _, e := s.a.DB.Exec("UPDATE calendars SET problem=?,next_at=? WHERE id=?", err.Error(), platform.Now()+syncEvery, c.I("id")); e != nil || !moved {
				return e
			}
			c["problem"] = err.Error()
		} else {
			c["problem"] = ""
			if data != "" && data != raw {
				raw, moved = data, true
			}
			etag = tag
		}
	}
	if !moved && c.S("problem") == "" && c.S("read_day") == u.now.Format("2006-01-02") {
		_, err := s.a.DB.Exec("UPDATE calendars SET problem='',synced_at=?,next_at=?,etag=? WHERE id=?", platform.Now(), platform.Now()+syncEvery, etag, c.I("id"))
		return err
	}
	return s.readCalendar(u, c, raw, etag)
}

// readCalendar replaces the dates of a calendar. Past dates outside the window stay as history.
func (s *service) readCalendar(u *self, c Row, raw, etag string) error {
	db, id := s.a.DB, c.I("id")
	from, to := dayOf(u.now).AddDate(0, 0, -120), dayOf(u.now).AddDate(0, 0, 400)
	res, err := ics.Read([]byte(raw), from, to, u.loc)
	if err != nil {
		_, e := db.Run("UPDATE calendars SET problem=?,next_at=?,zone=? WHERE id=?", err.Error(), platform.Now()+syncEvery, u.user.S("timezone"), id)
		return e
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	gen := time.Now().UnixMicro()
	put, err := tx.Prepare("INSERT INTO occasions(key,calendar_id,workspace_id,user_id,uid,start,stop,allday,free,title,place,about,url,people,gen) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(key) DO UPDATE SET start=excluded.start,stop=excluded.stop,allday=excluded.allday,free=excluded.free,title=excluded.title,place=excluded.place,about=excluded.about,url=excluded.url,people=excluded.people,gen=excluded.gen WHERE calendar_id=excluded.calendar_id")
	if err != nil {
		return err
	}
	defer put.Close()
	know, err := tx.Prepare("INSERT INTO people(workspace_id,user_id,name,email,created_at) SELECT ?1,?2,?3,?4,?5 WHERE (SELECT COUNT(*) FROM people WHERE user_id=?2 AND workspace_id=?1)<3000 ON CONFLICT(user_id,workspace_id,email) WHERE email<>'' DO UPDATE SET name=excluded.name WHERE name=email AND excluded.name<>email")
	if err != nil {
		return err
	}
	defer know.Close()
	met := map[string]bool{}
	for _, e := range res.Events {
		free, ps := e.Free, []ics.Person{}
		has := map[string]bool{}
		for _, p := range append([]ics.Person{e.Organizer}, e.People...) {
			if u.isMe(p.Email) {
				free = free || p.Status == "declined"
				continue
			}
			if (p.Email == "" && p.Name == "") || has[p.Email+p.Name] || (p.Email != "" && has[p.Email]) {
				continue
			}
			has[p.Email+p.Name], has[p.Email] = true, true
			if len(ps) < 60 {
				ps = append(ps, p)
			}
		}
		if len(ps) <= 25 { // larger meetings are audiences, not people one has to know
			for _, p := range ps {
				if p.Email == "" || met[p.Email] || p.Status == "declined" {
					continue
				}
				met[p.Email] = true
				if _, err := know.Exec(u.ws, u.uid, or(p.Name, p.Email), p.Email, platform.Now()); err != nil {
					return err
				}
			}
		}
		b, _ := json.Marshal(ps)
		key := platform.Hash(Row{"n": id}.S("n") + "|" + e.UID + "|" + e.Key)[:24]
		if _, err := put.Exec(key, id, u.ws, u.uid, e.UID, e.Start.Unix(), e.Stop.Unix(), e.AllDay, free, or(e.Title, "No title"), e.Place, platform.Trunc(2000, e.About), link(e.URL), string(b), gen); err != nil {
			return err
		}
	}
	if _, err := tx.Exec("DELETE FROM occasions WHERE calendar_id=? AND gen<>? AND stop>?", id, gen, from.Unix()); err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE calendars SET raw=?,etag=?,zone=?,read_day=?,synced_at=?,next_at=?,problem='',notes=? WHERE id=?", raw, etag, u.user.S("timezone"), u.now.Format("2006-01-02"), platform.Now(), platform.Now()+syncEvery, strings.Join(res.Notes, "\n"), id); err != nil {
		return err
	}
	return tx.Commit()
}

func or(a, b string) string {
	if strings.TrimSpace(a) == "" {
		return b
	}
	return a
}

// link keeps web addresses only.
func link(s string) string {
	if p, err := url.Parse(s); err == nil && (p.Scheme == "https" || p.Scheme == "http") && p.Host != "" {
		return s
	}
	return ""
}

func (s *service) addCalendar(u *self, r Row) (int64, error) {
	if s.a.DB.Int("SELECT COUNT(*) FROM calendars WHERE user_id=? AND workspace_id=?", u.uid, u.ws) >= 20 {
		return 0, platform.UserError("You can connect up to 20 calendars.")
	}
	r["workspace_id"], r["user_id"], r["created_at"] = u.ws, u.uid, platform.Now()
	return s.a.DB.Insert("calendars", r)
}

// addOwn writes an appointment into the calendar that belongs to this app.
func (s *service) addOwn(u *self, title, place string, start, stop time.Time, with []ics.Person) (string, error) {
	c, err := s.a.DB.One("SELECT id FROM calendars WHERE user_id=? AND workspace_id=? AND kind='own'", u.uid, u.ws)
	if err != nil {
		return "", err
	}
	id := c.I("id")
	if c == nil {
		if id, err = s.addCalendar(u, Row{"name": "Added here", "kind": "own"}); err != nil {
			return "", err
		}
	}
	key := platform.Token(12)
	b, _ := json.Marshal(with)
	_, err = s.a.DB.Exec("INSERT INTO occasions(key,calendar_id,workspace_id,user_id,uid,start,stop,title,place,people) VALUES(?,?,?,?,?,?,?,?,?,?)", key, id, u.ws, u.uid, key, start.Unix(), stop.Unix(), platform.Trunc(200, title), platform.Trunc(200, place), string(b))
	return key, err
}
