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
	states := map[string]snapshot{"ok": good(), "folding": good(), "space": good(), "review": good(), "unsaved": good(), "recovering": good(), "disk": good(), "failed": good(), "no-package": good(), "small": good(), "new": good(), "waiting": good(),
		"none": {Settings: defaultSettings, Health: Unknown}}
	states["folding"].Progress.Phase, states["folding"].Progress.WaitingKnown, states["folding"].Progress.WaitingCount = "folding", true, 12
	states["space"].Progress.LastError, states["space"].Progress.ErrorKind = "no space", "budget"
	states["review"].Progress.LastError, states["review"].Progress.ErrorKind = "verify", "storage"
	change := func(name string, by func(*snapshot)) { one := states[name]; by(&one); states[name] = one }
	change("unsaved", func(s *snapshot) { s.Unsaved = true })
	change("small", func(s *snapshot) { s.Sizes = &sizes{1_000_000_000, 90_000_000} })
	change("new", func(s *snapshot) {
		s.Sizes, s.Sessions, s.Progress = &sizes{0, 274_432}, nil, &foldProgress{Enabled: true, Phase: "idle"}
	})
	change("waiting", func(s *snapshot) {
		s.Sizes, s.Sessions, s.Progress = &sizes{11_445_351, 11_812_864}, new(int), &foldProgress{Enabled: true, Phase: "idle"}
	})
	change("recovering", func(s *snapshot) { s.Health, s.Problem, s.Parts[0].Health = Recovering, "service", Recovering })
	change("disk", func(s *snapshot) { s.Health, s.Problem = Failed, "disk" })
	change("failed", func(s *snapshot) {
		s.Health, s.Problem, s.Parts[0].Health, s.Parts[2].Health = Failed, "service", Failed, Failed
	})
	states["no-package"] = states["failed"]
	change("no-package", func(s *snapshot) { s.Missing = "fuse3" })
	return states
}

// firstPages are made-up states of setting up.
func firstPages() map[string]setup {
	status := setupStatus{Supported: true, Codex: "open", CodexIn: []string{"Code", "codex"}, CodexCompression: "unset", AutoFold: true}
	first := setup{phase: setupReady, status: &status, count: &setupCount{41_200_000_000, 2846}, counted: true, fold: true, compressionOff: true}
	pages := map[string]setup{}
	change := func(name string, by func(*setup)) {
		page, now := first, status
		page.status = &now
		by(&page)
		pages[name] = page
	}
	closed := func(s *setup) { s.status.Codex, s.status.CodexIn = "closed", nil }
	change("first", func(*setup) {})
	change("counting", func(s *setup) { s.count, s.counted, s.status = nil, false, nil })
	change("none", func(s *setup) { s.count = &setupCount{} })
	change("package", func(s *setup) { closed(s); s.needs, s.status.Missing = "fuse3", "fuse3" })
	change("ready", closed)
	change("working", func(s *setup) { closed(s); s.phase = setupWorking })
	change("failed", func(s *setup) {
		closed(s)
		s.phase, s.result = setupFailed, setupResult{Problem: "folders", Detail: "made up"}
	})
	change("done", func(s *setup) { s.phase, s.tray = setupDone, true })
	change("done-list", func(s *setup) { s.phase = setupDone })
	change("done-compression", func(s *setup) { s.phase, s.result = setupDone, setupResult{Active: true, CompressionFailed: true} })
	return pages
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
		states := examples()
		pages := firstPages()
		for name := range pages {
			states["setup-"+name] = states["none"]
		}
		for name, state := range states {
			for _, system := range []string{"linux", "windows"} {
				for _, dark := range []bool{false, true} {
					look := &theme{System: system, Dark: dark, Colors: map[string]string{}}
					shown := language.view(state)
					if page, first := pages[strings.TrimPrefix(name, "setup-")]; first && strings.HasPrefix(name, "setup-") {
						shown.Setup = language.setup(&page)
					} else {
						shown.Fold.Compression = &compressionView{Off: name == "ok"}
					}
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
