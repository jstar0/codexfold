package codexconfig

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func home(t *testing.T, config string) (string, string, string) {
	t.Helper()
	directory := t.TempDir()
	store := filepath.Join(directory, "fold-store")
	if err := os.Mkdir(store, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "config.toml")
	if config != "-" {
		if err := os.WriteFile(path, []byte(config), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	return directory, store, path
}

func content(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestCompressionOffAndBack(t *testing.T) {
	const key = "local_thread_store_compression"
	for name, test := range map[string]struct {
		before, off string
		state       Compression
	}{
		"empty":                {"", "[features]\n" + key + " = false\n", CompressionUnset},
		"no table":             {"model = \"x\"\n", "model = \"x\"\n\n[features]\n" + key + " = false\n", CompressionUnset},
		"no last line end":     {"model = \"x\"", "model = \"x\"\n\n[features]\n" + key + " = false\n", CompressionUnset},
		"table":                {"[features] # mine\nhooks = true\n\n[a]\nb = 1\n", "[features] # mine\n" + key + " = false\nhooks = true\n\n[a]\nb = 1\n", CompressionUnset},
		"table ends the file":  {"[features]", "[features]\n" + key + " = false\n", CompressionUnset},
		"on":                   {"[features]\n" + key + " = true # why\nx = 1\n", "[features]\n" + key + " = false # why\nx = 1\n", CompressionOn},
		"dotted":               {"features.hooks = true\n[a]\n", "features." + key + " = false\nfeatures.hooks = true\n[a]\n", CompressionUnset},
		"dotted and on":        {"features." + key + "=true\n", "features." + key + "=false\n", CompressionOn},
		"quoted":               {"[ \"features\" ]\n'" + key + "' = true\n", "[ \"features\" ]\n'" + key + "' = false\n", CompressionOn},
		"only a table inside":  {"[features.x]\ny = 1\n", "[features.x]\ny = 1\n\n[features]\n" + key + " = false\n", CompressionUnset},
		"Windows line ends":    {"[features]\r\nhooks = true\r\n", "[features]\r\n" + key + " = false\r\nhooks = true\r\n", CompressionUnset},
		"text that looks real": {"a = \"\"\"\n[features]\n" + key + " = true\n\"\"\"\nb = [\n  \"[features]\", # ]\n]\n", "a = \"\"\"\n[features]\n" + key + " = true\n\"\"\"\nb = [\n  \"[features]\", # ]\n]\n\n[features]\n" + key + " = false\n", CompressionUnset},
		"another table's key":  {"[profiles.a.features]\n" + key + " = true\n", "[profiles.a.features]\n" + key + " = true\n\n[features]\n" + key + " = false\n", CompressionUnset},
	} {
		t.Run(name, func(t *testing.T) {
			directory, store, path := home(t, test.before)
			if state, err := ReadCompression(directory); err != nil || state != test.state {
				t.Fatalf("state %q, %v", state, err)
			}
			if changed, err := TurnCompressionOff(directory, store); err != nil || !changed {
				t.Fatalf("changed %t, %v", changed, err)
			}
			if got := content(t, path); got != test.off {
				t.Fatalf("got\n%q\nwant\n%q", got, test.off)
			}
			if changed, err := TurnCompressionOff(directory, store); err != nil || changed {
				t.Fatalf("a second time changed %t, %v", changed, err)
			}
			if changed, err := RestoreCompression(directory, store); err != nil || !changed {
				t.Fatalf("restore changed %t, %v", changed, err)
			}
			want := test.before
			switch name {
			case "no last line end", "table ends the file":
				want += "\n"
			}
			if got := content(t, path); got != want {
				t.Fatalf("restored\n%q\nwant\n%q", got, want)
			}
			if info, _ := os.Stat(path); runtime.GOOS != "windows" && info.Mode().Perm() != 0o640 {
				t.Fatalf("mode %v", info.Mode())
			}
			if left, _ := filepath.Glob(filepath.Join(directory, "*codexfold-*")); len(left) != 0 || exists(recordPath(store)) {
				t.Fatalf("something is left: %v", left)
			}
		})
	}
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

func TestCompressionLeavesWhatItDoesNotUnderstand(t *testing.T) {
	for name, config := range map[string]string{
		"inline table":  "features = { hooks = true }\n",
		"list of":       "[[features]]\nhooks = true\n",
		"not a switch":  "[features]\nlocal_thread_store_compression = \"yes\"\n",
		"with settings": "[features.local_thread_store_compression]\nenabled = true\n",
		"twice":         "[features]\nlocal_thread_store_compression = true\nlocal_thread_store_compression = true\n",
		"open string":   "a = \"b\n[features]\n",
		"open list":     "a = [1,\n[features]\n",
		"no value":      "[features]\nlocal_thread_store_compression =\n",
		"not TOML":      "hello world\n",
	} {
		t.Run(name, func(t *testing.T) {
			directory, store, path := home(t, config)
			if changed, err := TurnCompressionOff(directory, store); !errors.Is(err, errUnusual) || changed {
				t.Fatalf("changed %t, %v", changed, err)
			}
			if got := content(t, path); got != config || exists(recordPath(store)) {
				t.Fatalf("changed to %q", got)
			}
		})
	}
}

func TestCompressionWithoutAFile(t *testing.T) {
	directory, store, path := home(t, "-")
	if state, err := ReadCompression(directory); err != nil || state != CompressionUnset {
		t.Fatalf("state %q, %v", state, err)
	}
	if changed, err := TurnCompressionOff(directory, store); err != nil || !changed {
		t.Fatalf("changed %t, %v", changed, err)
	}
	if got := content(t, path); got != "[features]\nlocal_thread_store_compression = false\n" {
		t.Fatalf("got %q", got)
	}
}

// What a person does after CodexFold's change counts, not what was before it.
func TestRestoreCompressionRespectsALaterChange(t *testing.T) {
	directory, store, path := home(t, "[features]\n")
	if _, err := TurnCompressionOff(directory, store); err != nil {
		t.Fatal(err)
	}
	const theirs = "[features]\nlocal_thread_store_compression = true\n"
	if err := os.WriteFile(path, []byte(theirs), 0o600); err != nil {
		t.Fatal(err)
	}
	if changed, err := RestoreCompression(directory, store); err != nil || changed || content(t, path) != theirs || exists(recordPath(store)) {
		t.Fatalf("changed %t, %v, now %q", changed, err, content(t, path))
	}
	// A person who had turned it off themselves keeps that, too.
	const own = "[features]\nlocal_thread_store_compression = false\n"
	if err := os.WriteFile(path, []byte(own), 0o600); err != nil {
		t.Fatal(err)
	}
	if changed, err := TurnCompressionOff(directory, store); err != nil || changed {
		t.Fatalf("changed %t, %v", changed, err)
	}
	if changed, err := RestoreCompression(directory, store); err != nil || changed || content(t, path) != own {
		t.Fatalf("changed %t, %v, now %q", changed, err, content(t, path))
	}
	// Until they ask for it.
	if changed, err := TurnCompressionOn(directory, store); err != nil || !changed || content(t, path) != theirs {
		t.Fatalf("changed %t, %v, now %q", changed, err, content(t, path))
	}
}

func TestCompressionKeepsALinkAndASecondWriter(t *testing.T) {
	directory, store, path := home(t, "[features]\n")
	real := filepath.Join(t.TempDir(), "settings.toml")
	if err := os.Rename(path, real); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, path); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := TurnCompressionOff(directory, store); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link is gone: %v", err)
	}
	file, err := load(directory)
	if err != nil {
		t.Fatal(err)
	}
	const newer = "[features]\nlocal_thread_store_compression = false\nhooks = true\n"
	if err := os.WriteFile(real, []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := file.write([]byte("[features]\nlocal_thread_store_compression = true\n"), CompressionOn); err == nil || content(t, real) != newer {
		t.Fatalf("a change by somebody else was lost: %v", err)
	}
}
