package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// hangingService is a service as the watch sees it.
type hangingService struct {
	mounted, silent, stopped, stays bool
	open                            string
	openErr                         error
	steps, questions, unanswered    int
	waiting                         []chan struct{}
	ended                           []time.Duration
	events                          []string
	begun                           time.Time
}

func (s *hangingService) watch(t *testing.T) *HangingWatch {
	s.begun = time.Now()
	return &HangingWatch{
		Mounted: func() (bool, error) { return s.mounted, nil },
		Ask: func() (<-chan struct{}, func(), error) {
			s.questions++
			answered := make(chan struct{})
			if s.silent {
				s.unanswered++
				s.waiting = append(s.waiting, answered)
			} else {
				close(answered)
			}
			return answered, func() { s.unanswered-- }, nil
		},
		Progress: func() string {
			if !s.stopped {
				s.steps++
			}
			return strings.Repeat("x", s.steps+1)
		},
		OpenFile: func() (string, error) { return s.open, s.openErr },
		End: func() error {
			s.ended = append(s.ended, time.Since(s.begun).Round(time.Minute))
			if !s.stays {
				s.silent, s.stopped = false, false
			}
			return nil
		},
		RecordPath: filepath.Join(t.TempDir(), "service-hangs.json"),
		Event:      func(text string) { s.events = append(s.events, text) },
	}
}

// during lets the watch run for a while in a world where waiting takes no time.
func during(t *testing.T, s *hangingService, duration time.Duration, then func(*HangingWatch)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		watch := s.watch(t)
		ctx, cancel := context.WithTimeout(t.Context(), duration)
		defer cancel()
		watch.Run(ctx)
		if then != nil {
			then(watch)
		}
	})
}

func TestAServiceThatWorksIsNeverEnded(t *testing.T) {
	for name, s := range map[string]*hangingService{
		"mounted":        {mounted: true},
		"still starting": {},
		// A busy service may be without a turn when it is looked at.
		"mounted and without progress": {mounted: true, stopped: true},
	} {
		t.Run(name, func(t *testing.T) {
			during(t, s, 24*time.Hour, nil)
			if len(s.ended) != 0 || len(s.events) != 0 {
				t.Errorf("ended %v, said %q", s.ended, s.events)
			}
		})
	}
}

func TestAServiceThatHangsIsEndedAfterTheLimit(t *testing.T) {
	for name, s := range map[string]*hangingService{
		"the mount is silent":           {mounted: true, silent: true},
		"stopped before it has a mount": {stopped: true},
	} {
		t.Run(name, func(t *testing.T) {
			during(t, s, time.Hour, nil)
			if len(s.ended) != 1 || s.ended[0] < 3*time.Minute || s.ended[0] > 5*time.Minute {
				t.Errorf("ended after %v, said %q", s.ended, s.events)
			}
		})
	}
}

// The breaks are 3, 6, 12, 24 and 48 minutes, and a look at the clock every 40
// seconds makes them a little longer.
func TestWhatDidNotHelpIsUsedLessAndLessOften(t *testing.T) {
	s := &hangingService{mounted: true, silent: true, stays: true}
	during(t, s, 5*time.Hour, nil)
	var breaks []time.Duration
	for index := 1; index < len(s.ended); index++ {
		breaks = append(breaks, s.ended[index]-s.ended[index-1])
	}
	want := []time.Duration{3, 6, 12, 24, 48, 48, 48, 48}
	if len(breaks) < len(want) {
		t.Fatalf("breaks: %v", breaks)
	}
	for index, minutes := range want {
		if got := breaks[index]; got < minutes*time.Minute-time.Minute || got > (minutes+2)*time.Minute {
			t.Errorf("break %d: %s, want %d minutes", index, got, minutes)
		}
	}
	if s.unanswered != 1 {
		t.Errorf("%d programs wait for the mount at the same time", s.unanswered)
	}
}

// The next service has another watch, which goes on where this one was.
func TestTheNextWatchKnowsWhatDidNotHelp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &hangingService{mounted: true, silent: true, stays: true}
		first := s.watch(t)
		run := func(watch *HangingWatch, duration time.Duration) {
			ctx, cancel := context.WithTimeout(t.Context(), duration)
			defer cancel()
			watch.Run(ctx)
		}
		run(first, 9*time.Minute)
		if len(s.ended) != 2 {
			t.Fatalf("ended after %v", s.ended)
		}
		second := s.watch(t)
		second.RecordPath, s.ended = first.RecordPath, nil
		run(second, 3*time.Minute)
		if len(s.ended) != 0 {
			t.Fatalf("the break was forgotten: %v", s.ended)
		}
		run(second, 5*time.Minute)
		if len(s.ended) != 1 {
			t.Fatalf("ended after %v", s.ended)
		}
		// One that answers for a moment may hang again. One that goes on does not.
		s.silent = false
		for _, answered := range s.waiting {
			close(answered)
		}
		run(second, 2*time.Minute)
		if record := second.record(); record.Times != 3 {
			t.Fatalf("record after two good minutes: %+v", record)
		}
		run(second, 5*time.Minute)
		if _, err := os.Stat(second.RecordPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the record is still there: %v", err)
		}
	})
}

func TestAServiceThatHangsStaysWhileAFileIsOpen(t *testing.T) {
	for name, s := range map[string]*hangingService{
		"open":      {mounted: true, silent: true, open: "editor (process 7)"},
		"not known": {mounted: true, silent: true, openErr: errors.New("no permission")},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				watch := s.watch(t)
				go func() {
					time.Sleep(3 * time.Hour)
					s.open, s.openErr = "", nil
				}()
				ctx, cancel := context.WithTimeout(t.Context(), 4*time.Hour)
				defer cancel()
				watch.Run(ctx)
				if len(s.ended) != 1 || s.ended[0] < 3*time.Hour || s.ended[0] > 3*time.Hour+2*time.Minute {
					t.Errorf("ended after %v", s.ended)
				}
				if len(s.events) != 2 || !strings.Contains(s.events[0], "stays") {
					t.Errorf("said %q", s.events)
				}
			})
		})
	}
}

// A search that gets stuck counts as an open file, and there is only one.
func TestASearchForOpenFilesThatHangsEndsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &hangingService{mounted: true, silent: true}
		watch := s.watch(t)
		searches, goOn := 0, make(chan struct{})
		watch.OpenFile = func() (string, error) {
			searches++
			<-goOn
			return "", nil
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
		defer cancel()
		watch.Run(ctx)
		close(goOn)
		if len(s.ended) != 0 || searches != 1 {
			t.Errorf("ended after %v, %d searches", s.ended, searches)
		}
	})
}

// One program that asks can get lost although the mount works.
func TestOneLostQuestionEndsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &hangingService{mounted: true}
		watch := s.watch(t)
		ask := watch.Ask
		watch.Ask = func() (<-chan struct{}, func(), error) {
			if s.questions++; s.questions == 2 {
				return make(chan struct{}), func() {}, nil
			}
			return ask()
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
		defer cancel()
		watch.Run(ctx)
		if len(s.ended) != 0 {
			t.Errorf("ended after %v", s.ended)
		}
	})
}

// A full disk must not keep a service from being repaired.
func TestAServiceIsEndedWithoutRoomForTheRecord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &hangingService{mounted: true, silent: true}
		watch := s.watch(t)
		watch.RecordPath = filepath.Join(watch.RecordPath, "missing", "record")
		ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
		defer cancel()
		watch.Run(ctx)
		if len(s.ended) != 1 || !slices.ContainsFunc(s.events, func(event string) bool { return strings.HasPrefix(event, "remember") }) {
			t.Errorf("ended after %v, said %q", s.ended, s.events)
		}
	})
}
