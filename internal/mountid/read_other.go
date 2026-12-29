//go:build !darwin

package mountid

import "os"

func readFresh(path string) ([]byte, error) { return os.ReadFile(path) }
