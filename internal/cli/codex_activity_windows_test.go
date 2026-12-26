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

func TestWindowsNamesTheProgramAroundCodex(t *testing.T) {
	programs := map[int]hostProcess{}
	for id, program := range map[int]struct {
		parent int
		file   string
	}{
		2: {1, "sihost.exe"}, 3: {2, "ChatGPT.exe"}, 4: {3, "codex.exe"},
		5: {1, "explorer.exe"}, 6: {5, "WindowsTerminal.exe"}, 7: {6, "powershell.exe"}, 8: {7, "node.exe"}, 9: {8, "codex.exe"},
		10: {5, "cmd.exe"}, 11: {10, "codex.exe"},
	} {
		programs[id] = hostProcess{id, program.parent, windowsProcessName(program.file)}
	}
	for id, want := range map[int]string{4: "ChatGPT", 9: "windowsterminal", 11: ""} {
		if name := codexProcessHost(programs[id], programs); name != want {
			t.Errorf("Codex %d runs in %q, want %q", id, name, want)
		}
	}
}
