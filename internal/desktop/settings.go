package desktop

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// Settings are the folding settings as the choices the macOS App offers.
type Settings struct {
	Enabled      bool
	Interval     string
	Idle         string
	ArchivedOnly bool
	Batch        int
}

var (
	intervalChoices = []string{"5m", "30m", "1h", "2h"}
	idleChoices     = []string{"1h", "6h", "24h"}
	batchChoices    = []int{0, 10, 25, 50, 100, 200}
	// What the service does without a policy file, except that nothing folds
	// without a service.
	defaultSettings = Settings{Interval: "5m", Idle: "1h"}
)

type policyFile struct {
	ArchivedOnly bool   `json:"archived_only"`
	BatchSize    int    `json:"batch_size"`
	Enabled      bool   `json:"enabled"`
	Interval     string `json:"interval"`
	StableFor    string `json:"stable_for"`
	Version      int    `json:"version"`
}

func policyPath(store string) string { return filepath.Join(store, "enrollment", "policy.json") }

// readPolicy returns nil when there is no file or it cannot be understood.
func readPolicy(store string) *policyFile {
	data, err := os.ReadFile(policyPath(store))
	if err != nil {
		return nil
	}
	var policy policyFile
	if json.Unmarshal(data, &policy) != nil {
		return nil
	}
	return &policy
}

func currentSettings(policy *policyFile, progress *foldProgress) Settings {
	switch {
	case policy != nil:
		return Settings{
			Enabled:      policy.Enabled,
			Interval:     choiceFor(intervalChoices, policy.Interval),
			Idle:         choiceFor(idleChoices, policy.StableFor),
			ArchivedOnly: policy.ArchivedOnly,
			Batch:        batchChoice(policy.BatchSize),
		}
	case progress != nil:
		return Settings{
			Enabled:      progress.Enabled,
			Interval:     choiceFor(intervalChoices, progress.Interval),
			Idle:         choiceFor(idleChoices, progress.StableFor),
			ArchivedOnly: progress.ArchivedOnly,
		}
	default:
		return defaultSettings
	}
}

// choiceFor also knows 30m as 30m0s, the way the service writes it.
func choiceFor(choices []string, stored string) string {
	if want, err := time.ParseDuration(stored); err == nil {
		for _, choice := range choices {
			if have, _ := time.ParseDuration(choice); have == want {
				return choice
			}
		}
	}
	return choices[0]
}

func batchChoice(stored int) int {
	if stored <= 0 {
		return 0
	}
	best := batchChoices[1]
	for _, choice := range batchChoices[2:] {
		if abs(choice-stored) < abs(best-stored) {
			best = choice
		}
	}
	return best
}

func abs(value int) int { return max(value, -value) }

// changeSetting changes one setting and leaves every other one as it is, also
// a value from the file that is not one of the choices.
func changeSetting(store, name, value string, progress *foldProgress) error {
	policy := readPolicy(store)
	settings := currentSettings(policy, progress)
	interval, idle, batch := settings.Interval, settings.Idle, settings.Batch
	if policy != nil {
		interval, idle, batch = policy.Interval, policy.StableFor, max(policy.BatchSize, 0)
	}
	switch name {
	case "enabled":
		settings.Enabled = value == "true"
	case "scope":
		settings.ArchivedOnly = value == "archived"
	case "interval":
		interval = choiceFor(intervalChoices, value)
	case "idle":
		idle = choiceFor(idleChoices, value)
	case "batch":
		number, err := strconv.Atoi(value)
		if err != nil {
			return err
		}
		if batchChoice(batch) != batchChoice(number) {
			batch = batchChoice(number)
		}
	default:
		return errors.New("unknown setting")
	}
	return writeJSON(policyPath(store), policyFile{
		Version: 1, Enabled: settings.Enabled, Interval: interval, StableFor: idle,
		ArchivedOnly: settings.ArchivedOnly, BatchSize: batch,
	})
}
