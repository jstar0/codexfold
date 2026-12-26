package storage

import (
	"context"
	"testing"
	"time"
)

func TestRestTakesAsLongAsTheWorkAndEndsWithTheContext(t *testing.T) {
	started := time.Now()
	Rest(context.Background(), 60*time.Millisecond)
	if rested := time.Since(started); rested < 50*time.Millisecond {
		t.Fatalf("rested for %v after 60ms of work", rested)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started = time.Now()
	Rest(ctx, time.Hour)
	if rested := time.Since(started); rested > maxRest/2 {
		t.Fatalf("a cancelled rest took %v", rested)
	}
}
