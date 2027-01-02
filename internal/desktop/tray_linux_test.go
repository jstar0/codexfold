package desktop

import (
	"os"
	"path/filepath"
	"testing"
)

func TestThePanelOfKDEHasItsOwnColors(t *testing.T) {
	root := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		name = filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for variable, folder := range map[string]string{
		"XDG_CONFIG_HOME": "config", "XDG_CONFIG_DIRS": "system", "XDG_DATA_HOME": "data", "XDG_DATA_DIRS": "share",
	} {
		t.Setenv(variable, filepath.Join(root, folder))
	}
	check := func(what string, dark, known bool) {
		t.Helper()
		if gotDark, gotKnown := plasmaPanelDark(); gotDark != dark || gotKnown != known {
			t.Errorf("%s: dark %t, known %t", what, gotDark, gotKnown)
		}
	}
	write("share/plasma/desktoptheme/breeze-dark/colors", "[Colors:Button]\nBackgroundNormal=252,252,252\n\n[Colors:Window]\nBackgroundAlternate=1,1,1\nBackgroundNormal=32,35,38\n")
	write("share/plasma/desktoptheme/breeze-light/colors", "[Colors:Window]\nBackgroundNormal=239,240,241\n")
	write("share/plasma/desktoptheme/default/metadata.json", "{}")
	check("nothing chosen", false, false)
	write("system/plasmarc", "[Theme]\nname=breeze-dark\n")
	check("chosen by the system", true, true)
	write("config/kdedefaults/plasmarc", "[Theme]\nname=breeze-light\n")
	check("chosen by a global theme", false, true)
	write("config/plasmarc", "[Other]\nname=breeze-light\n[Theme]\nname=default\n")
	check("like the windows", false, false)
}
