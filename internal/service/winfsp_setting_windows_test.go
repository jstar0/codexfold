package service

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

func TestWinFspSettingIsPutBack(t *testing.T) {
	const absent, off, on = -1, 0, 1
	fixture := func(t *testing.T, value int) winFspRegistry {
		root := fmt.Sprintf(`SOFTWARE\CodexFoldTest%d`, time.Now().UnixNano())
		r := winFspRegistry{registry.CURRENT_USER, root + `\WinFsp`, root + `\CodexFold`}
		key, _, err := registry.CreateKey(r.root, r.setting, registry.SET_VALUE)
		if err != nil {
			t.Fatal(err)
		}
		defer key.Close()
		t.Cleanup(func() {
			for _, path := range []string{r.setting, r.record, root} {
				_ = registry.DeleteKey(r.root, path)
			}
		})
		if value != absent {
			if err := key.SetDWordValue(winFspSetting, uint32(value)); err != nil {
				t.Fatal(err)
			}
		}
		return r
	}
	is := func(t *testing.T, r winFspRegistry, want int, recorded string) {
		t.Helper()
		value, present, err := r.value()
		got := int(value)
		if !present {
			got = absent
		}
		before, beforeErr := r.before()
		if err != nil || beforeErr != nil || got != want || before != recorded {
			t.Fatalf("setting = %d, want %d; record = %q, want %q (%v %v)", got, want, before, recorded, err, beforeErr)
		}
	}
	do := func(t *testing.T, step func() error) {
		t.Helper()
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	for before, record := range map[int]string{absent: winFspWasAbsent, off: "0"} {
		t.Run("when it was "+record, func(t *testing.T) {
			r := fixture(t, before)
			do(t, r.allow)
			is(t, r, on, record)
			do(t, r.allow) // installed again
			is(t, r, on, record)
			do(t, r.restore)
			is(t, r, before, "")
			if _, err := registry.OpenKey(r.root, r.record, registry.QUERY_VALUE); err == nil {
				t.Fatal("the key with the record is still there")
			}
			do(t, r.restore)
			is(t, r, before, "")
		})
	}
	t.Run("not when it was on already", func(t *testing.T) {
		r := fixture(t, on)
		do(t, r.allow)
		is(t, r, on, "")
		do(t, r.restore)
		is(t, r, on, "")
	})
	t.Run("not when somebody turned it off since", func(t *testing.T) {
		r := fixture(t, absent)
		do(t, r.allow)
		key, err := registry.OpenKey(r.root, r.setting, registry.SET_VALUE)
		if err != nil {
			t.Fatal(err)
		}
		defer key.Close()
		do(t, func() error { return key.SetDWordValue(winFspSetting, off) })
		do(t, r.restore)
		is(t, r, off, "")
	})
	t.Run("nor without WinFsp", func(t *testing.T) {
		r := fixture(t, absent)
		do(t, r.allow)
		do(t, func() error { return registry.DeleteKey(r.root, r.setting) })
		do(t, r.restore)
		if before, err := r.before(); before != "" || err != nil {
			t.Fatalf("record = %q (%v)", before, err)
		}
	})
}

func TestWinFspIsMissingAfterItsRemoval(t *testing.T) {
	r := winFspRegistry{root: registry.CURRENT_USER, setting: fmt.Sprintf(`SOFTWARE\CodexFoldTest%d`, time.Now().UnixNano())}
	if !r.missing() {
		t.Error("without a key")
	}
	key, _, err := registry.CreateKey(r.root, r.setting, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer registry.DeleteKey(r.root, r.setting)
	defer key.Close()
	// The setting stays when WinFsp is removed.
	if err := key.SetDWordValue(winFspSetting, winFspAllowed); err != nil {
		t.Fatal(err)
	}
	if !r.missing() {
		t.Error("with nothing but the setting")
	}
	folder := t.TempDir()
	if err := key.SetStringValue("InstallDir", folder+`\`); err != nil {
		t.Fatal(err)
	}
	if !r.missing() {
		t.Error("with an empty folder")
	}
	if err := os.Mkdir(filepath.Join(folder, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if r.missing() {
		t.Error("although it is there")
	}
}
