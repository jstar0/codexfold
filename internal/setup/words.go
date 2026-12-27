package setup

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"time"
)

//go:embed words.json
var wordsJSON []byte

var wordTables = func() map[string]Words {
	var tables map[string]Words
	if err := json.Unmarshal(wordsJSON, &tables); err != nil {
		panic(err)
	}
	return tables
}()

// Words are what a person reads, in their language.
type Words map[string]string

// WordsFor takes the tag of a desktop.Language.
func WordsFor(tag string) Words {
	if words, ok := wordTables[tag]; ok {
		return words
	}
	return wordTables["en"]
}

// Text returns one of the words. A missing one shows its name.
func (w Words) Text(name string, arguments ...any) string {
	word, ok := w[name]
	if !ok {
		return name
	}
	if len(arguments) == 0 {
		return word
	}
	return fmt.Sprintf(word, arguments...)
}

// Page is what the window shows.
type Page struct {
	Title, Text string
	More        string // opens below
	Note        string // at the foot, may hold links
	Button      string
	Shield      bool // the button asks for administrator rights
	Trouble     bool
	Careful     bool          // the Enter key cancels
	Waits       bool          // it goes away by itself, so it offers to cancel
	Patience    time.Duration // how long to wait when nobody is asked
}

// Problem is an error a person can do something about, in their words.
type Problem struct{ Text string }

func (p Problem) Error() string { return p.Text }
