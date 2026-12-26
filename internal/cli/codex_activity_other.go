//go:build !windows

package cli

import (
	"context"
	"errors"
	"os/exec"
	"strconv"
	"strings"
)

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
