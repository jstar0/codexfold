package cli

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// codexActivity reports whether Codex is currently running. The product may only
// be updated once Codex is completely closed, which means Desktop, CLI and
// app-server are all gone.
type codexActivity struct {
	Running  bool
	Unknown  bool
	Observed []string
	// In names the programs Codex runs in, as far as they can be told: the App,
	// an editor, a terminal. It is what a person has to look for.
	In []string
}

type hostProcess struct {
	id, parent int
	command    string // the executable with its arguments
}

// codexProcessLister returns every process. It is injected so the matching rules
// can be tested without depending on what happens to be running on the host.
type codexProcessLister func(context.Context) ([]hostProcess, error)

// codexActivityForUpdates is the seam the update commands use. Production always
// inspects the host; tests replace it so their expectations do not depend on what
// happens to be running on the machine running them.
var codexActivityForUpdates = func(ctx context.Context) codexActivity {
	return detectCodexActivity(ctx, nil)
}

func detectCodexActivity(ctx context.Context, list codexProcessLister) codexActivity {
	if list == nil {
		list = listHostProcesses
	}
	processes, err := list(ctx)
	if err != nil {
		return codexActivity{Unknown: true}
	}
	byID := make(map[int]hostProcess, len(processes))
	for _, process := range processes {
		byID[process.id] = process
	}
	activity := codexActivity{}
	for _, process := range processes {
		kind := codexProcessKind(process.command)
		if kind == "" {
			continue
		}
		activity.Running = true
		if !slices.Contains(activity.Observed, kind) {
			activity.Observed = append(activity.Observed, kind)
		}
		if name := codexProcessHost(process, byID); name != "" && !slices.Contains(activity.In, name) {
			activity.In = append(activity.In, name)
		}
	}
	slices.Sort(activity.In)
	return activity
}

// notHosts are between Codex and the program a person knows.
var notHosts = []string{
	"codex", "node", "sh", "bash", "zsh", "fish", "dash", "login", "su", "sudo", "sshd", "sshd-session", "systemd", "init", "launchd",
}

// codexProcessHost names the program around Codex that a person would
// recognize, or nothing.
func codexProcessHost(process hostProcess, all map[int]hostProcess) string {
	name := ""
	for range 32 {
		if before, _, found := strings.Cut(process.command, ".app/Contents/"); found {
			name = filepath.Base(before) // one App may have started another
		} else if fields := strings.Fields(process.command); runtime.GOOS != "darwin" && len(fields) != 0 {
			own := strings.Trim(filepath.Base(fields[0]), "-:")
			own = strings.TrimSuffix(strings.TrimSuffix(own, "-server"), "-agent") // of a terminal
			if !slices.Contains(notHosts, own) && !strings.HasPrefix(own, "codex") {
				return own
			}
		}
		parent, found := all[process.parent]
		if !found || parent.id <= 1 {
			break
		}
		process = parent
	}
	return name
}

// codexProcessKind names the Codex component a process line belongs to, or an
// empty string. CodexFold's own processes must never match: its binary and its
// helpers all contain "codex", so matching is done on exact executable names and
// on the Desktop bundle path rather than on a substring of the command.
func codexProcessKind(line string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return ""
	}
	executable := trimmed
	if fields := strings.Fields(trimmed); len(fields) > 0 {
		executable = fields[0]
	}
	base := filepath.Base(executable)
	if strings.HasPrefix(base, "codexfold") || strings.Contains(executable, "CodexFold") {
		return ""
	}
	switch base {
	case "codex":
		return "cli"
	case "codex-app-server", "codex_app_server":
		return "app-server"
	}
	if strings.Contains(executable, "/ChatGPT.app/") {
		return "desktop"
	}
	return ""
}

func listHostProcesses(ctx context.Context) ([]hostProcess, error) {
	command := exec.CommandContext(ctx, "ps", "-A", "-o", "pid=,ppid=,args=")
	output, err := command.Output()
	if err != nil {
		return nil, errors.Join(errors.New("list host processes"), err)
	}
	var processes []hostProcess
	for line := range strings.Lines(string(output)) {
		id, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		parent, text, _ := strings.Cut(strings.TrimSpace(rest), " ")
		process := hostProcess{command: strings.TrimSpace(text)}
		if process.id, err = strconv.Atoi(id); err == nil {
			process.parent, err = strconv.Atoi(parent)
		}
		if err != nil {
			return nil, errors.Join(errors.New("read the list of host processes"), err)
		}
		processes = append(processes, process)
	}
	return processes, nil
}
