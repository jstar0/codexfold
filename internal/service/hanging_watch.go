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
	// Ask asks the mount for something and does not wait. The channel gets one
	// answer: true from a service, and false from a mount whose service is gone.
	// The next service only takes that one away while it starts.
	Ask func() (answered <-chan bool, giveUp func(), err error)
	// Progress changes when the service runs, and is empty when that is not known.
	Progress func() string
	// Processor is how much processor time the service has used.
	Processor func() time.Duration
	// OpenFile says which program has a file open in the mount, if any.
	OpenFile func() (string, error)
	// End ends the service, and its mount with it.
	End func() error
	// RecordPath remembers how often that did not help. The next service has
	// another watch.
	RecordPath string
	Event      func(string)

	answered      <-chan bool
	giveUp        func()
	progress      string
	processor     time.Duration
	lookedAt      time.Time
	silentSince   time.Time
	busyAt        time.Time // the last time that it was silent and worked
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

const (
	// A program that has a file open gets an error for it when the service ends,
	// so then it may hang for ten minutes instead of three.
	openFilePatience = 10.0 / 3
	// A service that works on something has more time, but not for ever: it may
	// be going round in circles.
	busyPatience = 10
	// busyShare of one processor is work. What a service does by itself every
	// second is far less.
	busyShare = 0.1
)

// Run watches until ctx is done.
func (w *HangingWatch) Run(ctx context.Context) {
	if w.Limit <= 0 {
		w.Limit = defaultSilenceLimit
	}
	defer w.forgetQuestion()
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
	busy := w.busy()
	alive, mounted := w.alive(ctx, mounted)
	if alive {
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
		w.silentSince, w.busyAt = begun, begun
	}
	if busy {
		w.busyAt = time.Now()
	}
	again := w.Limit / 9
	silent := time.Since(w.silentSince)
	if time.Since(w.busyAt) < w.Limit && silent < busyPatience*w.Limit {
		return again
	}
	record := w.record()
	// What did not help is used less and less often: 3, 6, 12, 24 and 48 minutes
	// apart. A time in the future only says that the clock was changed.
	if since := time.Since(record.Last); record.Times != 0 && since >= 0 && since < w.Limit<<min(record.Times-1, 4) {
		return again
	}
	who := ""
	if mounted {
		if who, err = w.openFile(); err != nil {
			w.say(fmt.Sprintf("look for open files: %v", err))
		}
		if patience := time.Duration(openFilePatience * float64(w.Limit)); who != "" && silent < patience {
			w.say(fmt.Sprintf("the service gives no sign of life. %s has a file open, so it is ended after %s", who, patience.Round(time.Second)))
			return again
		}
	}
	w.remember(hangingRecord{Times: record.Times + 1, Last: time.Now().UTC()})
	// The last look, because the one question may have been lost in another way,
	// and a disk that hangs may have kept this process waiting as well.
	w.forgetQuestion()
	if alive, _ := w.alive(ctx, mounted); alive || ctx.Err() != nil {
		return 0
	}
	said := fmt.Sprintf("the service gave no sign of life for %s and is ended", time.Since(w.silentSince).Round(time.Second))
	if who != "" {
		said += fmt.Sprintf(". %s had a file open", who)
	}
	w.Event(said)
	if err := w.End(); err != nil {
		w.Event(err.Error())
	}
	return again
}

// alive looks for a sign of life, and reports whether the service has a mount.
// Until then, which takes long with a big store, it only has to do something.
func (w *HangingWatch) alive(ctx context.Context, mounted bool) (alive, served bool) {
	if !mounted {
		w.forgetQuestion()
		return w.moves(), false
	}
	if w.answered == nil {
		answered, giveUp, err := w.Ask()
		if err != nil {
			w.say(fmt.Sprintf("ask the mount: %v", err))
			return true, true // It is not known, so nothing is done.
		}
		w.answered, w.giveUp = answered, giveUp
	}
	// One question at a time. A program that asks may get stuck in the mount, and
	// they must not pile up.
	select {
	case served := <-w.answered:
		w.answered, w.giveUp = nil, nil
		if !served {
			return w.moves(), false
		}
		w.progress = ""
		return true, true
	case <-ctx.Done():
	case <-time.After(w.Limit / 9):
	}
	w.progress = ""
	return false, true
}

// moves reports whether the service did anything since the last look.
func (w *HangingWatch) moves() bool {
	before := w.progress
	w.progress = w.Progress()
	return w.progress == "" || w.progress != before
}

// busy reports whether the service used the processor since the last look.
func (w *HangingWatch) busy() bool {
	before, lookedAt := w.processor, w.lookedAt
	w.processor, w.lookedAt = w.Processor(), time.Now()
	used := w.processor - before
	return !lookedAt.IsZero() && used > 0 && float64(used) >= busyShare*float64(w.lookedAt.Sub(lookedAt))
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
