package ics

import (
	"strings"
	"testing"
	"time"
	_ "time/tzdata"
)

func loc(t *testing.T, n string) *time.Location {
	l, err := time.LoadLocation(n)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func read(t *testing.T, body, from, to string) Result {
	t.Helper()
	home := loc(t, "Europe/Berlin")
	a, _ := time.ParseInLocation("2006-01-02", from, home)
	b, _ := time.ParseInLocation("2006-01-02", to, home)
	r, err := Read([]byte("BEGIN:VCALENDAR\r\n"+strings.ReplaceAll(strings.TrimSpace(body), "\n", "\r\n")+"\r\nEND:VCALENDAR\r\n"), a, b, home)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func want(t *testing.T, r Result, l string, starts ...string) {
	t.Helper()
	got := []string{}
	for _, e := range r.Events {
		got = append(got, e.Start.In(loc(t, l)).Format("2006-01-02 15:04"))
	}
	if strings.Join(got, "|") != strings.Join(starts, "|") {
		t.Errorf("got  %v\nwant %v (notes %v)", got, starts, r.Notes)
	}
}

func ev(lines ...string) string {
	return "BEGIN:VEVENT\nUID:a\nSUMMARY:X\n" + strings.Join(lines, "\n") + "\nEND:VEVENT"
}

func named(uid, s string) string { return "\n" + strings.Replace(s, "UID:a", "UID:"+uid, 1) }

func TestWeeklyKeepsClockTimeAcrossDaylightSaving(t *testing.T) {
	r := read(t, ev("DTSTART;TZID=America/New_York:20260225T090000", "DTEND;TZID=America/New_York:20260225T093000", "RRULE:FREQ=WEEKLY"), "2026-03-01", "2026-03-20")
	want(t, r, "America/New_York", "2026-03-04 09:00", "2026-03-11 09:00", "2026-03-18 09:00")
	want(t, r, "Europe/Berlin", "2026-03-04 15:00", "2026-03-11 14:00", "2026-03-18 14:00") // two weeks of a smaller difference
	if r.Events[0].Stop.Sub(r.Events[0].Start) != 30*time.Minute {
		t.Error("length")
	}
}

func TestSkippedAndDoubledHour(t *testing.T) {
	r := read(t, ev("DTSTART;TZID=Europe/Berlin:20260328T023000", "RRULE:FREQ=DAILY;COUNT=3"), "2026-03-01", "2026-04-20")
	want(t, r, "UTC", "2026-03-28 01:30", "2026-03-29 01:30", "2026-03-30 00:30") // 02:30 does not exist on the 29th and becomes 03:30
	r = read(t, ev("DTSTART;TZID=Europe/Berlin:20261025T023000"), "2026-10-01", "2026-11-01")
	want(t, r, "UTC", "2026-10-25 00:30") // the first of two
	r = read(t, ev("DTSTART;TZID=America/New_York:20261101T013000"), "2026-10-01", "2026-12-01")
	want(t, r, "UTC", "2026-11-01 05:30")
}

func TestZones(t *testing.T) {
	r := read(t, ev("DTSTART:20260110T120000Z")+named("b", ev("DTSTART:20260111T120000"))+named("c", ev("DTSTART;TZID=\"India Standard Time\":20260112T120000"))+named("d", ev("DTSTART;TZID=/mozilla.org/20050126_1/America/Argentina/Buenos_Aires:20260113T120000")), "2026-01-01", "2026-02-01")
	want(t, r, "UTC", "2026-01-10 12:00", "2026-01-11 11:00", "2026-01-12 06:30", "2026-01-13 15:00")
	r = read(t, ev("DTSTART;TZID=Nowhere/Land:20260110T120000"), "2026-01-01", "2026-02-01")
	if want(t, r, "UTC", "2026-01-10 11:00"); len(r.Notes) != 1 {
		t.Error("unknown zone is not mentioned", r.Notes)
	}
}

func TestZoneDefinedInTheFile(t *testing.T) {
	z := `BEGIN:VTIMEZONE
TZID:Office
BEGIN:DAYLIGHT
DTSTART:16010101T020000
RRULE:FREQ=YEARLY;BYDAY=-1SU;BYMONTH=3
TZOFFSETFROM:+0100
TZOFFSETTO:+0200
END:DAYLIGHT
BEGIN:STANDARD
DTSTART:16010101T030000
RRULE:FREQ=YEARLY;BYDAY=-1SU;BYMONTH=10
TZOFFSETFROM:+0200
TZOFFSETTO:+0100
END:STANDARD
END:VTIMEZONE
`
	r := read(t, z+ev("DTSTART;TZID=Office:20260201T100000", "RRULE:FREQ=MONTHLY"), "2026-02-01", "2026-12-31")
	want(t, r, "UTC", "2026-02-01 09:00", "2026-03-01 09:00", "2026-04-01 08:00", "2026-05-01 08:00", "2026-06-01 08:00", "2026-07-01 08:00", "2026-08-01 08:00", "2026-09-01 08:00", "2026-10-01 08:00", "2026-11-01 09:00", "2026-12-01 09:00")
	if len(r.Notes) > 0 {
		t.Error(r.Notes)
	}
}

func TestRules(t *testing.T) {
	for rule, days := range map[string]string{
		"FREQ=MONTHLY;BYDAY=2TU;COUNT=3":                        "01-01 01-13 02-10",
		"FREQ=MONTHLY;BYDAY=-1FR;COUNT=3":                       "01-01 01-30 02-27", // the first date always counts
		"FREQ=MONTHLY;BYMONTHDAY=-1;UNTIL=20260331T230000Z":     "01-01 01-31 02-28 03-31",
		"FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=-1;COUNT=3": "01-01 01-30 02-27",
		"FREQ=WEEKLY;INTERVAL=2;BYDAY=TH,SA;COUNT=4":            "01-01 01-03 01-15 01-17",
		"FREQ=WEEKLY;INTERVAL=2;WKST=SU;BYDAY=SU,TH;COUNT=4":    "01-01 01-11 01-15 01-25",
		"FREQ=DAILY;INTERVAL=10;UNTIL=20260121":                 "01-01 01-11 01-21",
		"FREQ=DAILY;BYDAY=SA,SU;UNTIL=20260111":                 "01-01 01-03 01-04 01-10 01-11",
		"FREQ=YEARLY;BYMONTH=2;BYDAY=1MO;COUNT=2":               "01-01 02-02",
		"FREQ=YEARLY": "01-01",
		"FREQ=MONTHLY;BYMONTHDAY=13;BYDAY=FR;UNTIL=20260401T000000Z": "01-01 02-13 03-13",
	} {
		r := read(t, ev("DTSTART;TZID=Europe/Berlin:20260101T100000", "RRULE:"+rule), "2026-01-01", "2026-12-31")
		got := []string{}
		for _, e := range r.Events {
			got = append(got, e.Start.Format("01-02"))
		}
		if strings.Join(got, " ") != days {
			t.Errorf("%s: %v, want %s %v", rule, got, days, r.Notes)
		}
	}
	// the 31st exists in seven months only
	if r := read(t, ev("DTSTART:20260131T100000Z", "RRULE:FREQ=MONTHLY"), "2026-01-01", "2027-01-01"); len(r.Events) != 7 {
		t.Error("31st", len(r.Events))
	}
	// jumping ahead gives the same dates as counting from the start
	a := read(t, ev("DTSTART:19990104T100000Z", "RRULE:FREQ=WEEKLY;INTERVAL=3;BYDAY=MO,WE"), "2026-01-01", "2026-06-01")
	b := read(t, ev("DTSTART:19990104T100000Z", "RRULE:FREQ=WEEKLY;INTERVAL=3;BYDAY=MO,WE;COUNT=5000"), "2026-01-01", "2026-06-01")
	if len(a.Events) < 10 || len(a.Events) != len(b.Events) || !a.Events[3].Start.Equal(b.Events[3].Start) {
		t.Error("jump", len(a.Events), len(b.Events))
	}
}

func TestExceptions(t *testing.T) {
	r := read(t, ev("DTSTART;TZID=Europe/Berlin:20260105T100000", "DURATION:PT1H", "RRULE:FREQ=WEEKLY;COUNT=5", "EXDATE;TZID=Europe/Berlin:20260112T100000", "EXDATE:20260119T090000Z", "RDATE;TZID=Europe/Berlin:20260107T160000")+
		"\nBEGIN:VEVENT\nUID:a\nRECURRENCE-ID;TZID=Europe/Berlin:20260126T100000\nDTSTART;TZID=Europe/Berlin:20260127T140000\nDTEND;TZID=Europe/Berlin:20260127T150000\nSUMMARY:Moved\nEND:VEVENT"+
		"\nBEGIN:VEVENT\nUID:a\nRECURRENCE-ID:20260202T090000Z\nDTSTART;TZID=Europe/Berlin:20260202T100000\nSTATUS:CANCELLED\nEND:VEVENT", "2026-01-01", "2026-03-01")
	want(t, r, "Europe/Berlin", "2026-01-05 10:00", "2026-01-07 16:00", "2026-01-27 14:00")
	if len(r.Events) == 3 && (r.Events[2].Title != "Moved" || r.Events[2].Key != "20260126T090000Z") {
		t.Error(r.Events[2])
	}
	// a date moved into the wanted time from outside
	r = read(t, ev("DTSTART:20260105T100000Z", "RRULE:FREQ=WEEKLY;COUNT=5")+"\nBEGIN:VEVENT\nUID:a\nRECURRENCE-ID:20260112T100000Z\nDTSTART:20260520T100000Z\nEND:VEVENT", "2026-05-01", "2026-06-01")
	want(t, r, "UTC", "2026-05-20 10:00")
}

func TestWholeDays(t *testing.T) {
	r := read(t, ev("DTSTART;VALUE=DATE:20260328", "DTEND;VALUE=DATE:20260330", "RRULE:FREQ=YEARLY;UNTIL=20270328", "EXDATE;VALUE=DATE:20270328"), "2026-01-01", "2028-01-01")
	want(t, r, "Europe/Berlin", "2026-03-28 00:00")
	if e := r.Events[0]; !e.AllDay || e.Stop.Sub(e.Start) != 47*time.Hour { // two days, one of them an hour short
		t.Error(e.Stop.Sub(e.Start))
	}
}

func TestTextAndPeople(t *testing.T) {
	r := read(t, "X-WR-CALNAME:Work\\, mine\nBEGIN:VEVENT\nUID:a\nDTSTART:20260110T120000Z\nSUMMARY:Plan\\, part \\\\n 1\nDESCRIPTION:one\\ntwo a ver\n y long line\nLOCATION:Room 1\\; floor 2\nORGANIZER;CN=\"Hall, Ada: chair\":MAILTO:Ada@Example.com\nATTENDEE;PARTSTAT=DECLINED;CN=Ben:mailto:ben@example.com\nATTENDEE;CUTYPE=ROOM:mailto:room@example.com\nATTENDEE:javascript:alert(1)\nBEGIN:VALARM\nDESCRIPTION:Not this\nTRIGGER:-PT5M\nEND:VALARM\nTRANSP:TRANSPARENT\nEND:VEVENT", "2026-01-01", "2026-02-01")
	e := r.Events[0]
	if r.Name != "Work, mine" || e.Title != `Plan, part \n 1` || e.About != "one\ntwo a very long line" || e.Place != "Room 1; floor 2" || !e.Free {
		t.Errorf("%q %+v", r.Name, e)
	}
	if e.Organizer != (Person{"Hall, Ada: chair", "ada@example.com", ""}) || len(e.People) != 2 || e.People[0].Status != "declined" || e.People[1].Email != "" {
		t.Errorf("%+v %+v", e.Organizer, e.People)
	}
}

func TestHostileFiles(t *testing.T) {
	home := time.UTC
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, home)
	to := from.AddDate(1, 0, 0)
	for _, s := range []string{"", "<html>", "BEGIN:VCARD\nEND:VCARD", "{}"} {
		if _, err := Read([]byte(s), from, to, home); err == nil {
			t.Error("accepted", s)
		}
	}
	if _, err := Read(make([]byte, MaxBytes+1), from, to, home); err == nil {
		t.Error("size")
	}
	cases := map[string]string{
		"many old series": strings.Repeat("BEGIN:VEVENT\nDTSTART:19000101T000000Z\nRRULE:FREQ=DAILY;COUNT=999999999\nEND:VEVENT\n", 25000),
		"never matches":   strings.Repeat(ev("DTSTART:19000101T000000Z", "RRULE:FREQ=DAILY;BYMONTH=2;BYMONTHDAY=31")+"\n", 500),
		"slow yearly":     strings.Repeat("BEGIN:VEVENT\nDTSTART:19000101T000000Z\nRRULE:FREQ=YEARLY;BYMONTHDAY=31,30;COUNT=9999\nEND:VEVENT\n", 20000),
		"every second":    ev("DTSTART:20260101T000000Z", "RRULE:FREQ=SECONDLY"),
		"huge numbers":    ev("DTSTART:20260101T000000Z", "RRULE:FREQ=DAILY;INTERVAL=99999999999999999999"),
		"far dates":       ev("DTSTART:99990101T000000Z") + "\n" + ev("DTSTART:00010101T000000Z", "RRULE:FREQ=DAILY"),
		"never closed":    strings.Repeat("BEGIN:VEVENT\n", 50000),
		"one long line":   "BEGIN:VEVENT\nDTSTART:20260101T000000Z\nSUMMARY:" + strings.Repeat("a\n ", 600000) + "\nEND:VEVENT",
		"many params":     "BEGIN:VEVENT\nDTSTART" + strings.Repeat(";A=1", 300000) + ":20260101T000000Z\nEND:VEVENT",
		"broken text":     ev("DTSTART:20260101T000000Z", "DESCRIPTION:\xff\xfe\\", "ATTENDEE;CN=\"open:mailto:x"),
		"zones":           strings.Repeat("BEGIN:VTIMEZONE\nTZID:Z\nBEGIN:STANDARD\nDTSTART:19700101T000000\nRRULE:FREQ=DAILY\nTZOFFSETTO:+0100\nEND:STANDARD\nEND:VTIMEZONE\n", 300) + ev("DTSTART;TZID=Z:20260101T000000", "RRULE:FREQ=DAILY"),
	}
	for name, s := range cases {
		at := time.Now()
		r, err := Read([]byte("BEGIN:VCALENDAR\n"+s), from, to, home)
		if err != nil {
			t.Error(name, err)
		}
		d := time.Since(at)
		t.Log(name, d, len(r.Events), r.Notes)
		if d > 5*time.Second || len(r.Events) > maxOut {
			t.Error(name, "took", d, "and gave", len(r.Events))
		}
	}
}

func FuzzRead(f *testing.F) {
	f.Add("BEGIN:VEVENT\nUID:a\nDTSTART;TZID=Europe/Berlin:20260101T100000\nRRULE:FREQ=MONTHLY;BYDAY=-1FR;BYSETPOS=1\nEXDATE:20260201\nEND:VEVENT")
	f.Fuzz(func(t *testing.T, s string) {
		from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		r, _ := Read([]byte("BEGIN:VCALENDAR\n"+s), from, from.AddDate(1, 0, 0), time.UTC)
		for _, e := range r.Events {
			if e.Stop.Before(e.Start) {
				t.Error("ends before it starts")
			}
		}
	})
}
