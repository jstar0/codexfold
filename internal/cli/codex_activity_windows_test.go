package cli

import (
	"context"
	"testing"
)

func TestWindowsProcessNames(t *testing.T) {
	for file, want := range map[string]string{
		"codex.exe": "cli", "Codex.EXE": "cli", "ChatGPT.exe": "desktop", "codex-app-server.exe": "app-server",
		"codexfold.exe": "", "codexfold-service.exe": "", "codexfold-app.exe": "",
		// Runs all the time once Codex has set it up, also while Codex is closed.
		"codex-windows-sandbox-service.exe": "",
	} {
		if kind := codexProcessKind(windowsProcessName(file)); kind != want {
			t.Errorf("%s = %q, want %q", file, kind, want)
		}
	}
	if activity := detectCodexActivity(context.Background(), nil); activity.Unknown {
		t.Fatal("the programs that run could not be listed")
	}
}
