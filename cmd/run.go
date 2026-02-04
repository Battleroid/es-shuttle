package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/battleroid/es-shuttle/internal/config"
	"github.com/battleroid/es-shuttle/internal/shuttle"
	"github.com/spf13/cobra"
)

var (
	// Source cluster flags
	sourceURL      string
	sourceUsername string
	sourcePassword string
	sourceInsecure bool

	// Destination cluster flags
	destURL      string
	destUsername string
	destPassword string
	destInsecure bool

	// Index flags
	indices []string

	// Scroll flags
	scrollSize    int
	scrollTimeout string

	// Bulk flags
	bulkBatchSize int
	bulkWorkers   int
	bulkTimeout   string
	preserveIDs   bool

	// Retry flags
	maxRetries  int
	initialWait string
	maxWait     string

	// DLQ flags
	dlqEnabled   bool
	dlqDirectory string
)

// runCmd represents the run command
var runCmd = &cobra.Command{
	Use:   "run",
	Short: "Run the data shuttle operation",
	Long: `Run the data shuttle operation to transfer data from a source cluster to a destination cluster.

Examples:
  # Using config file
  es-shuttle run --config config.yaml

  # Using CLI flags
  es-shuttle run \
    --source-url https://source:9200 \
    --dest-url https://dest:9200 \
    --indices "logs-*,metrics-*"

  # Using environment variables for sensitive data
  export ES_SHUTTLE_SOURCE_USERNAME=admin
  export ES_SHUTTLE_SOURCE_PASSWORD=secret
  export ES_SHUTTLE_DEST_USERNAME=admin
  export ES_SHUTTLE_DEST_PASSWORD=secret
  es-shuttle run --config config.yaml`,
	RunE: runShuttle,
}

func init() {
	rootCmd.AddCommand(runCmd)

	// Source cluster flags
	runCmd.Flags().StringVar(&sourceURL, "source-url", "", "source cluster URL")
	runCmd.Flags().StringVar(&sourceUsername, "source-username", "", "source cluster username (prefer ES_SHUTTLE_SOURCE_USERNAME env var)")
	runCmd.Flags().StringVar(&sourcePassword, "source-password", "", "source cluster password (prefer ES_SHUTTLE_SOURCE_PASSWORD env var)")
	runCmd.Flags().BoolVar(&sourceInsecure, "source-insecure", false, "skip TLS verification for source cluster")

	// Destination cluster flags
	runCmd.Flags().StringVar(&destURL, "dest-url", "", "destination cluster URL")
	runCmd.Flags().StringVar(&destUsername, "dest-username", "", "destination cluster username (prefer ES_SHUTTLE_DEST_USERNAME env var)")
	runCmd.Flags().StringVar(&destPassword, "dest-password", "", "destination cluster password (prefer ES_SHUTTLE_DEST_PASSWORD env var)")
	runCmd.Flags().BoolVar(&destInsecure, "dest-insecure", false, "skip TLS verification for destination cluster")

	// Index flags
	runCmd.Flags().StringSliceVar(&indices, "indices", nil, "comma-separated list of indices or patterns to shuttle")

	// Scroll flags
	runCmd.Flags().IntVar(&scrollSize, "scroll-size", 1000, "number of documents per scroll batch")
	runCmd.Flags().StringVar(&scrollTimeout, "scroll-timeout", "5m", "scroll context timeout")

	// Bulk flags
	runCmd.Flags().IntVar(&bulkBatchSize, "bulk-batch-size", 500, "number of documents per bulk request")
	runCmd.Flags().IntVar(&bulkWorkers, "bulk-workers", 2, "number of parallel bulk indexing workers")
	runCmd.Flags().StringVar(&bulkTimeout, "bulk-timeout", "60s", "bulk request timeout")
	runCmd.Flags().BoolVar(&preserveIDs, "preserve-ids", true, "preserve document IDs from source")

	// Retry flags
	runCmd.Flags().IntVar(&maxRetries, "max-retries", 5, "maximum number of retries for failed requests")
	runCmd.Flags().StringVar(&initialWait, "initial-wait", "1s", "initial wait time between retries")
	runCmd.Flags().StringVar(&maxWait, "max-wait", "30s", "maximum wait time between retries")

	// DLQ flags
	runCmd.Flags().BoolVar(&dlqEnabled, "dlq-enabled", true, "enable dead letter queue for failed documents")
	runCmd.Flags().StringVar(&dlqDirectory, "dlq-directory", "./dlq", "directory for dead letter queue files")
}

func runShuttle(cmd *cobra.Command, args []string) error {
	log := GetLogger()

	// Load configuration
	cfg, err := config.Load(GetConfigFile())
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}

	// Override with CLI flags
	applyCliOverrides(cfg)

	// Validate configuration
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}

	log.Info().
		Str("source", cfg.Source.URL).
		Str("destination", cfg.Destination.URL).
		Strs("indices", cfg.Indices).
		Int("scroll_size", cfg.Scroll.Size).
		Int("bulk_batch_size", cfg.Bulk.BatchSize).
		Int("bulk_workers", cfg.Bulk.Workers).
		Bool("dlq_enabled", cfg.DLQ.Enabled).
		Msg("Starting es-shuttle")

	// Create shuttle instance
	s, err := shuttle.New(cfg, log)
	if err != nil {
		return fmt.Errorf("creating shuttle: %w", err)
	}

	// Set up context with cancellation
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Handle interrupt signals
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigChan
		log.Warn().Msg("Received interrupt signal, shutting down gracefully...")
		cancel()
	}()

	// Run the shuttle
	stats, err := s.Run(ctx)
	if err != nil && ctx.Err() == nil {
		log.Error().Err(err).Msg("Shuttle operation failed")
		return err
	}

	// Print final report
	printReport(stats)

	if stats.FailedDocuments > 0 {
		log.Warn().
			Int64("failed", stats.FailedDocuments).
			Str("dlq_dir", cfg.DLQ.Directory).
			Msg("Some documents failed and were saved to DLQ")
		return fmt.Errorf("%d documents failed to transfer", stats.FailedDocuments)
	}

	log.Info().Msg("Shuttle operation completed successfully")
	return nil
}

func applyCliOverrides(cfg *config.Config) {
	// Source cluster
	if sourceURL != "" {
		cfg.Source.URL = sourceURL
	}
	if sourceUsername != "" {
		cfg.Source.Username = sourceUsername
	}
	if sourcePassword != "" {
		cfg.Source.Password = sourcePassword
	}
	if sourceInsecure {
		cfg.Source.Insecure = sourceInsecure
	}

	// Destination cluster
	if destURL != "" {
		cfg.Destination.URL = destURL
	}
	if destUsername != "" {
		cfg.Destination.Username = destUsername
	}
	if destPassword != "" {
		cfg.Destination.Password = destPassword
	}
	if destInsecure {
		cfg.Destination.Insecure = destInsecure
	}

	// Indices
	if len(indices) > 0 {
		cfg.Indices = indices
	}

	// Scroll settings
	if scrollSize != 1000 {
		cfg.Scroll.Size = scrollSize
	}
	if scrollTimeout != "5m" {
		if d, err := time.ParseDuration(scrollTimeout); err == nil {
			cfg.Scroll.Timeout = d
		}
	}

	// Bulk settings
	if bulkBatchSize != 500 {
		cfg.Bulk.BatchSize = bulkBatchSize
	}
	if bulkWorkers != 2 {
		cfg.Bulk.Workers = bulkWorkers
	}
	if bulkTimeout != "60s" {
		if d, err := time.ParseDuration(bulkTimeout); err == nil {
			cfg.Bulk.Timeout = d
		}
	}
	cfg.Bulk.PreserveIDs = preserveIDs

	// Retry settings
	if maxRetries != 5 {
		cfg.Retry.MaxRetries = maxRetries
	}
	if initialWait != "1s" {
		if d, err := time.ParseDuration(initialWait); err == nil {
			cfg.Retry.InitialWait = d
		}
	}
	if maxWait != "30s" {
		if d, err := time.ParseDuration(maxWait); err == nil {
			cfg.Retry.MaxWait = d
		}
	}

	// DLQ settings
	cfg.DLQ.Enabled = dlqEnabled
	if dlqDirectory != "./dlq" {
		cfg.DLQ.Directory = dlqDirectory
	}
}

func printReport(stats *shuttle.Stats) {
	log := GetLogger()

	// Calculate completion percentage
	var pct float64
	if stats.ExpectedTotal > 0 {
		pct = float64(stats.SuccessDocuments) / float64(stats.ExpectedTotal) * 100
	}

	fmt.Println()
	fmt.Println(strings.Repeat("=", 60))
	fmt.Println("                    SHUTTLE REPORT")
	fmt.Println(strings.Repeat("=", 60))
	fmt.Println()
	fmt.Printf("  Duration:              %s\n", stats.Duration.Round(time.Second))
	fmt.Println()
	fmt.Println("  Documents:")
	fmt.Printf("    Expected (source):   %d\n", stats.ExpectedTotal)
	fmt.Printf("    Total Processed:     %d\n", stats.TotalDocuments)
	fmt.Printf("    Successfully Sent:   %d\n", stats.SuccessDocuments)
	fmt.Printf("    Failed:              %d\n", stats.FailedDocuments)
	fmt.Printf("    Completion:          %.1f%%\n", pct)
	fmt.Println()
	fmt.Println("  Bulk Requests:")
	fmt.Printf("    Total:               %d\n", stats.TotalBulks)
	fmt.Printf("    Successful:          %d\n", stats.SuccessBulks)
	fmt.Printf("    Failed:              %d\n", stats.FailedBulks)
	fmt.Println()

	if stats.Duration.Seconds() > 0 {
		docsPerSec := float64(stats.SuccessDocuments) / stats.Duration.Seconds()
		fmt.Printf("  Throughput:            %.2f docs/sec\n", docsPerSec)
		fmt.Println()
	}

	fmt.Println(strings.Repeat("=", 60))

	log.Info().
		Int64("expected_docs", stats.ExpectedTotal).
		Int64("total_docs", stats.TotalDocuments).
		Int64("success_docs", stats.SuccessDocuments).
		Int64("failed_docs", stats.FailedDocuments).
		Int64("total_bulks", stats.TotalBulks).
		Str("completion", fmt.Sprintf("%.1f%%", pct)).
		Dur("duration", stats.Duration).
		Msg("Shuttle operation complete")
}
