package cmd

import (
	"fmt"

	"github.com/battleroid/es-shuttle/internal/config"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// validateCmd represents the validate command
var validateCmd = &cobra.Command{
	Use:   "validate",
	Short: "Validate the configuration file",
	Long: `Validate the configuration file and print the resolved configuration.

This command is useful for testing your configuration before running
the shuttle operation. It will load the config file, apply environment
variable overrides, and validate all settings.`,
	RunE: validateConfig,
}

func init() {
	rootCmd.AddCommand(validateCmd)
}

func validateConfig(cmd *cobra.Command, args []string) error {
	log := GetLogger()

	// Load configuration
	cfg, err := config.Load(GetConfigFile())
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}

	// Validate configuration
	if err := cfg.Validate(); err != nil {
		log.Error().Err(err).Msg("Configuration validation failed")
		return err
	}

	log.Info().Msg("Configuration is valid")

	// Print resolved configuration (masking sensitive fields)
	maskedCfg := *cfg
	if maskedCfg.Source.Password != "" {
		maskedCfg.Source.Password = "********"
	}
	if maskedCfg.Destination.Password != "" {
		maskedCfg.Destination.Password = "********"
	}

	fmt.Println("\nResolved Configuration:")
	fmt.Println("------------------------")

	out, err := yaml.Marshal(maskedCfg)
	if err != nil {
		return fmt.Errorf("marshaling config: %w", err)
	}
	fmt.Println(string(out))

	return nil
}
