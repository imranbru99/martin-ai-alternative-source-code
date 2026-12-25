package app

import (
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// found is a sentence that looks like a promise. Mine tells who has to act.
type found struct {
	Text  string `json:"text"`
	Quote string `json:"quote"`
	Name  string `json:"name"` // the other person, when the sentence names one
	Due   string `json:"due"`
	Mine  bool   `json:"mine"`
}

const doing = `(?:send|share|call|phone|write|prepare|review|check|confirm|book|pay|finish|deliver|bring|update|introduce|forward|get back|look (?:into|at)|follow up|draft|fix|order|sign|return|arrange|schedule|ask|talk|give|provide|read|make|set up|organi[sz]e|add|create|complete|submit|reply|answer|find|test|print|invite|buy|clean|collect|compare|correct|discuss|email|get|inform|install|let|mail|measure|pick|put|repair|reserve|show|speak|translate|visit|work)\b`

var (
	sentence  = regexp.MustCompile(`(?:[^.!?\n]|\.\S)+[.!?]*`)
	reWe      = regexp.MustCompile(`(?i)\b(?:I|we)(?:(?:['’]ll| will| shall)(?: also| then| gladly| definitely)?| promise to| promised to| agreed to| can| am going to| are going to|['’]m going to)\s+(.+)`)
	reAsk     = regexp.MustCompile(`(?i)\b(?:(?:can|could|would|will) you(?: please| kindly)?|please)\s+(.+)`)
	reThey    = regexp.MustCompile(`\b(\p{Lu}[\p{L}'’-]+(?: \p{Lu}[\p{L}'’-]+)?) (?:will|promised to|agreed to|is going to|wants to|has to|can)\s+(.+)`)
	reNot     = regexp.MustCompile(`(?i)\b(?:not|never|won['’]t|can['’]t|cannot)\b|\b(?:if|whether|unless|when) (?:I|we|you)\b|\b(?:hope|think|wish|maybe|perhaps|might)\b`)
	reDo      = regexp.MustCompile(`(?i)^(?:also |then |just |please )?` + doing)
	reReply   = regexp.MustCompile(`(?im)^(?:On .{5,200} wrote:|-+ ?Original Message ?-+|_{10,}).*$`)
	reForward = regexp.MustCompile(`(?im)^(?:-+ ?Forwarded message ?-+|Begin forwarded message:|-+ ?Original Message ?-+)[ \t]*$`)
	notNames  = map[string]bool{"It": true, "This": true, "That": true, "These": true, "Those": true, "There": true, "Who": true, "What": true, "We": true, "You": true, "Everyone": true, "Nobody": true, "Someone": true, "Which": true, "The": true, "Our": true, "My": true, "Your": true, "Nothing": true, "Everything": true}
)

// findPromises looks for promises and requests. mine is true for words written by the
// person themselves, and false for a message they received.
func findPromises(text string, mine bool, now time.Time) []found {
	text = ownWords(text)
	out := []found{}
	seen := map[string]bool{}
	for _, q := range sentence.FindAllString(text, 400) {
		q = strings.TrimSpace(spaces.ReplaceAllString(strings.TrimLeft(q, " -*•\t>"), " "))
		if n := utf8.RuneCountInString(q); n < 8 || n > 400 {
			continue
		}
		f := found{Quote: q}
		body, force := "", false
		if m := reWe.FindStringSubmatch(q); m != nil && !strings.HasSuffix(q, "?") {
			body, f.Mine = m[1], mine
			force = strings.Contains(strings.ToLower(m[0]), "promise")
		} else if m := reAsk.FindStringSubmatch(q); m != nil && !mine {
			body, f.Mine = m[1], true
		} else if m := reThey.FindStringSubmatch(q); m != nil {
			first, _, _ := strings.Cut(m[1], " ")
			if notNames[first] {
				continue
			}
			f.Name, body = m[1], m[2]
			if first == "He" || first == "She" || first == "They" {
				f.Name = ""
			}
			force = strings.Contains(m[0], "promised") || strings.Contains(m[0], "agreed")
		} else {
			continue
		}
		if reNot.MatchString(q) {
			continue
		}
		at, rest, dated := findWhen(body, now)
		if !force && !reDo.MatchString(body) {
			continue
		}
		if dated {
			body, f.Due = rest, at.T.Format("2006-01-02")
		}
		if f.Text = tidy(body); utf8.RuneCountInString(f.Text) < 4 || seen[strings.ToLower(f.Text)] {
			continue
		}
		seen[strings.ToLower(f.Text)] = true
		if out = append(out, f); len(out) == 20 {
			break
		}
	}
	return out
}

func tidy(s string) string {
	s = strings.Trim(strings.TrimSpace(s), " .!?,;:")
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

// ownWords drops quoted lines, older messages below the text and signatures.
func ownWords(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	if at := reReply.FindStringIndex(s); at != nil && strings.TrimSpace(s[:at[0]]) != "" {
		s = s[:at[0]]
	}
	if i := strings.Index(s, "\n-- \n"); i > 0 {
		s = s[:i]
	}
	out := []string{}
	for _, l := range strings.Split(s, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), ">") {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

var reHead = regexp.MustCompile(`(?i)^\*?(from|date|sent|subject|to|cc|reply-to):\*?\s*(.*)$`)

// unwrap finds the real sender of a forwarded message.
func unwrap(text string) (from, subject, body string, ok bool) {
	text = strings.ReplaceAll(text, "\r", "")
	at := reForward.FindStringIndex(text)
	if at == nil {
		return "", "", text, false
	}
	ls := strings.Split(strings.TrimLeft(text[at[1]:], "\n"), "\n")
	i := 0
	for ; i < len(ls) && i < 20; i++ {
		l := strings.TrimSpace(ls[i])
		m := reHead.FindStringSubmatch(l)
		if m == nil {
			if l == "" && from != "" {
				break
			}
			continue
		}
		switch strings.ToLower(m[1]) {
		case "from":
			from = strings.NewReplacer("*", "", "[mailto:", "<", "]", ">").Replace(m[2])
		case "subject":
			subject = m[2]
		}
	}
	if from == "" {
		return "", "", text, false
	}
	return from, subject, strings.TrimSpace(strings.Join(ls[i:], "\n")), true
}
