package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/imranbru99/martin-ai-alternative-source-code/internal/platform"
)

// Seed adds sample records for the demo workspace.
func Seed(a *platform.App, ws, owner int64) error {
	s, db := newService(a), a.DB
	if err := s.starter(ws, owner); err != nil {
		return err
	}
	for _, p := range []Row{
		{"name": "Harbour house", "words": "harbour, quay 7", "minutes": 25, "notes": "Entrance from the water side. Hard hats are in the green box."},
		{"name": "Studio", "words": "studio, mill street 4", "minutes": 0, "notes": "Second floor, ring twice."},
		{"name": "City building office", "words": "building office, town hall", "minutes": 35, "notes": "Bring an identity card."},
	} {
		p["workspace_id"], p["created_by"], p["created_at"] = ws, owner, platform.Now()
		if _, err := db.Insert("places", p); err != nil {
			return err
		}
	}
	u, err := s.self(ws, owner, time.Now())
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("BEGIN:VCALENDAR\nX-WR-CALNAME:Studio calendar\n")
	at := func(day int, hm string) string {
		return u.now.AddDate(0, 0, day).Format("20060102") + "T" + strings.ReplaceAll(hm, ":", "") + "00"
	}
	nadia, tomasz, lena := "Nadia Brandt:mailto:nadia@harbour.example", "Tomasz Zielinski:mailto:tomasz@zielinski.example", "Lena Okafor:mailto:lena@okafor.example"
	elena, mahin := "Elena Editor:mailto:editor@demo.test", "Mahin Manager:mailto:manager@demo.test"
	entry := func(uid, title, place, from, to, more string, who ...string) {
		fmt.Fprintf(&b, "BEGIN:VEVENT\nUID:%s\nSUMMARY:%s\nLOCATION:%s\nDTSTART:%s\nDTEND:%s\n%s", uid, title, place, from, to, more)
		for _, w := range who {
			fmt.Fprintf(&b, "ATTENDEE;PARTSTAT=ACCEPTED;CN=%s\n", w)
		}
		b.WriteString("END:VEVENT\n")
	}
	entry("standup", "Studio round", "Studio", at(-7, "09:00"), at(-7, "09:30"), "RRULE:FREQ=WEEKLY\n", elena, mahin)
	entry("review", "Client review: Harbour house", "Quay 7", at(0, "09:45"), at(0, "10:45"), "", nadia)
	entry("budget", "Budget for the spring", "Studio", at(0, "11:15"), at(0, "12:30"), "", mahin)
	entry("interview", "Interview: Lena Okafor", "Studio", at(0, "12:00"), at(0, "12:45"), "", lena)
	entry("one", "1:1 with Tomasz", "Studio", at(-14, "14:00"), at(-14, "14:45"), "RRULE:FREQ=WEEKLY\n", tomasz)
	entry("roof", "Roof and façade", "https://meet.example/roof", at(0, "15:30"), at(0, "16:30"), "", tomasz, nadia, elena)
	entry("office", "Permit appointment", "City building office", at(1, "10:00"), at(1, "11:00"), "")
	entry("site", "Site walk", "Quay 7", at(2, "08:30"), at(2, "10:00"), "", nadia, tomasz)
	entry("lunch", "Lunch with Lena", "Café Anker", at(3, "12:30"), at(3, "13:30"), "", lena)
	entry("print", "Drawings to the printer", "Studio", at(-2, "15:00"), at(-2, "16:00"), "", elena)
	entry("kick", "Kickoff: school library", "Studio", at(4, "13:00"), at(4, "15:00"), "", mahin, elena)
	entry("kick2", "Call with the structural engineer", "phone", at(4, "14:30"), at(4, "15:15"), "", tomasz)
	fmt.Fprintf(&b, "BEGIN:VEVENT\nUID:permit\nSUMMARY:Last day for the permit papers\nDTSTART;VALUE=DATE:%s\nEND:VEVENT\nEND:VCALENDAR\n", u.now.Format("20060102"))
	c := Row{"name": "Studio calendar", "kind": "file", "raw": b.String()}
	id, err := s.addCalendar(u, c)
	if err != nil {
		return err
	}
	c["id"] = id
	if err := s.readCalendar(u, c, b.String(), ""); err != nil {
		return err
	}
	for email, about := range map[string]string{"nadia@harbour.example": "Owner of the Harbour house. Decides quickly with a drawing on the table.\nPrefers the phone to email.", "tomasz@zielinski.example": "Structural engineer, freelance.\nOn site on Mondays and Thursdays.", "lena@okafor.example": "Applied for the drawing position. Portfolio: timber houses."} {
		if _, err := db.Run("UPDATE people SET about=? WHERE email=? AND user_id=? AND workspace_id=?", about, email, u.uid, u.ws); err != nil {
			return err
		}
	}
	last, err := db.One("SELECT key FROM occasions WHERE user_id=? AND uid='one' AND start<? ORDER BY start DESC LIMIT 1", u.uid, u.now.Unix()-6*86400)
	if err != nil {
		return err
	}
	who, err := s.know(u, "Tomasz Zielinski", "tomasz@zielinski.example")
	if err != nil {
		return err
	}
	due := func(d int) string { return u.now.AddDate(0, 0, d).Format("2 January 2006") }
	note, _, err := s.addPaper(u, paper{Kind: "note", Title: "1:1 with Tomasz", Meeting: last.S("key"), Series: "one", Person: who, Text: "The beam above the stairs needs a second calculation.\nTomasz will send the photos of the roof by " + due(-1) + ".\nI will ask two builders for prices by " + due(2) + ".\nTomasz is away in the first week of February."})
	if err != nil {
		return err
	}
	if _, err := db.Run("UPDATE promises SET status='open' WHERE paper_id=?", note); err != nil {
		return err
	}
	if _, err := db.Run("UPDATE papers SET created_at=created_at-7*86400 WHERE id=?", note); err != nil {
		return err
	}
	nid, err := s.know(u, "Nadia Brandt", "nadia@harbour.example")
	if err != nil {
		return err
	}
	for _, f := range []found{{Text: "Send the new floor plan", Mine: true, Due: u.now.Format("2006-01-02")}, {Text: "Choose the colour of the window frames", Due: u.now.AddDate(0, 0, 4).Format("2006-01-02")}} {
		if _, err := s.promise(u, f, nid, 0, "open"); err != nil {
			return err
		}
	}
	msg, _, err := s.addPaper(u, paper{Kind: "message", From: "Nadia Brandt <nadia@harbour.example>", Title: "Kitchen and floor plan", Text: "Hello Olivia,\n\nthank you for the walk through the house. The light in the kitchen is wonderful.\n\nCould you please check if the island fits with 90 cm on both sides? I will talk to the plumber by " + due(3) + ".\n\nWe might paint the ceiling, but that can wait.\n\nBest,\nNadia"})
	if err != nil {
		return err
	}
	p, err := s.own(u, "papers", msg)
	if err != nil {
		return err
	}
	if _, err := db.Insert("drafts", Row{"workspace_id": ws, "user_id": owner, "paper_id": msg, "email": "nadia@harbour.example", "subject": "Re: " + p.S("title"), "engine": "template", "created_at": platform.Now(), "text": "Hello Nadia,\n\nthank you for your message about “Kitchen and floor plan”.\n\nI will check the island and send you a drawing tomorrow.\n\nBest regards,\nOlivia Owner"}); err != nil {
		return err
	}
	for _, r := range []struct {
		text, again string
		day, h      int
	}{{"Bring the colour samples", "once", 0, 23}, {"Call the printer about the paper", "once", 1, 9}, {"Look through the open promises", "weekly", 3, 16}} {
		t := clock(u.now.AddDate(0, 0, r.day), r.h, 30)
		if !t.After(u.now) {
			t = u.now.Add(time.Hour)
		}
		if _, err := s.addReminder(u, r.text, t, r.again); err != nil {
			return err
		}
	}
	for _, l := range [][2]string{{"you", "What is still open with Tomasz?"}, {"equerry", "You promised:\n- Ask two builders for prices (for Tomasz Zielinski), " + u.sayDue(u.now.AddDate(0, 0, 2).Format("2006-01-02")) + "\nOthers promised you:\n- Tomasz Zielinski: Send the photos of the roof, since yesterday"}} {
		if _, err := db.Insert("says", Row{"workspace_id": ws, "user_id": owner, "role": l[0], "text": l[1], "created_at": platform.Now()}); err != nil {
			return err
		}
	}
	return nil
}
