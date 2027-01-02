package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteLines(t *testing.T) {
	folder := os.Getenv("CODEXFOLD_LINES")
	if folder == "" {
		t.Skip()
	}
	for _, tag := range []string{"zh-CN", "zh-TW", "en"} {
		for _, name := range []string{"recovering", "failed"} {
			shown := NewLanguage(tag, "").view(examples()[name])
			line, err := json.Marshal(toWindow{View: &shown, Raise: true})
			if err == nil {
				err = os.WriteFile(filepath.Join(folder, name+"-"+tag+".json"), append(line, '\n'), 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
	}
}
