package cli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jstar0/codexfold/internal/mountfs"
)

// lookAgainInMount asks about files through the mount, in a process of its own:
// see mountfs.SetNameRefresher.
func lookAgainInMount(mount string, routes []string) error {
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	paths := make([]string, len(routes))
	for index, route := range routes {
		paths[index] = filepath.Join(mount, filepath.FromSlash(route))
	}
	command := exec.Command(binary, "fs", "look-again")
	command.Env = enrollmentChildEnvironment(os.Environ())
	command.Stdin = strings.NewReader(strings.Join(paths, "\x00"))
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("look again at %d files: %w: %s", len(paths), err, strings.TrimSpace(string(output)))
	}
	return nil
}

// newFSLookCommand is for the supervisor on Windows. A program that waits for a
// mount that hangs cannot be ended there, so this one waits in its place.
func newFSLookCommand() *cobra.Command {
	return &cobra.Command{
		Use: "look <path>", Hidden: true,
		Short: "Look up one name and say nothing",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			_, _ = os.Lstat(args[0])
			return nil
		},
	}
}

func newFSLookAgainCommand() *cobra.Command {
	return &cobra.Command{
		Use: "look-again", Hidden: true,
		Short: "Make the system ask the mount again about the files named on standard input",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			names, err := io.ReadAll(command.InOrStdin())
			if err != nil {
				return err
			}
			return mountfs.LookAgain(strings.FieldsFunc(string(names), func(r rune) bool { return r == 0 }))
		},
	}
}
