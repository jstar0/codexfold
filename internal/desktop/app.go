//go:build linux || windows

package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"time"

	"github.com/jstar0/codexfold/internal/service"
	"github.com/jstar0/codexfold/internal/storage"
)

const serviceLabel = "com.codexfold.fs"

// trayIcon is the icon and its menu. Everything but run may be called from any
// goroutine.
type trayIcon interface {
	run() // on the main thread, until stop
	show(trayState)
	notify(title, text string) // without words it takes the last one away
	visible() bool
	stop()
}

type trayState struct {
	Health  Health
	Tooltip string
	Items   []menuItem
}

type app struct {
	version  string
	language Language
	state    string // folder for what this program itself keeps
	monitor  *monitor
	tray     trayIcon
	events   chan func()
	done     chan struct{}

	definition string // the service's file
	changed    time.Time
	program    string
	arguments  []string
	checking   bool

	setup       setup
	asking      bool      // "setup status" has not answered yet
	asked       time.Time // when it was asked last
	lookedFor   time.Time // when a missing package was looked for last
	compression *compressionView
	turn        int    // counts the changes to it; only the latest one shows
	turning     int    // changes that have not been answered
	stays       string // where setting up put this program

	last     snapshot
	told     bool // a notification is out
	saved    time.Time
	shown    trayState
	window   *windowProcess
	rangeOf  string
	pastSent time.Time
}

type windowProcess struct {
	command *exec.Cmd
	input   io.WriteCloser
	lines   chan []byte
	view    []byte
	ended   chan struct{}
}

// Run is the tray program. A second start shows the window of the first.
func Run(version string, hidden bool) error {
	socket := socketPath()
	if tell(socket, map[bool]string{true: "hello", false: "open"}[hidden]) {
		return nil
	}
	_ = os.Remove(socket)
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		return err
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	defer listener.Close()

	a := &app{
		version: version, language: systemLanguage(), state: stateFolder(),
		events: make(chan func(), 16), done: make(chan struct{}), rangeOf: "day", saved: time.Now(),
	}
	a.monitor = &monitor{installed: a.installed, check: a.check, free: storage.AvailableBytes}
	readJSON(a.historyPath(), &a.monitor.history)
	if a.tray, err = newTray(a.language, func(action string) { a.events <- func() { a.act(fromWindow{Do: action}) } }); err != nil {
		return err
	}
	go a.listen(listener)
	go func() {
		a.loop(hidden)
		a.tray.stop()
	}()
	a.tray.run()
	<-a.done
	return nil
}

// Quit ends a running tray program, for an update or a removal.
func Quit() bool { return tell(socketPath(), "quit") }

func tell(socket, word string) bool {
	connection, err := net.DialTimeout("unix", socket, time.Second)
	if err != nil {
		return false
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(connection, word+"\n"); err != nil {
		return false
	}
	answer, _ := io.ReadAll(connection) // ends when the program did it
	return string(answer) == "ok\n"
}

func (a *app) listen(listener net.Listener) {
	for {
		connection, err := listener.Accept()
		if err != nil {
			return
		}
		go func() {
			defer connection.Close()
			_ = connection.SetDeadline(time.Now().Add(5 * time.Second))
			word, _ := bufio.NewReader(connection).ReadString('\n')
			_, _ = io.WriteString(connection, "ok\n")
			if word = strings.TrimSpace(word); word == "quit" || word == "open" {
				a.events <- func() { a.act(fromWindow{Do: word}) }
			}
			if word == "quit" {
				<-a.done
			}
		}()
	}
}

func (a *app) loop(hidden bool) {
	defer close(a.done)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	a.refresh()
	if !hidden {
		a.open()
	}
	timer := time.NewTimer(time.Second)
	for {
		select {
		case <-signals:
			a.quit()
			return
		case event := <-a.events:
			if event(); a.monitor == nil {
				return
			}
		case <-timer.C:
			a.refresh()
			// The speeds in the window move; the tray can wait.
			next := 3 * time.Second
			if a.window != nil || a.last.Health != Healthy {
				next = time.Second
			}
			timer.Reset(next)
		}
	}
}

func (a *app) quit() {
	a.save()
	if a.told {
		a.tray.notify("", "")
	}
	if a.window != nil {
		_ = a.window.input.Close()
		select { // a removal takes the window's files away next
		case <-a.window.ended:
		case <-time.After(3 * time.Second):
		}
	}
	a.monitor = nil
}

func (a *app) historyPath() string { return filepath.Join(a.state, "history.json") }

func (a *app) save() {
	a.monitor.recorded, a.saved = false, time.Now()
	if data, err := json.Marshal(a.monitor.history); err == nil {
		_ = writeFile(a.historyPath(), data) // the next one tries again
	}
}

func (a *app) refresh() {
	now := time.Now()
	a.monitor.store = a.store()
	incidents := len(a.monitor.history.Incidents)
	open := a.monitor.history.open()
	state, notify := a.monitor.refresh(now)
	a.last = state
	a.lookForMissing(now)
	if notify {
		a.tray.notify(a.language.notice(state))
		a.told = true
	} else if a.told && state.Health == Healthy {
		a.tray.notify("", "")
		a.told = false
	}
	if a.monitor.recorded && (now.Sub(a.saved) >= 10*time.Minute || incidents != len(a.monitor.history.Incidents) || open != a.monitor.history.open()) {
		a.save()
	}
	shown := trayState{Health: state.Health, Tooltip: a.language.tooltip(state), Items: a.language.menu(state)}
	if !reflect.DeepEqual(shown, a.shown) {
		a.shown = shown
		a.tray.show(shown)
	}
	if a.window == nil {
		return
	}
	if !state.Connected || a.setup.shown() {
		a.lookSetup(now)
	}
	if !state.Connected && a.setup.phase == setupUnknown {
		return // an empty page would only flash by
	}
	view := a.language.view(state)
	view.Fold.Compression = a.compression
	if a.setup.shown() {
		view.Setup = a.language.setup(&a.setup)
	}
	if data, _ := json.Marshal(view); string(data) != string(a.window.view) {
		a.window.view = data
		a.send(toWindow{View: &view})
	}
	if now.Sub(a.pastSent) >= time.Minute {
		a.sendHistory()
	}
}

func (a *app) act(message fromWindow) {
	switch message.Do {
	case "open":
		a.open()
	case "quit":
		a.quit()
	case "fold":
		a.change("enabled", map[bool]string{true: "false", false: "true"}[a.last.Settings.Enabled])
	case "set":
		a.change(message.Name, message.Value)
	case "choose":
		a.setup.choose(message.Name, message.Value == "true")
		a.refresh()
	case "start":
		a.startSetup()
	case "compression":
		a.turnCompression(message.Value == "true")
	case "look":
		a.lookCompression()
	case "check":
		a.monitor.asked = time.Time{}
		a.refresh()
	case "ready":
		if a.window != nil {
			a.window.view = nil
			a.refresh()
			a.sendHistory()
			a.lookCompression()
		}
	case "history":
		a.rangeOf = message.Range
		a.sendHistory()
	case "copy":
		a.send(toWindow{Clipboard: string(a.diagnostics())})
	case "export":
		words := "diagnosticsSaved"
		if writeFile(message.Path, a.diagnostics()) != nil {
			words = "diagnosticsSaveFailed"
		}
		a.send(toWindow{Notice: a.language.text(words)})
	case "reveal":
		folder := filepath.Join(a.monitor.store, "fs", "status")
		if _, err := os.Stat(folder); err != nil {
			folder = a.monitor.store
		}
		openFolder(folder)
	}
}

func (a *app) change(name, value string) {
	a.monitor.change(name, value)
	a.refresh()
}

func (a *app) diagnostics() []byte {
	return diagnostics(a.last, &a.monitor.history, a.version, time.Now())
}

func (a *app) sendHistory() {
	a.pastSent = time.Now()
	past := a.language.history(&a.monitor.history, a.rangeOf, a.pastSent)
	a.send(toWindow{History: &past})
}

func (a *app) send(message toWindow) {
	if a.window == nil {
		return
	}
	line, err := json.Marshal(message)
	if err != nil {
		return
	}
	select {
	case a.window.lines <- append(line, '\n'):
	default: // a window that takes nothing for a minute misses updates
	}
}

func (a *app) open() {
	if a.window != nil {
		a.send(toWindow{Raise: true})
		return
	}
	program := a.stays // the file this one was started from may be gone
	if program == "" {
		var err error
		if program, err = os.Executable(); err != nil {
			return
		}
	}
	command := exec.Command(program, "--window")
	if !a.last.Connected {
		command.Args = append(command.Args, "first")
	}
	command.Stderr = os.Stderr
	input, err := command.StdinPipe()
	output, pipeErr := command.StdoutPipe()
	if errors.Join(err, pipeErr) != nil || command.Start() != nil {
		return
	}
	window := &windowProcess{command: command, input: input, lines: make(chan []byte, 64), ended: make(chan struct{})}
	a.window = window
	go func() {
		for line := range window.lines {
			if _, err := input.Write(line); err != nil {
				return
			}
		}
	}()
	go func() {
		reader := bufio.NewScanner(output)
		for reader.Scan() {
			var message fromWindow
			if json.Unmarshal(reader.Bytes(), &message) == nil {
				a.events <- func() { a.act(message) }
			}
		}
		_ = command.Wait()
		close(window.ended)
		a.events <- func() {
			a.window = nil
			a.setup.closed()
			close(window.lines)
			if command.ProcessState.ExitCode() == windowNoWebKit {
				a.tray.notify("CodexFold", a.language.text(windowNeeds))
			}
		}
	}()
}

// installed reads the service's file again when it changed.
func (a *app) installed() bool {
	if a.definition == "" {
		return false
	}
	info, err := os.Stat(a.definition)
	if err != nil {
		a.program, a.arguments, a.changed = "", nil, time.Time{}
		return false
	}
	if platform, _ := service.CurrentPlatform(); !info.ModTime().Equal(a.changed) {
		a.program, _ = service.DefinitionBinary(platform, a.definition)
		a.arguments, _ = service.DefinitionArguments(platform, a.definition)
		a.changed = info.ModTime()
	}
	return true
}

func (a *app) argument(name string) string {
	for index := 1; index+1 < len(a.arguments); index++ {
		if a.arguments[index] == name {
			return a.arguments[index+1]
		}
	}
	return ""
}

// store is the folder the installed service uses, or the usual one.
func (a *app) store() string {
	if platform, err := service.CurrentPlatform(); err == nil && a.definition == "" {
		if adapter := adapterFor(platform); adapter != nil {
			a.definition, _ = adapter.DefinitionPath(serviceLabel)
		}
	}
	a.installed()
	if store := a.argument("--store"); store != "" {
		return store
	}
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		user, _ := os.UserHomeDir()
		home = filepath.Join(user, ".codex")
	}
	return filepath.Join(home, "fold-store")
}

func adapterFor(platform service.Platform) service.Adapter {
	switch platform {
	case service.PlatformSystemd:
		return service.SystemdAdapter{}
	case service.PlatformWindows:
		return service.WindowsAdapter{}
	}
	return nil
}

// check asks the installed program in a process of its own: a mount that hangs
// must not hang the tray.
func (a *app) check() {
	if a.checking || a.program == "" {
		return
	}
	a.checking = true
	arguments := []string{"fs", "service", "status", "--json"}
	for _, name := range []string{"--codex-home", "--mount"} {
		if value := a.argument(name); value != "" {
			arguments = append(arguments, name, value)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	command := exec.CommandContext(ctx, a.program, arguments...)
	command.WaitDelay = time.Second
	hideConsole(command)
	finished := make(chan struct{})
	result := checkResult{}
	go func() {
		defer close(finished)
		output, err := command.Output()
		if ctx.Err() != nil {
			err = errors.New("the check took more than 15 seconds")
		} else if err == nil {
			err = json.Unmarshal(output, &result.Status)
		}
		if err != nil {
			result.Err = err.Error()
		}
	}()
	go func() {
		defer cancel()
		select {
		case <-finished:
		case <-time.After(17 * time.Second):
			// Not even ending it helps. Say so, and do not start another one.
			hung := checkResult{Err: "the check does not end", At: time.Now()}
			a.events <- func() { a.monitorAnswered(hung) }
			<-finished
		}
		result.At = time.Now()
		a.events <- func() {
			a.checking = false
			a.monitorAnswered(result)
		}
	}()
}

func (a *app) monitorAnswered(result checkResult) {
	a.monitor.answered(result)
	a.refresh()
}

// command is the codexfold program: the one beside this one, the one the
// service runs, or any other the system finds.
func (a *app) command() string {
	if own, err := os.Executable(); err == nil {
		if own, err = filepath.EvalSymlinks(own); err == nil {
			beside := filepath.Join(filepath.Dir(own), "codexfold"+filepath.Ext(own))
			if _, err := os.Stat(beside); err == nil {
				return beside
			}
		}
	}
	if a.program != "" {
		return a.program
	}
	found, _ := exec.LookPath("codexfold")
	return found
}

// ask runs the codexfold program and hands what it printed to the event loop.
// A failure is in what it printed; without an answer there is nothing. Without
// a limit it may take as long as it needs, even longer than this program runs.
func (a *app) ask(limit time.Duration, answer func([]byte), arguments ...string) {
	program := a.command()
	if program == "" {
		answer(nil)
		return
	}
	command := exec.Command(program, arguments...)
	hideConsole(command)
	go func() {
		if limit > 0 {
			defer time.AfterFunc(limit, func() { _ = command.Process.Kill() }).Stop()
		}
		output, _ := command.Output()
		a.events <- func() { answer(output) }
	}()
}

const answersIn = 15 * time.Second

func (a *app) lookSetup(now time.Time) {
	if a.asking || a.setup.settled() || now.Sub(a.asked) < time.Second {
		return
	}
	a.asking, a.asked = true, now
	first := a.setup.phase == setupUnknown
	a.ask(answersIn, func(output []byte) {
		a.asking = false
		a.setup.looked(output)
		if first && a.setup.shown() {
			// Many files take a moment, and the page is of use without them.
			a.ask(0, func(output []byte) { a.setup.sized(output); a.refresh() }, "setup", "count", "--json")
		}
		if a.setup.phase != setupUnknown {
			a.refresh()
		}
	}, "setup", "status", "--json")
}

// lookForMissing asks whether a package is missing, for as long as sessions
// cannot be opened. Then a restart does not help, and only a person can.
func (a *app) lookForMissing(now time.Time) {
	if !a.last.Connected || a.last.Health < Recovering {
		a.monitor.missing = ""
		return
	}
	if now.Sub(a.lookedFor) < 2*answersIn {
		return
	}
	a.lookedFor = now
	a.ask(answersIn, func(output []byte) {
		var status setupStatus
		if json.Unmarshal(output, &status) == nil {
			a.monitor.missing = status.Missing
		}
	}, "setup", "status", "--json")
}

func (a *app) startSetup() {
	arguments := a.setup.start()
	if arguments == nil {
		return
	}
	a.refresh()
	a.ask(0, func(output []byte) {
		a.setup.ended(output)
		if a.setup.phase == setupDone {
			a.setup.tray = a.tray.visible()
			program, err := stay()
			if err != nil {
				_, _ = os.Stderr.WriteString("cannot add CodexFold to the app list: " + err.Error() + "\n")
			}
			a.stays = program
		}
		a.refresh()
	}, arguments...)
}

// stay puts this program where it can stay and into the app list.
func stay() (string, error) {
	program, err := os.Executable()
	if err == nil {
		program, err = filepath.EvalSymlinks(program)
	}
	if err == nil {
		program, err = lasting(program)
	}
	if err != nil {
		return "", err
	}
	_, err = Install(program)
	return program, err
}

func (a *app) lookCompression() {
	if a.turning == 0 {
		a.askCompression("status")
	}
}

func (a *app) turnCompression(off bool) {
	if a.compression == nil {
		return
	}
	a.turning++
	a.askCompression(map[bool]string{true: "off", false: "on"}[off])
}

func (a *app) askCompression(word string) {
	a.turn++
	turn, before, change := a.turn, a.compression, word != "status"
	if change {
		a.compression = &compressionView{Off: word == "off"}
		a.refresh()
	}
	arguments := []string{"codex-compression", word, "--json"}
	if home := a.argument("--codex-home"); home != "" {
		arguments = append(arguments, "--codex-home", home)
	}
	a.ask(answersIn, func(output []byte) {
		if change {
			a.turning--
		}
		if turn == a.turn {
			a.compression = a.language.compressionNow(before, output, change)
			a.refresh()
		}
	}, arguments...)
}
