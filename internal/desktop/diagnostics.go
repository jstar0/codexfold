package desktop

import (
	"encoding/json"
	"regexp"
	"runtime"
	"time"
)

// redactions are the macOS App's, plus Windows paths.
var redactions = []struct {
	pattern *regexp.Regexp
	with    string
}{
	{regexp.MustCompile(`(?i)\b[A-Za-z][A-Za-z0-9+.-]*://[^\s<>"']+`), "<redacted-url>"},
	{regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]+`), "$1<redacted>"},
	{regexp.MustCompile(`(?i)((?:token|secret|password|api[_-]?key)\s*[:=]\s*)[^\s,;]+`), "$1<redacted>"},
	{regexp.MustCompile(`(^|\s)~/[^\r\n,;]+`), "$1<redacted-path>"},
	{regexp.MustCompile(`(?i)(^|[^A-Z0-9])[A-Z]:[\\/][^\r\n,;]+`), "$1<redacted-path>"},
	{regexp.MustCompile(`\\\\[^\r\n,;]+`), "<redacted-path>"},
	{regexp.MustCompile(`(^|[^A-Za-z0-9._~-])/[^\r\n,;]+`), "$1<redacted-path>"},
}

func redact(text string) string {
	for _, one := range redactions {
		text = one.pattern.ReplaceAllString(text, one.with)
	}
	return text
}

// diagnostics is what a person can attach to an issue. It has no path, no
// title and nothing from a session.
func diagnostics(state snapshot, h *history, version string, now time.Time) []byte {
	parts := []map[string]any{}
	for _, one := range state.Parts {
		parts = append(parts, map[string]any{"component": one.Name, "state": one.Health.String(), "detail": redact(one.Detail)})
	}
	report := map[string]any{
		"schema_version": 2,
		"generated_at":   now.UTC().Format(time.RFC3339),
		"application":    "codexfold-app",
		"version":        version,
		"system":         runtime.GOOS + "/" + runtime.GOARCH,
		"redaction":      "conservative-structured",
		"connected":      state.Connected,
		"state":          state.Health.String(),
		"problem":        state.Problem,
		"components":     parts,
		"free_bytes":     state.Free,
	}
	if state.Sizes != nil {
		report["logical_bytes"], report["physical_bytes"] = state.Sizes.Original, state.Sizes.OnDisk
	}
	if state.Sessions != nil {
		report["managed_sessions"] = *state.Sessions
	}
	if managed := state.Managed; managed != nil {
		report["sessions_report"] = map[string]any{
			"state": managed.State, "updated_at": managed.UpdatedAt, "observation_sequence": managed.ObservationSequence,
			"reason": redact(managed.Reason), "detail": redact(managed.Detail),
		}
	}
	if progress := state.Progress; progress != nil {
		report["folding"] = map[string]any{
			"enabled": progress.Enabled, "phase": progress.Phase, "waiting": progress.WaitingCount, "waiting_known": progress.WaitingKnown,
			"last_error": redact(progress.LastError), "error_kind": progress.ErrorKind, "updated_at": progress.UpdatedAt,
		}
	}
	if check := state.Check; check != nil {
		report["service"] = map[string]any{
			"checked_at": check.At.UTC().Format(time.RFC3339), "error": redact(check.Err),
			"daemon_running": check.DaemonRunning, "daemon_error": redact(check.DaemonError),
			"mount_healthy": check.MountHealthy, "mount_error": redact(check.MountError),
			"build_healthy": check.Build.Healthy, "running_build": check.Build.RunningBuildSHA256,
			"configured_build": check.Build.ConfiguredBuildSHA256, "build_error": redact(check.Build.Error),
		}
	}
	incidents := []map[string]any{}
	for _, one := range h.Incidents {
		entry := map[string]any{"problem": one.Kind, "since": time.UnixMilli(one.Since).UTC().Format(time.RFC3339)}
		if one.Recovered != 0 {
			entry["recovered_at"] = time.UnixMilli(one.Recovered).UTC().Format(time.RFC3339)
		}
		incidents = append(incidents, entry)
	}
	report["incidents"] = incidents
	data, _ := json.MarshalIndent(report, "", "  ")
	return append(data, '\n')
}

func diagnosticsName() string {
	return "CodexFold-diagnostics-" + time.Now().Format("20060102-150405") + ".json"
}
