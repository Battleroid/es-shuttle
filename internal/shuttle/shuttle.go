package shuttle

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/battleroid/es-shuttle/internal/client"
	"github.com/battleroid/es-shuttle/internal/config"
	"github.com/battleroid/es-shuttle/internal/dlq"
	"github.com/rs/zerolog"
)

// Stats holds statistics about the shuttle operation
type Stats struct {
	ExpectedTotal    int64 // Total docs expected from source (for progress %)
	TotalDocuments   int64
	SuccessDocuments int64
	FailedDocuments  int64
	TotalBulks       int64
	SuccessBulks     int64
	FailedBulks      int64
	Duration         time.Duration
}

// Shuttle handles the data transfer between clusters
type Shuttle struct {
	sourceClient *client.Client
	destClient   *client.Client
	config       *config.Config
	dlq          *dlq.DeadLetterQueue
	logger       zerolog.Logger
	stats        Stats
}

// New creates a new Shuttle instance
func New(cfg *config.Config, logger zerolog.Logger) (*Shuttle, error) {
	sourceClient := client.NewClient(cfg.Source, cfg.Retry, logger.With().Str("cluster", "source").Logger())
	destClient := client.NewClient(cfg.Destination, cfg.Retry, logger.With().Str("cluster", "destination").Logger())

	dlqInstance, err := dlq.New(cfg.DLQ.Enabled, cfg.DLQ.Directory, logger.With().Str("component", "dlq").Logger())
	if err != nil {
		return nil, fmt.Errorf("creating DLQ: %w", err)
	}

	return &Shuttle{
		sourceClient: sourceClient,
		destClient:   destClient,
		config:       cfg,
		dlq:          dlqInstance,
		logger:       logger,
	}, nil
}

// Run executes the shuttle operation
func (s *Shuttle) Run(ctx context.Context) (*Stats, error) {
	startTime := time.Now()

	// Expand index patterns if needed
	indices, err := s.expandIndices(ctx)
	if err != nil {
		return nil, fmt.Errorf("expanding indices: %w", err)
	}

	if len(indices) == 0 {
		s.logger.Warn().Msg("No indices found to shuttle")
		return &s.stats, nil
	}

	// Get total document count across all indices for progress %
	var totalExpected int64
	for _, index := range indices {
		count, err := s.sourceClient.GetDocCount(ctx, index)
		if err != nil {
			s.logger.Warn().Err(err).Str("index", index).Msg("Failed to get doc count, progress % may be inaccurate")
		} else {
			totalExpected += count
			s.logger.Debug().Str("index", index).Int64("docs", count).Msg("Index document count")
		}
	}
	atomic.StoreInt64(&s.stats.ExpectedTotal, totalExpected)

	s.logger.Info().
		Strs("indices", indices).
		Int("count", len(indices)).
		Int64("total_docs", totalExpected).
		Msg("Starting shuttle operation")

	// Start progress reporter
	progressCtx, cancelProgress := context.WithCancel(ctx)
	go s.reportProgress(progressCtx, startTime)
	defer cancelProgress()

	// Process each index
	for _, index := range indices {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		if err := s.processIndex(ctx, index); err != nil {
			s.logger.Error().
				Err(err).
				Str("index", index).
				Msg("Failed to process index")
			// Continue with other indices
		}
	}

	// Stop progress reporter
	cancelProgress()

	// Flush any remaining DLQ documents
	if err := s.dlq.Close(); err != nil {
		s.logger.Error().Err(err).Msg("Failed to close DLQ")
	}

	s.stats.Duration = time.Since(startTime)
	s.stats.FailedDocuments = int64(s.dlq.Count())

	return &s.stats, nil
}

// reportProgress logs progress every 10 seconds
func (s *Shuttle) reportProgress(ctx context.Context, startTime time.Time) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			elapsed := time.Since(startTime)
			expected := atomic.LoadInt64(&s.stats.ExpectedTotal)
			total := atomic.LoadInt64(&s.stats.TotalDocuments)
			success := atomic.LoadInt64(&s.stats.SuccessDocuments)
			failed := int64(s.dlq.Count())

			var rate float64
			if elapsed.Seconds() > 0 {
				rate = float64(success) / elapsed.Seconds()
			}

			// Calculate percentage based on successfully indexed docs
			var pct float64
			if expected > 0 {
				pct = float64(success) / float64(expected) * 100
			}

			s.logger.Info().
				Int64("pulled", total).
				Int64("pushed", success).
				Int64("expected", expected).
				Str("progress", fmt.Sprintf("%.1f%%", pct)).
				Int64("failed", failed).
				Dur("elapsed", elapsed).
				Float64("docs_per_sec", rate).
				Msg("Progress")
		}
	}
}

func (s *Shuttle) expandIndices(ctx context.Context) ([]string, error) {
	var allIndices []string
	seen := make(map[string]bool)

	for _, pattern := range s.config.Indices {
		indices, err := s.sourceClient.GetIndices(ctx, pattern)
		if err != nil {
			return nil, fmt.Errorf("getting indices for pattern %q: %w", pattern, err)
		}

		for _, idx := range indices {
			if !seen[idx] {
				seen[idx] = true
				allIndices = append(allIndices, idx)
			}
		}
	}

	return allIndices, nil
}

func (s *Shuttle) processIndex(ctx context.Context, index string) error {
	s.logger.Info().
		Str("index", index).
		Msg("Processing index")

	docChan := make(chan []client.Hit, s.config.Bulk.Workers*2)

	var wg sync.WaitGroup
	workerErrors := make(chan error, s.config.Bulk.Workers)

	for i := 0; i < s.config.Bulk.Workers; i++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			if err := s.bulkWorker(ctx, workerID, index, docChan); err != nil {
				workerErrors <- err
			}
		}(i)
	}

	s.logger.Debug().
		Int("workers", s.config.Bulk.Workers).
		Int("channel_buffer", s.config.Bulk.Workers*2).
		Msg("Started concurrent pull/push pipeline")

	searchErr := s.searchIndex(ctx, index, docChan)
	close(docChan)

	wg.Wait()
	close(workerErrors)

	if searchErr != nil {
		return fmt.Errorf("search error: %w", searchErr)
	}

	for err := range workerErrors {
		if err != nil {
			s.logger.Error().Err(err).Str("index", index).Msg("Worker error")
		}
	}

	return nil
}

func (s *Shuttle) searchIndex(ctx context.Context, index string, docChan chan<- []client.Hit) error {
	var searchAfter []interface{}
	totalDocs := 0
	batchNum := 0

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		resp, err := s.sourceClient.Search(ctx, index, s.config.Search.Size, searchAfter)
		if err != nil {
			return fmt.Errorf("search request failed: %w", err)
		}

		if len(resp.Hits.Hits) == 0 {
			s.logger.Info().
				Str("index", index).
				Int("total_docs", totalDocs).
				Msg("Search completed")
			return nil
		}

		batchNum++
		totalDocs += len(resp.Hits.Hits)

		lastHit := resp.Hits.Hits[len(resp.Hits.Hits)-1]
		searchAfter = lastHit.Sort

		s.logger.Debug().
			Str("index", index).
			Int("batch", batchNum).
			Int("docs", len(resp.Hits.Hits)).
			Int("total", totalDocs).
			Msg("Received batch from search")

		select {
		case docChan <- resp.Hits.Hits:
		case <-ctx.Done():
			return ctx.Err()
		}

		atomic.AddInt64(&s.stats.TotalDocuments, int64(len(resp.Hits.Hits)))
	}
}

func (s *Shuttle) bulkWorker(ctx context.Context, workerID int, index string, docChan <-chan []client.Hit) error {
	logger := s.logger.With().Int("worker", workerID).Str("index", index).Logger()

	for docs := range docChan {
		if err := ctx.Err(); err != nil {
			return err
		}

		if err := s.processBatch(ctx, docs, logger); err != nil {
			logger.Error().Err(err).Msg("Failed to process batch")
			// Add all documents to DLQ
			for _, doc := range docs {
				s.dlq.Add(dlq.Document{
					Index:     doc.Index,
					ID:        doc.ID,
					Source:    doc.Source,
					Error:     err.Error(),
					ErrorType: "batch_error",
				})
			}
			atomic.AddInt64(&s.stats.FailedBulks, 1)
		}
	}

	return nil
}

func (s *Shuttle) processBatch(ctx context.Context, docs []client.Hit, logger zerolog.Logger) error {
	if len(docs) == 0 {
		return nil
	}

	atomic.AddInt64(&s.stats.TotalBulks, 1)

	// Build bulk request body
	var buf bytes.Buffer
	for _, doc := range docs {
		// Action line
		action := map[string]interface{}{
			"index": map[string]interface{}{
				"_index": doc.Index,
			},
		}

		// Preserve document ID if configured
		if s.config.Bulk.PreserveIDs && doc.ID != "" {
			action["index"].(map[string]interface{})["_id"] = doc.ID
		}

		actionBytes, err := json.Marshal(action)
		if err != nil {
			return fmt.Errorf("marshaling action: %w", err)
		}

		buf.Write(actionBytes)
		buf.WriteByte('\n')
		buf.Write(doc.Source)
		buf.WriteByte('\n')
	}

	// Send bulk request
	resp, err := s.destClient.Bulk(ctx, buf.Bytes(), s.config.Bulk.Timeout)
	if err != nil {
		return fmt.Errorf("bulk request failed: %w", err)
	}

	// Process response
	successCount := 0
	if resp.Errors {
		// Process individual item errors
		for i, item := range resp.Items {
			if item.Index != nil && item.Index.Error != nil {
				// Document failed
				if i < len(docs) {
					s.dlq.Add(dlq.Document{
						Index:     docs[i].Index,
						ID:        docs[i].ID,
						Source:    docs[i].Source,
						Error:     item.Index.Error.Reason,
						ErrorType: item.Index.Error.Type,
					})
				}
			} else {
				successCount++
			}
		}
	} else {
		successCount = len(docs)
	}

	atomic.AddInt64(&s.stats.SuccessDocuments, int64(successCount))
	atomic.AddInt64(&s.stats.SuccessBulks, 1)

	logger.Debug().
		Int("success", successCount).
		Int("total", len(docs)).
		Bool("errors", resp.Errors).
		Msg("Bulk request completed")

	return nil
}

// RetryDLQ loads DLQ files from disk and re-indexes them to the destination cluster.
// Original DLQ files are removed after processing; any documents that still fail
// are written to new DLQ files.
func (s *Shuttle) RetryDLQ(ctx context.Context) (*Stats, error) {
	startTime := time.Now()

	docs, files, err := dlq.LoadFiles(s.config.DLQ.Directory)
	if err != nil {
		return nil, fmt.Errorf("loading DLQ files: %w", err)
	}

	if len(docs) == 0 {
		s.logger.Info().Msg("No DLQ documents found to retry")
		return &s.stats, nil
	}

	atomic.StoreInt64(&s.stats.ExpectedTotal, int64(len(docs)))

	s.logger.Info().
		Int("documents", len(docs)).
		Int("files", len(files)).
		Msg("Loaded DLQ documents for retry")

	progressCtx, cancelProgress := context.WithCancel(ctx)
	go s.reportProgress(progressCtx, startTime)
	defer cancelProgress()

	docChan := make(chan []client.Hit, s.config.Bulk.Workers*2)

	var wg sync.WaitGroup
	workerErrors := make(chan error, s.config.Bulk.Workers)

	for i := 0; i < s.config.Bulk.Workers; i++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			if err := s.bulkWorker(ctx, workerID, "dlq-retry", docChan); err != nil {
				workerErrors <- err
			}
		}(i)
	}

	batchSize := s.config.Search.Size
	for i := 0; i < len(docs); i += batchSize {
		if err := ctx.Err(); err != nil {
			break
		}

		end := i + batchSize
		if end > len(docs) {
			end = len(docs)
		}

		batch := make([]client.Hit, 0, end-i)
		for _, doc := range docs[i:end] {
			batch = append(batch, client.Hit{
				Index:  doc.Index,
				ID:     doc.ID,
				Source: doc.Source,
			})
		}

		atomic.AddInt64(&s.stats.TotalDocuments, int64(len(batch)))

		select {
		case docChan <- batch:
		case <-ctx.Done():
		}
	}

	close(docChan)
	wg.Wait()
	close(workerErrors)

	for err := range workerErrors {
		if err != nil {
			s.logger.Error().Err(err).Msg("Worker error during DLQ retry")
		}
	}

	cancelProgress()

	if err := s.dlq.Close(); err != nil {
		s.logger.Error().Err(err).Msg("Failed to close DLQ")
	}

	for _, f := range files {
		if err := os.Remove(f); err != nil {
			s.logger.Warn().Err(err).Str("file", f).Msg("Failed to remove processed DLQ file")
		} else {
			s.logger.Debug().Str("file", f).Msg("Removed processed DLQ file")
		}
	}

	s.stats.Duration = time.Since(startTime)
	s.stats.FailedDocuments = int64(s.dlq.Count())

	return &s.stats, nil
}

// GetStats returns the current statistics
func (s *Shuttle) GetStats() *Stats {
	return &s.stats
}
