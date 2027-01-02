package desktop

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The tray and the window say what the macOS App says.
func TestWordsAreTheMacOSAppsWords(t *testing.T) {
	source, err := os.ReadFile("../../platform/darwin/fskit/Host/Localization.swift")
	if err != nil {
		t.Fatal(err)
	}
	// Things the macOS App has no words for, or says differently in a tray.
	own := []string{
		"more", "quit", "blockedBody", "blockedPackage", "revealStatusFiles", "windowNeedsWebKit", "windowNeedsWebView2",
		"setupPackage", "setupPackageDone", "setupFailedPackage",
		"setupDoneTray", "setupDoneTrayOff", "setupDoneTrayCompression", "setupDoneList", "setupDoneListOff", "setupDoneListCompression",
	}
	line := regexp.MustCompile(`(?m)^\s*\.(\w+): "((?:[^"\\]|\\.)*)"`)
	for tag, name := range map[string]string{"zh-CN": "simplifiedChinese", "zh-TW": "traditionalChinese", "en": "english"} {
		_, table, found := strings.Cut(string(source), "let "+name+": [L10nKey: String] = [")
		if !found {
			t.Fatal("no table", name)
		}
		table, _, _ = strings.Cut(table, "\n    ]")
		theirs := map[string]string{}
		for _, match := range line.FindAllStringSubmatch(table, -1) {
			theirs[match[1]] = strings.NewReplacer("%@", "%s", "%lld", "%s", `\"`, `"`, `\n`, "\n").Replace(match[2])
		}
		if len(theirs) < 50 {
			t.Fatalf("%s: read only %d words", tag, len(theirs))
		}
		for key, ours := range wordTables[tag] {
			if ours == "" {
				t.Errorf("%s: %s is empty", tag, key)
			}
			if !slices.Contains(own, key) && ours != theirs[key] {
				t.Errorf("%s: %s is %q, the macOS App says %q", tag, key, ours, theirs[key])
			}
		}
		for key := range wordTables["en"] {
			if _, found := wordTables[tag][key]; !found {
				t.Errorf("%s: no word for %s", tag, key)
			}
		}
	}
}

func TestLanguage(t *testing.T) {
	for _, one := range []struct{ reads, clock, tag, locale string }{
		{"zh_CN.UTF-8", "zh_CN.UTF-8", "zh-CN", "zh-CN"},
		{"zh_HK", "", "zh-TW", "zh-HK"},
		{"zh-Hans-CN", "en-US", "zh-CN", "zh-Hans-CN"},
		{"en_US.UTF-8", "en_GB.UTF-8@euro", "en", "en-GB"},
		{"fr_FR.UTF-8", "fr_FR.UTF-8", "en", "en"},
		{"C", "", "en", "en"},
	} {
		if got := NewLanguage(one.reads, one.clock); got != (Language{one.tag, one.locale}) {
			t.Errorf("%s, %s: %+v", one.reads, one.clock, got)
		}
	}
}

// The numbers on the right are what the macOS App shows.
func TestSizesReadAsOnMacOS(t *testing.T) {
	for bytes, want := range map[int64]string{
		0: "0 KB", 499: "0 KB", 500: "1 KB", 2500: "3 KB", 12345: "12 KB", 999499: "999 KB", 999500: "1 MB",
		1050000: "1.1 MB", 1250000: "1.3 MB", 12345678: "12.3 MB", 99950000: "100 MB", 999949999: "999.9 MB", 999950000: "1 GB",
		1005000000: "1.01 GB", 1234567890: "1.23 GB", 30114836480: "30.11 GB", 146300000000: "146.3 GB", 999994999999: "999.99 GB",
		999995000000: "1 TB", 2345678900000: "2.35 TB", 1234500000000000: "1,234.5 TB",
	} {
		if got := sizeText(bytes); got != want {
			t.Errorf("%d is %q, want %q", bytes, got, want)
		}
	}
}
