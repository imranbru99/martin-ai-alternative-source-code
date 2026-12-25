package app

import (
	"strings"
	"testing"
)

// Some letters change their length when they are lower-cased. That must not move a cut.
func TestLettersThatChangeLength(t *testing.T) {
	for _, l := range []string{"İ", "Ⱥ", "K"} {
		s := "Zoe" + strings.Repeat(l, 9) + " THAT I will pay"
		if i := foldIndex(s, " that i will "); i < 0 || s[i:] != " THAT I will pay" {
			t.Errorf("%q at %d", l, i)
		}
	}
	if foldIndex("abc", "abcd") != -1 || foldIndex("abc", "x") != -1 {
		t.Error("found something that is not there")
	}
	for in, want := range map[string]string{"Éclairs for Ana": "éclairs for Ana", "Send it": "send it", "": ""} {
		if got := lowerFirst(in); got != want {
			t.Errorf("%q", got)
		}
	}
}
