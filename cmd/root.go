package cmd

import (
	"os"
	"time"

	"github.com/rs/zerolog"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var (
	cfgFile     string
	debug       bool
	logFormat   string
	logger      zerolog.Logger
)

// rootCmd represents the base command
var rootCmd = &cobra.Command{
	Use:   "es-shuttle",
	Short: "Shuttle data between OpenSearch/Elasticsearch clusters",
	Long: `es-shuttle is a CLI tool for backfilling data between OpenSearch or Elasticsearch clusters.

It paginates through source indices using search_after and bulk indexes the data to a
destination cluster, preserving the original document IDs and index names.

Features:
  - Fault tolerant with retry logic for 429s and server errors
  - Configurable timeouts and batch sizes
  - Dead letter queue for failed documents
  - Multiple configuration methods (CLI, env vars, config file)
  - Detailed logging with debug mode

Configuration priority (highest to lowest):
  1. CLI flags
  2. Environment variables (ES_SHUTTLE_*)
  3. Config file (config.yaml)
  4. Default values`,
	PersistentPreRun: func(cmd *cobra.Command, args []string) {
		initLogger()
	},
}

// Execute runs the root command
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

func init() {
	cobra.OnInitialize(initConfig)

	// Global flags
	rootCmd.PersistentFlags().StringVar(&cfgFile, "config", "", "config file (default is ./config.yaml)")
	rootCmd.PersistentFlags().BoolVar(&debug, "debug", false, "enable debug logging")
	rootCmd.PersistentFlags().StringVar(&logFormat, "log-format", "console", "log format (console or json)")

	// Bind flags to viper
	viper.BindPFlag("logging.level", rootCmd.PersistentFlags().Lookup("debug"))
	viper.BindPFlag("logging.format", rootCmd.PersistentFlags().Lookup("log-format"))
}

func initConfig() {
	if cfgFile != "" {
		viper.SetConfigFile(cfgFile)
	}
}

func initLogger() {
	level := zerolog.InfoLevel
	if debug {
		level = zerolog.DebugLevel
	}

	if logFormat == "json" {
		logger = zerolog.New(os.Stdout).
			Level(level).
			With().
			Timestamp().
			Logger()
	} else {
		output := zerolog.ConsoleWriter{
			Out:        os.Stdout,
			TimeFormat: time.RFC3339,
		}
		logger = zerolog.New(output).
			Level(level).
			With().
			Timestamp().
			Logger()
	}
}

// GetLogger returns the configured logger
func GetLogger() zerolog.Logger {
	return logger
}

// GetConfigFile returns the config file path
func GetConfigFile() string {
	return cfgFile
}
