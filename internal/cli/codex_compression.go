package cli

import (
	"fmt"

	"github.com/jstar0/codexfold/internal/codex"
	"github.com/jstar0/codexfold/internal/codexconfig"
	"github.com/spf13/cobra"
)

// CodexCompressionResult is what the App and the window read.
type CodexCompressionResult struct {
	State   codexconfig.Compression `json:"state"`
	Changed bool                    `json:"changed"`
	// Writable is false where the system manages Codex's settings.
	Writable bool `json:"writable"`
}

func newCodexCompressionCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "codex-compression",
		Short: "Show or change whether Codex compresses old sessions itself",
		Long: "Codex can compress sessions that were not used for a week. Folding saves more, because it also\n" +
			"stores only once what several sessions have in common, so the two are best not used together.\n" +
			"Codex reads the setting when it starts.",
	}
	add := func(use, short string, change func(home, store string) (bool, error)) {
		var codexHome, storeDir string
		var jsonOutput bool
		sub := &cobra.Command{Use: use, Short: short, Args: cobra.NoArgs, RunE: func(command *cobra.Command, _ []string) error {
			home, err := codex.ResolveHome(codexHome)
			if err != nil {
				return err
			}
			result := CodexCompressionResult{Writable: codexconfig.CanChange(home)}
			if change != nil {
				if result.Changed, err = change(home, resolveFoldStore(home, storeDir)); err != nil {
					return err
				}
			}
			if result.State, err = codexconfig.ReadCompression(home); err != nil {
				return err
			}
			if jsonOutput {
				return writeJSON(command, result)
			}
			line := "Codex's own compression: " + string(result.State)
			if result.State == codexconfig.CompressionUnset {
				line += " (Codex decides)"
			}
			if result.Changed {
				line += ". Restart Codex to apply it."
			}
			_, err = fmt.Fprintln(command.OutOrStdout(), line)
			return err
		}}
		sub.Flags().StringVar(&codexHome, "codex-home", "", "Codex home directory; defaults to CODEX_HOME or ~/.codex")
		sub.Flags().StringVar(&storeDir, "store", "", "Fold store directory; defaults to <codex-home>/fold-store")
		sub.Flags().BoolVar(&jsonOutput, "json", false, "Emit JSON output")
		command.AddCommand(sub)
	}
	add("status", "Show the setting without changing it", nil)
	add("off", "Turn Codex's own compression off", codexconfig.TurnCompressionOff)
	add("on", "Put the setting back as it was before, or turn the compression on", codexconfig.TurnCompressionOn)
	return command
}
