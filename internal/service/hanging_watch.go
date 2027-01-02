package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"
)

// HangingWatch ends a service that hangs, so that the system starts the next
// one. It does not ask why it hangs: the next cause may be one that nobody has
// seen yet. It runs in another process than the service.
type HangingWatch struct {
	// Limit is how long the service may give no sign of life. Zero means as long
	// as on macOS.
	Limit time.Duration
	// Mounted reads the list of mounts and never the mount.
	Mounted func() (bool, error)
	// Ask asks the mount for something and does not wait. The channel is closed
	// when it has answered.
	Ask func() (answered <-chan struct{}, giveUp func(), err error)
	// Progress changes when the service runs, and is empty when that is not known.
	Progress func() string
	// OpenFile says which program has a file open in the mount, if any.
	OpenFile func() (string, error)
	// End ends the service, and its mount with it.
	End func() error
	// RecordPath remembers how often that did not help. The next service has
	// another watch.
	RecordPath string
	Event      func(string)

	answered      <-chan struct{}
	giveUp        func()
	progress      string
	silentSince   time.Time
	answeredSince time.Time
	searched      chan openFileResult
	said          string
}

type openFileResult struct {
	who string
	err error
}

// hangingRecord is there from the first time a service was ended until one has
// answered for as long as the limit.
type hangingRecord struct {
	Times int       `json:"times"`
	Last  time.Time `json:"last"`
}

// Run watches until ctx is done.
func (w *HangingWatch) Run(ctx context.Context) {
	if w.Limit <= 0 {
		w.Limit = defaultSilenceLimit
	}
	for {
		pause := w.look(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

// look asks once, ends the service if it is time to, and returns when to look
// again.
func (w *HangingWatch) look(ctx context.Context) time.Duration {
	begun := time.Now()
	mounted, err := w.Mounted()
	if err != nil {
		w.say(fmt.Sprintf("read the list of mounts: %v", err))
		return w.Limit / 3
	}
	if w.alive(ctx, mounted) {
		w.silentSince, w.said = time.Time{}, ""
		if !mounted {
			w.answeredSince = time.Time{}
		} else if w.answeredSince.IsZero() {
			w.answeredSince = begun
		} else if time.Since(w.answeredSince) >= w.Limit {
			_ = os.Remove(w.RecordPath)
		}
		return w.Limit / 3
	}
	if ctx.Err() != nil {
		return 0
	}
	w.answeredSince = time.Time{}
	if w.silentSince.IsZero() {
		w.silentSince = begun
	}
	again := w.Limit / 9
	if time.Since(w.silentSince) < w.Limit {
		return again
	}
	record := w.record()
	// What did not help is used less and less often: 3, 6, 12, 24 and 48 minutes
	// apart. A time in the future only says that the clock was changed.
	if since := time.Since(record.Last); record.Times != 0 && since >= 0 && since < w.Limit<<min(record.Times-1, 4) {
		return again
	}
	if mounted {
		who, err := w.openFile()
		if err != nil {
			w.say(fmt.Sprintf("the service hangs and stays, because it is not known whether a program has a file open: %v", err))
			return again
		}
		if who != "" {
			w.say(fmt.Sprintf("the service hangs and stays until the file is closed that %s has open", who))
			return again
		}
	}
	w.remember(hangingRecord{Times: record.Times + 1, Last: time.Now().UTC()})
	// The last look, because the one question may have been lost in another way,
	// and a disk that hangs may have kept this process waiting as well.
	w.forgetQuestion()
	if w.alive(ctx, mounted) || ctx.Err() != nil {
		return 0
	}
	w.Event(fmt.Sprintf("the service gave no sign of life for %s and is ended", time.Since(w.silentSince).Round(time.Second)))
	if err := w.End(); err != nil {
		w.Event(err.Error())
	}
	return again
}

// alive looks for a sign of life. Without a mount, which takes long with a big
// store, the service only has to do something.
func (w *HangingWatch) alive(ctx context.Context, mounted bool) bool {
	if !mounted {
		w.forgetQuestion()
		before := w.progress
		w.progress = w.Progress()
		return w.progress == "" || w.progress != before
	}
	w.progress = ""
	if w.answered == nil {
		answered, giveUp, err := w.Ask()
		if err != nil {
			w.say(fmt.Sprintf("ask the mount: %v", err))
			return true // It is not known, so nothing is done.
		}
		w.answered, w.giveUp = answered, giveUp
	}
	// One question at a time. A program that asks may get stuck in the mount, and
	// they must not pile up.
	select {
	case <-w.answered:
		w.answered, w.giveUp = nil, nil
		return true
	case <-ctx.Done():
	case <-time.After(w.Limit / 9):
	}
	return false
}

func (w *HangingWatch) forgetQuestion() {
	if w.answered != nil {
		w.giveUp()
		w.answered, w.giveUp = nil, nil
	}
}

// openFile never waits for long, and never searches twice at the same time.
func (w *HangingWatch) openFile() (string, error) {
	if w.searched == nil {
		searched := make(chan openFileResult, 1)
		w.searched = searched
		go func() {
			who, err := w.OpenFile()
			searched <- openFileResult{who, err}
		}()
	}
	select {
	case result := <-w.searched:
		w.searched = nil
		return result.who, result.err
	case <-time.After(w.Limit / 9):
		return "", errors.New("the system does not say")
	}
}

func (w *HangingWatch) say(text string) {
	if text != w.said {
		w.said = text
		w.Event(text)
	}
}

func (w *HangingWatch) record() (record hangingRecord) {
	data, err := os.ReadFile(w.RecordPath)
	if err != nil || json.Unmarshal(data, &record) != nil || record.Times < 0 {
		return hangingRecord{}
	}
	return record
}

// remember may fail, for example on a full disk. The next break is then not
// longer than the last one, which is never shorter than the limit.
func (w *HangingWatch) remember(record hangingRecord) {
	data, err := json.Marshal(record)
	if err == nil {
		err = os.WriteFile(w.RecordPath, append(data, '\n'), 0o600)
	}
	if err != nil {
		w.Event(fmt.Sprintf("remember that the service was ended: %v", err))
	}
}
