//go:build !darwin

package cli

import "github.com/jstar0/codexfold/internal/service"

func newFSKitRepairs(string, string, func(string)) service.NativeFSKitRepairs { return nil }
