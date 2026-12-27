package cli

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"testing"
)

// CodexFold's own processes all contain "codex", so a substring match would make
// the service permanently believe Codex is running and block every update.
// withCodexClosed pins the update commands' view of Codex for one test, so an
// expectation about update policy does not depend on whether the machine running
// the suite happens to have Codex open.
func withCodexClosed(t *testing.T) {
	t.Helper()
	previous := codexActivityForUpdates
	codexActivityForUpdates = func(context.Context) codexActivity { return codexActivity{} }
	t.Cleanup(func() { codexActivityForUpdates = previous })
}

func TestCodexProcessKindNeverMatchesCodexFoldItself(t *testing.T) {
	for _, line := range []string{
		"/Users/x/Library/Application Support/CodexFold/acceptance-a1/codexfold-candidate fs serve --apply",
		"/usr/local/bin/codexfold fs supervise --apply",
		"/Users/x/Applications/CodexFoldFSKit.app/Contents/MacOS/CodexFoldFSKit --run-helper /usr/local/bin/codexfold fs serve",
		"/Users/x/Applications/CodexFoldFSKit.app/Contents/MacOS/CodexFoldIncidentMonitor",
	} {
		if kind := codexProcessKind(line); kind != "" {
			t.Fatalf("CodexFold process classified as Codex %q: %s", kind, line)
		}
	}
}

func TestCodexProcessKindRecognisesEveryCodexComponent(t *testing.T) {
	for _, testCase := range []struct {
		line string
		want string
	}{
		{line: "/opt/homebrew/bin/codex exec --skip-git-repo-check hello", want: "cli"},
		{line: "/opt/homebrew/bin/codex", want: "cli"},
		{line: "/opt/homebrew/lib/codex-app-server --port 0", want: "app-server"},
		{line: "/Applications/ChatGPT.app/Contents/MacOS/ChatGPT", want: "desktop"},
		{line: "/Applications/ChatGPT.app/Contents/Frameworks/helper", want: "desktop"},
		{line: "/usr/bin/vim notes.txt", want: ""},
		{line: "   ", want: ""},
	} {
		if kind := codexProcessKind(testCase.line); kind != testCase.want {
			t.Fatalf("kind(%q) = %q, want %q", testCase.line, kind, testCase.want)
		}
	}
}

func TestDetectCodexActivityReportsRunningComponentsOnce(t *testing.T) {
	activity := detectCodexActivity(context.Background(), func(context.Context) ([]hostProcess, error) {
		return []hostProcess{
			{10, 1, "/Applications/Ghostty.app/Contents/MacOS/ghostty"},
			{11, 10, "/usr/bin/login -flp me"},
			{12, 11, "-/bin/zsh"},
			{13, 12, "/opt/homebrew/bin/codex exec one"},
			{14, 12, "/opt/homebrew/bin/codex exec two"},
			{15, 1, "/Applications/ChatGPT.app/Contents/MacOS/ChatGPT"},
			{16, 1, "/usr/local/bin/codexfold fs serve"},
		}, nil
	})
	if !activity.Running || activity.Unknown {
		t.Fatalf("activity = %#v, want running and known", activity)
	}
	if len(activity.Observed) != 2 {
		t.Fatalf("observed = %v, want exactly cli and desktop", activity.Observed)
	}
	if !slices.Equal(activity.In, []string{"ChatGPT", "Ghostty"}) {
		t.Fatalf("in = %v, want the App and the terminal", activity.In)
	}
}

// Without Apps the terminal is a process like any other, and what lies between
// it and Codex means nothing to a person.
func TestCodexProcessHostIsAProgramAPersonKnows(t *testing.T) {
	for command, want := range map[string]string{
		"/usr/libexec/gnome-terminal-server": "gnome-terminal", "/usr/share/code/code --type=utility": "code",
		"/usr/libexec/ptyxis-agent --socket-fd=3": "ptyxis",
		"tmux: server": "tmux", "/usr/sbin/sshd -D": "", "sshd-session: me@pts/0": "", "/usr/lib/systemd/systemd --user": "",
	} {
		if runtime.GOOS == "darwin" {
			want = ""
		}
		all := map[int]hostProcess{
			2: {2, 1, command}, 3: {3, 2, "bash"}, 4: {4, 3, "node /usr/bin/codex"}, 5: {5, 4, "/usr/lib/codex/codex"},
		}
		if name := codexProcessHost(all[5], all); name != want {
			t.Errorf("inside %q the name is %q, want %q", command, name, want)
		}
	}
	// A process may outlive its parent, and ids are used again.
	loop := map[int]hostProcess{2: {2, 3, "bash"}, 3: {3, 2, "/usr/bin/codex"}}
	if name := codexProcessHost(loop[3], loop); name != "" {
		t.Errorf("a loop has the name %q", name)
	}
}

// Failing to look is not proof that Codex is closed.
func TestDetectCodexActivityIsUnknownWhenListingFails(t *testing.T) {
	activity := detectCodexActivity(context.Background(), func(context.Context) ([]hostProcess, error) {
		return nil, errors.New("ps unavailable")
	})
	if !activity.Unknown || activity.Running {
		t.Fatalf("activity = %#v, want unknown", activity)
	}
}

func TestDetectCodexActivityIsQuietWhenCodexIsClosed(t *testing.T) {
	activity := detectCodexActivity(context.Background(), func(context.Context) ([]hostProcess, error) {
		return []hostProcess{{1, 0, "/usr/local/bin/codexfold fs serve"}, {2, 1, "/usr/bin/vim"}}, nil
	})
	if activity.Running || activity.Unknown {
		t.Fatalf("activity = %#v, want closed and known", activity)
	}
}
