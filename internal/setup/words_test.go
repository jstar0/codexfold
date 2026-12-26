package setup

import (
	"regexp"
	"slices"
	"testing"
)

func TestEveryLanguageHasTheSameWords(t *testing.T) {
	arguments := regexp.MustCompile(`%[a-z]|https?://[^\s">,]+`)
	english := WordsFor("en")
	for _, tag := range []string{"en", "zh-CN", "zh-TW"} {
		words := wordTables[tag]
		if len(words) != len(english) {
			t.Errorf("%s has %d words, English has %d", tag, len(words), len(english))
		}
		for name, word := range words {
			if word == "" || !slices.Equal(arguments.FindAllString(word, -1), arguments.FindAllString(english[name], -1)) {
				t.Errorf("%s %s = %q", tag, name, word)
			}
		}
	}
	if WordsFor("fr").Text("install") != "Install" {
		t.Error("another language does not get the English words")
	}
}
