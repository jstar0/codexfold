//go:build linux || windows

package desktop

import "os"

func removeAll(paths ...string) ([]string, error) {
	var removed []string
	for _, path := range paths {
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			continue
		}
		if err := os.RemoveAll(path); err != nil {
			return removed, err
		}
		removed = append(removed, path)
	}
	return removed, nil
}
