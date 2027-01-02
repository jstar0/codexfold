package desktop

import (
	"path/filepath"
	"slices"
	"time"

	"github.com/jstar0/codexfold/internal/fskitstatus"
	"github.com/jstar0/codexfold/internal/service"
)

// Health is ordered from good to bad. The history file stores the number.
type Health int

const (
	Healthy Health = iota
	Unknown
	Recovering
	Failed
)

func (h Health) String() string { return [...]string{"healthy", "unknown", "recovering", "failed"}[h] }

const (
	// The service writes its state every second.
	freshFor = 10 * time.Second
	// CodexFold repairs the service and the mount by itself, and nobody can do
	// anything meanwhile. It is a failure when that has not helped for this long.
	blockedAfter = 5 * time.Minute
	// Only a person can make room on a full disk or install a missing package, so
	// that is said soon.
	personNeededAfter = 10 * time.Second
	// After a start or a wake every report is as old as the sleep.
	settlesIn = 30 * time.Second

	diskCritical  = 16 << 20
	diskRecovered = 64 << 20
)

// foldProgress is enrollment/status.json.
type foldProgress struct {
	Enabled      bool   `json:"enabled"`
	Interval     string `json:"interval"`
	StableFor    string `json:"stable_for"`
	ArchivedOnly bool   `json:"archived_only"`
	Phase        string `json:"phase"`
	ManagedCount int    `json:"managed_count"`
	WaitingCount int    `json:"waiting_count"`
	WaitingKnown bool   `json:"waiting_known"`
	LastError    string `json:"last_error"`
	ErrorKind    string `json:"error_kind"`
	UpdatedAt    string `json:"updated_at"`
}

func (p *foldProgress) working() bool {
	switch p.Phase {
	case "checking", "folding", "packing", "migrating", "reclaiming":
		return true
	}
	return false
}

// checkResult is one answer of "codexfold fs service status".
type checkResult struct {
	service.Status
	Err string // why there is no answer
	At  time.Time
}

// snapshot is what is true at one moment. Nothing in it is worked out from
// session files; every number is one the service wrote.
type snapshot struct {
	Store     string
	Connected bool
	Health    Health
	Parts     []part
	Problem   string // "", "disk", "service" or "sessions"
	Missing   string // a package without which nothing can be mounted

	Sizes    *sizes
	Sessions *int
	Read     *float64
	Written  *float64

	Progress *foldProgress
	Settings Settings
	Unsaved  bool // the last change of a setting was not written

	Managed *fskitstatus.Snapshot
	Check   *checkResult
	Free    int64
}

// nothingFolded is also true when there are many sessions, all of them still as
// they were. The sizes count those as well.
func (s snapshot) nothingFolded() bool {
	return s.Sizes != nil && s.Sizes.Saved() == 0 && (s.Sessions == nil || *s.Sessions == 0)
}

type part struct {
	Name   string // a word: frontend, managed or daemon
	Health Health
	Detail string
}

type sizes struct{ Original, OnDisk int64 }

func (s sizes) Saved() int64 { return max(0, s.Original-s.OnDisk) }

// monitor turns the files the service writes into snapshots. It remembers what
// one reading cannot show: how long something is wrong, and speeds.
type monitor struct {
	store     string
	installed func() bool
	check     func() // asks the service; the answer arrives in answered
	free      func(string) (int64, error)

	history  history
	recorded bool // history holds something its file does not

	lastTick, settled time.Time
	wrongSince        time.Time // something is being repaired
	diskSince         time.Time
	asked             time.Time
	answer            *checkResult
	missing           string
	managed           *fskitstatus.Snapshot
	diskFull          bool
	totals            *totals
	read, written     *float64
	unsaved           bool
}

type totals struct {
	publisher     string
	at            time.Time
	read, written uint64
}

func (m *monitor) statusPath(name string) string {
	return filepath.Join(m.store, "fs", "status", name+".json")
}

// refresh reads everything once. notify is true when a failure begins that
// nobody has been told about.
func (m *monitor) refresh(now time.Time) (state snapshot, notify bool) {
	if m.lastTick.IsZero() || now.Sub(m.lastTick) > freshFor || now.Before(m.lastTick) {
		m.settled = now.Add(settlesIn)
		m.wrongSince, m.diskSince = time.Time{}, time.Time{}
	}
	m.lastTick = now

	var managed, storage fskitstatus.Snapshot
	if readJSON(m.statusPath("managed"), &managed) {
		m.managed = &managed
	}
	state = snapshot{Store: m.store, Managed: m.managed, Check: m.answer, Missing: m.missing, Unsaved: m.unsaved}
	if readJSON(m.statusPath("storage"), &storage) && storage.LogicalBytes != nil && storage.PhysicalBytes != nil {
		state.Sizes = &sizes{Original: *storage.LogicalBytes, OnDisk: *storage.PhysicalBytes}
	}
	var progress foldProgress
	if readJSON(filepath.Join(m.store, "enrollment", "status.json"), &progress) {
		state.Progress = &progress
	}
	state.Settings = currentSettings(readPolicy(m.store), state.Progress)

	fresh := false
	if m.managed != nil {
		state.Sessions = m.managed.ManagedSessions
		if at, err := time.Parse(time.RFC3339Nano, m.managed.UpdatedAt); err == nil {
			fresh = now.Sub(at).Abs() <= freshFor
			m.speed(m.managed, at)
		}
	}
	if !fresh {
		m.read, m.written = nil, nil
	}
	state.Read, state.Written = m.read, m.written

	installed := m.installed()
	state.Connected = fresh || installed && (m.managed != nil || state.Sizes != nil)
	if !state.Connected {
		m.wrongSince, m.diskSince = time.Time{}, time.Time{}
		state.Health = Unknown
		return state, false
	}
	m.judge(&state, now, fresh)
	m.ask(now, installed, fresh && state.Health == Healthy)

	switch state.Health {
	case Failed:
		// One that is still open was there before this program started, or
		// changed its cause; the person already knows.
		if !m.history.open() {
			m.history.begin(state.Problem, m.wrongFrom())
			m.recorded, notify = true, true
		}
	case Healthy:
		if m.history.open() {
			m.history.end(now)
			m.recorded = true
		}
	}
	if state.Sizes != nil && m.history.record(sample{
		At: now.UnixMilli(), Health: state.Health, Sessions: state.Sessions,
		Original: state.Sizes.Original, OnDisk: state.Sizes.OnDisk, Read: state.Read, Written: state.Written,
	}) {
		m.recorded = true
	}
	return state, notify
}

// judge fills in the parts and the overall health.
func (m *monitor) judge(state *snapshot, now time.Time, fresh bool) {
	sessions := part{Name: "managed", Health: Unknown}
	daemon := part{Name: "daemon", Health: Unknown}
	access := part{Name: "frontend", Health: Unknown}
	if fresh {
		daemon.Health = Healthy
		sessions.Health = reportedHealth(m.managed.State)
		sessions.Detail = m.managed.Detail
	}
	if answer := m.answer; answer != nil {
		access.Detail, daemon.Detail = answer.MountError, answer.DaemonError
		switch {
		case answer.Err != "":
			access.Health, access.Detail = Recovering, answer.Err
		case answer.MountHealthy:
			access.Health = Healthy
		default:
			access.Health = Recovering
		}
		if !fresh && answer.Err == "" && !answer.DaemonRunning {
			daemon.Health = Recovering
		}
	}

	free, err := m.free(m.store)
	if err == nil {
		m.diskFull = free < diskCritical || m.diskFull && free < diskRecovered
	}
	state.Free = free

	wrong := !fresh || sessions.Health >= Recovering || daemon.Health >= Recovering || access.Health >= Recovering
	settling := now.Before(m.settled)
	if !wrong && !m.diskFull {
		m.settled = now
	}
	since(&m.wrongSince, wrong && !settling, now)
	since(&m.diskSince, m.diskFull && !settling, now)
	blocked := lasts(m.wrongSince, now, blockedAfter) || m.missing != "" && lasts(m.wrongSince, now, personNeededAfter)

	state.Parts = []part{access, sessions, daemon}
	for index := range state.Parts {
		one := &state.Parts[index]
		switch {
		case settling:
			one.Health = min(one.Health, Unknown)
		case one.Health == Unknown && !fresh, one.Health == Recovering:
			one.Health = Recovering
			if blocked {
				one.Health = Failed
			}
		}
		state.Health = max(state.Health, one.Health)
	}
	if settling {
		return
	}
	switch {
	case m.diskFull:
		state.Problem, state.Health = "disk", max(state.Health, Recovering)
		if lasts(m.diskSince, now, personNeededAfter) {
			state.Health = Failed
		}
	case state.Health >= Recovering && fresh && access.Health == Healthy:
		state.Problem = "sessions"
	case state.Health >= Recovering:
		state.Problem = "service"
	}
}

func (m *monitor) wrongFrom() time.Time {
	if m.wrongSince.IsZero() || !m.diskSince.IsZero() && m.diskSince.Before(m.wrongSince) {
		return m.diskSince
	}
	return m.wrongSince
}

// blocked tells whether sessions cannot be opened although everything was tried.
func (s snapshot) blocked() bool {
	return slices.ContainsFunc(s.Parts, func(one part) bool { return one.Health == Failed })
}

func since(start *time.Time, holds bool, now time.Time) {
	if !holds {
		*start = time.Time{}
	} else if start.IsZero() {
		*start = now
	}
}

func lasts(start, now time.Time, span time.Duration) bool {
	return !start.IsZero() && now.Sub(start) >= span
}

// ask has the service checked once a minute while all is well, and every five
// seconds while it is not. The heartbeat alone cannot show that a file opens.
func (m *monitor) ask(now time.Time, installed, well bool) {
	every := 5 * time.Second
	if well {
		every = time.Minute
	}
	if installed && (m.asked.IsZero() || now.Sub(m.asked) >= every) {
		m.asked = now
		m.check()
	}
}

func (m *monitor) answered(result checkResult) { m.answer = &result }

func (m *monitor) speed(report *fskitstatus.Snapshot, at time.Time) {
	if report.ReadBytesTotal == nil || report.WrittenBytesTotal == nil {
		m.totals = nil
		return
	}
	next := &totals{publisher: report.PublisherInstanceID, at: at, read: *report.ReadBytesTotal, written: *report.WrittenBytesTotal}
	last := m.totals
	if last != nil && last.at.Equal(at) {
		return
	}
	m.totals, m.read, m.written = next, nil, nil
	if last == nil || last.publisher != next.publisher || !at.After(last.at) || next.read < last.read || next.written < last.written {
		return
	}
	seconds := at.Sub(last.at).Seconds()
	read, written := float64(next.read-last.read)/seconds, float64(next.written-last.written)/seconds
	m.read, m.written = &read, &written
}

func reportedHealth(state string) Health {
	switch state {
	case "healthy", "ok", "ready", "running", "available":
		return Healthy
	case "recovering", "degraded", "starting", "waiting", "retrying",
		"failed", "failure", "critical", "error", "unhealthy", "unavailable", "stopped":
		return Recovering
	}
	return Unknown
}

func (m *monitor) change(name, value string) {
	var progress foldProgress
	var known *foldProgress
	if readJSON(filepath.Join(m.store, "enrollment", "status.json"), &progress) {
		known = &progress
	}
	m.unsaved = changeSetting(m.store, name, value, known) != nil
}
