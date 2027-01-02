package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/enroll"
	"github.com/jstar0/codexfold/internal/fskitstatus"
	"github.com/jstar0/codexfold/internal/service"
)

// bench is a made-up service: files in a folder and a clock.
type bench struct {
	t       *testing.T
	now     time.Time
	free    int64
	checks  int
	monitor *monitor
	told    int
}

func newBench(t *testing.T) *bench {
	b := &bench{t: t, now: time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC), free: 1 << 40}
	b.monitor = &monitor{
		store: t.TempDir(), installed: func() bool { return true }, check: func() { b.checks++ },
		free: func(string) (int64, error) { return b.free, nil },
	}
	return b
}

func (b *bench) write(name string, value any) {
	b.t.Helper()
	path := filepath.Join(b.monitor.store, filepath.FromSlash(name))
	data, err := json.Marshal(value)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	if err == nil {
		err = os.WriteFile(path, data, 0o600)
	}
	if err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) sessions(state string, read uint64) {
	count, written := 12, uint64(0)
	b.write("fs/status/managed.json", fskitstatus.Snapshot{
		State: state, ManagedSessions: &count, UpdatedAt: b.now.Format(time.RFC3339Nano),
		ReadBytesTotal: &read, WrittenBytesTotal: &written, PublisherInstanceID: "one",
	})
}

func (b *bench) answer(mounted bool) {
	b.monitor.answered(checkResult{Status: service.Status{DaemonRunning: true, MountHealthy: mounted}, At: b.now})
}

// pass moves the clock on, second by second, and returns the last state.
func (b *bench) pass(span time.Duration, each func()) snapshot {
	var state snapshot
	for end := b.now.Add(span); !b.now.After(end); b.now = b.now.Add(time.Second) {
		if each != nil {
			each()
		}
		var notify bool
		if state, notify = b.monitor.refresh(b.now); notify {
			b.told++
		}
	}
	return state
}

func (b *bench) healthy() snapshot {
	original, onDisk := int64(3_000_000_000), int64(1_000_000_000)
	b.write("fs/status/storage.json", fskitstatus.Snapshot{LogicalBytes: &original, PhysicalBytes: &onDisk})
	b.answer(true)
	return b.pass(time.Minute, func() { b.sessions("healthy", uint64(b.now.Unix())*1000) })
}

func TestVerificationWarningClearsWhenTheFileIsReadable(t *testing.T) {
	b := newBench(t)
	b.healthy()
	language := NewLanguage("en", "en")
	for _, broken := range []bool{false, true, false} {
		progress := enroll.Progress{Enabled: true, Phase: enroll.PhaseIdle}
		want := ""
		if broken {
			progress.LastError, progress.ErrorKind = "retry", "storage"
			want = language.text("autoFoldStorageNeedsReview")
		}
		if err := enroll.SaveProgress(enroll.ProgressPath(b.monitor.store), progress); err != nil {
			t.Fatal(err)
		}
		state := b.pass(time.Second, nil)
		if got := language.foldProblem(state); state.Progress == nil || got != want || needsReview(state.Progress) != broken {
			t.Fatalf("broken=%t: problem=%q, progress=%+v", broken, got, state.Progress)
		}
	}
}

func TestAllIsWell(t *testing.T) {
	b := newBench(t)
	state := b.healthy()
	if !state.Connected || state.Health != Healthy || state.Problem != "" || state.Sizes.Saved() != 2_000_000_000 || *state.Sessions != 12 {
		t.Fatalf("%+v", state)
	}
	if state.Read == nil || *state.Read != 1000 || *state.Written != 0 {
		t.Fatalf("speeds %v %v", state.Read, state.Written)
	}
	if b.told != 0 || b.checks > 4 {
		t.Fatalf("told %d times, checked %d times", b.told, b.checks)
	}
	if len(b.monitor.history.Samples) == 0 || len(b.monitor.history.Incidents) != 0 {
		t.Fatalf("history %+v", b.monitor.history)
	}
}

func TestNothingInstalled(t *testing.T) {
	b := newBench(t)
	b.monitor.installed = func() bool { return false }
	if state := b.pass(5*time.Minute, nil); state.Connected || state.Health != Unknown || b.told != 0 || b.checks != 0 {
		t.Fatalf("%+v", state)
	}
}

// CodexFold repairs itself first. Only when that has not helped for five minutes
// is it a failure, and told once. A service that is silent is no different.
func TestTroubleIsToldOnceAfterFiveMinutes(t *testing.T) {
	for _, silent := range []bool{false, true} {
		b := newBench(t)
		b.healthy()
		b.answer(false)
		report := func() { b.sessions("healthy", 1) }
		if silent {
			b.monitor.answer, report = nil, nil
		}
		if state := b.pass(4*time.Minute+50*time.Second, report); state.Health != Recovering || state.blocked() || state.Problem != "service" || b.told != 0 {
			t.Fatalf("silent %t: %v %q, told %d times", silent, state.Health, state.Problem, b.told)
		}
		if state := b.pass(10*time.Minute, report); state.Health != Failed || !state.blocked() || b.told != 1 {
			t.Fatalf("silent %t: %v, told %d times", silent, state.Health, b.told)
		}
		b.answer(true)
		if state := b.pass(time.Minute, func() { b.sessions("healthy", 1) }); state.Health != Healthy {
			t.Fatal(state.Health)
		}
		if incidents := b.monitor.history.Incidents; len(incidents) != 1 || incidents[0].Recovered == 0 {
			t.Fatalf("%+v", incidents)
		}
	}
}

// Nobody but a person can install a package, so that is not waited for.
func TestAMissingPackageIsToldSoon(t *testing.T) {
	b := newBench(t)
	b.healthy()
	b.answer(false)
	busy := func() { b.sessions("healthy", 1) }
	b.monitor.missing = "fuse3"
	if state := b.pass(5*time.Second, busy); state.Health != Recovering || b.told != 0 {
		t.Fatalf("%v, told %d times", state.Health, b.told)
	}
	if state := b.pass(10*time.Second, busy); state.Health != Failed || state.Missing != "fuse3" || b.told != 1 {
		t.Fatalf("%v %q, told %d times", state.Health, state.Missing, b.told)
	}
	// It is there again, and the mount follows.
	b.monitor.missing = ""
	if state := b.pass(5*time.Second, busy); state.Health != Recovering || b.told != 1 {
		t.Fatalf("%v, told %d times", state.Health, b.told)
	}
	b.answer(true)
	if state := b.pass(time.Minute, busy); state.Health != Healthy || b.told != 1 {
		t.Fatalf("%v, told %d times", state.Health, b.told)
	}
}

// A repair that helps in time is never told.
func TestARepairIsNotTold(t *testing.T) {
	b := newBench(t)
	b.healthy()
	for range 5 {
		b.pass(4*time.Minute, nil)
		if state := b.pass(time.Minute, func() { b.sessions("healthy", 1) }); state.Health != Healthy || b.told != 0 {
			t.Fatalf("%v, told %d times", state.Health, b.told)
		}
	}
}

// Something needs attention only when a person can do something about it.
func TestNeedsAttentionOnlyOnAFullDisk(t *testing.T) {
	language, states := Language{Tag: "en"}, examples()
	both := states["failed"]
	both.Problem = "disk"
	states["disk and failed"] = both
	for name, state := range states {
		shown, err := json.Marshal([]any{language.view(state).Trouble, language.view(state).Status, language.menu(state), language.tooltip(state)})
		if err != nil {
			t.Fatal(err)
		}
		if said := strings.Contains(strings.ToLower(string(shown)), "attention"); said != (name == "disk") {
			t.Errorf("%s: %s", name, shown)
		}
	}
	if title, text := language.notice(states["failed"]); title != "Sessions unavailable" || text != "Nothing is lost. Please restart your computer." {
		t.Errorf("%q, %q", title, text)
	}
	if title, text := language.notice(states["no-package"]); title != "Sessions unavailable" || text != "Nothing is lost. Please install fuse3, and the sessions come back." {
		t.Errorf("%q, %q", title, text)
	}
	if title, text := language.notice(states["disk"]); title != "CodexFold needs attention" || text != language.text("diskSpaceExhausted") {
		t.Errorf("%q, %q", title, text)
	}
}

func TestWakingUpIsNoTrouble(t *testing.T) {
	b := newBench(t)
	b.healthy()
	b.now = b.now.Add(8 * time.Hour)
	if state := b.pass(20*time.Second, nil); state.Health > Unknown {
		t.Fatal(state.Health)
	}
	if state := b.pass(time.Minute, func() { b.sessions("healthy", 1) }); state.Health != Healthy || b.told != 0 {
		t.Fatalf("%v, told %d times", state.Health, b.told)
	}
}

func TestFullDisk(t *testing.T) {
	b := newBench(t)
	b.healthy()
	busy := func() { b.sessions("healthy", 1) }
	b.free = diskCritical - 1
	if state := b.pass(20*time.Second, busy); state.Problem != "disk" || state.Health != Failed || b.told != 1 {
		t.Fatalf("%v %q, told %d times", state.Health, state.Problem, b.told)
	}
	b.free = diskRecovered - 1
	if state := b.pass(20*time.Second, busy); state.Problem != "disk" {
		t.Fatal("a few freed bytes are not enough")
	}
	b.free = diskRecovered
	if state := b.pass(20*time.Second, busy); state.Health != Healthy {
		t.Fatal(state.Health)
	}
}

// A disk that gets full during a repair is said soon, and the repair goes on.
func TestFullDiskDuringARepair(t *testing.T) {
	b := newBench(t)
	b.healthy()
	b.answer(false)
	busy := func() { b.sessions("healthy", 1) }
	b.pass(time.Minute, busy)
	b.free = diskCritical - 1
	if state := b.pass(5*time.Second, busy); state.Health != Recovering {
		t.Fatal(state.Health)
	}
	if state := b.pass(20*time.Second, busy); state.Problem != "disk" || state.Health != Failed || state.blocked() || b.told != 1 {
		t.Fatalf("%v %q, blocked %t, told %d times", state.Health, state.Problem, state.blocked(), b.told)
	}
}

// The service has to read the settings this program writes.
func TestSettingsReachTheService(t *testing.T) {
	store := t.TempDir()
	for _, change := range [][2]string{{"enabled", "true"}, {"scope", "all"}, {"interval", "2h"}, {"idle", "6h"}, {"batch", "50"}} {
		if err := changeSetting(store, change[0], change[1], nil); err != nil {
			t.Fatal(err)
		}
	}
	control, err := enroll.LoadControl(policyPath(store))
	want := enroll.Control{Present: true, Enabled: true, Interval: 2 * time.Hour, StableFor: 6 * time.Hour, BatchSize: 50}
	if err != nil || control != want {
		t.Fatalf("%+v, %v", control, err)
	}
	if err := changeSetting(store, "color", "red", nil); err == nil {
		t.Fatal("an unknown setting was accepted")
	}

	// What was typed into the file stays when another setting changes.
	control.BatchSize, control.Interval, control.StableFor = 37, 45*time.Minute, 90*time.Minute
	if err := enroll.SaveControl(policyPath(store), control); err != nil {
		t.Fatal(err)
	}
	if err := changeSetting(store, "enabled", "false", nil); err != nil {
		t.Fatal(err)
	}
	if control, err = enroll.LoadControl(policyPath(store)); err != nil || control.Enabled ||
		control.BatchSize != 37 || control.Interval != 45*time.Minute || control.StableFor != 90*time.Minute {
		t.Fatalf("%+v, %v", control, err)
	}
}

func TestSettingThatIsNotSavedIsSaid(t *testing.T) {
	b := newBench(t)
	b.healthy()
	b.write("enrollment", "a file where the folder belongs")
	b.monitor.change("enabled", "true")
	state := b.pass(0, nil)
	if !state.Unsaved || state.Settings.Enabled {
		t.Fatalf("%+v", state.Settings)
	}
	if words := (Language{Tag: "en"}).foldState(state); words != wordTables["en"]["panelSaveFailed"] {
		t.Fatal(words)
	}
}

func TestHistoryStaysSmall(t *testing.T) {
	h, start := &history{}, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for minute := range 40 * 24 * 60 {
		h.record(sample{At: start.Add(time.Duration(minute) * time.Minute).UnixMilli(), OnDisk: int64(minute)})
	}
	now := start.Add(40*24*time.Hour - time.Minute)
	if count := len(h.Samples); count > 6*60+7*24*4+30*24+8 || h.Samples[count-1].At != now.UnixMilli() {
		t.Fatalf("%d samples", count)
	}
	if oldest := now.Sub(time.UnixMilli(h.Samples[0].At)); oldest > historyAge || oldest < historyAge-2*time.Hour {
		t.Fatal(oldest)
	}
	if drawn := h.between(now, historyAge, 240); len(drawn) != 240 || drawn[239].OnDisk != h.Samples[len(h.Samples)-1].OnDisk {
		t.Fatalf("%d drawn", len(drawn))
	}
}

func TestDiagnosticsHoldNothingPrivate(t *testing.T) {
	state := examples()["failed"]
	state.Store = "/home/someone/.codex/fold-store"
	state.Parts[0].Detail = `open /home/someone/.codex/sessions/2026/my plan.jsonl: token=abc123 at C:\Users\Someone\x`
	report := string(diagnostics(state, exampleHistory(time.Now()), "1", time.Now()))
	for _, private := range []string{"someone", "Someone", "my plan", "abc123"} {
		if strings.Contains(report, private) {
			t.Errorf("%q is in the report:\n%s", private, report)
		}
	}
}

// The tray menu leads to everything the window offers and says the same.
func TestMenu(t *testing.T) {
	language := Language{Tag: "en"}
	for name, state := range examples() {
		items := language.menu(state)
		if last := items[len(items)-1]; last.Action != "quit" || items[len(items)-2].Action != "open" {
			t.Errorf("%s ends with %+v", name, last)
		}
		for index, item := range items {
			if !item.Separator && item.Text == "" || item.Separator && (index == 0 || items[index-1].Separator) {
				t.Errorf("%s: line %d is %+v", name, index, item)
			}
		}
		if language.tooltip(state) == "" {
			t.Errorf("%s has no tooltip", name)
		}
	}
	if text := language.menu(examples()["ok"])[0].Text; text != "Space saved 46.26 GB" {
		t.Error(text)
	}
}

// After setting up nothing is folded for a while, whether there are sessions or
// not, and zero says nothing.
func TestNothingFoldedYet(t *testing.T) {
	english, state := Language{"en", "en"}, examples()["new"]
	for name, state := range map[string]snapshot{"no sessions": state, "sessions as they were": examples()["waiting"]} {
		shown := english.view(state)
		if shown.Sizes != nil || shown.Empty == nil || *shown.Empty != (emptyView{"No folded sessions yet", "Sessions fold automatically after 1 hour of inactivity."}) {
			t.Errorf("%s: %+v", name, shown.Empty)
		}
		if english.menu(state)[0].Text != "No folded sessions yet" || english.tooltip(state) != "No folded sessions yet" {
			t.Error(name, english.menu(state)[0].Text, english.tooltip(state))
		}
	}
	folded := examples()["waiting"]
	if *folded.Sessions = 1; english.view(folded).Sizes == nil {
		t.Error("one session is folded, and that is not said")
	}
	for _, settings := range []Settings{{Idle: "1h"}, {Enabled: true, Idle: "1h", ArchivedOnly: true}} {
		if state.Settings = settings; english.view(state).Empty.Detail != "" {
			t.Errorf("%+v promises something", settings)
		}
	}
	for _, idle := range idleChoices {
		if english.whenFoldingBegins(Settings{Enabled: true, Idle: idle}) == english.text("nothingFoldedDetail", "idle") || idleWords[idle] == "" {
			t.Error("no words for", idle)
		}
	}
}
