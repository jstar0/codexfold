package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// refuseTargetInStore keeps `fs rollback --to` from putting the only ordinary
// file of a session where it is deleted together with the store. It compares
// folders as the system knows them, so neither a link into the store nor
// another spelling of its path gets around it.
func refuseTargetInStore(store, target string) error {
	storeInfo, err := os.Stat(store)
	if err != nil {
		return err
	}
	folder, err := filepath.Abs(filepath.Dir(filepath.Clean(target)))
	if err != nil {
		return err
	}
	// Folders that do not exist yet are made below the first one that does.
	for {
		if _, err = os.Stat(folder); err == nil {
			break
		}
		parent := filepath.Dir(folder)
		if !errors.Is(err, os.ErrNotExist) || parent == folder {
			return fmt.Errorf("check the rollback target: %w", err)
		}
		folder = parent
	}
	if folder, err = realFolder(folder); err != nil {
		return fmt.Errorf("check the rollback target: %w", err)
	}
	for {
		info, err := os.Stat(folder)
		if err != nil {
			return fmt.Errorf("check the rollback target: %w", err)
		}
		if os.SameFile(info, storeInfo) {
			return fmt.Errorf("%s is inside the store, which is deleted when CodexFold is removed; choose a path outside %s", target, store)
		}
		parent := filepath.Dir(folder)
		if parent == folder {
			return nil
		}
		folder = parent
	}
}
