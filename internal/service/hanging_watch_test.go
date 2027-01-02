package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// hangingService is a service as the watch sees it.
type hangingService struct {
	mounted, silent, stopped, stays bool
	leftover                        bool // the mount is from a service that is gone
	open                            string
	openErr                         error
	unknown                         bool // what it reads and writes
	// share of one processor that it uses, for workFor if that is not zero
	share            float64
	workFor          time.Duration
	openFor          time.Duration // how long the file is open, if not for ever
	questions        int
	unanswered, most int // programs that wait for the mount now, and at most
	waiting          []chan bool
	ended            []time.Duration
	events           []string
	begun            time.Time
}

func (s *hangingService) watch(t *testing.T) *HangingWatch {
	s.begun = time.Now()
	return &HangingWatch{
		Mounted: func() (bool, error) { return s.mounted, nil },
		Ask: func() (<-chan bool, func(), error) {
			s.questions++
			answered := make(chan bool, 1)
			if s.silent {
				s.unanswered++
				s.most = max(s.most, s.unanswered)
				s.waiting = append(s.waiting, answered)
			} else {
				answered <- !s.leftover
			}
			return answered, func() { s.unanswered-- }, nil
		},
		Transferred: func() (uint64, bool) {
			if s.stopped {
				return 5000, !s.unknown
			}
			return uint64(1000 * time.Since(s.begun).Seconds()), !s.unknown
		},
		Processor: func() time.Duration {
			worked := time.Since(s.begun)
			if s.workFor != 0 {
				worked = min(worked, s.workFor)
			}
			return time.Duration(s.share * float64(worked))
		},
		OpenFile: func() (string, error) {
			if s.openFor != 0 && time.Since(s.begun) >= s.openFor {
				return "", nil
			}
			return s.open, s.openErr
		},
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
		"still starting, and the last mount is there":   {mounted: true, leftover: true},
		"still starting, and nobody knows what it does": {stopped: true, unknown: true},
		"still starting, and it only calculates":        {stopped: true, share: 0.5},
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
	for name, test := range map[string]struct {
		service  hangingService
		from, to time.Duration
	}{
		"the mount is silent":                  {hangingService{mounted: true, silent: true}, 3 * time.Minute, 5 * time.Minute},
		"stopped before it has a mount":        {hangingService{stopped: true}, 3 * time.Minute, 5 * time.Minute},
		"and the last mount is still there":    {hangingService{stopped: true, mounted: true, leftover: true}, 3 * time.Minute, 5 * time.Minute},
		"it still does something every second": {hangingService{mounted: true, silent: true, share: 0.02}, 3 * time.Minute, 5 * time.Minute},
		"a file is open":                       {hangingService{mounted: true, silent: true, open: "editor (process 7)"}, 10 * time.Minute, 12 * time.Minute},
		"the system does not say what is open": {hangingService{mounted: true, silent: true, openErr: errors.New("no permission")}, 3 * time.Minute, 5 * time.Minute},
		"it goes round in circles":             {hangingService{mounted: true, silent: true, share: 1}, 30 * time.Minute, 32 * time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			s := &test.service
			during(t, s, 2*time.Hour, nil)
			if len(s.ended) != 1 || s.ended[0] < test.from || s.ended[0] > test.to {
				t.Errorf("ended after %v, said %q", s.ended, s.events)
			}
			if s.open != "" && !strings.Contains(s.events[len(s.events)-1], s.open) {
				t.Errorf("the log does not say who had a file open: %q", s.events)
			}
		})
	}
}

// Every answer takes two and a half minutes, as on a disk that hardly moves.
func TestAServiceThatAnswersLateIsNotEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &hangingService{mounted: true}
		watch := s.watch(t)
		watch.Ask = func() (<-chan bool, func(), error) {
			answered := make(chan bool, 1)
			go func() {
				time.Sleep(150 * time.Second)
				answered <- true
			}()
			return answered, func() {}, nil
		}
		ctx, cancel := context.WithTimeout(t.Context(), 24*time.Hour)
		defer cancel()
		watch.Run(ctx)
		if len(s.ended) != 0 {
			t.Errorf("ended after %v", s.ended)
		}
		time.Sleep(time.Hour)
	})
}

// A large pack may take longer than the limit, and hanging starts after it.
func TestAServiceThatWorksWithoutAnsweringHasMoreTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &hangingService{mounted: true, silent: true, share: 0.5, workFor: 20 * time.Minute}
		watch := s.watch(t)
		ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
		defer cancel()
		watch.Run(ctx)
		if len(s.ended) != 1 || s.ended[0] < 23*time.Minute || s.ended[0] > 25*time.Minute {
			t.Errorf("ended after %v", s.ended)
		}
	})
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
	if s.most != 1 || s.unanswered != 0 {
		t.Errorf("%d programs waited for the mount at the same time, and %d still do", s.most, s.unanswered)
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
		run(second, 2*time.Minute)
		if len(s.ended) != 0 {
			t.Fatalf("the break was forgotten: %v", s.ended)
		}
		run(second, 6*time.Minute)
		if len(s.ended) != 1 {
			t.Fatalf("ended after %v", s.ended)
		}
		// One that answers for a moment may hang again. One that goes on does not.
		s.silent = false
		for _, answered := range s.waiting {
			answered <- true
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

// A file that is closed in time does not delay it any longer.
func TestAServiceIsEndedWhenTheFileIsClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &hangingService{mounted: true, silent: true, open: "editor (process 7)", openFor: 6 * time.Minute}
		watch := s.watch(t)
		ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
		defer cancel()
		watch.Run(ctx)
		if len(s.ended) != 1 || s.ended[0] < 6*time.Minute || s.ended[0] > 8*time.Minute {
			t.Errorf("ended after %v, said %q", s.ended, s.events)
		}
	})
}

// A search that gets stuck says nothing, and there is only one.
func TestThereIsOnlyOneSearchForOpenFiles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &hangingService{mounted: true, silent: true, stays: true}
		watch := s.watch(t)
		var searches atomic.Int32
		goOn := make(chan struct{})
		watch.OpenFile = func() (string, error) {
			searches.Add(1)
			<-goOn
			return "", nil
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
		defer cancel()
		watch.Run(ctx)
		close(goOn)
		if len(s.ended) < 3 || searches.Load() != 1 {
			t.Errorf("ended after %v, %d searches", s.ended, searches.Load())
		}
	})
}

// One program that asks can get lost although the mount works.
func TestOneLostQuestionEndsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &hangingService{mounted: true}
		watch := s.watch(t)
		ask := watch.Ask
		watch.Ask = func() (<-chan bool, func(), error) {
			if s.questions++; s.questions == 2 {
				return make(chan bool), func() {}, nil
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

// clock can be set forward, as when the computer sleeps.
type clock struct{ slept atomic.Int64 }

func (c *clock) now() time.Time         { return time.Now().Add(time.Duration(c.slept.Load())) }
func (c *clock) sleeps(d time.Duration) { c.slept.Add(int64(d)) }

// The clock goes on while the computer sleeps. Whoever wakes up with it cannot
// have answered in time.
func TestNothingIsEndedBecauseTheComputerSlept(t *testing.T) {
	const editor = "editor (process 7)"
	for name, test := range map[string]struct {
		service hangingService
		slept   time.Duration
		// The service was ended five times before, and may be ended again this long
		// after the computer wakes up.
		again time.Duration
		// The search for open files takes this long.
		search time.Duration
	}{
		"no file is open":     {slept: 8 * time.Hour},
		"a file is open":      {service: hangingService{open: editor}, slept: 8 * time.Hour},
		"the search is slow":  {service: hangingService{open: editor}, slept: 8 * time.Hour, search: 15 * time.Second},
		"busy":                {service: hangingService{share: 0.5}, slept: busyPatience*DefaultSilenceLimit - 40*time.Second},
		"busy, and a file":    {service: hangingService{share: 0.5, open: editor}, slept: busyPatience*DefaultSilenceLimit - 40*time.Second},
		"was ended before":    {slept: 40 * time.Minute, again: 30 * time.Second},
		"was ended long ago":  {slept: 8 * time.Hour, again: -time.Hour},
		"before, and is busy": {service: hangingService{share: 0.5}, slept: 40 * time.Minute, again: 30 * time.Second},
	} {
		// At any moment of a look and of the break after it.
		for after := time.Duration(0); after <= 4*time.Minute; after += 5 * time.Second {
			t.Run(fmt.Sprintf("%s, slept after %s", name, after), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					var clock clock
					s := test.service
					s.mounted = true
					watch := s.watch(t)
					watch.now = clock.now
					begun := time.Now()
					if test.again != 0 {
						watch.remember(hangingRecord{Times: 5, Last: begun.Add(after + test.slept + test.again - 16*DefaultSilenceLimit)})
					}
					openFile := watch.OpenFile
					watch.OpenFile = func() (string, error) { time.Sleep(test.search); return openFile() }
					watch.Ask = func() (<-chan bool, func(), error) {
						answered := make(chan bool, 1)
						go func() {
							// It answers fast, and for 90 seconds after the computer wakes up it
							// does not get to it.
							if passed := time.Since(begun); passed+15*time.Second > after && passed < after+90*time.Second {
								time.Sleep(after + 90*time.Second - passed)
							}
							answered <- true
						}()
						return answered, func() {}, nil
					}
					go func() {
						time.Sleep(after)
						clock.sleeps(test.slept)
					}()
					ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
					defer cancel()
					watch.Run(ctx)
					if len(s.ended) != 0 {
						t.Errorf("ended after %v, said %q", s.ended, s.events)
					}
					time.Sleep(time.Hour)
				})
			})
		}
	}
}

// One that hangs is still ended, after the whole time.
func TestAServiceThatHangsIsEndedAfterTheComputerSlept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var clock clock
		s := &hangingService{mounted: true, silent: true}
		watch := s.watch(t)
		watch.now = clock.now
		go func() {
			time.Sleep(2 * time.Minute)
			clock.sleeps(8 * time.Hour)
		}()
		ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
		defer cancel()
		watch.Run(ctx)
		if len(s.ended) != 1 || s.ended[0] < 5*time.Minute || s.ended[0] > 7*time.Minute {
			t.Errorf("ended after %v, said %q", s.ended, s.events)
		}
	})
}

// The ten minutes for an open file do not get shorter either, at whatever moment
// the computer slept.
func TestAServiceWithAnOpenFileHasItsTimeAfterTheComputerSlept(t *testing.T) {
	for after := time.Duration(0); after <= 9*time.Minute; after += 5 * time.Second {
		t.Run(after.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var clock clock
				s := &hangingService{mounted: true, silent: true, open: "editor (process 7)"}
				watch := s.watch(t)
				watch.now = clock.now
				openFile := watch.OpenFile
				watch.OpenFile = func() (string, error) { time.Sleep(15 * time.Second); return openFile() }
				go func() {
					time.Sleep(after)
					clock.sleeps(8 * time.Hour)
				}()
				ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
				defer cancel()
				watch.Run(ctx)
				if len(s.ended) != 1 || s.ended[0] < after+10*time.Minute || s.ended[0] > after+13*time.Minute {
					t.Errorf("ended after %v, said %q", s.ended, s.events)
				}
				time.Sleep(time.Hour)
			})
		})
	}
}

// This process may not get a turn for minutes either.
func TestTimeInWhichNobodyLookedDoesNotCount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &hangingService{mounted: true}
		watch := s.watch(t)
		ask := watch.Ask
		watch.Ask = func() (<-chan bool, func(), error) {
			if s.questions++; s.questions == 2 {
				return make(chan bool), func() {}, nil // lost
			}
			return ask()
		}
		watch.OpenFile = func() (string, error) { return "", nil }
		looks := 0
		watch.Mounted = func() (bool, error) {
			if looks++; looks == 3 {
				time.Sleep(time.Hour)
			}
			return true, nil
		}
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Hour)
		defer cancel()
		watch.Run(ctx)
		if len(s.ended) != 0 {
			t.Errorf("ended after %v, said %q", s.ended, s.events)
		}
	})
}

// The reason is said once, and not with every look.
func TestWhyNobodyCanAskIsSaidOnce(t *testing.T) {
	s := &hangingService{mounted: true}
	synctest.Test(t, func(t *testing.T) {
		watch := s.watch(t)
		watch.Ask = func() (<-chan bool, func(), error) { return nil, nil, errors.New("no more processes") }
		ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
		defer cancel()
		watch.Run(ctx)
	})
	if len(s.events) != 1 || len(s.ended) != 0 {
		t.Errorf("said %q, ended after %v", s.events, s.ended)
	}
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
