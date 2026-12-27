//go:build !windows

package service

import "context"

// WindowsAdapter runs the service on Windows.
type WindowsAdapter struct{}

func (WindowsAdapter) DefinitionPath(string) (string, error)       { return "", ErrNotBuilt }
func (WindowsAdapter) Start(context.Context, string, string) error { return ErrNotBuilt }
func (WindowsAdapter) Stop(context.Context, string) error          { return ErrNotBuilt }

// RemoveWindowsService takes away the installed service.
func RemoveWindowsService(string) error { return ErrNotBuilt }

func (WindowsAdapter) Status(context.Context, string, string) (Status, error) {
	return Status{}, ErrNotBuilt
}
