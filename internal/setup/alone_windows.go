package setup

import (
	"errors"
	"time"

	"golang.org/x/sys/windows"
)

// alone waits until no other setup of this person is at work, and keeps later
// ones waiting until release. The uninstaller hands its work to a copy and ends
// at once, so somebody can start an installation while it still deletes.
func (s *Setup) alone() (release func(), err error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	name, err := windows.UTF16PtrFromString(`Global\codexfold-setup-` + user.User.Sid.String())
	if err != nil {
		return nil, err
	}
	var mine windows.Handle
	var failure error
	// Whoever created it has it. Windows drops it when that process ends.
	take := func() bool {
		handle, err := windows.CreateMutex(nil, false, name)
		switch {
		case err == nil:
			mine = handle
		case errors.Is(err, windows.ERROR_ALREADY_EXISTS):
			_ = windows.CloseHandle(handle)
			return false
		case errors.Is(err, windows.ERROR_ACCESS_DENIED):
			return false
		default:
			failure = err
		}
		return true
	}
	page := Page{Title: s.Words.Text("otherTitle"), Text: s.Words.Text("otherText"), Patience: 5 * time.Minute}
	if !take() && !s.UI.Wait(page, take) {
		return nil, ErrStopped
	}
	if failure != nil {
		return nil, failure
	}
	return func() { _ = windows.CloseHandle(mine) }, nil
}
