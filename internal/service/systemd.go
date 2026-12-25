package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type systemdFormat struct{}

func (systemdFormat) Render(options Options) ([]byte, error) { return RenderSystemd(options) }

func (systemdFormat) Binary(definition []byte) (string, error) {
	return systemdDefinitionBinary(definition)
}

func (systemdFormat) Label(path string, _ []byte) (string, error) {
	return strings.TrimSuffix(filepath.Base(path), ".service"), nil
}

// SystemdAdapter runs the service as a systemd user unit.
type SystemdAdapter struct{}

func (SystemdAdapter) DefinitionPath(label string) (string, error) {
	configHome := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(configHome) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		configHome = filepath.Join(home, ".config")
	}
	unit, err := SystemdUnitName(label)
	if err != nil {
		return "", err
	}
	return filepath.Join(configHome, "systemd", "user", unit), nil
}

func (SystemdAdapter) Start(ctx context.Context, definitionPath, mountPoint string) error {
	unit, err := systemdUnitOf(definitionPath)
	if err != nil {
		return err
	}
	manager := SystemdManager{}
	_ = manager.Stop(ctx, unit)
	if err := manager.Start(ctx, unit); err != nil {
		return err
	}
	if _, err := manager.WaitHealthy(ctx, unit, mountPoint, 15*time.Second); err != nil {
		_ = manager.Stop(ctx, unit)
		return err
	}
	if err := VerifyBuild(PlatformSystemd, definitionPath, mountPoint); err != nil {
		_ = manager.Stop(ctx, unit)
		return err
	}
	return nil
}

func (SystemdAdapter) Stop(ctx context.Context, definitionPath string) error {
	unit, err := systemdUnitOf(definitionPath)
	if err != nil {
		return err
	}
	return SystemdManager{}.Stop(ctx, unit)
}

func (SystemdAdapter) Status(ctx context.Context, definitionPath, mountPoint string) (Status, error) {
	label, err := DefinitionLabel(PlatformSystemd, definitionPath)
	if err != nil {
		return Status{}, err
	}
	unit, err := SystemdUnitName(label)
	if err != nil {
		return Status{}, err
	}
	return SystemdManager{}.Status(ctx, unit, mountPoint), nil
}

func systemdUnitOf(definitionPath string) (string, error) {
	label, err := DefinitionLabel(PlatformSystemd, definitionPath)
	if err != nil {
		return "", err
	}
	unit, err := SystemdUnitName(label)
	if err != nil {
		return "", err
	}
	if filepath.Base(definitionPath) != unit {
		return "", fmt.Errorf("systemd definition filename must be %s", unit)
	}
	return unit, nil
}

type SystemdManager struct {
	Runner     Runner
	MountProbe func(string) error
}

func RenderSystemd(options Options) ([]byte, error) {
	arguments, err := ServeArguments(options)
	if err != nil {
		return nil, err
	}
	execStart := make([]string, 0, len(arguments)+1)
	for _, argument := range append([]string{options.BinaryPath}, arguments...) {
		quoted, err := quoteSystemdArgument(argument)
		if err != nil {
			return nil, err
		}
		execStart = append(execStart, quoted)
	}
	stdout, err := escapeSystemdSettingValue("append:" + options.StdoutPath)
	if err != nil {
		return nil, err
	}
	stderr, err := escapeSystemdSettingValue("append:" + options.StderrPath)
	if err != nil {
		return nil, err
	}

	var output bytes.Buffer
	output.WriteString("[Unit]\n")
	output.WriteString("Description=CodexFold transparent session filesystem\n")
	output.WriteString("After=default.target\n")
	// Without the service the files are gone, so systemd must never give up.
	output.WriteString("StartLimitIntervalSec=0\n\n")
	output.WriteString("[Service]\n")
	// Started means that the files can be used. Preparing a large store may
	// take long after a crash, and starting again would only take longer.
	output.WriteString("Type=notify\n")
	output.WriteString("TimeoutStartSec=infinity\n")
	output.WriteString("ExecStart=:")
	output.WriteString(strings.Join(execStart, " "))
	output.WriteByte('\n')
	output.WriteString("Restart=on-failure\n")
	output.WriteString("RestartSec=2s\n")
	output.WriteString("TimeoutStopSec=30s\n")
	output.WriteString("KillMode=mixed\n")
	output.WriteString("StandardOutput=")
	output.WriteString(stdout)
	output.WriteByte('\n')
	output.WriteString("StandardError=")
	output.WriteString(stderr)
	output.WriteString("\n\n[Install]\n")
	output.WriteString("WantedBy=default.target\n")
	return output.Bytes(), nil
}

// NotifyReady tells systemd that the files can be used. It does nothing when
// something else started the service.
func NotifyReady() {
	address := &net.UnixAddr{Name: os.Getenv("NOTIFY_SOCKET"), Net: "unixgram"}
	if address.Name == "" {
		return
	}
	if connection, err := net.DialUnix(address.Net, nil, address); err == nil {
		_, _ = connection.Write([]byte("READY=1"))
		_ = connection.Close()
	}
}

func SystemdUnitName(label string) (string, error) {
	if !safeLabel(label) {
		return "", errors.New("safe service label is required")
	}
	return label + ".service", nil
}

func (m SystemdManager) Start(ctx context.Context, unit string) error {
	if !safeSystemdUnit(unit) {
		return errors.New("safe systemd service unit is required")
	}
	if output, err := m.runner().Run(ctx, "systemctl", "--user", "daemon-reload"); err != nil {
		return commandFailure("systemctl --user daemon-reload", output, err)
	}
	if output, err := m.runner().Run(ctx, "systemctl", "--user", "enable", "--now", unit); err != nil {
		return commandFailure("systemctl --user enable --now", output, err)
	}
	return nil
}

func (m SystemdManager) Stop(ctx context.Context, unit string) error {
	if !safeSystemdUnit(unit) {
		return errors.New("safe systemd service unit is required")
	}
	output, err := m.runner().Run(ctx, "systemctl", "--user", "stop", unit)
	if err != nil {
		return commandFailure("systemctl --user stop", output, err)
	}
	return nil
}

func (m SystemdManager) Status(ctx context.Context, unit string, mountPoint string) Status {
	result := Status{}
	if !safeSystemdUnit(unit) {
		result.DaemonError = "safe systemd service unit is required"
	} else {
		output, err := m.runner().Run(ctx, "systemctl", "--user", "show", unit, "--property=ActiveState", "--property=SubState", "--no-pager")
		if err != nil {
			result.DaemonError = commandFailure("systemctl --user show", output, err).Error()
		} else if systemdStateRunning(output) {
			result.DaemonRunning = true
		} else {
			result.DaemonError = "systemd user service is loaded but not running"
		}
	}
	probe := m.MountProbe
	if probe == nil {
		probe = ProbeMount
	}
	if err := probe(mountPoint); err != nil {
		result.MountError = err.Error()
	} else {
		result.MountHealthy = true
	}
	return result
}

func (m SystemdManager) WaitHealthy(ctx context.Context, unit string, mountPoint string, timeout time.Duration) (Status, error) {
	return waitHealthy(ctx, timeout, func() Status { return m.Status(ctx, unit, mountPoint) })
}

func (m SystemdManager) runner() Runner {
	if m.Runner != nil {
		return m.Runner
	}
	return ExecRunner{}
}

func quoteSystemdArgument(value string) (string, error) {
	if strings.ContainsAny(value, "\x00\r\n") {
		return "", errors.New("systemd arguments cannot contain NUL or newlines")
	}
	value = strings.ReplaceAll(value, "\\", "\\\\")
	value = strings.ReplaceAll(value, "\"", "\\\"")
	value = strings.ReplaceAll(value, "%", "%%")
	return "\"" + value + "\"", nil
}

func escapeSystemdSettingValue(value string) (string, error) {
	if strings.ContainsAny(value, "\x00\r\n") {
		return "", errors.New("systemd setting values cannot contain NUL or newlines")
	}
	var output strings.Builder
	for index := 0; index < len(value); index++ {
		character := value[index]
		switch {
		case character == '%':
			output.WriteString("%%")
		case character <= 0x20 || character == '\\' || character == '"':
			_, _ = fmt.Fprintf(&output, "\\x%02x", character)
		default:
			output.WriteByte(character)
		}
	}
	return output.String(), nil
}

func safeSystemdUnit(unit string) bool {
	return strings.HasSuffix(unit, ".service") && safeLabel(strings.TrimSuffix(unit, ".service"))
}

func systemdStateRunning(output []byte) bool {
	active := false
	running := false
	for _, line := range strings.Split(string(output), "\n") {
		switch strings.TrimSpace(line) {
		case "ActiveState=active":
			active = true
		case "SubState=running":
			running = true
		}
	}
	return active && running
}

func commandFailure(action string, output []byte, err error) error {
	message := strings.TrimSpace(string(output))
	if message == "" {
		return fmt.Errorf("%s: %w", action, err)
	}
	return fmt.Errorf("%s: %w: %s", action, err, message)
}
