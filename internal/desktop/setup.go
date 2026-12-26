package desktop

import (
	"encoding/json"
	"os/exec"
	"strings"
)

// setup is the first page: a person's own sessions, what is still missing, two
// choices and one button. "codexfold setup" knows and does everything; this
// remembers what it said and what the person chose.
type setup struct {
	phase   setupPhase
	status  *setupStatus
	count   *setupCount
	counted bool // or it could not be counted

	fold, compressionOff bool
	needs                string // a package that was missing when the page opened
	result               setupResult
	tray                 bool // the last page can point at the icon
	seen                 bool // the strip opens once
}

type setupPhase string

const (
	setupUnknown setupPhase = ""     // nobody has said yet whether it is needed
	setupNever   setupPhase = "none" // it is set up, or cannot be
	setupReady   setupPhase = "ready"
	setupWorking setupPhase = "working"
	setupDone    setupPhase = "done"
	setupFailed  setupPhase = "failed"
)

// These three are what the command prints.

type setupStatus struct {
	Active           bool     `json:"active"`
	Supported        bool     `json:"supported"`
	Missing          string   `json:"missing"`
	Codex            string   `json:"codex"`
	CodexIn          []string `json:"codex_in"`
	CodexCompression string   `json:"codex_compression"`
	AutoFold         bool     `json:"auto_fold"`
}

type setupCount struct {
	Bytes int64 `json:"bytes"`
	Files int64 `json:"files"`
}

type setupResult struct {
	Active            bool   `json:"active"`
	Problem           string `json:"problem"`
	Detail            string `json:"detail"`
	CompressionFailed bool   `json:"compression_failed"`
}

// shown is true while the window belongs to setting up.
func (s *setup) shown() bool { return s.phase != setupUnknown && s.phase != setupNever }

// settled is true when nothing the person does elsewhere changes the page.
func (s *setup) settled() bool {
	return s.phase == setupNever || s.phase == setupWorking || s.phase == setupDone
}

// looked takes the answer of "setup status", or none.
func (s *setup) looked(output []byte) {
	if s.settled() {
		return // it began in the meantime
	}
	var status setupStatus
	if json.Unmarshal(output, &status) != nil {
		if s.phase == setupUnknown {
			s.phase = setupNever // then this page could not set anything up either
		} else {
			s.status = nil
		}
		return
	}
	if s.phase == setupUnknown {
		if status.Active || !status.Supported {
			s.phase = setupNever
			return
		}
		s.phase, s.fold, s.compressionOff, s.needs = setupReady, status.AutoFold, true, status.Missing
	}
	if status.Active { // somebody did it in a terminal
		s.phase = setupNever
		return
	}
	s.status = &status
	if s.phase == setupFailed && (s.result.Problem == "codex_open" && status.Codex == "closed" || s.result.Problem == "missing_package" && status.Missing == "") {
		s.phase = setupReady // what it asked for is done
	}
}

func (s *setup) sized(output []byte) {
	var count setupCount
	if json.Unmarshal(output, &count) == nil {
		s.count = &count
	}
	s.counted = true
}

func (s *setup) canStart() bool {
	return (s.phase == setupReady || s.phase == setupFailed) && s.status != nil && s.status.Missing == "" && s.status.Codex == "closed"
}

// offersCompression is false when it is off already or Codex's settings cannot
// be changed. With automatic folding off nothing would take over from it.
func (s *setup) offersCompression() bool {
	return s.fold && s.status != nil && (s.status.CodexCompression == "on" || s.status.CodexCompression == "unset")
}

func (s *setup) choose(name string, on bool) {
	switch name {
	case "fold":
		s.fold = on
	case "compression":
		s.compressionOff = on
	}
}

// start returns what to run, or nothing when it cannot start.
func (s *setup) start() []string {
	if !s.canStart() {
		return nil
	}
	arguments := []string{"setup", "start", "--apply", "--json", "--auto-fold=" + map[bool]string{true: "true", false: "false"}[s.fold]}
	if s.offersCompression() && s.compressionOff {
		arguments = append(arguments, "--codex-compression-off")
	}
	s.phase = setupWorking
	return arguments
}

// ended takes the answer of "setup start". Without one nobody knows how far it
// came, so the page says the careful thing.
func (s *setup) ended(output []byte) {
	s.result = setupResult{}
	if json.Unmarshal(output, &s.result) != nil || !s.result.Active && s.result.Problem == "" {
		s.result = setupResult{Problem: "unfinished"}
	}
	s.phase = setupFailed
	if s.result.Active {
		s.phase = setupDone
	}
}

// closed is called when the window is gone. Setting up goes on without it, and
// choices that were not used yet are kept.
func (s *setup) closed() {
	switch s.phase {
	case setupWorking:
	case setupReady, setupFailed:
		s.phase, s.seen = setupReady, true
	default:
		*s = setup{}
	}
}

// installCommand is how this system installs a package, if it is one we know.
func installCommand(name string) string {
	for _, known := range [][2]string{{"apt", "install"}, {"dnf", "install"}, {"zypper", "install"}, {"pacman", "-S"}} {
		if _, err := exec.LookPath(known[0]); err == nil {
			return "sudo " + known[0] + " " + known[1] + " " + name
		}
	}
	return ""
}

type setupView struct {
	Phase setupPhase `json:"phase"`
	Seen  bool       `json:"seen"`
	Strip *printView `json:"strip,omitempty"` // nothing while it counts
	Steps []stepView `json:"steps"`
	Fold  bool       `json:"fold"`
	// Compression is missing when there is nothing to ask.
	Compression *bool  `json:"compression,omitempty"`
	CanStart    bool   `json:"canStart"`
	Problem     string `json:"problem,omitempty"`
	Detail      string `json:"detail,omitempty"`
	Hint        string `json:"hint,omitempty"` // of the last page; %s is the icon
}

// printView is what is printed on the strip.
type printView struct {
	Label  string `json:"label"`
	Amount string `json:"amount"`
	Count  string `json:"count"`
}

type stepView struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Done  bool   `json:"done"`
	Text  string `json:"text"`
	// Command is one the person can copy into a terminal.
	Command string `json:"command,omitempty"`
}

func (l Language) setup(s *setup) *setupView {
	shown := &setupView{Phase: s.phase, Seen: s.seen, Steps: []stepView{}, Fold: s.fold, CanStart: s.canStart()}
	switch {
	case s.count != nil && s.count.Bytes > 0:
		shown.Strip = &printView{l.text("setupSessions"), sizeText(s.count.Bytes), l.text("setupFiles", groupDigits(s.count.Files))}
	case s.count != nil:
		shown.Strip = &printView{Label: l.text("setupSessions"), Amount: l.text("setupNoSessions")}
	case s.counted:
		shown.Strip = &printView{Label: l.text("setupCountFailed")}
	}
	if s.phase == setupDone {
		place := map[bool]string{true: "setupDoneTray", false: "setupDoneList"}[s.tray]
		switch {
		case s.result.CompressionFailed:
			shown.Hint = l.text(place + "Compression")
		case !s.fold:
			shown.Hint = l.text(place + "Off")
		default:
			shown.Hint = l.text(place)
		}
		return shown
	}
	if s.needs != "" {
		step := stepView{ID: "package", Label: l.text("setupPackage", s.needs)}
		if s.status != nil && s.status.Missing == "" {
			step.Done, step.Text = true, l.text("setupPackageDone")
		} else {
			step.Command = installCommand(s.needs)
		}
		shown.Steps = append(shown.Steps, step)
	}
	step := stepView{ID: "codex", Label: l.text("setupQuitCodex")}
	if s.status != nil {
		switch s.status.Codex {
		case "closed":
			step.Done, step.Text = true, l.text("setupCodexClosed")
		case "open":
			step.Text = l.text("setupCodexIsOpen")
			if len(s.status.CodexIn) != 0 {
				step.Text = l.text("setupCodexIsOpenIn", strings.Join(s.status.CodexIn, map[bool]string{true: ", ", false: "、"}[l.Tag == "en"]))
			}
		}
	}
	shown.Steps = append(shown.Steps, step)
	if s.offersCompression() {
		shown.Compression = &s.compressionOff
	}
	if s.phase == setupFailed {
		shown.Detail = s.result.Detail
		switch s.result.Problem {
		case "codex_open":
			shown.Problem = l.text("setupFailedCodexOpen")
		case "missing_package":
			shown.Problem = l.text("setupFailedPackage", s.result.Detail)
		case "service":
			shown.Problem = l.text("setupFailedService")
		case "folders":
			shown.Problem = l.text("setupFailedFolders")
		default:
			shown.Problem = l.text("setupFailedUnfinished")
		}
	}
	return shown
}

// compressionView is the switch for Codex's own compression. Codex keeps the
// setting, so it is read again whenever the window comes to the front.
type compressionView struct {
	Off  bool   `json:"off"`
	Note string `json:"note,omitempty"`
}

type compressionAnswer struct {
	State    string `json:"state"`
	Changed  bool   `json:"changed"`
	Writable bool   `json:"writable"`
}

// compressionNow is nothing when the setting cannot be read or changed. An
// answer to a change also says when it counts, or that it was not saved.
func (l Language) compressionNow(before *compressionView, output []byte, change bool) *compressionView {
	var answer compressionAnswer
	if json.Unmarshal(output, &answer) != nil {
		if !change || before == nil {
			return nil
		}
		return &compressionView{Off: before.Off, Note: l.text("panelSaveFailed")}
	}
	if !answer.Writable {
		return nil
	}
	now := &compressionView{Off: answer.State == "off"}
	if change && answer.Changed {
		now.Note = l.text("codexCompressionRestart")
	} else if before != nil && before.Off == now.Off {
		now.Note = before.Note
	}
	return now
}
