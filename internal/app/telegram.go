package app

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/imranbru99/martin-ai-alternative-source-code/internal/agent"
	"github.com/imranbru99/martin-ai-alternative-source-code/internal/platform"
)

var tokenRe = regexp.MustCompile(`^\d{5,20}:[A-Za-z0-9_-]{30,64}$`)

// sendError tells whether a message can be tried again without arriving twice.
type sendError struct {
	text  string
	again bool
}

func (e *sendError) Error() string { return e.text }

// bot calls the Telegram service. The address contains the token of the bot, so
// errors never repeat it and the original error is not logged.
func (s *service) bot(x context.Context, token, method string, in Row, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	rq, err := http.NewRequestWithContext(x, "POST", s.telegram+"/bot"+token+"/"+method, bytes.NewReader(b))
	if err != nil {
		return &sendError{"the Telegram address of this server is not valid", false}
	}
	rq.Header.Set("Content-Type", "application/json")
	custom := s.telegram != telegramHome // set by whoever runs the server
	rs, err := agent.Client(custom || s.a.Cfg.AllowPrivateNet, 20*time.Second).Do(rq)
	if err != nil {
		var oe *net.OpError
		return &sendError{plain(err, "Telegram").Error(), errors.As(err, &oe) && oe.Op == "dial"}
	}
	defer rs.Body.Close()
	switch {
	case rs.StatusCode == 401 || rs.StatusCode == 404:
		return &sendError{"Telegram does not accept this token", false}
	case rs.StatusCode == 403:
		return &sendError{"the bot was blocked in Telegram", false}
	case rs.StatusCode == 429 || rs.StatusCode >= 500:
		return &sendError{fmt.Sprintf("Telegram answered with status %d", rs.StatusCode), true}
	case rs.StatusCode != 200:
		return &sendError{fmt.Sprintf("Telegram refused the request with status %d", rs.StatusCode), false}
	}
	a := struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}{}
	if json.NewDecoder(io.LimitReader(rs.Body, 1<<20)).Decode(&a) != nil || !a.OK {
		return &sendError{"Telegram gave an answer that could not be read", false}
	}
	if out != nil && json.Unmarshal(a.Result, out) != nil {
		return &sendError{"Telegram gave an answer that could not be read", false}
	}
	return nil
}

const telegramHome = "https://api.telegram.org"

func (s *service) connectBot(x context.Context, u *self, token string) error {
	token = strings.TrimSpace(token)
	if !tokenRe.MatchString(token) {
		return platform.UserError("This does not look like a bot token. BotFather shows it when you create a bot.")
	}
	if !strings.HasPrefix(s.a.Cfg.BaseURL, "https://") && s.telegram == telegramHome {
		return platform.UserError("Telegram delivers messages to HTTPS addresses only. Set BASE_URL to the public https:// address of this server first.")
	}
	var bot struct {
		Username string `json:"username"`
	}
	if err := s.bot(x, token, "getMe", Row{}, &bot); err != nil {
		return platform.UserError("The bot was not connected: " + err.Error() + ".")
	}
	hook, secret := platform.Token(16), platform.Token(24)
	if _, err := s.a.DB.Run("UPDATE prefs SET tg_token=?,tg_hook=?,tg_secret=?,tg_code=?,tg_chat=0,tg_name=? WHERE workspace_id=? AND user_id=?", s.a.Seal(token), hook, platform.Hash(secret), platform.Token(12), platform.Trunc(64, bot.Username), u.ws, u.uid); err != nil {
		return err
	}
	if err := s.bot(x, token, "setWebhook", Row{"url": s.a.Cfg.BaseURL + "/webhooks/telegram/" + hook, "secret_token": secret, "allowed_updates": []string{"message"}, "drop_pending_updates": true}, nil); err != nil {
		if e := s.dropBot(x, u, false); e != nil {
			return e
		}
		return platform.UserError("The bot was not connected: " + err.Error() + ".")
	}
	return nil
}

func (s *service) dropBot(x context.Context, u *self, tell bool) error {
	if t := s.a.Open(u.pref.S("tg_token")); tell && t != "" {
		_ = s.bot(x, t, "deleteWebhook", Row{"drop_pending_updates": true}, nil) // the link ends here in any case
	}
	if _, err := s.a.DB.Run("UPDATE prefs SET tg_token='',tg_hook='',tg_secret='',tg_code='',tg_chat=0,tg_name='' WHERE workspace_id=? AND user_id=?", u.ws, u.uid); err != nil {
		return err
	}
	_, err := s.a.DB.Run("DELETE FROM outbox WHERE way='telegram' AND workspace_id=? AND user_id=?", u.ws, u.uid)
	return err
}

type update struct {
	ID      int64 `json:"update_id"`
	Message *struct {
		Text    string `json:"text"`
		Caption string `json:"caption"`
		Chat    struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
		} `json:"chat"`
		Forward *struct {
			Type   string `json:"type"`
			Name   string `json:"sender_user_name"`
			Sender *struct {
				First string `json:"first_name"`
				Last  string `json:"last_name"`
			} `json:"sender_user"`
		} `json:"forward_origin"`
	} `json:"message"`
}

// hook receives messages from Telegram. Only calls with the secret of this bot
// count, and only messages from the one linked chat are read.
func (s *service) hook(w http.ResponseWriter, r *http.Request) {
	p, err := s.a.DB.One("SELECT * FROM prefs WHERE tg_hook=? AND tg_hook<>''", r.PathValue("id"))
	if err != nil {
		http.Error(w, "try again", 500)
		return
	}
	given := platform.Hash(r.Header.Get("X-Telegram-Bot-Api-Secret-Token"))
	if p == nil || subtle.ConstantTimeCompare([]byte(given), []byte(p.S("tg_secret"))) != 1 {
		http.Error(w, "not found", 404)
		return
	}
	var up update
	if json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&up) != nil || up.Message == nil || up.ID == 0 || up.Message.Chat.Type != "private" {
		w.WriteHeader(200)
		return
	}
	ws, uid, chat, text := p.I("workspace_id"), p.I("user_id"), up.Message.Chat.ID, strings.TrimSpace(up.Message.Text+up.Message.Caption)
	linked := p.I("tg_chat")
	if code, ok := strings.CutPrefix(text, "/start "); ok && linked == 0 {
		if s.a.Allow("link:"+p.S("tg_hook"), 10, 10*time.Minute) && p.S("tg_code") != "" && subtle.ConstantTimeCompare([]byte(strings.TrimSpace(code)), []byte(p.S("tg_code"))) == 1 {
			if n, err := s.a.DB.Changed("UPDATE prefs SET tg_chat=?,tg_code='' WHERE workspace_id=? AND user_id=? AND tg_chat=0 AND tg_code=?", chat, ws, uid, p.S("tg_code")); err == nil && n == 1 {
				_ = s.answerChat(ws, uid, "Hello. This chat is linked now. Ask me what is on today, or forward me a message. Write “help” to see what I understand.")
			}
		}
		w.WriteHeader(200)
		return
	}
	if linked == 0 || chat != linked {
		w.WriteHeader(200)
		return
	}
	// Telegram repeats a message until it gets an answer, so each one is taken once
	n, err := s.a.DB.Changed("INSERT INTO delivered(workspace_id,user_id,key,created_at) VALUES(?,?,?,?) ON CONFLICT DO NOTHING", ws, uid, fmt.Sprintf("telegram:%s:%d", p.S("tg_hook"), up.ID), platform.Now())
	if err != nil {
		http.Error(w, "try again", 500)
		return
	}
	w.WriteHeader(200)
	if n == 0 {
		return
	}
	go func() {
		x, stop := context.WithTimeout(context.Background(), 2*time.Minute)
		defer stop()
		defer func() {
			if e := recover(); e != nil {
				slog.Error("telegram message", "panic", e)
			}
		}()
		if out := s.fromChat(x, ws, uid, text, up); out != "" {
			if err := s.answerChat(ws, uid, out); err != nil {
				slog.Error("telegram answer", "err", err)
			}
		}
	}()
}

func (s *service) fromChat(x context.Context, ws, uid int64, text string, up update) string {
	u, err := s.self(ws, uid, time.Now())
	if err != nil {
		return "" // no longer a member
	}
	if text == "" {
		return "I can read text only. Voice messages, pictures and files are not read."
	}
	if !s.a.Allow(fmt.Sprintf("chat:%d", uid), 30, time.Minute) {
		return "That was a lot at once. Please wait a minute."
	}
	if f := up.Message.Forward; f != nil {
		from := f.Name
		if f.Sender != nil {
			from = strings.TrimSpace(f.Sender.First + " " + f.Sender.Last)
		}
		if err := s.a.Spend(ws, "requests", 1); err != nil {
			return err.Error()
		}
		_, fs, err := s.addPaper(u, paper{Kind: "message", Text: text, From: from, Via: "telegram"})
		if err != nil {
			return said(err)
		}
		return keptText(fs)
	}
	a, err := s.hear(x, u, text, "telegram")
	if err != nil {
		return said(err)
	}
	return a.Text
}

// said gives the text of errors that are meant for people.
func said(err error) string {
	var ue platform.UserError
	if errors.As(err, &ue) {
		return ue.Error()
	}
	slog.Error("request", "err", err)
	return "Something went wrong on the server. Please try again."
}

func keptText(fs []found) string {
	if len(fs) == 0 {
		return "Kept. I found no promise in it."
	}
	var b strings.Builder
	b.WriteString("Kept. It may contain " + plural(int64(len(fs)), "promise", "promises") + ":\n")
	for _, f := range fs {
		who := "They: "
		if f.Mine {
			who = "You: "
		} else if f.Name != "" {
			who = f.Name + ": "
		}
		b.WriteString("- " + who + f.Text)
		if t, err := time.Parse("2006-01-02", f.Due); err == nil {
			b.WriteString(", by " + t.Format("Monday, 2 January"))
		}
		b.WriteString("\n")
	}
	b.WriteString("They count after you confirm them on the Promises page.")
	return b.String()
}

func (s *service) answerChat(ws, uid int64, text string) error {
	_, err := s.a.DB.Insert("outbox", Row{"workspace_id": ws, "user_id": uid, "way": "telegram", "title": "", "text": text, "created_at": platform.Now()})
	return err
}

// short cuts a text to the length Telegram accepts, which it counts in UTF-16 units.
func short(s string) string {
	if len(utf16.Encode([]rune(s))) <= 4096 {
		return s
	}
	r := []rune(s)
	n, i := 0, 0
	for ; i < len(r) && n < 4000; i++ {
		n += len(utf16.Encode(r[i : i+1]))
	}
	return string(r[:i]) + " …"
}

// sendDue sends waiting messages by Telegram and email. Each one is claimed first.
func (s *service) sendDue(x context.Context) {
	for x.Err() == nil {
		rs, err := s.a.DB.All("UPDATE outbox SET status='sending',tries=tries+1 WHERE id=(SELECT id FROM outbox WHERE status='waiting' AND next_at<=? ORDER BY id LIMIT 1) RETURNING *", platform.Now())
		if err != nil {
			slog.Error("outbox", "err", err)
			return
		}
		if len(rs) == 0 {
			return
		}
		o := rs[0]
		err = s.sendOne(x, o)
		var se *sendError
		var res error
		switch {
		case err == nil:
			_, res = s.a.DB.Run("UPDATE outbox SET status='sent',text='',title='',problem='' WHERE id=?", o.I("id"))
		case errors.As(err, &se) && se.again && o.I("tries") < 6:
			_, res = s.a.DB.Run("UPDATE outbox SET status='waiting',next_at=?,problem=? WHERE id=?", platform.Now()+int64(5<<(2*(o.I("tries")-1))), se.text, o.I("id"))
		default:
			_, res = s.a.DB.Run("UPDATE outbox SET status='failed',text='',title='',problem=? WHERE id=?", said2(err), o.I("id"))
		}
		if res != nil {
			slog.Error("outbox", "err", res)
			return
		}
	}
}

func said2(err error) string {
	var se *sendError
	if errors.As(err, &se) {
		return se.text
	}
	return said(err)
}

func (s *service) sendOne(x context.Context, o Row) error {
	u, err := s.self(o.I("workspace_id"), o.I("user_id"), time.Now())
	if err != nil {
		return &sendError{"the person is no longer in this workspace", false}
	}
	if o.S("way") == "mail" {
		err := s.a.SendPrivate(u.user.S("email"), "", "Daily brief", o.S("title"), o.S("text")+"\n\n"+s.a.Cfg.BaseURL+"/app\n")
		if err != nil && err != error(platform.ErrMailUnknown) {
			return &sendError{err.Error(), true}
		}
		return err
	}
	token := s.a.Open(u.pref.S("tg_token"))
	if token == "" || u.pref.I("tg_chat") == 0 {
		return &sendError{"no Telegram chat is linked", false}
	}
	return s.bot(x, token, "sendMessage", Row{"chat_id": u.pref.I("tg_chat"), "text": short(o.S("text")), "link_preview_options": Row{"is_disabled": true}}, nil)
}
