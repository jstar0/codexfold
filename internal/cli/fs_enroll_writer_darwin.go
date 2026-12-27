package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/jstar0/codexfold/internal/codex"
	"github.com/jstar0/codexfold/internal/mountid"
)

func detectEnrollmentWriters(ctx context.Context, sessions []codex.Session) (map[string]bool, error) {
	if len(sessions) == 0 {
		return map[string]bool{}, nil
	}
	lsof := "/usr/sbin/lsof"
	if _, err := os.Stat(lsof); err != nil {
		resolved, lookErr := exec.LookPath("lsof")
		if lookErr != nil {
			return nil, fmt.Errorf("native writer probe requires lsof: %w", lookErr)
		}
		lsof = resolved
	}
	output, err := exec.CommandContext(ctx, lsof, "-n", "-P", "-F", "pfan").Output()
	if err != nil {
		return nil, fmt.Errorf("run native writer probe: %w", err)
	}
	return parseEnrollmentWriterSnapshot(output, sessions), nil
}

func parseEnrollmentWriterSnapshot(output []byte, sessions []codex.Session) map[string]bool {
	aliases := make(map[string][]string, len(sessions)*2)
	for _, session := range sessions {
		for _, path := range enrollmentPathAliases(session.RolloutPath) {
			aliases[path] = append(aliases[path], session.ID)
		}
	}
	writers := make(map[string]bool)
	var access string
	var name string
	flush := func() {
		if name == "" || !strings.ContainsAny(access, "wu") {
			access = ""
			name = ""
			return
		}
		for _, sessionID := range aliases[canonicalEnrollmentPath(name)] {
			writers[sessionID] = true
		}
		access = ""
		name = ""
	}
	for _, line := range strings.Split(string(output), "\n") {
		if line == "" {
			continue
		}
		switch line[0] {
		case 'p', 'f':
			flush()
		case 'a':
			access = line[1:]
		case 'n':
			name = strings.TrimSuffix(line[1:], " (deleted)")
		}
	}
	flush()
	return writers
}

func enrollmentPathAliases(path string) []string {
	path = canonicalEnrollmentPath(path)
	aliases := []string{path}
	if resolved, err := mountid.Resolve(path); err == nil && resolved != path {
		aliases = append(aliases, resolved)
	}
	return aliases
}

func canonicalEnrollmentPath(path string) string {
	return filepath.Clean(path)
}
