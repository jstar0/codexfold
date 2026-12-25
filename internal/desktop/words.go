// Package desktop is the CodexFold tray icon and window on Linux and Windows.
// It shows what the service publishes and writes one file, the folding
// settings. DESIGN.md says what a person sees; the macOS App is the model.
package desktop

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
)

// words.json holds the macOS App's words under the App's own names. The few
// names it adds are listed in words_test.go.
//
//go:embed words.json
var wordsJSON []byte

var wordTables = func() map[string]map[string]string {
	var tables map[string]map[string]string
	if err := json.Unmarshal(wordsJSON, &tables); err != nil {
		panic(err)
	}
	return tables
}()

// Language is what the words are written in and how the page writes times.
type Language struct {
	Tag    string // zh-CN, zh-TW or en
	Locale string // such as en-GB
}

// NewLanguage picks the table for the language a person reads. The region of
// their clock is kept when it belongs to the same language.
func NewLanguage(reads, clock string) Language {
	reads, clock = localeTag(reads), localeTag(clock)
	language := Language{Tag: tableFor(reads)}
	language.Locale = language.Tag
	for _, candidate := range []string{clock, reads} {
		if strings.HasPrefix(strings.ToLower(candidate), language.Tag[:2]) && tableFor(candidate) == language.Tag {
			language.Locale = candidate
			break
		}
	}
	return language
}

func tableFor(locale string) string {
	lower := strings.ToLower(locale)
	for _, prefix := range []string{"zh-hant", "zh-tw", "zh-hk", "zh-mo"} {
		if strings.HasPrefix(lower, prefix) {
			return "zh-TW"
		}
	}
	if lower == "zh" || strings.HasPrefix(lower, "zh-") {
		return "zh-CN"
	}
	return "en"
}

// localeTag turns en_GB.UTF-8@euro into en-GB.
func localeTag(value string) string {
	value, _, _ = strings.Cut(value, ".")
	value, _, _ = strings.Cut(value, "@")
	return strings.ReplaceAll(value, "_", "-")
}

func (l Language) text(name string, arguments ...any) string {
	word, ok := wordTables[l.Tag][name]
	if !ok {
		word = wordTables["en"][name]
	}
	if word == "" {
		return name
	}
	if len(arguments) == 0 {
		return word
	}
	return fmt.Sprintf(word, arguments...)
}
