package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/imranbru99/martin-ai-alternative-source-code/internal/platform"
	"github.com/imranbru99/martin-ai-alternative-source-code/web"
)

const botToken = "123456789:AAsecretsecretsecretsecretsecret_x"

// start opens the app on a folder. Background work runs only when the test calls it.
func start(t *testing.T, dir string, change func(*platform.Config)) *service {
	t.Helper()
	cfg := platform.Config{DataDir: dir, BaseURL: "https://equerry.example", Secret: "test-secret", AllowPrivateNet: true}
	if change != nil {
		change(&cfg)
	}
	a, err := platform.New(cfg, Brand, web.FS)
	if err != nil {
		t.Fatal(err)
	}
	stopped, stop := context.WithCancel(context.Background())
	stop() // no loops
	if err := Setup(stopped, a); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.DB.Close() })
	return newService(a)
}

func member(t *testing.T, s *service, name string, ws int64) (int64, int64) {
	t.Helper()
	id, err := s.a.CreateUser(name+" Test", strings.ToLower(name)+"@example.com", "long-password-1", "user")
	if err != nil {
		t.Fatal(err)
	}
	if ws == 0 {
		if ws, err = s.a.CreateWorkspace("W", id); err != nil {
			t.Fatal(err)
		}
	} else if err := s.a.AddMember(ws, id, "manager"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.a.DB.Run("UPDATE users SET timezone='Europe/Berlin' WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	return ws, id
}

func (s *service) must(t *testing.T, ws, uid int64, now time.Time) *self {
	t.Helper()
	u, err := s.self(ws, uid, now)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (s *service) calendar(t *testing.T, u *self, lines ...string) int64 {
	t.Helper()
	raw := "BEGIN:VCALENDAR\n" + strings.Join(lines, "\n") + "\nEND:VCALENDAR"
	r := Row{"name": "Test", "kind": "file", "raw": raw}
	id, err := s.addCalendar(u, r)
	if err != nil {
		t.Fatal(err)
	}
	r["id"] = id
	if err := s.readCalendar(u, r, raw, ""); err != nil {
		t.Fatal(err)
	}
	return id
}

func meetingLines(uid, title, place, from, to string, who ...string) string {
	s := "BEGIN:VEVENT\nUID:" + uid + "\nSUMMARY:" + title + "\nLOCATION:" + place + "\nDTSTART:" + from + "\nDTEND:" + to
	for _, w := range who {
		s += "\nATTENDEE;CN=" + w
	}
	return s + "\nEND:VEVENT"
}

func (s *service) count(q string, args ...any) int64 {
	return s.a.DB.Int("SELECT COUNT(*) FROM "+q, args...)
}

func TestRemindersOnceAlsoAfterRestart(t *testing.T) {
	dir := t.TempDir()
	s := start(t, dir, nil)
	ws, uid := member(t, s, "Olivia", 0)
	now := berlin("2026-03-28 08:00") // the clocks change in the following night
	u := s.must(t, ws, uid, now)
	if _, err := s.a.DB.Run("UPDATE prefs SET brief_days='never',lead=0 WHERE user_id=?", uid); err != nil {
		t.Fatal(err)
	}
	if _, err := s.addReminder(u, "call Ada", now.Add(time.Hour), "once"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.addReminder(u, "water the plants", now.Add(time.Hour), "daily"); err != nil {
		t.Fatal(err)
	}
	s.tick(now.Add(59 * time.Minute))
	if n := s.count("notifications WHERE user_id=?", uid); n != 0 {
		t.Fatal("too early", n)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { s.tick(now.Add(61 * time.Minute)) })
	}
	wg.Wait()
	if n := s.count("notifications WHERE user_id=?", uid); n != 2 {
		t.Fatal("eight checks at the same time gave", n)
	}
	// a restart, and a reminder whose state was not saved although it was delivered
	if _, err := s.a.DB.Run("UPDATE reminders SET status='waiting' WHERE again='once'"); err != nil {
		t.Fatal(err)
	}
	_ = s.a.DB.Close()
	s = start(t, dir, nil)
	s.tick(now.Add(2 * time.Hour))
	if n := s.count("notifications WHERE user_id=?", uid); n != 2 {
		t.Error("sent again after a restart", n)
	}
	r, _ := s.a.DB.One("SELECT * FROM reminders WHERE again='daily'")
	if got := time.Unix(r.I("at"), 0).In(now.Location()).Format("2006-01-02 15:04"); got != "2026-03-29 09:00" {
		t.Error("the clock time moved", got)
	}
	// three days without a server give one message, not three
	s.tick(berlin("2026-04-01 12:00"))
	if n := s.count("notifications WHERE user_id=? AND title LIKE '%plants%'", uid); n != 2 {
		t.Error("after a pause", n)
	}
	r, _ = s.a.DB.One("SELECT * FROM reminders WHERE again='daily'")
	if got := time.Unix(r.I("at"), 0).In(now.Location()).Format("2006-01-02 15:04"); got != "2026-04-02 09:00" {
		t.Error("next", got)
	}
}

func TestDailyAndMeetingBriefs(t *testing.T) {
	s := start(t, t.TempDir(), nil)
	ws, uid := member(t, s, "Olivia", 0)
	day := berlin("2026-03-25 07:00")
	u := s.must(t, ws, uid, day)
	s.calendar(t, u, meetingLines("a", "Plan", "", "20260325T100000", "20260325T110000", "Ada Hall:mailto:ada@example.com", "Me:mailto:olivia@example.com"), meetingLines("b", "Interview", "", "20260325T150000", "20260325T160000"))
	s.tick(day)
	if n := s.count("notifications"); n != 0 {
		t.Fatal("early", n)
	}
	for _, m := range []int{31, 32, 60, 120} {
		s.tick(day.Add(time.Duration(m) * time.Minute))
	}
	if n := s.count("notifications WHERE title LIKE 'Your brief%'"); n != 1 {
		t.Fatal("daily brief", n)
	}
	s.tick(berlin("2026-03-25 09:44"))
	if n := s.count("notifications WHERE title LIKE '%Plan'"); n != 0 {
		t.Fatal("meeting brief too early")
	}
	s.tick(berlin("2026-03-25 09:46"))
	s.tick(berlin("2026-03-25 09:50"))
	if n := s.count("notifications WHERE title='10:00 Plan'"); n != 1 {
		t.Fatal("meeting brief", n)
	}
	// a guide can ask for an earlier brief
	if _, err := s.a.DB.Run("UPDATE guides SET lead=120 WHERE name='Interview'"); err != nil {
		t.Fatal(err)
	}
	s.tick(berlin("2026-03-25 13:05"))
	if n := s.count("notifications WHERE title='15:00 Interview'"); n != 1 {
		t.Error("lead of the guide", n)
	}
	// reading the calendar again keeps the meeting, so the brief does not come twice
	c, _ := s.a.DB.One("SELECT * FROM calendars")
	if err := s.readCalendar(s.must(t, ws, uid, berlin("2026-03-25 09:51")), c, c.S("raw"), ""); err != nil {
		t.Fatal(err)
	}
	s.tick(berlin("2026-03-25 09:52"))
	if n := s.count("notifications WHERE title='10:00 Plan'"); n != 1 {
		t.Error("twice", n)
	}
	// late in the day the morning brief is no longer useful
	s.tick(berlin("2026-03-26 15:00"))
	if n := s.count("notifications WHERE title LIKE 'Your brief%'"); n != 1 {
		t.Error("late brief", n)
	}
	// former members get nothing
	if _, err := s.a.DB.Run("DELETE FROM members WHERE user_id=?", uid); err != nil {
		t.Fatal(err)
	}
	s.tick(berlin("2026-03-27 07:31"))
	if n := s.count("notifications WHERE title LIKE 'Your brief%'"); n != 1 {
		t.Error("former member", n)
	}
}

func TestFlags(t *testing.T) {
	s := start(t, t.TempDir(), nil)
	ws, uid := member(t, s, "Olivia", 0)
	u := s.must(t, ws, uid, berlin("2026-03-25 07:00"))
	if _, err := s.a.DB.Insert("places", Row{"workspace_id": ws, "created_by": uid, "created_at": 1, "name": "Harbour", "words": "quay 7", "minutes": 25}); err != nil {
		t.Fatal(err)
	}
	s.calendar(t, u,
		meetingLines("a", "One", "", "20260325T090000", "20260325T103000"),
		meetingLines("b", "Two", "Quay 7, gate", "20260325T104500", "20260325T120000"),
		meetingLines("c", "Three", "Zoom call", "20260325T113000", "20260325T123000"),
		meetingLines("d", "Long", "", "20260325T140000", "20260325T180000"),
		meetingLines("e", "Inside", "", "20260325T150000", "20260325T153000"),
		meetingLines("f", "Four", "", "20260325T180500", "20260325T190000"),
		strings.Replace(meetingLines("g", "Not busy", "", "20260325T090000", "20260325T100000"), "\nEND:", "\nTRANSP:TRANSPARENT\nEND:", 1),
		meetingLines("h", "Declined", "", "20260325T090000", "20260325T100000", "Me;PARTSTAT=DECLINED:mailto:olivia@example.com"))
	d, err := s.day(u, u.now)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, f := range d.Flags {
		got = append(got, f.Kind+": "+f.Text)
	}
	want := []string{
		"way: The way to “Harbour” takes 25 minutes, but only 15 minutes are free after “One”.",
		"clash: “Two” and “Three” overlap by 30 minutes.",
		"clash: “Long” and “Inside” overlap by 30 minutes.",
		"pause: No break of 10 minutes between 14:00 and 19:00.",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s", strings.Join(got, "\n"))
	}
	if len(d.Free) != 2 || d.Meets[1].Leave != "10:20" || d.Meets[1].Width != 50 || d.Meets[0].Width != 100 {
		t.Errorf("%d %+v", len(d.Free), d.Meets[1])
	}
	f, _ := s.slots(u, u.now)
	if strings.Join(f, ", ") != "12:30 to 14:00" {
		t.Error("free time", f)
	}
}

func TestHistoryAndZoneChange(t *testing.T) {
	s := start(t, t.TempDir(), nil)
	ws, uid := member(t, s, "Olivia", 0)
	u := s.must(t, ws, uid, time.Now())
	d := u.now.AddDate(0, 0, 1).Format("20060102")
	id := s.calendar(t, u, meetingLines("a", "Floating", "", d+"T100000", d+"T110000"), meetingLines("b", "Fixed", "", d+"T100000Z", d+"T110000Z"))
	before, _ := s.a.DB.One("SELECT start,key FROM occasions WHERE uid='a'")
	if _, err := s.a.DB.Run("UPDATE users SET timezone='Asia/Dhaka' WHERE id=?", uid); err != nil {
		t.Fatal(err)
	}
	s.syncDue(context.Background())
	after, _ := s.a.DB.One("SELECT start,key FROM occasions WHERE uid='a'")
	if before.I("start") == after.I("start") {
		t.Error("a time without a zone has to follow the person")
	}
	c, _ := s.a.DB.One("SELECT * FROM calendars WHERE id=?", id)
	if c.S("zone") != "Asia/Dhaka" || c.I("claim") != 0 || s.count("occasions") != 2 {
		t.Error(c.S("zone"), c.I("claim"), s.count("occasions"))
	}
	// a file that breaks later keeps the last good state
	if err := s.readCalendar(u, c, "<html>login</html>", ""); err != nil {
		t.Fatal(err)
	}
	if s.count("occasions") != 2 || s.count("calendars WHERE problem<>'' AND raw LIKE 'BEGIN%'") != 1 {
		t.Error("the last good state was lost")
	}
}

func TestCalendarAddresses(t *testing.T) {
	var log strings.Builder
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(old)
	hits, mode := atomic.Int64{}, atomic.Value{}
	mode.Store("ok")
	body := "BEGIN:VCALENDAR\nX-WR-CALNAME:Far\n" + meetingLines("a", "Remote", "", time.Now().UTC().Add(48*time.Hour).Format("20060102T150405Z"), time.Now().UTC().Add(49*time.Hour).Format("20060102T150405Z")) + "\nEND:VCALENDAR"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch mode.Load() {
		case "ok":
			w.Header().Set("ETag", `"v1"`)
			if r.Header.Get("If-None-Match") == `"v1"` {
				w.WriteHeader(304)
				return
			}
			_, _ = io.WriteString(w, body)
		case "secret":
			http.Error(w, "no access for hush-hush", 500)
		case "big":
			_, _ = io.WriteString(w, body+strings.Repeat("x", 4<<20))
		case "away":
			http.Redirect(w, r, "http://127.0.0.1:1/hush-hush", 302)
		}
	}))
	defer srv.Close()
	x := context.Background()
	address := srv.URL + "/hush-hush/basic.ics"

	closed := start(t, t.TempDir(), func(c *platform.Config) { c.AllowPrivateNet = false })
	for _, a := range []string{address, strings.Replace(address, "127.0.0.1", "localhost", 1), "http://[::1]:80/hush-hush", "http://169.254.169.254/hush-hush", "http://10.0.0.1/hush-hush", "http://0.0.0.0/hush-hush"} {
		if _, _, err := closed.fetch(x, a, ""); err == nil || !strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "hush") {
			t.Errorf("%s: %v", a, err)
		}
	}
	if hits.Load() != 0 {
		t.Fatal("a private address was reached")
	}
	for in, want := range map[string]string{"webcal://cal.example/a.ics": "https://cal.example/a.ics", "WEBCAL://cal.example/a": "https://cal.example/a", "file:///etc/passwd": "", "ftp://cal.example": "", "https://user:pw@cal.example/": "", "cal.example/a.ics": "", "https://": ""} {
		if got, _, err := cleanAddress(in); got != want || (err == nil) != (want != "") {
			t.Errorf("%s: %q %v", in, got, err)
		}
	}

	s := start(t, t.TempDir(), nil)
	ws, uid := member(t, s, "Olivia", 0)
	u := s.must(t, ws, uid, time.Now())
	id, err := s.addCalendar(u, Row{"name": "Far", "kind": "address", "address": s.a.Seal(address), "host": "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	s.syncDue(x)
	s.syncDue(x)
	if hits.Load() != 1 || s.count("occasions WHERE title='Remote'") != 1 {
		t.Fatal("first read", hits.Load())
	}
	again := func(m string) Row {
		mode.Store(m)
		if _, err := s.a.DB.Run("UPDATE calendars SET next_at=0 WHERE id=?", id); err != nil {
			t.Fatal(err)
		}
		s.syncDue(x)
		c, _ := s.a.DB.One("SELECT * FROM calendars WHERE id=?", id)
		return c
	}
	if c := again("ok"); c.S("problem") != "" || hits.Load() != 2 {
		t.Error("not modified", c.S("problem"))
	}
	for _, m := range []string{"secret", "big", "away"} {
		c := again(m)
		if c.S("problem") == "" || strings.Contains(c.S("problem"), "hush") || strings.Contains(c.S("problem"), srv.URL) || s.count("occasions WHERE title='Remote'") != 1 {
			t.Error(m, c.S("problem"))
		}
	}
	if c := again("ok"); c.S("problem") != "" {
		t.Error("recovered", c.S("problem"))
	}
	if strings.Contains(log.String(), "hush") {
		t.Error("the address is in the log", log.String())
	}
	raw, _ := s.a.DB.One("SELECT address FROM calendars WHERE id=?", id)
	if strings.Contains(raw.S("address"), "hush") {
		t.Error("the address is stored in the clear")
	}
}

func TestOutboxTriesAndRestart(t *testing.T) {
	var log strings.Builder
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(old)
	var mu sync.Mutex
	texts, status := []string{}, 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m struct{ Text string }
		_ = json.NewDecoder(r.Body).Decode(&m)
		mu.Lock()
		defer mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/sendMessage") && status == 200 {
			texts = append(texts, m.Text)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"ok":true,"result":{"username":"olivia_bot"},"description":"`+botToken+`"}`)
	}))
	defer srv.Close()
	t.Setenv("TELEGRAM_API", srv.URL)
	dir := t.TempDir()
	s := start(t, dir, nil)
	ws, uid := member(t, s, "Olivia", 0)
	u := s.must(t, ws, uid, time.Now())
	x := context.Background()
	if err := s.connectBot(x, u, "nonsense"); err == nil {
		t.Error("token format")
	}
	if err := s.connectBot(x, u, botToken); err != nil {
		t.Fatal(err)
	}
	if _, err := s.a.DB.Run("UPDATE prefs SET tg_chat=77 WHERE user_id=?", uid); err != nil {
		t.Fatal(err)
	}
	say := func(v string) {
		if err := s.answerChat(ws, uid, v); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 20 {
		say(fmt.Sprint("m", i))
	}
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() { s.sendDue(x) })
	}
	wg.Wait()
	if len(texts) != 20 || s.count("outbox WHERE status='sent' AND text=''") != 20 {
		t.Fatal("twenty messages gave", len(texts))
	}
	// busy: tried again later. refused: given up.
	mu.Lock()
	status = 503
	mu.Unlock()
	say("later")
	s.sendDue(x)
	if s.count("outbox WHERE status='waiting' AND next_at>? AND problem<>''", platform.Now()) != 1 {
		t.Error("retry")
	}
	mu.Lock()
	status = 200
	mu.Unlock()
	if _, err := s.a.DB.Run("UPDATE outbox SET next_at=0"); err != nil {
		t.Fatal(err)
	}
	s.sendDue(x)
	if texts[len(texts)-1] != "later" {
		t.Error("second try", texts)
	}
	mu.Lock()
	status = 403
	mu.Unlock()
	say("blocked")
	s.sendDue(x)
	if s.count("outbox WHERE status='failed' AND problem LIKE '%blocked%' AND text=''") != 1 {
		t.Error("refused")
	}
	// the server stops in the middle of sending: not sent a second time
	mu.Lock()
	status = 200
	mu.Unlock()
	say("in between")
	if _, err := s.a.DB.Run("UPDATE outbox SET status='sending' WHERE status='waiting'"); err != nil {
		t.Fatal(err)
	}
	_ = s.a.DB.Close()
	s = start(t, dir, nil)
	n := len(texts)
	s.sendDue(x)
	if len(texts) != n || s.count("outbox WHERE status='unknown'") != 1 {
		t.Error("sent twice after a restart")
	}
	// neither the log nor an error may contain the token
	srv.Close()
	err := s.bot(x, botToken, "getMe", Row{}, nil)
	if err == nil || strings.Contains(err.Error(), "secretsecret") || strings.Contains(log.String(), "secretsecret") {
		t.Error("token", err, log.String())
	}
	if p, _ := s.a.DB.One("SELECT tg_token FROM prefs WHERE user_id=?", uid); strings.Contains(p.S("tg_token"), "secretsecret") {
		t.Error("the token is stored in the clear")
	}
	if got := short(strings.Repeat("😀", 5000)); len([]rune(got)) > 2010 {
		t.Error("length", len([]rune(got)))
	}
}

func TestTelegramNeedsHTTPS(t *testing.T) {
	_ = os.Unsetenv("TELEGRAM_API")
	s := start(t, t.TempDir(), func(c *platform.Config) { c.BaseURL = "http://localhost:8080" })
	ws, uid := member(t, s, "Olivia", 0)
	if err := s.connectBot(context.Background(), s.must(t, ws, uid, time.Now()), botToken); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Error(err)
	}
}

// mailServer is a small stand-in that records messages.
func mailServer(t *testing.T, refuse *atomic.Bool) (string, string, func() []string) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	var mu sync.Mutex
	got := []string{}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_, _ = io.WriteString(c, "220 test\r\n")
				buf, all, data := make([]byte, 65536), "", false
				for {
					n, err := c.Read(buf)
					if err != nil {
						return
					}
					in := string(buf[:n])
					switch {
					case data:
						if all += in; strings.HasSuffix(all, "\r\n.\r\n") {
							mu.Lock()
							got = append(got, all)
							mu.Unlock()
							all, data = "", false
							_, _ = io.WriteString(c, "250 ok\r\n")
						}
					case strings.HasPrefix(in, "RCPT") && refuse.Load():
						_, _ = io.WriteString(c, "550 no\r\n")
					case strings.HasPrefix(in, "DATA"):
						data = true
						_, _ = io.WriteString(c, "354 go\r\n")
					case strings.HasPrefix(in, "QUIT"):
						_, _ = io.WriteString(c, "221 bye\r\n")
						return
					default:
						_, _ = io.WriteString(c, "250 ok\r\n")
					}
				}
			}()
		}
	}()
	h, p, _ := net.SplitHostPort(l.Addr().String())
	return h, p, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string{}, got...) }
}

func TestReplyNeedsAYesAndGoesOnce(t *testing.T) {
	refuse := &atomic.Bool{}
	host, port, got := mailServer(t, refuse)
	s := start(t, t.TempDir(), func(c *platform.Config) { c.SMTPHost, c.SMTPPort, c.MailFrom = host, port, "app@equerry.example" })
	ws, uid := member(t, s, "Olivia", 0)
	u := s.must(t, ws, uid, time.Now())
	id, _, err := s.addPaper(u, paper{Kind: "message", From: "Zoë <zoe@example.com>", Title: "Straße\r\nBcc: evil@example.com", Text: "Could you please send the plan by Friday?"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.hear(context.Background(), u, "draft a reply to Zoë: The plan is nearly ready.", "web")
	if err != nil || !strings.Contains(a.Text, "The plan is nearly ready.") || !strings.Contains(a.Text, "I will send the plan by Friday") {
		t.Fatal(a.Text, err)
	}
	s.sendDue(context.Background())
	if len(got()) != 0 {
		t.Fatal("a draft was sent without a yes")
	}
	d, _ := s.a.DB.One("SELECT * FROM drafts WHERE paper_id=?", id)
	refuse.Store(true)
	if err := s.sendDraft(u, d.I("id")); err == nil || s.count("drafts WHERE status='draft'") != 1 {
		t.Error("refused by the mail server", err)
	}
	refuse.Store(false)
	var wg sync.WaitGroup
	good := atomic.Int64{}
	for range 6 {
		wg.Go(func() {
			if s.sendDraft(u, d.I("id")) == nil {
				good.Add(1)
			}
		})
	}
	wg.Wait()
	ms := got()
	if len(ms) != 1 || good.Load() != 1 {
		t.Fatal("six clicks sent", len(ms))
	}
	head, _, _ := strings.Cut(ms[0], "\r\n\r\n")
	if !strings.Contains(head, "Reply-To: olivia@example.com") || !strings.Contains(head, "=?utf-8?q?") || strings.Contains(head, "\nBcc:") {
		t.Error(head)
	}
	if e, _ := s.a.DB.One("SELECT * FROM emails ORDER BY id DESC"); strings.Contains(e.S("subject")+e.S("body"), "plan") {
		t.Error("administrators can read the reply", e)
	}
}

func TestSentences(t *testing.T) {
	s := start(t, t.TempDir(), nil)
	ws, uid := member(t, s, "Olivia", 0)
	now := berlin("2026-03-25 10:20")
	u := s.must(t, ws, uid, now)
	s.calendar(t, u, meetingLines("a", "Roof talk", "Quay 7", "20260325T140000", "20260325T150000", "Ada Hall:mailto:ada@example.com"), meetingLines("b", "Dentist", "", "20260327T090000", "20260327T100000"))
	for _, c := range [][2]string{
		{"What's next?", "Roof talk, today at 14:00"},
		{"what's on Friday", "09:00 to 10:00  Dentist"},
		{"today", "Roof talk, Quay 7"},
		{"Brief me for the roof talk", "Who comes:\n- Ada Hall"},
		{"when am I free on Friday?", "Free on Friday: 10:00 to 17:00."},
		{"Am I free today at 14:30", "No. “Roof talk” is from 14:00 to 15:00."},
		{"Am I free tomorrow at 14:30", "Yes, I see nothing tomorrow at 14:30."},
		{"remind me to call Ada tomorrow at 3pm", "I will remind you tomorrow at 15:00: Call Ada"},
		{"remind me every weekday at 9 am to check the post", "I will remind you tomorrow at 09:00 and then every weekday: Check the post"},
		{"remind me every Monday to plan the week", "I will remind you on Monday at 09:00 and then every week: Plan the week"},
		{"remind me to breathe", "When?"},
		{"I promised Ada to send the plan by Friday", "You owe Ada Hall: Send the plan, due Friday."},
		{"Ada promised to pay the invoice by 1 April", "Ada Hall owes you: Pay the invoice"},
		{"what is open with Ada", "You promised:\n- Send the plan (for Ada Hall), Friday\nOthers promised you:\n- Ada Hall: Pay the invoice"},
		{"done: send the plan", "Done: Send the plan."},
		{"done: fly to the moon", "no open promise like that"},
		{"who is Ada?", "Still open:\n- Ada Hall: Pay the invoice"},
		{"meet Ada tomorrow at 14:00 for 45 minutes", "Added: Meeting with Ada tomorrow at 14:00, 45 minutes."},
		{"add lunch today at 14:15", "Take care: “Roof talk” and “Lunch” overlap by 45 minutes."},
		{"note: Ada prefers the blue door", "I found no promise in it"},
		{"note: I will bring the keys on Monday.\nSecond line", "- You: Bring the keys, by Monday, 30 March"},
		{"draft a reply to Ada", "no message from Ada Hall"},
		{"help", "remind me to call Ada"},
		{"Why is the sky blue", "I did not understand that."},
	} {
		a, err := s.hear(context.Background(), u, c[0], "web")
		if err != nil || !strings.Contains(a.Text, c[1]) {
			t.Errorf("%q gave %q %v", c[0], a.Text, err)
		}
	}
	if s.count("promises WHERE status='found' AND text='Bring the keys'") != 1 || s.count("papers WHERE text LIKE '%Second line'") != 1 {
		t.Error("a found promise has to wait")
	}
}

func TestPeopleKeepTheirOwnRecords(t *testing.T) {
	s := start(t, t.TempDir(), nil)
	ws, one := member(t, s, "Olivia", 0)
	_, two := member(t, s, "Mahin", ws)
	a, b := s.must(t, ws, one, time.Now()), s.must(t, ws, two, time.Now())
	if _, _, err := s.addPaper(a, paper{Kind: "message", From: "Ada Hall <ada@example.com>", Text: "I will send the zebra by Friday."}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"what is open with Ada", "who is Ada", "promises", "draft a reply to Ada"} {
		r, err := s.hear(context.Background(), b, q, "web")
		if err != nil || strings.Contains(r.Text, "zebra") || strings.Contains(r.Text, "Hall") {
			t.Error(q, r.Text, err)
		}
	}
	for _, table := range []string{"papers", "promises", "people"} {
		if _, err := s.own(b, table, 1); err != platform.ErrNotFound {
			t.Error(table, err)
		}
		if _, err := s.own(a, table, 1); err != nil {
			t.Error(table, err)
		}
	}
	if rs, err := s.papers(b, "zebra", 9); err != nil || len(rs) != 0 {
		t.Error("search", rs, err)
	}
}
