package nativezst

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/fold"
)

type madePack struct {
	generation string
	packs      *madePacks
}

func (p madePack) Generation() string          { return p.generation }
func (madePack) HasObject(fold.ObjectRef) bool { return false }
func (madePack) CanReuse(string) (bool, error) { return false, nil }
func (p madePack) Close() error                { p.packs.count(p.generation, -1); return nil }
func (madePack) OpenObject(context.Context, fold.ObjectRef) (io.ReadCloser, error) {
	return nil, errors.New("not here")
}

// madePacks counts how often each pack is open.
type madePacks struct {
	mu         sync.Mutex
	generation string
	open       map[string]int
	opened     int
}

func (p *madePacks) count(generation string, change int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.open[generation] += change
	if change > 0 {
		p.opened++
	}
}

func (p *madePacks) seen(generation string) (open, opened int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.open[generation], p.opened
}

func (p *madePacks) CurrentGeneration(string) (string, error) {
	if p.generation == "" {
		return "", os.ErrNotExist
	}
	return p.generation, nil
}

func (p *madePacks) Open(string) (Pack, error) {
	p.count(p.generation, 1)
	return madePack{p.generation, p}, nil
}

func usePack(t *testing.T, source *Source) func() {
	t.Helper()
	_, release, err := source.ExistingObjects()
	if err != nil {
		t.Fatal(err)
	}
	return release
}

func keepPacksFor(t *testing.T, keep time.Duration) {
	usual := packKeepFor
	packKeepFor = keep
	t.Cleanup(func() { packKeepFor = usual })
}

// A pack that is open cannot be removed once the next one replaces it.
func TestAnUnusedPackIsLetGo(t *testing.T) {
	keepPacksFor(t, 20*time.Millisecond)
	packs := &madePacks{generation: "gen-1", open: map[string]int{}}
	source := NewSource(t.TempDir(), packs)
	defer source.Close()
	first, second := usePack(t, source), usePack(t, source)
	first()
	time.Sleep(5 * packKeepFor)
	if open, _ := packs.seen("gen-1"); open != 1 {
		t.Fatalf("a pack in use is open %d times", open)
	}
	second()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		open, _ := packs.seen("gen-1")
		if open == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("nobody uses the pack any more, but it is still open")
		}
	}
	// It is opened again when somebody needs it.
	usePack(t, source)()
	if _, opened := packs.seen("gen-1"); opened != 2 {
		t.Fatalf("opened %d times, want 2", opened)
	}
}

func TestAPackStaysOpenBetweenTwoReads(t *testing.T) {
	keepPacksFor(t, time.Hour)
	packs := &madePacks{generation: "gen-1", open: map[string]int{}}
	source := NewSource(t.TempDir(), packs)
	for range 3 {
		usePack(t, source)()
	}
	if open, opened := packs.seen("gen-1"); open != 1 || opened != 1 {
		t.Fatalf("open %d, opened %d times, want 1 and 1", open, opened)
	}
	packs.generation = "gen-2"
	usePack(t, source)()
	if open, _ := packs.seen("gen-1"); open != 0 {
		t.Fatal("the replaced pack is still open")
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	if open, _ := packs.seen("gen-2"); open != 0 {
		t.Fatal("the pack is still open after the source was closed")
	}
}
