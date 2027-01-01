package setup

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jstar0/codexfold/internal/junction"
	"golang.org/x/sys/windows/registry"
)

// The programs are played by this one under their names. They write down how
// they were called and do to the folders what the real ones do.
const playedHome = "CODEXFOLD_TEST_PLAYED_HOME"

func TestMain(m *testing.M) {
	if home := os.Getenv(playedHome); home != "" {
		os.Exit(play(home, strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe"), os.Args[1:]))
	}
	os.Exit(m.Run())
}

func play(home, program string, arguments []string) int {
	call := strings.Join(append([]string{program}, arguments...), " ")
	log, err := os.OpenFile(filepath.Join(home, "calls"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return 3
	}
	_, _ = fmt.Fprintln(log, call)
	_ = log.Close()
	if len(arguments) > 1 && exists(filepath.Join(home, "fail "+arguments[len(arguments)-2])) {
		return 1
	}
	switch {
	case program == "codexfold-uninstall":
		time.Sleep(time.Minute)
	case strings.Contains(call, "restore-all --json"):
		// The second answer counts once the folders are ordinary.
		answer := filepath.Join(home, "answer")
		if _, linkErr := os.Readlink(filepath.Join(home, "sessions")); linkErr != nil && exists(answer+" later") {
			answer += " later"
		}
		data, readErr := os.ReadFile(answer)
		if readErr != nil {
			data = []byte("{}")
		}
		_, err = os.Stdout.Write(data)
	case strings.Contains(call, "restore-all --apply"):
		err = os.RemoveAll(filepath.Join(home, "fold-store", "fs", "sessions"))
	case strings.Contains(call, "namespace recover") && !exists(filepath.Join(home, namespaceJournal)): // nothing to do
	case strings.Contains(call, "namespace recover"), strings.Contains(call, "namespace deactivate"):
		err = os.RemoveAll(filepath.Join(home, namespaceJournal))
		for _, name := range []string{"sessions", "archived_sessions"} {
			if _, linkErr := os.Readlink(filepath.Join(home, name)); linkErr == nil {
				err = errors.Join(err, os.Remove(filepath.Join(home, name)), os.Rename(filepath.Join(home, "fold-native", name), filepath.Join(home, name)))
			}
		}
	}
	if err != nil {
		return 2
	}
	return 0
}

type answers struct {
	codexCloses bool
	agrees      func(Page) bool // nil agrees to nothing
}

func (answers) Busy(string)                       {}
func (a answers) Ask(page Page) bool              { return a.agrees != nil && a.agrees(page) }
func (a answers) Wait(_ Page, _ func() bool) bool { return a.codexCloses }

// newPlayed returns a setup with a made-up home that has two folders of
// sessions, both in use, and one folded session.
func newPlayed(t *testing.T) (*Setup, func() []string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("USERPROFILE", root)
	s := &Setup{Words: WordsFor("en"), UI: answers{}, Log: io.Discard, home: filepath.Join(root, "codex"), folder: filepath.Join(root, "programs")}
	t.Setenv(playedHome, s.home)
	key, isMounted, runs := uninstallKey, mounted, codexRuns
	uninstallKey = fmt.Sprintf(`Software\CodexFoldTest%d`, time.Now().UnixNano())
	mounted = func(string) bool { return true }
	codexRuns = func() (bool, error) { return false, nil }
	t.Cleanup(func() { uninstallKey, mounted, codexRuns = key, isMounted, runs })
	write(t, filepath.Join(s.home, "fold-store", "fs", "sessions", "one", "state.json"), "{}")
	for _, name := range []string{"sessions", "archived_sessions"} {
		write(t, filepath.Join(s.home, "fold-native", name, "a.jsonl"), name)
		link(t, s, name)
	}
	own, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.MkdirAll(s.folder, 0o700), os.WriteFile(filepath.Join(s.folder, commandProgram), own, 0o700)); err != nil {
		t.Fatal(err)
	}
	return s, func() []string {
		data, _ := os.ReadFile(filepath.Join(s.home, "calls"))
		return strings.Split(strings.TrimSpace(string(data)), "\n")
	}
}

func link(t *testing.T, s *Setup, name string) {
	t.Helper()
	path, target := filepath.Join(s.home, name), filepath.Join(s.home, "fold-fs", name)
	if err := errors.Join(os.MkdirAll(path, 0o700), junction.Set(path, `\??\`+target, target)); err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(content), 0o600)); err != nil {
		t.Fatal(err)
	}
}

const (
	callAsk        = "codexfold fs restore-all --json"
	callRecover    = "codexfold fs namespace recover --apply"
	callRestore    = "codexfold fs restore-all --apply"
	callCancel     = "codexfold fs restore-all --cancel"
	callDeactivate = "codexfold fs namespace deactivate --apply --keep-winfsp-setting"
)

func isRemoved(t *testing.T, s *Setup) {
	t.Helper()
	for _, name := range []string{"sessions", "archived_sessions"} {
		if data, err := os.ReadFile(filepath.Join(s.home, name, "a.jsonl")); err != nil || string(data) != name {
			t.Fatalf("%s = %q, %v", name, data, err)
		}
	}
	for _, path := range []string{s.folder, filepath.Join(s.home, "fold-store"), filepath.Join(s.home, "fold-native")} {
		if exists(path) {
			t.Fatalf("%s is still there", path)
		}
	}
}

func TestRemoveFinishesWhatWasCutOff(t *testing.T) {
	t.Run("nothing was", func(t *testing.T) {
		s, calls := newPlayed(t)
		if err := s.takeAway(t.Context()); err != nil {
			t.Fatal(err)
		}
		if want := []string{callAsk, callRecover, callRestore, callDeactivate, callAsk}; !slices.Equal(calls(), want) {
			t.Fatalf("calls = %q", calls())
		}
		isRemoved(t, s)
	})
	// WinFsp is broken or gone, which is a reason to remove CodexFold.
	t.Run("nothing can be mounted", func(t *testing.T) {
		s, calls := newPlayed(t)
		start, started := startService, 0
		t.Cleanup(func() { startService = start })
		startService = func(context.Context, string, string) error {
			started++
			return errors.New("WinFsp is not there")
		}
		mounted = func(string) bool { return false }
		if err := s.takeAway(t.Context()); err != nil {
			t.Fatal(err)
		}
		if want := []string{callAsk, callRecover, callRestore, callDeactivate, callAsk}; started != 1 || !slices.Equal(calls(), want) {
			t.Fatalf("started %d times, calls = %q", started, calls())
		}
		isRemoved(t, s)
	})
	// Turning off moved the first folder, then the computer went off.
	t.Run("turning off", func(t *testing.T) {
		s, calls := newPlayed(t)
		if err := errors.Join(os.RemoveAll(filepath.Join(s.home, "fold-store", "fs")), os.Remove(filepath.Join(s.home, "sessions")),
			os.Rename(filepath.Join(s.home, "fold-native", "sessions"), filepath.Join(s.home, "sessions"))); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(s.home, namespaceJournal), "{}")
		if err := s.takeAway(t.Context()); err != nil {
			t.Fatal(err)
		}
		if calls()[1] != callRecover {
			t.Fatalf("calls = %q", calls())
		}
		isRemoved(t, s)
	})
	// Only the second folder still leads into the mount, without a journal.
	t.Run("one folder is left", func(t *testing.T) {
		s, _ := newPlayed(t)
		if err := errors.Join(os.Remove(filepath.Join(s.home, "sessions")),
			os.Rename(filepath.Join(s.home, "fold-native", "sessions"), filepath.Join(s.home, "sessions"))); err != nil {
			t.Fatal(err)
		}
		if err := s.takeAway(t.Context()); err != nil {
			t.Fatal(err)
		}
		isRemoved(t, s)
	})
}

// As long as a session is not an ordinary file, everything that can bring it
// back stays, and the next try goes on.
func TestRemoveKeepsTheProgramsWhileASessionNeedsThem(t *testing.T) {
	for name, step := range map[string]string{"restoring fails": "restore-all", "turning off fails": "--apply"} {
		t.Run(name, func(t *testing.T) {
			s, _ := newPlayed(t)
			fail := filepath.Join(s.home, "fail "+step)
			write(t, fail, "")
			for range 2 {
				if err := s.takeAway(t.Context()); err == nil {
					t.Fatal("it did not fail")
				}
				for _, path := range []string{filepath.Join(s.folder, commandProgram), filepath.Join(s.home, "fold-store"), filepath.Join(s.home, "fold-native", "sessions", "a.jsonl")} {
					if !exists(path) {
						t.Fatalf("%s is gone", path)
					}
				}
			}
			if err := os.Remove(fail); err != nil {
				t.Fatal(err)
			}
			if err := s.takeAway(t.Context()); err != nil {
				t.Fatal(err)
			}
			isRemoved(t, s)
		})
	}
	t.Run("a session was not written back", func(t *testing.T) {
		s, _ := newPlayed(t)
		if err := errors.Join(os.RemoveAll(filepath.Join(s.home, "sessions")), os.RemoveAll(filepath.Join(s.home, "archived_sessions"))); err != nil {
			t.Fatal(err)
		}
		if err := s.removeStore(t.Context()); err == nil || !exists(filepath.Join(s.home, "fold-store")) {
			t.Fatalf("the store of a folded session was deleted (%v)", err)
		}
		if err := os.RemoveAll(filepath.Join(s.home, "fold-store", "fs", "sessions")); err != nil {
			t.Fatal(err)
		}
		if err := s.removeStore(t.Context()); err == nil || !exists(filepath.Join(s.home, "fold-native", "sessions", "a.jsonl")) {
			t.Fatalf("a session in fold-native was deleted (%v)", err)
		}
	})
}

// Writing back takes a while. Codex opened meanwhile must not lose its sessions.
func TestRemoveLooksForCodexAgainBeforeItStopsTheService(t *testing.T) {
	s, calls := newPlayed(t)
	codexRuns = func() (bool, error) { return true, nil }
	if err := s.takeAway(t.Context()); !errors.Is(err, ErrStopped) {
		t.Fatalf("err = %v", err)
	}
	if want := []string{callAsk, callRecover, callRestore, callCancel}; !slices.Equal(calls(), want) {
		t.Fatalf("calls = %q", calls())
	}
	if !exists(filepath.Join(s.folder, commandProgram)) || !exists(filepath.Join(s.home, "fold-store")) {
		t.Fatal("something was taken away while Codex is open")
	}
}

// Some sessions have no ordinary file and nothing writes them back. The person
// hears which, and everything that can bring them back stays.
func TestRemoveKeepsAStoreWithTheOnlyCopy(t *testing.T) {
	s, calls := newPlayed(t)
	answer := filepath.Join(s.home, "answer")
	s.Silent = true
	expect := func(want ...string) {
		t.Helper()
		var problem Problem
		if err := s.takeAway(t.Context()); !errors.As(err, &problem) || !strings.Contains(problem.Text, "\n\nfirst\nsecond\n\n") || !strings.Contains(problem.Text, "materialize first") {
			t.Fatalf("err = %v", err)
		}
		if !slices.Equal(calls(), want) {
			t.Fatalf("calls = %q", calls())
		}
		if !exists(filepath.Join(s.folder, commandProgram)) || !exists(filepath.Join(s.home, "fold-store")) {
			t.Fatal("the only copy was deleted, or the program that can read it")
		}
	}
	write(t, answer, `{"only_in_store":["first","second"]}`)
	expect(callAsk)
	// It could not say so at first, or it happened since.
	write(t, answer, "no answer")
	write(t, filepath.Join(s.home, "answer later"), `{"only_in_store":["first","second"]}`)
	expect(callAsk, callAsk, callRecover, callRestore, callDeactivate, callAsk)
	// Without an answer the store stays as well.
	if err := errors.Join(os.Remove(filepath.Join(s.home, "answer later")), os.Rename(answer, answer+" later")); err != nil {
		t.Fatal(err)
	}
	if err := s.takeAway(t.Context()); err == nil || !exists(filepath.Join(s.home, "fold-store")) {
		t.Fatalf("the store was deleted without an answer (%v)", err)
	}
	if err := os.Remove(answer + " later"); err != nil {
		t.Fatal(err)
	}
	if err := s.takeAway(t.Context()); err != nil {
		t.Fatal(err)
	}
	isRemoved(t, s)
}

// Whoever does not need them any more, or has a damaged record, can still remove
// CodexFold. Only what the person has seen and agreed to is deleted.
func TestRemoveDeletesTheOnlyCopyWhenThePersonAgrees(t *testing.T) {
	s, calls := newPlayed(t)
	write(t, filepath.Join(s.home, "answer"), `{"only_in_store":["first","second"]}`)
	var asked []string
	agree := false
	s.UI = answers{agrees: func(page Page) bool {
		if !page.Careful || page.Button != s.Words.Text("onlyInStoreDelete") {
			t.Fatalf("asked with %+v", page)
		}
		asked = append(asked, page.Text)
		return agree
	}}
	// Saying no changes nothing.
	if err := s.takeAway(t.Context()); !errors.Is(err, ErrStopped) || !slices.Equal(calls(), []string{callAsk}) || !exists(filepath.Join(s.folder, commandProgram)) {
		t.Fatalf("err = %v, calls = %q", err, calls())
	}
	// Another one turns up later. It was not agreed to yet.
	agree = true
	write(t, filepath.Join(s.home, "answer later"), `{"only_in_store":["first","second","third"]}`)
	asked = nil
	if err := s.takeAway(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 2 || !strings.Contains(asked[0], "\n\nfirst\nsecond\n\n") || !strings.Contains(asked[1], "\n\nthird\n\n") {
		t.Fatalf("asked %q", asked)
	}
	if !slices.Equal(s.Deleted, []string{"first", "second", "third"}) {
		t.Fatalf("deleted %q", s.Deleted)
	}
	isRemoved(t, s)
}

// Agreeing to the first ones does not cover the one that turns up later.
func TestRemoveKeepsTheStoreWhenThePersonDoesNotAgreeToAll(t *testing.T) {
	s, _ := newPlayed(t)
	write(t, filepath.Join(s.home, "answer"), `{"only_in_store":["first"]}`)
	write(t, filepath.Join(s.home, "answer later"), `{"only_in_store":["first","second"]}`)
	s.UI = answers{agrees: func(page Page) bool { return strings.Contains(page.Text, "\n\nfirst\n\n") }}
	var problem Problem
	if err := s.takeAway(t.Context()); !errors.As(err, &problem) || !strings.Contains(problem.Text, "\n\nsecond\n\n") {
		t.Fatalf("err = %v", err)
	}
	if !exists(filepath.Join(s.folder, commandProgram)) || !exists(filepath.Join(s.home, "fold-store")) {
		t.Fatal("a session that nobody agreed to was deleted, or the program that can read it")
	}
}

// Installing touches no session and turns nothing on. The window does.
func TestInstallLeavesTurningOnToTheWindow(t *testing.T) {
	s, calls := newPlayed(t)
	for _, name := range []string{"sessions", "archived_sessions"} {
		if err := os.Remove(filepath.Join(s.home, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.RemoveAll(s.folder); err != nil {
		t.Fatal(err)
	}
	own, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	var packed bytes.Buffer
	pack, _ := gzip.NewWriterLevel(&packed, gzip.BestSpeed)
	if _, err := pack.Write(own); errors.Join(err, pack.Close()) != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{}
	for _, name := range []string{commandProgram, keeperProgram, appProgram, RemoverProgram, licenses} {
		files[name+".gz"] = &fstest.MapFile{Data: packed.Bytes()}
	}
	s.Payload = fs.FS(files)
	for silent, want := range map[bool]string{false: "codexfold-app install", true: "codexfold-app install --hidden"} {
		_ = os.Remove(filepath.Join(s.home, "calls"))
		s.Silent = silent
		if err := s.install(t.Context(), false, false); err != nil {
			t.Fatal(err)
		}
		if got := calls(); got[len(got)-1] != want || slices.ContainsFunc(got, func(call string) bool { return strings.HasPrefix(call, "codexfold fs") }) {
			t.Fatalf("calls = %q", got)
		}
	}
}

// The uninstaller waits for its copy, so its own file is in use to the end.
func TestRemoveProgramsWhileTheUninstallerRuns(t *testing.T) {
	s, _ := newPlayed(t)
	own, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	remover := filepath.Join(s.folder, RemoverProgram)
	if err := os.WriteFile(remover, own, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	running := exec.CommandContext(ctx, remover, "waits", "for", "it")
	if err := running.Start(); err != nil {
		t.Fatal(err)
	}
	err = s.removePrograms()
	cancel()
	_ = running.Wait()
	if err != nil || exists(s.folder) {
		t.Fatalf("the programs are still there: %v", err)
	}
	if s.Moved == "" || !exists(s.Moved) {
		t.Fatalf("moved to %q", s.Moved)
	}
	if err := os.Remove(s.Moved); err != nil {
		t.Fatal(err)
	}
}

func TestOthersWhoInstalledCodexFold(t *testing.T) {
	const me, other = "S-1-5-21-1-2-3-1001", "S-1-5-21-1-2-3-1002"
	root := t.TempDir()
	list := fmt.Sprintf(`Software\CodexFoldTest%d`, time.Now().UnixNano())
	for _, person := range []string{me, other} {
		key, _, err := registry.CreateKey(registry.CURRENT_USER, list+`\`+person, registry.SET_VALUE)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = registry.DeleteKey(registry.CURRENT_USER, list+`\`+person) })
		if err := errors.Join(key.SetExpandStringValue("ProfileImagePath", filepath.Join(root, person)), key.Close()); err != nil {
			t.Fatal(err)
		}
	}
	defer registry.DeleteKey(registry.CURRENT_USER, list)
	for _, step := range []struct {
		installs string
		want     bool
	}{{"", false}, {me, false}, {other, true}} {
		if step.installs != "" {
			write(t, filepath.Join(root, step.installs, `AppData\Local\Programs\CodexFold`, commandProgram), "")
		}
		if got, err := othersInstalled(registry.CURRENT_USER, list, me); err != nil || got != step.want {
			t.Fatalf("after %q installed it: %t, %v", step.installs, got, err)
		}
	}
}
