package desktop

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/service"
)

// examples are made-up states for tests and pictures.
func examples() map[string]snapshot {
	sessions, idle, reading := 2766, 0.0, 3.4e6
	good := func() snapshot {
		return snapshot{
			Connected: true, Sizes: &sizes{76_360_000_000, 30_100_000_000}, Sessions: &sessions, Read: &reading, Written: &idle,
			Settings: Settings{Enabled: true, Interval: "30m", Idle: "1h"},
			Progress: &foldProgress{Enabled: true, Phase: "idle", ManagedCount: sessions},
			Parts:    []part{{Name: "frontend"}, {Name: "managed"}, {Name: "daemon"}},
			Check:    &checkResult{Status: service.Status{DaemonRunning: true, MountHealthy: true}},
			Free:     90 << 30,
		}
	}
	states := map[string]snapshot{"ok": good(), "folding": good(), "space": good(), "review": good(), "unsaved": good(), "recovering": good(), "disk": good(), "failed": good(), "small": good(),
		"none": {Settings: defaultSettings, Health: Unknown}}
	states["folding"].Progress.Phase, states["folding"].Progress.WaitingKnown, states["folding"].Progress.WaitingCount = "folding", true, 12
	states["space"].Progress.LastError, states["space"].Progress.ErrorKind = "no space", "budget"
	states["review"].Progress.LastError, states["review"].Progress.ErrorKind = "verify", "storage"
	change := func(name string, by func(*snapshot)) { one := states[name]; by(&one); states[name] = one }
	change("unsaved", func(s *snapshot) { s.Unsaved = true })
	change("small", func(s *snapshot) { s.Sizes = &sizes{1_000_000_000, 90_000_000} })
	change("recovering", func(s *snapshot) { s.Health, s.Problem, s.Parts[0].Health = Recovering, "service", Recovering })
	change("disk", func(s *snapshot) { s.Health, s.Problem = Failed, "disk" })
	change("failed", func(s *snapshot) {
		s.Health, s.Problem, s.Parts[0].Health, s.Parts[2].Health = Failed, "service", Failed, Failed
	})
	return states
}

// exampleHistory is a made-up month that ends at now.
func exampleHistory(now time.Time) *history {
	h := &history{}
	for hours := 30 * 24.0; hours >= 0; hours -= 1.0 / 60 {
		at := now.Add(-time.Duration(hours * float64(time.Hour)))
		if hours > 6 && at.Minute()%15 != 0 || hours > 7*24 && at.Minute() != 0 {
			continue
		}
		done := 1 - hours/(30*24)
		read := math.Max(0, math.Sin(hours*1.7)*math.Sin(hours*0.31)) * 60e6
		written := math.Max(0, math.Sin(hours*2.3)*math.Cos(hours*0.7)) * 9e6
		h.Samples = append(h.Samples, sample{At: at.UnixMilli(), Original: int64(64e9 + 12.36e9*done), OnDisk: int64(30.1e9 + 25e9*math.Max(0, 0.5-done)), Read: &read, Written: &written})
	}
	start := now.Add(-50 * time.Hour)
	h.Incidents = []incident{{Kind: "service", Since: start.UnixMilli(), Recovered: start.Add(72 * time.Second).UnixMilli()}}
	return h
}

// Look at the page with CODEXFOLD_PAGES=<folder> go test -run DrawPages.
func TestDrawPages(t *testing.T) {
	folder := os.Getenv("CODEXFOLD_PAGES")
	if folder == "" {
		t.Skip("only for looking at the page")
	}
	now := time.Now()
	month := exampleHistory(now)
	for _, tag := range []string{"zh-CN", "zh-TW", "en"} {
		language := NewLanguage(tag, "")
		for name, state := range examples() {
			for _, system := range []string{"linux", "windows"} {
				for _, dark := range []bool{false, true} {
					look := &theme{System: system, Dark: dark, Colors: map[string]string{}}
					shown := language.view(state)
					past := language.history(month, "month", now)
					script := pageCall(toWindow{Theme: look, View: &shown, History: &past})
					document := strings.Replace(pageDocument(), "</body>", "<script>"+script+`;if(location.hash==='#history'){range='month';document.querySelector('[data-page=history]').click()}</script></body>`, 1)
					file := fmt.Sprintf("%s-%s-%s-%v.html", system, name, tag, dark)
					if err := os.WriteFile(filepath.Join(folder, file), []byte(document), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
	}
}
