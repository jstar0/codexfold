package desktop

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"io"
	"os"
	"strconv"
	"strings"
)

// The window is a second process of the same program that lives only while it
// is open, so the web view costs nothing the rest of the time. The two talk in
// lines of JSON over its standard input and output.

// toWindow is one line to the window. It passes everything on to the page
// except the last three, which it does itself.
type toWindow struct {
	View    *view        `json:"view,omitempty"`
	History *historyView `json:"history,omitempty"`
	Notice  string       `json:"notice,omitempty"`
	Theme   *theme       `json:"theme,omitempty"`

	Clipboard string `json:"clipboard,omitempty"`
	Raise     bool   `json:"raise,omitempty"`
}

// fromWindow is one line from the page. The window itself answers "close" and
// "height" and adds the path to "export".
type fromWindow struct {
	Do    string `json:"do"`
	Name  string `json:"name,omitempty"`
	Value string `json:"value,omitempty"`
	Range string `json:"range,omitempty"`
	Path  string `json:"path,omitempty"`
}

// theme is how the system looks: its colors and font, by CSS name.
type theme struct {
	System string            `json:"system"`
	Dark   bool              `json:"dark"`
	Colors map[string]string `json:"colors"`
}

var (
	//go:embed page/page.html
	pageHTML string
	//go:embed page/page.css
	pageCSS string
	//go:embed page/page.js
	pageJS string
)

func pageDocument() string {
	return strings.NewReplacer("{{style}}", pageCSS, "{{script}}", pageJS).Replace(pageHTML)
}

// pageCall is the script that hands a message to the page.
func pageCall(message toWindow) string {
	message.Clipboard, message.Raise = "", false
	data, _ := json.Marshal(message) // escapes < > & and line separators
	return "receive(" + string(data) + ")"
}

// Exit codes of the window process.
const (
	windowClosed   = 0
	windowNoWebKit = 3
)

// windowSize is the macOS App's window in the system's own units.
const (
	windowWidth, windowHeight       = 560, 604
	windowMinWidth, windowMinHeight = 480, 420
	// The first page is lower. It asks for the height it really needs, and
	// starting close to it keeps the window from jumping.
	setupHeight = 510
)

// host is what a system has to give the window.
type host interface {
	// run shows the page and returns when the window is closed. Everything
	// else may only be called on the thread that runs it, through post.
	run(document string, height float64, received func(string)) error
	post(func())
	evaluate(script string)
	copy(text string)
	raise()
	close()
	resize(height float64) // of the page, in its own units
	savePath(title, name string) string
}

// RunWindow is the window process. It returns the exit code.
func RunWindow(first bool) int {
	window, code := newHost()
	if window == nil {
		return code
	}
	replies := json.NewEncoder(os.Stdout)
	words := make(map[string]string)
	go func() {
		lines := bufio.NewReader(os.Stdin)
		for {
			line, err := lines.ReadBytes('\n')
			if err != nil {
				// The tray program is gone and nothing here is true any more.
				if err != io.EOF {
					_, _ = os.Stderr.WriteString(err.Error() + "\n")
				}
				window.post(window.close)
				return
			}
			var message toWindow
			if json.Unmarshal(line, &message) != nil {
				continue
			}
			window.post(func() {
				if message.View != nil {
					words = message.View.Words
				}
				if message.Clipboard != "" {
					window.copy(message.Clipboard)
				}
				if message.Raise {
					window.raise()
				}
				window.evaluate(pageCall(message))
			})
		}
	}()
	height := map[bool]float64{true: setupHeight, false: windowHeight}[first]
	err := window.run(pageDocument(), height, func(text string) {
		var message fromWindow
		if json.Unmarshal([]byte(text), &message) != nil {
			return
		}
		switch message.Do {
		case "close":
			window.close()
			return
		case "height":
			if height, err := strconv.ParseFloat(message.Value, 64); err == nil && height >= 100 && height <= 2000 {
				window.resize(height)
			}
			return
		case "export":
			if message.Path = window.savePath(words["exportDiagnostics"], diagnosticsName()); message.Path == "" {
				return
			}
		}
		_ = replies.Encode(message)
	})
	if err != nil {
		_, _ = os.Stderr.WriteString(err.Error() + "\n")
		return 1
	}
	return windowClosed
}
