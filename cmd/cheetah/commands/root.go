package commands

import (
	_ "net/http/pprof"

	"github.com/spf13/cobra"
)

var (
	// Used for flags.
	flagConfig              string
	flagPoll                bool   // exit after execution
	flagConfigCheckInterval string // interval for checking config changes (e.g., "30s", "1m")
	flagVersion             bool   // print version information
	flagVersionFormat       string // version output format (text or json)

	rootCmd = &cobra.Command{
		Use:   "cheetah",
		Short: "A fast and efficient Stream files uploader",
		Long:  "Solo Cheetah - A fast and efficient stream file uploader",
		RunE: func(cmd *cobra.Command, args []string) error {
			// If --version/-v flag is used, print version and exit
			if flagVersion {
				return printVersion(flagVersionFormat)
			}
			// Otherwise show help
			return cmd.Help()
		},
	}
)

// Execute executes the root command.
func Execute() error {
	return rootCmd.Execute()
}

func init() {
	rootCmd.PersistentFlags().StringVarP(&flagConfig, "config", "c", "", "config file path")
	rootCmd.PersistentFlags().BoolVarP(&flagPoll, "poll", "", true, "continuously poll for marker files")
	rootCmd.PersistentFlags().StringVarP(&flagConfigCheckInterval, "config-check-interval", "", "30s", "interval for checking configuration changes (e.g., 10s, 1m, 5m)")
	rootCmd.Flags().BoolVarP(&flagVersion, "version", "v", false, "print version information")
	rootCmd.Flags().StringVarP(&flagVersionFormat, "format", "f", "text", "output format for version (text or json)")

	rootCmd.AddCommand(uploadCmd)
	rootCmd.AddCommand(versionCmd)
}
