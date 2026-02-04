package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/battleroid/es-shuttle/internal/config"
	"github.com/rs/zerolog"
	"golang.org/x/time/rate"
)

// Client is an OpenSearch HTTP client with retry logic
type Client struct {
	httpClient  *http.Client
	baseURL     string
	username    string
	password    string
	retryConfig config.RetryConfig
	logger      zerolog.Logger
	limiter     *rate.Limiter
}

// NewClient creates a new OpenSearch client
func NewClient(cfg config.ClusterConfig, retryCfg config.RetryConfig, logger zerolog.Logger) *Client {
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: cfg.Insecure,
		},
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 100,
		IdleConnTimeout:     90 * time.Second,
	}

	return &Client{
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   60 * time.Second,
		},
		baseURL:     cfg.URL,
		username:    cfg.Username,
		password:    cfg.Password,
		retryConfig: retryCfg,
		logger:      logger,
		limiter:     rate.NewLimiter(rate.Limit(100), 10), // 100 requests/sec with burst of 10
	}
}

// Response wraps an HTTP response
type Response struct {
	StatusCode int
	Body       []byte
	Headers    http.Header
}

// Do performs an HTTP request with retry logic
func (c *Client) Do(ctx context.Context, method, path string, body []byte) (*Response, error) {
	var lastErr error
	wait := c.retryConfig.InitialWait

	for attempt := 0; attempt <= c.retryConfig.MaxRetries; attempt++ {
		if attempt > 0 {
			c.logger.Debug().
				Int("attempt", attempt).
				Dur("wait", wait).
				Msg("Retrying request")

			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
			}

			// Exponential backoff
			wait = time.Duration(float64(wait) * c.retryConfig.Multiplier)
			if wait > c.retryConfig.MaxWait {
				wait = c.retryConfig.MaxWait
			}
		}

		// Rate limiting
		if err := c.limiter.Wait(ctx); err != nil {
			return nil, fmt.Errorf("rate limiter error: %w", err)
		}

		resp, err := c.doRequest(ctx, method, path, body)
		if err != nil {
			lastErr = err
			c.logger.Warn().
				Err(err).
				Int("attempt", attempt).
				Str("method", method).
				Str("path", path).
				Msg("Request failed")
			continue
		}

		// Check for retryable status codes
		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("retryable status code: %d", resp.StatusCode)
			c.logger.Warn().
				Int("status", resp.StatusCode).
				Int("attempt", attempt).
				Str("method", method).
				Str("path", path).
				Msg("Retryable error")

			// Check for Retry-After header on 429
			if resp.StatusCode == 429 {
				if retryAfter := resp.Headers.Get("Retry-After"); retryAfter != "" {
					if parsed, err := time.ParseDuration(retryAfter + "s"); err == nil {
						wait = parsed
					}
				}
			}
			continue
		}

		return resp, nil
	}

	return nil, fmt.Errorf("max retries exceeded: %w", lastErr)
}

func (c *Client) doRequest(ctx context.Context, method, path string, body []byte) (*Response, error) {
	url := c.baseURL + path

	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	if c.username != "" && c.password != "" {
		req.SetBasicAuth(c.username, c.password)
	}

	c.logger.Debug().
		Str("method", method).
		Str("url", url).
		Msg("Sending request")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("executing request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading response body: %w", err)
	}

	return &Response{
		StatusCode: resp.StatusCode,
		Body:       respBody,
		Headers:    resp.Header,
	}, nil
}

// Scroll initiates or continues a scroll
func (c *Client) Scroll(ctx context.Context, index string, scrollTimeout time.Duration, size int, scrollID string) (*ScrollResponse, error) {
	var path string
	var body []byte
	var err error

	if scrollID == "" {
		// Initial scroll request
		path = fmt.Sprintf("/%s/_search?scroll=%s", index, formatDuration(scrollTimeout))
		body, err = json.Marshal(map[string]interface{}{
			"size": size,
			"query": map[string]interface{}{
				"match_all": map[string]interface{}{},
			},
			"sort": []string{"_doc"},
		})
	} else {
		// Continue scroll
		path = "/_search/scroll"
		body, err = json.Marshal(map[string]interface{}{
			"scroll":    formatDuration(scrollTimeout),
			"scroll_id": scrollID,
		})
	}

	if err != nil {
		return nil, fmt.Errorf("marshaling scroll request: %w", err)
	}

	resp, err := c.Do(ctx, "POST", path, body)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("scroll failed with status %d: %s", resp.StatusCode, string(resp.Body))
	}

	var scrollResp ScrollResponse
	if err := json.Unmarshal(resp.Body, &scrollResp); err != nil {
		return nil, fmt.Errorf("unmarshaling scroll response: %w", err)
	}

	return &scrollResp, nil
}

// ClearScroll clears a scroll context
func (c *Client) ClearScroll(ctx context.Context, scrollID string) error {
	body, _ := json.Marshal(map[string]interface{}{
		"scroll_id": scrollID,
	})

	_, err := c.Do(ctx, "DELETE", "/_search/scroll", body)
	return err
}

// Bulk performs a bulk indexing request
func (c *Client) Bulk(ctx context.Context, body []byte, timeout time.Duration) (*BulkResponse, error) {
	path := fmt.Sprintf("/_bulk?timeout=%s", formatDuration(timeout))

	resp, err := c.Do(ctx, "POST", path, body)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != 200 && resp.StatusCode != 201 {
		return nil, fmt.Errorf("bulk failed with status %d: %s", resp.StatusCode, string(resp.Body))
	}

	var bulkResp BulkResponse
	if err := json.Unmarshal(resp.Body, &bulkResp); err != nil {
		return nil, fmt.Errorf("unmarshaling bulk response: %w", err)
	}

	return &bulkResp, nil
}

// GetDocCount returns the document count for an index
func (c *Client) GetDocCount(ctx context.Context, index string) (int64, error) {
	path := fmt.Sprintf("/%s/_count", index)

	resp, err := c.Do(ctx, "GET", path, nil)
	if err != nil {
		return 0, err
	}

	if resp.StatusCode != 200 {
		return 0, fmt.Errorf("count failed with status %d: %s", resp.StatusCode, string(resp.Body))
	}

	var countResp struct {
		Count int64 `json:"count"`
	}
	if err := json.Unmarshal(resp.Body, &countResp); err != nil {
		return 0, fmt.Errorf("unmarshaling count response: %w", err)
	}

	return countResp.Count, nil
}

// GetIndices returns a list of indices matching a pattern
func (c *Client) GetIndices(ctx context.Context, pattern string) ([]string, error) {
	path := fmt.Sprintf("/_cat/indices/%s?format=json", pattern)

	resp, err := c.Do(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode == 404 {
		return nil, nil // No matching indices
	}

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("get indices failed with status %d: %s", resp.StatusCode, string(resp.Body))
	}

	var indices []struct {
		Index string `json:"index"`
	}
	if err := json.Unmarshal(resp.Body, &indices); err != nil {
		return nil, fmt.Errorf("unmarshaling indices response: %w", err)
	}

	result := make([]string, len(indices))
	for i, idx := range indices {
		result[i] = idx.Index
	}

	return result, nil
}

// ScrollResponse represents the response from a scroll API call
type ScrollResponse struct {
	ScrollID string `json:"_scroll_id"`
	Hits     struct {
		Total struct {
			Value int `json:"value"`
		} `json:"total"`
		Hits []Hit `json:"hits"`
	} `json:"hits"`
}

// Hit represents a single document hit
type Hit struct {
	Index  string          `json:"_index"`
	ID     string          `json:"_id"`
	Source json.RawMessage `json:"_source"`
}

// BulkResponse represents the response from a bulk API call
type BulkResponse struct {
	Took   int  `json:"took"`
	Errors bool `json:"errors"`
	Items  []struct {
		Index *BulkItemResponse `json:"index,omitempty"`
	} `json:"items"`
}

// BulkItemResponse represents a single item response in a bulk operation
type BulkItemResponse struct {
	Index  string `json:"_index"`
	ID     string `json:"_id"`
	Status int    `json:"status"`
	Error  *struct {
		Type   string `json:"type"`
		Reason string `json:"reason"`
	} `json:"error,omitempty"`
}

func formatDuration(d time.Duration) string {
	if d >= time.Minute {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%ds", int(d.Seconds()))
}
