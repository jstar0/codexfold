package service

import "context"

// The Windows service, still to be written. Fill in both types; systemd.go is
// the shortest finished example. platform/README.md lists the other parts.

type windowsFormat struct{}

func (windowsFormat) Render(Options) ([]byte, error)       { return nil, ErrNotBuilt }
func (windowsFormat) Binary([]byte) (string, error)        { return "", ErrNotBuilt }
func (windowsFormat) Label(string, []byte) (string, error) { return "", ErrNotBuilt }

// WindowsAdapter runs the service on Windows.
type WindowsAdapter struct{}

func (WindowsAdapter) DefinitionPath(string) (string, error)       { return "", ErrNotBuilt }
func (WindowsAdapter) Start(context.Context, string, string) error { return ErrNotBuilt }
func (WindowsAdapter) Stop(context.Context, string) error          { return ErrNotBuilt }
func (WindowsAdapter) Status(context.Context, string, string) (Status, error) {
	return Status{}, ErrNotBuilt
}
