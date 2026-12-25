// Package app contains the product modules.
package app

import "github.com/imranbru99/martin-ai-alternative-source-code/internal/platform"

// Brand is the product description used on every page.
var Brand = platform.Brand{
	Name: "Equerry", Tagline: "Know who you meet and what you promised",
	Description: "Equerry is a self-hosted chief of staff for one person. It reads your calendars, warns about clashes, briefs you before each meeting and keeps track of promises in both directions, by web, email or Telegram.",
	Repo:        "https://github.com/imranbru99/martin-ai-alternative-source-code",
	Features: []platform.Feature{
		{Icon: "clock", Title: "A day that adds up", Text: "Read any calendar by its address or as a file. Clashes, missing breaks and ways that take longer than the gap are marked before you run into them."},
		{Icon: "users", Title: "A brief before each meeting", Text: "Who comes, what you wrote down last time, what is still open between you, and what to have ready."},
		{Icon: "check", Title: "Promises in both directions", Text: "Forward a message or type a note. Equerry finds sentences like “I will send it by Friday”. They count after you say yes."},
		{Icon: "bell", Title: "Reminders that come once", Text: "A daily brief at your time and reminders on the web, by email or through your own Telegram bot."},
		{Icon: "mail", Title: "Replies wait for your yes", Text: "Get a draft for any message. You read it, change it and press send. Nothing goes out by itself."},
		{Icon: "chat", Title: "Ask by text or voice", Text: "“When am I free on Thursday?” or “I promised Ada to call by noon.” Common sentences work without a language model."},
	},
	FAQ: []platform.QA{
		{Q: "Do I need a language model?", A: "No. Calendars, warnings, briefs, promises, reminders and common sentences follow fixed rules in English. A model adds free questions, better reply drafts and a second look for promises. Any endpoint that follows the OpenAI format works, also on your own computer."},
		{Q: "Which calendars can it read?", A: "Every calendar that offers an iCalendar address or an .ics file, such as Google Calendar, Outlook, iCloud, Nextcloud and Fastmail. It reads only: meetings you add here stay here."},
		{Q: "Who can see my meetings and notes?", A: "Only you, inside the app. Owners, managers and administrators cannot open them. Whoever runs the server can reach the database, and a connected model provider receives the texts you ask about."},
		{Q: "Does it send messages for me?", A: "Only when you press the send button on a draft. The assistant and the language model have no way to send anything to other people."},
		{Q: "Does it read my mailbox?", A: "No. You forward single messages to your private address through a mail service or a script, forward them to your Telegram bot, or paste them."},
		{Q: "Is Equerry the same as Martin?", A: "No. It is an independent project with its own code and has no connection to Martin or the company behind it."},
	},
	Plans: []platform.Plan{
		{Key: "free", Name: "Page", Blurb: "For yourself.", Limits: map[string]int64{"requests": 300, "seats": 1}, Perks: []string{"300 requests a month", "All calendars, briefs and reminders", "1 seat"}},
		{Key: "team", Name: "Squire", Blurb: "For a small team, each with their own assistant.", Price: 1500, Limits: map[string]int64{"requests": 10000, "seats": 10}, Perks: []string{"10,000 requests a month", "Shared places and meeting guides", "10 seats"}},
		{Key: "house", Name: "Marshal", Blurb: "For companies.", Price: 9900, Limits: map[string]int64{"requests": -1, "seats": -1}, Perks: []string{"Unlimited requests", "Shared places and meeting guides", "Unlimited seats"}},
	},
	Nav: []platform.NavItem{
		{Href: "/app/talk", Label: "Talk", Icon: "chat", Min: "viewer"}, {Href: "/app/promises", Label: "Promises", Icon: "check", Min: "viewer"}, {Href: "/app/people", Label: "People", Icon: "users", Min: "viewer"}, {Href: "/app/papers", Label: "Papers", Icon: "file", Min: "viewer"}, {Href: "/app/reminders", Label: "Reminders", Icon: "bell", Min: "viewer"}, {Href: "/app/connections", Label: "Connections", Icon: "plug", Min: "viewer"}, {Href: "/app/places", Label: "Places", Icon: "globe", Min: "viewer"}, {Href: "/app/guides", Label: "Meeting guides", Icon: "book", Min: "viewer"},
	},
	Metrics: map[string]string{"requests": "requests"},
	Post: platform.Post{Title: "Write down what you promised", Summary: "Small promises do the most damage.",
		Body: "Nobody forgets the big contract. What gets lost is the sentence at the end of a meeting: “I will send you that this evening.”\n\nMake a list with two sides, what you owe and what others owe you. Give every line a name and a day. Look at it before the next meeting with the same person. It is remarkable how much calmer a talk begins when the first sentence is “here is what I promised”.\n\nEquerry keeps both sides and shows them in the brief before a meeting. Whether a sentence was a promise is still for you to say."},
	About:     []string{"An equerry rides ahead, knows who is waiting and remembers what was agreed.", "We think an assistant should first get the simple things right: the correct time zone, the name of the person at the door and the promise from last week. And it should ask before it speaks for you."},
	DocsIntro: "Read your day, add promises and notes, and ask questions from your own scripts. A key works for the person who made it.",
}
