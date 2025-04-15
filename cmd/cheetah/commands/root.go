package commands

import (
	"fmt"
	"github.com/spf13/cobra"
	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/internal/logx"
	"os"
	"path"
)

var (
	// Used for flags.
	flagDestinationBucket string
	flagStartDate         string
	flagEndDate           string
	flagHomeDir           string
	flagForce             bool

	rootCmd = &cobra.Command{
		Use:   "cheetah",
		Short: "A fast and efficient Stream files uploader",
		Long:  "Solo Cheetah - A fast and efficient stream file uploader",
	}
)

// Execute executes the root command.
func Execute() error {
	return rootCmd.Execute()
}

func init() {
	cobra.OnInitialize(initConfig)

	rootCmd.PersistentFlags().StringVarP(&flagHomeDir, "home-dir", "d", "", "home directory")
	rootCmd.PersistentFlags().BoolVarP(&flagForce, "force", "", false, "force overwrite")

	uploadCmd.PersistentFlags().StringVarP(&flagDestinationBucket, "bucket", "", "", "remote bucket name")
	uploadCmd.PersistentFlags().StringVarP(&flagStartDate, "start-date", "s", "", "start date")
	uploadCmd.PersistentFlags().StringVarP(&flagEndDate, "end-date", "e", "", "end date")

	// make flags mandatory
	//_ = rootCmd.MarkPersistentFlagRequired("node-id")
	//_ = rootCmd.MarkPersistentFlagRequired("host-id")
	//_ = rootCmd.MarkPersistentFlagRequired("start-date")
	//_ = rootCmd.MarkPersistentFlagRequired("end-date")

	rootCmd.AddCommand(uploadCmd)
}

func initConfig() {
	var err error
	if flagHomeDir == "" {
		flagHomeDir, err = os.UserHomeDir()
		cobra.CheckErr(err)
		flagHomeDir += "/.cheetah"
	}

	err = config.Initialize(path.Join(flagHomeDir))
	if err != nil {
		fmt.Println("failed to initialize config")
		cobra.CheckErr(err)
	}

	err = logx.Initialize()
	if err != nil {
		fmt.Println(err)
		cobra.CheckErr(err)
	}

}
