package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/battleroid/es-shuttle/internal/config"
	"github.com/battleroid/es-shuttle/internal/shuttle"
	"github.com/spf13/cobra"
)

var (
	retryDestURL      string
	retryDestUsername string
	retryDestPassword string
	retryDestInsecure bool

	retryDlqDirectory string
	retryBulkWorkers  int
	retryBulkTimeout  string
	retryMaxRetries   int
	retryInitialWait  string
	retryMaxWait      string
)

var retryCmd = &cobra.Command{
	Use:   "retry",
	Short: "Retry failed documents from the dead letter queue",
	Long: `Retry re-indexes documents that were saved to the dead letter queue (DLQ) during
a previous shuttle operation. Documents that still fail are written to new DLQ
files, and the original DLQ files are removed after processing.

Successive retries will only process the remaining failures.

Examples:
  # Retry using the same config as the original run
  es-shuttle retry --config config.yaml

  # Retry with a specific DLQ directory
  es-shuttle retry --config config.yaml --dlq-directory ./dlq

  # Retry with destination overrides
  es-shuttle retry --dest-url https://dest:9200 --dlq-directory ./dlq`,
	RunE: runRetry,
}

func init() {
	rootCmd.AddCommand(retryCmd)

	retryCmd.Flags().StringVar(&retryDestURL, "dest-url", "", "destination cluster URL")
	retryCmd.Flags().StringVar(&retryDestUsername, "dest-username", "", "destination cluster username")
	retryCmd.Flags().StringVar(&retryDestPassword, "dest-password", "", "destination cluster password")
	retryCmd.Flags().BoolVar(&retryDestInsecure, "dest-insecure", false, "skip TLS verification for destination cluster")

	retryCmd.Flags().StringVar(&retryDlqDirectory, "dlq-directory", "", "DLQ directory to read from (default from config)")
	retryCmd.Flags().IntVar(&retryBulkWorkers, "bulk-workers", 0, "number of parallel bulk indexing workers (default from config)")
	retryCmd.Flags().StringVar(&retryBulkTimeout, "bulk-timeout", "", "bulk request timeout (default from config)")
	retryCmd.Flags().IntVar(&retryMaxRetries, "max-retries", 0, "maximum number of retries for failed requests (default from config)")
	retryCmd.Flags().StringVar(&retryInitialWait, "initial-wait", "", "initial wait time between retries (default from config)")
	retryCmd.Flags().StringVar(&retryMaxWait, "max-wait", "", "maximum wait time between retries (default from config)")
}

func runRetry(cmd *cobra.Command, args []string) error {
	log := GetLogger()

	cfg, err := config.Load(GetConfigFile())
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}

	applyRetryCliOverrides(cfg)

	if cfg.Destination.URL == "" {
		return fmt.Errorf("destination URL is required")
	}
	if cfg.Bulk.Workers <= 0 {
		return fmt.Errorf("bulk workers must be positive")
	}

	cfg.Bulk.PreserveIDs = true

	log.Info().
		Str("destination", cfg.Destination.URL).
		Str("dlq_directory", cfg.DLQ.Directory).
		Int("bulk_workers", cfg.Bulk.Workers).
		Msg("Starting DLQ retry")

	s, err := shuttle.New(cfg, log)
	if err != nil {
		return fmt.Errorf("creating shuttle: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigChan
		log.Warn().Msg("Received interrupt signal, shutting down gracefully...")
		cancel()
	}()

	stats, err := s.RetryDLQ(ctx)
	if err != nil && ctx.Err() == nil {
		log.Error().Err(err).Msg("DLQ retry failed")
		return err
	}

	printReport(stats)

	if stats.FailedDocuments > 0 {
		log.Warn().
			Int64("failed", stats.FailedDocuments).
			Str("dlq_dir", cfg.DLQ.Directory).
			Msg("Some documents still failed and were saved to DLQ")
		return fmt.Errorf("%d documents still failed after retry", stats.FailedDocuments)
	}

	log.Info().Msg("DLQ retry completed successfully")
	return nil
}

func applyRetryCliOverrides(cfg *config.Config) {
	if retryDestURL != "" {
		cfg.Destination.URL = retryDestURL
	}
	if retryDestUsername != "" {
		cfg.Destination.Username = retryDestUsername
	}
	if retryDestPassword != "" {
		cfg.Destination.Password = retryDestPassword
	}
	if retryDestInsecure {
		cfg.Destination.Insecure = retryDestInsecure
	}

	if retryDlqDirectory != "" {
		cfg.DLQ.Directory = retryDlqDirectory
	}
	if retryBulkWorkers > 0 {
		cfg.Bulk.Workers = retryBulkWorkers
	}
	if retryBulkTimeout != "" {
		if d, err := time.ParseDuration(retryBulkTimeout); err == nil {
			cfg.Bulk.Timeout = d
		}
	}
	if retryMaxRetries > 0 {
		cfg.Retry.MaxRetries = retryMaxRetries
	}
	if retryInitialWait != "" {
		if d, err := time.ParseDuration(retryInitialWait); err == nil {
			cfg.Retry.InitialWait = d
		}
	}
	if retryMaxWait != "" {
		if d, err := time.ParseDuration(retryMaxWait); err == nil {
			cfg.Retry.MaxWait = d
		}
	}
}
