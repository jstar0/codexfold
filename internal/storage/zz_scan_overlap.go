// Only for controlled tests of two phases of a single synthetic scan.
package storage

import (
	"context"
	"fmt"
)

func BenchPastMetadata(ctx context.Context, store, id string) (func() error, error) {
	s, present, err := prepareScanner(ctx, Options{StoreDir: store})
	if err != nil || !present {
		return nil, fmt.Errorf("store=%v err=%v", present, err)
	}
	if _, ok := s.managedStates[id]; !ok {
		return nil, fmt.Errorf("old state missing before deletion")
	}
	return s.calculateLogicalBytes, nil
}
