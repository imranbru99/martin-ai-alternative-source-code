package app

import (
	"testing"
	"time"
	_ "time/tzdata"
)

func berlin(s string) time.Time {
	l, _ := time.LoadLocation("Europe/Berlin")
	t, err := time.ParseInLocation("2006-01-02 15:04", s, l)
	if err != nil {
		panic(err)
	}
	return t
}

func TestFindWhen(t *testing.T) {
	now := berlin("2026-03-25 10:20") // a Wednesday, four days before the clocks change
	for in, want := range map[string][2]string{
		"call Ada tomorrow at 15:00":              {"2026-03-26 15:00", "call Ada"},
		"call Ada at 3":                           {"2026-03-25 15:00", "call Ada"},
		"call Ada at 9":                           {"2026-03-26 09:00", "call Ada"},
		"call Ada at 9.30 pm":                     {"2026-03-25 21:30", "call Ada"},
		"in 20 minutes stretch":                   {"2026-03-25 10:40", "stretch"},
		"stretch in half an hour":                 {"2026-03-25 10:50", "stretch"},
		"send it by Friday":                       {"2026-03-27 00:00", "send it"},
		"send it by next Friday":                  {"2026-04-03 00:00", "send it"},
		"Wednesday walk":                          {"2026-04-01 00:00", "walk"},
		"walk this Wednesday at noon":             {"2026-03-25 12:00", "walk"},
		"pay on 3 April":                          {"2026-04-03 00:00", "pay"},
		"pay on the 3rd of April 2027":            {"2027-04-03 00:00", "pay"},
		"pay January 5":                           {"2027-01-05 00:00", "pay"},
		"pay 2026-12-24 at 8am":                   {"2026-12-24 08:00", "pay"},
		"report by the end of the week":           {"2026-03-27 00:00", "report"},
		"report by end of month":                  {"2026-03-31 00:00", "report"},
		"wake me on Sunday at 2:30":               {"2026-03-29 03:30", "wake me"}, // this hour is skipped
		"dinner tonight":                          {"2026-03-25 19:00", "dinner"},
		"the day after tomorrow in the morning x": {"2026-03-27 09:00", "x"},
		"water the plants in 2 weeks":             {"2026-04-08 00:00", "water the plants"},
	} {
		m, rest, ok := findWhen(in, now)
		if got := m.T.Format("2006-01-02 15:04"); !ok || got != want[0] || rest != want[1] {
			t.Errorf("%q: %s %q %v", in, got, rest, ok)
		}
	}
	for _, in := range []string{"call Ada", "the sun is out", "we sat down", "30 February is no date", "good morning", "version 2026-13-40", "25:99"} {
		if m, _, ok := findWhen(in, now); ok {
			t.Errorf("%q gave %v", in, m)
		}
	}
}

func TestFindPromises(t *testing.T) {
	now := berlin("2026-03-25 10:20")
	got := findPromises("Hi Olivia,\n\nThanks for today. I will send you the floor plan by Friday. We might paint it blue. I won't call before that.\nCould you please check the budget of 3.500 euros by 1 April?\nIf I find the key, I will bring it. Will you be there?\n\nBest,\nNadia\n\nOn Mon, 23 Mar 2026 at 10:00 Olivia wrote:\n> I will pay the invoice tomorrow.", false, now)
	if len(got) != 2 || got[0].Text != "Send you the floor plan" || got[0].Mine || got[0].Due != "2026-03-27" || got[1].Text != "Check the budget of 3.500 euros" || !got[1].Mine || got[1].Due != "2026-04-01" {
		t.Errorf("%+v", got)
	}
	got = findPromises("- Good talk about the roof.\n- I promised to ask two builders for prices by next Tuesday\n- Tomasz Zielinski will send the photos tomorrow\n- The roof will need work\n- She agreed to pay half", true, now)
	if len(got) != 3 || !got[0].Mine || got[0].Text != "Ask two builders for prices" || got[0].Due != "2026-03-31" || got[1].Mine || got[1].Name != "Tomasz Zielinski" || got[1].Due != "2026-03-26" || got[2].Name != "" || got[2].Text != "Pay half" {
		t.Errorf("%+v", got)
	}
}

func TestUnwrap(t *testing.T) {
	from, sub, body, ok := unwrap("FYI\n\n---------- Forwarded message ---------\nFrom: Nadia Brandt <nadia@example.com>\nDate: Tue, 24 Mar 2026\nSubject: Floor plan\nTo: <olivia@example.com>\n\n\nHello,\nI will send it.")
	if !ok || from != "Nadia Brandt <nadia@example.com>" || sub != "Floor plan" || body != "Hello,\nI will send it." {
		t.Errorf("%q %q %q", from, sub, body)
	}
	if _, _, b, ok := unwrap("Just text"); ok || b != "Just text" {
		t.Error("plain text")
	}
}
