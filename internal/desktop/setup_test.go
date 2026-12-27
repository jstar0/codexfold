package desktop

import (
	"slices"
	"testing"
)

const readyStatus = `{"active":false,"supported":true,"codex":"closed","codex_compression":"unset","auto_fold":true}`

func TestSetupIsOnlyForThoseWhoNeedIt(t *testing.T) {
	for name, one := range map[string]struct {
		status string
		want   setupPhase
	}{
		"new":           {readyStatus, setupReady},
		"set up":        {`{"active":true,"supported":true,"codex":"closed"}`, setupNever},
		"not supported": {`{"active":false,"supported":false,"codex":"closed"}`, setupNever},
		"no answer":     {``, setupNever},
	} {
		var s setup
		if s.shown() || s.settled() {
			t.Error("a page before anybody was asked")
		}
		s.looked([]byte(one.status))
		if s.phase != one.want {
			t.Errorf("%s: %q, want %q", name, s.phase, one.want)
		}
	}
}

func TestSetupStartsWhenNothingIsMissing(t *testing.T) {
	var s setup
	s.looked([]byte(`{"supported":true,"missing":"fuse3","codex":"open","codex_in":["Code"],"codex_compression":"on","auto_fold":true}`))
	if s.canStart() || s.start() != nil {
		t.Error("started without a package and with Codex open")
	}
	english := Language{"en", "en"}
	if steps := english.setup(&s).Steps; len(steps) != 2 || steps[0].Done || steps[1].Done || steps[1].Text != "Running: Code" {
		t.Errorf("%+v", steps)
	}
	s.looked([]byte(`{"supported":true,"codex":"unknown","codex_compression":"on","auto_fold":true}`))
	if s.canStart() {
		t.Error("unknown is not closed")
	}
	s.looked(nil)
	if s.canStart() || !s.shown() {
		t.Error("without an answer nothing can start, and the page stays")
	}
	s.looked([]byte(readyStatus))
	if steps := english.setup(&s).Steps; len(steps) != 2 || !steps[0].Done || !steps[1].Done {
		t.Errorf("a step that is done keeps its row: %+v", steps)
	}
	if got, want := s.start(), []string{"setup", "start", "--apply", "--json", "--auto-fold=true", "--codex-compression-off"}; !slices.Equal(got, want) {
		t.Error(got)
	}
	if s.phase != setupWorking || s.start() != nil {
		t.Error("it can only start once")
	}
	s.looked([]byte(`{"active":true,"supported":true,"codex":"closed"}`))
	s.closed()
	if s.phase != setupWorking {
		t.Error("it goes on when the window is closed")
	}
	s.ended([]byte(`{"active":true}`))
	if page := english.setup(&s); page.Phase != setupDone || page.Hint == "" || len(page.Steps) != 0 {
		t.Errorf("%+v", page)
	}
	if s.closed(); s.shown() {
		t.Error("the last page came back")
	}
}

func TestSetupChoices(t *testing.T) {
	for name, one := range map[string]struct {
		state, choose string
		want          string
	}{
		"both":              {"unset", "", "--auto-fold=true --codex-compression-off"},
		"kept on":           {"on", "compression", "--auto-fold=true"},
		"off already":       {"off", "", "--auto-fold=true"},
		"cannot be changed": {"unknown", "", "--auto-fold=true"},
		// Nothing would take over from Codex's compression.
		"no folding": {"on", "fold", "--auto-fold=false"},
	} {
		var s setup
		s.looked([]byte(`{"supported":true,"codex":"closed","auto_fold":true,"codex_compression":"` + one.state + `"}`))
		if one.choose != "" {
			s.choose(one.choose, false)
		}
		got := s.start()[4:]
		if want := map[bool][]string{true: {"--auto-fold=true", "--codex-compression-off"}, false: {one.want}}[name == "both"]; !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}

func TestSetupSaysWhatFailed(t *testing.T) {
	english := Language{"en", "en"}
	for output, want := range map[string]string{
		`{"active":false,"problem":"codex_open","detail":"x"}`:    "setupFailedCodexOpen",
		`{"active":false,"problem":"service","detail":"x"}`:       "setupFailedService",
		`{"active":false,"problem":"folders","detail":"x"}`:       "setupFailedFolders",
		`{"active":false,"problem":"unfinished","detail":"x"}`:    "setupFailedUnfinished",
		`{"active":false,"problem":"something new","detail":"x"}`: "setupFailedUnfinished",
		`{"active":false}`: "setupFailedUnfinished",
		`panic: runtime`:   "setupFailedUnfinished",
		``:                 "setupFailedUnfinished",
	} {
		s := setup{}
		s.looked([]byte(readyStatus))
		s.start()
		s.ended([]byte(output))
		page := english.setup(&s)
		if page.Phase != setupFailed || page.Problem != english.text(want) || !page.CanStart {
			t.Errorf("%q: %+v", output, page)
		}
		// What it asked for is done, so it is of no use any more.
		s.looked([]byte(readyStatus))
		if gone := s.phase == setupReady; gone != (want == "setupFailedCodexOpen") {
			t.Errorf("%q: the message is gone: %v", output, gone)
		}
	}
}

func TestSetupNumbers(t *testing.T) {
	english := Language{"en", "en"}
	var s setup
	if english.setup(&s).Strip != nil {
		t.Error("numbers before they were counted")
	}
	s.sized([]byte(`{"bytes":41200000000,"files":2846}`))
	if got := *english.setup(&s).Strip; got != (printView{"Your Codex sessions", "41.2 GB", "2,846 files"}) {
		t.Error(got)
	}
	s = setup{}
	s.sized([]byte(`{"bytes":0,"files":0}`))
	if got := *english.setup(&s).Strip; got.Amount != "None yet" {
		t.Error(got)
	}
	// A folder that cannot be read must not look like an empty one.
	s = setup{}
	s.sized(nil)
	if got := *english.setup(&s).Strip; got.Amount != "" || got.Label != "Couldn’t read the session sizes" {
		t.Error(got)
	}
}

func TestCompressionSwitch(t *testing.T) {
	english := Language{"en", "en"}
	answer := func(state, changed, writable string) []byte {
		return []byte(`{"state":"` + state + `","changed":` + changed + `,"writable":` + writable + `}`)
	}
	now := english.compressionNow(nil, answer("unset", "false", "true"), false)
	if now == nil || now.Off || now.Note != "" {
		t.Errorf("%+v", now)
	}
	off := english.compressionNow(now, answer("off", "true", "true"), true)
	if !off.Off || off.Note != "Takes effect when you reopen Codex." {
		t.Errorf("%+v", off)
	}
	if again := english.compressionNow(off, answer("off", "false", "true"), false); again.Note != off.Note {
		t.Error("the note went away while it still counts")
	}
	if other := english.compressionNow(off, answer("on", "false", "true"), false); other.Off || other.Note != "" {
		t.Errorf("somebody else changed it: %+v", other)
	}
	if failed := english.compressionNow(now, nil, true); failed.Off || failed.Note != english.text("panelSaveFailed") {
		t.Errorf("%+v", failed)
	}
	if english.compressionNow(now, answer("on", "false", "false"), false) != nil || english.compressionNow(now, nil, false) != nil {
		t.Error("a switch for something nobody can change")
	}
}
