//go:build !cgo

package mountfs

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// What waits for a file must not wait for a thread that Windows runs slowly.
func TestWindowsMountAnswersAtFullSpeed(t *testing.T) {
	filesystem, _, _, route, _ := namespaceFixture(t)
	path := filepath.Join(mountForTest(t, filesystem), filepath.FromSlash(route))
	if _, err := os.ReadFile(path); err != nil {
		t.Fatal(err)
	}
	getThreadInformation := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetThreadInformation")
	checked := 0
	fullSpeedThreads.Range(func(id, _ any) bool {
		thread, err := windows.OpenThread(windows.THREAD_QUERY_INFORMATION, false, id.(uint32))
		if err != nil {
			return true // of a mount that is gone
		}
		defer windows.CloseHandle(thread)
		state := struct{ version, control, state uint32 }{version: 1}
		if ok, _, err := getThreadInformation.Call(uintptr(thread), 3, uintptr(unsafe.Pointer(&state)), unsafe.Sizeof(state)); ok == 0 {
			t.Fatalf("read the power state of a thread: %v", err)
		}
		if state.control != 1 || state.state != 0 {
			t.Errorf("thread %d is still slowed down: %+v", id, state)
		}
		checked++
		return true
	})
	if checked == 0 {
		t.Fatal("no thread answered")
	}
}
