package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// WindowsAdapter runs the service on Windows, see windows.go.
type WindowsAdapter struct{}

const windowsSupervisorName = "codexfold-service.exe"

// DefinitionPath is outside AppData on purpose: Windows shows a program from
// the Store its own copy of AppData, so a service installed from there could
// not be found by any other program.
func (WindowsAdapter) DefinitionPath(label string) (string, error) {
	if !safeLabel(label) {
		return "", errors.New("safe service label is required")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".codexfold", label+".json"), nil
}

func (a WindowsAdapter) Start(ctx context.Context, definitionPath, mountPoint string) error {
	definition, err := readWindowsDefinition(definitionPath)
	if err != nil {
		return err
	}
	supervisor := filepath.Join(filepath.Dir(definition.Program), windowsSupervisorName)
	if info, err := os.Stat(supervisor); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("%s has to be in the same folder as %s; the release archive has both", windowsSupervisorName, definition.Program)
	}
	if err := checkWinFsp(); err != nil {
		return err
	}
	installed := windowsTaskExists(ctx, definition.Label)
	if err := a.Stop(ctx, definitionPath); err != nil {
		return err
	}
	if err := a.start(ctx, definition, definitionPath, supervisor, mountPoint); err != nil {
		if installed {
			// Folded sessions may depend on it, so it keeps trying, now and
			// after the next logon, as it does on Linux.
			return err
		}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		return errors.Join(err, a.Stop(cleanup, definitionPath), deleteWindowsTask(cleanup, definition.Label))
	}
	return nil
}

func (a WindowsAdapter) start(ctx context.Context, definition WindowsDefinition, definitionPath, supervisor, mountPoint string) error {
	if err := createWindowsTask(ctx, definition.Label, supervisor, definitionPath, true); err != nil {
		return err
	}
	if err := os.WriteFile(windowsStartRequest(definitionPath), nil, 0o600); err != nil {
		return err
	}
	logged := fileSize(definition.Stderr)
	if err := runWindowsTask(ctx, "/Run", definition.Label); err != nil {
		return err
	}
	status := func() Status {
		var status Status
		if err := ProbeMount(mountPoint); err != nil {
			// Looking at the lock now could get in the way of the starting
			// service, which needs it.
			status.DaemonError, status.MountError = "starting", err.Error()
			return status
		}
		status.MountHealthy = true
		windowsDaemonStatus(definition, &status)
		return status
	}
	starting := func() bool {
		return windowsSupervisorRuns(definition.Label) && !startFailedSince(definition.Stderr, logged)
	}
	if err := waitWhileStarting(ctx, windowsStartGrace, time.Second, status, starting); err != nil {
		return fmt.Errorf("%w; the reason is at the end of %s", err, definition.Stderr)
	}
	return VerifyBuild(PlatformWindows, definitionPath, mountPoint)
}

// windowsStartGrace is how long the Task Scheduler and the supervisor may take
// before they have to be there. Tests shorten it.
var windowsStartGrace = 15 * time.Second

// waitWhileStarting waits until the service is healthy. After grace it goes on
// as long as starting is true, however long that is: preparing a large store
// after a crash takes time, and starting again would only take longer.
func waitWhileStarting(ctx context.Context, grace, interval time.Duration, status func() Status, starting func() bool) error {
	_, err := waitHealthy(ctx, grace, status)
	for err != nil && ctx.Err() == nil && starting() {
		_, err = waitHealthy(ctx, interval, status)
	}
	return err
}

func windowsSupervisorRuns(label string) bool {
	name, err := windowsStopEventName(label)
	if err != nil {
		return false
	}
	running, err := signalWindowsSupervisor(name, false)
	return running && err == nil
}

func fileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}

// startFailedSince reports whether the supervisor had to start the service
// again after the log was offset bytes long.
func startFailedSince(log string, offset int64) bool {
	file, err := os.Open(log)
	if err != nil {
		return false
	}
	defer file.Close()
	data, err := io.ReadAll(io.NewSectionReader(file, offset, 1<<20))
	return err == nil && strings.Contains(string(data), startingAgain)
}

// Stop leaves the task in place, so the service returns with the next logon as
// it does on Linux. Once Codex has its ordinary folders back, that logon
// removes the task instead.
func (WindowsAdapter) Stop(ctx context.Context, definitionPath string) error {
	definition, err := readWindowsDefinition(definitionPath)
	if err != nil {
		return err
	}
	event, err := windowsStopEventName(definition.Label)
	if err != nil {
		return err
	}
	if windowsTaskExists(ctx, definition.Label) {
		supervisor := filepath.Join(filepath.Dir(definition.Program), windowsSupervisorName)
		if err := createWindowsTask(ctx, definition.Label, supervisor, definitionPath, false); err != nil {
			return err
		}
	}
	ended := false
	for deadline := time.Now().Add(windowsStopTimeout + windowsReleaseTimeout + 5*time.Second); ; {
		running, err := signalWindowsSupervisor(event, true)
		if err != nil {
			return fmt.Errorf("stop the filesystem service: %w", err)
		}
		if !running {
			return waitPredecessorGone(ctx, definition)
		}
		if time.Now().After(deadline) {
			if ended {
				return errors.New("the filesystem service does not stop")
			}
			ended = true
			deadline = time.Now().Add(10 * time.Second)
			if err := runWindowsTask(ctx, "/End", definition.Label); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (WindowsAdapter) Status(_ context.Context, definitionPath, mountPoint string) (Status, error) {
	definition, err := readWindowsDefinition(definitionPath)
	if err != nil {
		return Status{}, err
	}
	event, err := windowsStopEventName(definition.Label)
	if err != nil {
		return Status{}, err
	}
	var status Status
	if status.SupervisorRunning, err = signalWindowsSupervisor(event, false); err != nil {
		status.SupervisorError = err.Error()
	} else if !status.SupervisorRunning {
		status.SupervisorError = windowsSupervisorName + " is not running"
	}
	windowsDaemonStatus(definition, &status)
	if err := ProbeMount(mountPoint); err != nil {
		status.MountError = err.Error()
	} else {
		status.MountHealthy = true
	}
	return status, nil
}

func windowsDaemonStatus(definition WindowsDefinition, status *Status) {
	lock, err := InspectProcessLock(filepath.Join(definition.argument("--store"), "fs", "service.lock"))
	switch {
	case err != nil:
		status.DaemonError = err.Error()
	case !lock.Held:
		status.DaemonError = "the filesystem service is not running"
	default:
		status.DaemonRunning, status.DaemonPID = true, lock.PID
	}
}

func readWindowsDefinition(path string) (WindowsDefinition, error) {
	if !filepath.IsAbs(path) {
		return WindowsDefinition{}, errors.New("absolute service definition path is required")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return WindowsDefinition{}, err
	}
	return parseWindowsDefinition(data)
}

// windowsStartRequest is a file that is there while a person starts the
// service, which tells that apart from a logon.
func windowsStartRequest(definitionPath string) string { return definitionPath + ".start" }

// checkWinFsp says what is missing before anything is changed. Otherwise the
// service would fail in the background, where nobody sees why.
func checkWinFsp() error {
	value, present, err := systemWinFsp.value()
	if err != nil || present && value == winFspAllowed {
		return err
	}
	return errors.New("WinFsp may not register a mount with Windows for you, and without that Codex cannot resume sessions; run fs service install --apply again to allow it")
}

func createWindowsTask(ctx context.Context, label, supervisor, definitionPath string, started bool) error {
	task, err := renderWindowsTask(supervisor, definitionPath, started)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp("", "codexfold-task-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(task)
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	return runWindowsTask(ctx, "/Create", label, "/F", "/XML", file.Name())
}

// renderWindowsTask describes the task. The Task Scheduler does not start a
// program again that was killed, but it can start one every minute and leave it
// alone while it runs, which comes to the same. A stopped service only returns
// with the next logon, so it lacks the trigger that is always due.
func renderWindowsTask(supervisor, definitionPath string, started bool) ([]byte, error) {
	for _, path := range []string{supervisor, definitionPath} {
		// The Task Scheduler replaces these in what it runs.
		if strings.ContainsAny(path, `%"`) || strings.Contains(path, "$(") {
			return nil, fmt.Errorf("the Task Scheduler cannot run from a path with %%, \" or $( in it: %s", path)
		}
	}
	sid, err := currentSID()
	if err != nil {
		return nil, err
	}
	escape := func(value string) string {
		var output bytes.Buffer
		_ = xml.EscapeText(&output, []byte(value))
		return output.String()
	}
	const everyMinute = `<Repetition><Interval>PT1M</Interval></Repetition>`
	always := ""
	if started {
		always = `
    <TimeTrigger>` + everyMinute + `<StartBoundary>2026-01-01T00:00:00</StartBoundary></TimeTrigger>`
	}
	// Priority 5 is that of an ordinary program; tasks otherwise get slow disk
	// access, which Codex would feel.
	text := `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>Gives Codex its folded sessions back while you are logged on. Installed by CodexFold.</Description>
  </RegistrationInfo>
  <Triggers>
    <LogonTrigger>` + everyMinute + `<UserId>` + sid + `</UserId></LogonTrigger>` + always + `
  </Triggers>
  <Principals>
    <Principal id="Author"><UserId>` + sid + `</UserId><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <IdleSettings><StopOnIdleEnd>false</StopOnIdleEnd></IdleSettings>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>5</Priority>
  </Settings>
  <Actions Context="Author">
    <Exec><Command>` + escape(supervisor) + `</Command><Arguments>` + escape(`"`+definitionPath+`"`) + `</Arguments></Exec>
  </Actions>
</Task>
`
	data := []byte{0xff, 0xfe}
	for _, unit := range utf16.Encode([]rune(text)) {
		data = binary.LittleEndian.AppendUint16(data, unit)
	}
	return data, nil
}

func deleteWindowsTask(ctx context.Context, label string) error {
	if !windowsTaskExists(ctx, label) {
		return nil
	}
	return runWindowsTask(ctx, "/Delete", label, "/F")
}

func windowsTaskExists(ctx context.Context, label string) bool {
	return runWindowsTask(ctx, "/Query", label) == nil
}

// windowsTaskName is different for everybody on this computer: they share one
// list of tasks, and nobody may replace the task of somebody else.
func windowsTaskName(label, sid string) string { return label + "-" + sid }

func runWindowsTask(ctx context.Context, action, label string, options ...string) error {
	sid, err := currentSID()
	if err != nil {
		return err
	}
	arguments := append([]string{action, "/TN", windowsTaskName(label, sid)}, options...)
	output, err := ExecRunner{}.Run(ctx, filepath.Join(windowsSystemDirectory(), "schtasks.exe"), arguments...)
	if err != nil {
		return commandFailure("schtasks "+action, output, err)
	}
	return nil
}

func windowsSystemDirectory() string {
	directory, err := windows.GetSystemDirectory()
	if err != nil {
		return `C:\Windows\System32`
	}
	return directory
}

func currentSID() (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", fmt.Errorf("read the current user: %w", err)
	}
	return user.User.Sid.String(), nil
}
