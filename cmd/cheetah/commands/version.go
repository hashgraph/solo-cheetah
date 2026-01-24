package commands

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
	"golang.hedera.com/solo-cheetah/internal/version"
)

// VersionInfo holds version information
type VersionInfo struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

// versionCmd represents the version command
var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print version information",
	Long:  `Print version information including version number and git commit hash.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		return printVersion(flagVersionFormat)
	},
}

func init() {
	versionCmd.Flags().StringVarP(&flagVersionFormat, "format", "f", "text", "output format (text or json)")
}

// printVersion prints version information in the specified format
func printVersion(format string) error {
	versionInfo := VersionInfo{
		Version: version.Number(),
		Commit:  version.Commit(),
	}

	switch format {
	case "json":
		output, err := json.MarshalIndent(versionInfo, "", "  ")
		if err != nil {
			return fmt.Errorf("failed to marshal version info: %w", err)
		}
		fmt.Println(string(output))
	case "text", "txt", "":
		fmt.Printf("cheetah version %s (commit: %s)\n", versionInfo.Version, versionInfo.Commit)
	default:
		return fmt.Errorf("invalid format '%s': supported formats are 'text' or 'json'", format)
	}
	return nil
}
