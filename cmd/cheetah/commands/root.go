package commands

import (
	"context"
	"fmt"
	"github.com/spf13/cobra"
	"golang.hedera.com/solo-cheetah/internal/config"
	"golang.hedera.com/solo-cheetah/pkg/fsx"
	"golang.hedera.com/solo-cheetah/pkg/logx"
	"os"
	"runtime"
	"runtime/pprof"
)

var (
	// Used for flags.
	flagConfig     string
	flagCpuProfile string
	flagMemProfile string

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

	rootCmd.PersistentFlags().StringVarP(&flagConfig, "config", "c", "", "config file path")
	rootCmd.PersistentFlags().StringVarP(&flagCpuProfile, "cpu-profile", "", "", "file to write cpu profile")
	rootCmd.PersistentFlags().StringVarP(&flagMemProfile, "mem-profile", "", "", "file to write memory profile")

	// make flags mandatory
	_ = rootCmd.MarkPersistentFlagRequired("config")
	//_ = rootCmd.MarkPersistentFlagRequired("host-id")
	//_ = rootCmd.MarkPersistentFlagRequired("start-date")
	//_ = rootCmd.MarkPersistentFlagRequired("end-date")

	rootCmd.AddCommand(uploadCmd)
}

func initConfig() {
	var err error
	err = config.Initialize(flagConfig)
	if err != nil {
		fmt.Println("failed to initialize config")
		cobra.CheckErr(err)
	}

	err = logx.Initialize(config.Get().Log)
	if err != nil {
		fmt.Println(err)
		cobra.CheckErr(err)
	}
}

func startProfiling(ctx context.Context) {
	if flagCpuProfile != "" {
		go func() {
			f, err := os.Create(flagCpuProfile)
			if err != nil {
				logx.As().Fatal().Err(err).Msg("could not create CPU profile")
			}
			defer fsx.CloseFile(f)

			if err := pprof.StartCPUProfile(f); err != nil {
				logx.As().Fatal().Err(err).Msg("could not start CPU profile")
			}
			defer pprof.StopCPUProfile()

			logx.As().Info().Msg("Started CPU profiling...")
			select {
			case <-ctx.Done():
				logx.As().Info().Msg("CPU profiling stopped")
				return
			}
		}()
	}

	if flagMemProfile != "" {
		go func() {
			f, err := os.Create(flagMemProfile)
			if err != nil {
				logx.As().Fatal().Err(err).Msg("could not create memory profile")
			}
			defer fsx.CloseFile(f)

			runtime.GC() // get up-to-date statistics
			// Lookup("allocs") creates a profile similar to go test -memprofile.
			// Alternatively, use Lookup("heap") for a profile
			// that has inuse_space as the default index.
			if err := pprof.Lookup("allocs").WriteTo(f, 0); err != nil {
				logx.As().Fatal().Err(err).Msg("could not write memory profile")
			}

			logx.As().Info().Msg("Started memory profiling...")
			select {
			case <-ctx.Done():
				logx.As().Info().Msg("Memory profiling stopped")
				return
			}

		}()
	}
}
