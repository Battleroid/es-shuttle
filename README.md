# es-shuttle

A fault-tolerant CLI tool for backfilling data between OpenSearch/Elasticsearch clusters.

## Features

- **Scroll & Bulk**: Efficiently scrolls through source indices and bulk indexes to destination
- **Fault Tolerant**: Handles 429s (rate limiting) and server errors with exponential backoff
- **Configurable**: Adjustable timeouts, batch sizes, and worker counts
- **Flexible Configuration**: CLI flags, environment variables, or YAML/JSON config files
- **Dead Letter Queue**: Failed documents are saved to disk for later processing
- **Detailed Reporting**: Summary of transferred documents, failures, and throughput
- **Debug Mode**: Verbose logging for troubleshooting

## Installation

```bash
# Clone the repository
git clone https://github.com/battleroid/es-shuttle.git
cd es-shuttle

# Build
go build -o es-shuttle .

# Or install directly
go install github.com/battleroid/es-shuttle@latest
```

## Quick Start

### Using a Config File

```bash
# Copy and edit the example config
cp config.example.yaml config.yaml
vim config.yaml

# Set credentials via environment variables (recommended)
export ES_SHUTTLE_SOURCE_PASSWORD="source-password"
export ES_SHUTTLE_DEST_PASSWORD="dest-password"

# Run the shuttle
./es-shuttle run --config config.yaml
```

### Using CLI Flags

```bash
# Set credentials via environment variables
export ES_SHUTTLE_SOURCE_USERNAME="admin"
export ES_SHUTTLE_SOURCE_PASSWORD="source-password"
export ES_SHUTTLE_DEST_USERNAME="admin"
export ES_SHUTTLE_DEST_PASSWORD="dest-password"

# Run with CLI flags
./es-shuttle run \
  --source-url https://source:9200 \
  --dest-url https://dest:9200 \
  --indices "logs-*,metrics-*" \
  --scroll-size 1000 \
  --bulk-workers 4
```

### Using Only Environment Variables

```bash
export ES_SHUTTLE_SOURCE_URL="https://source:9200"
export ES_SHUTTLE_SOURCE_USERNAME="admin"
export ES_SHUTTLE_SOURCE_PASSWORD="source-password"
export ES_SHUTTLE_DEST_URL="https://dest:9200"
export ES_SHUTTLE_DEST_USERNAME="admin"
export ES_SHUTTLE_DEST_PASSWORD="dest-password"

./es-shuttle run --indices "my-index-*"
```

## Configuration

Configuration is loaded in the following priority (highest to lowest):

1. CLI flags
2. Environment variables (`ES_SHUTTLE_*`)
3. Config file (`config.yaml`)
4. Default values

### Environment Variables

| Variable | Description |
|----------|-------------|
| `ES_SHUTTLE_SOURCE_URL` | Source cluster URL |
| `ES_SHUTTLE_SOURCE_USERNAME` | Source cluster username |
| `ES_SHUTTLE_SOURCE_PASSWORD` | Source cluster password |
| `ES_SHUTTLE_SOURCE_INSECURE` | Skip TLS verification for source |
| `ES_SHUTTLE_DEST_URL` | Destination cluster URL |
| `ES_SHUTTLE_DEST_USERNAME` | Destination cluster username |
| `ES_SHUTTLE_DEST_PASSWORD` | Destination cluster password |
| `ES_SHUTTLE_DEST_INSECURE` | Skip TLS verification for destination |

### CLI Flags

```
Global Flags:
      --config string       config file (default is ./config.yaml)
      --debug               enable debug logging
      --log-format string   log format (console or json) (default "console")

Run Flags:
      --source-url string       source cluster URL
      --source-username string  source cluster username
      --source-password string  source cluster password
      --source-insecure         skip TLS verification for source
      --dest-url string         destination cluster URL
      --dest-username string    destination cluster username
      --dest-password string    destination cluster password
      --dest-insecure           skip TLS verification for destination
      --indices strings         comma-separated list of indices or patterns
      --scroll-size int         documents per scroll batch (default 1000)
      --scroll-timeout string   scroll context timeout (default "5m")
      --bulk-batch-size int     documents per bulk request (default 500)
      --bulk-workers int        parallel bulk workers (default 2)
      --bulk-timeout string     bulk request timeout (default "60s")
      --preserve-ids            preserve document IDs (default true)
      --max-retries int         max retries for failed requests (default 5)
      --initial-wait string     initial retry wait time (default "1s")
      --max-wait string         max retry wait time (default "30s")
      --dlq-enabled             enable dead letter queue (default true)
      --dlq-directory string    DLQ directory (default "./dlq")
```

## Commands

### run

Run the data shuttle operation:

```bash
es-shuttle run --config config.yaml
```

### validate

Validate configuration and display resolved settings:

```bash
es-shuttle validate --config config.yaml
```

### version

Display version information:

```bash
es-shuttle version
```

## Dead Letter Queue

Failed documents are saved to the DLQ directory as JSON files. Each file contains an array of failed documents with their error details:

```json
[
  {
    "index": "logs-2024.01.15",
    "id": "doc123",
    "source": { ... },
    "error": "mapper_parsing_exception",
    "error_type": "strict_dynamic_mapping_exception",
    "timestamp": "2024-01-15T10:30:00Z"
  }
]
```

To retry failed documents, you can process the DLQ files and re-index them.

## Tuning for Performance

### For High-Volume Transfers

```yaml
scroll:
  size: 5000         # Larger scroll batches

bulk:
  batch_size: 1000   # Larger bulk batches
  workers: 8         # More parallel workers
  timeout: 120s      # Longer timeout for large batches
```

### For Rate-Limited Clusters

```yaml
scroll:
  size: 500          # Smaller batches

bulk:
  batch_size: 200    # Smaller bulk requests
  workers: 1         # Single worker

retry:
  max_retries: 10    # More retries
  initial_wait: 5s   # Longer initial wait
  max_wait: 120s     # Much longer max wait
```

## Example Report Output

```
============================================================
                    SHUTTLE REPORT
============================================================

  Duration:              5m32s

  Documents:
    Total Processed:     1,234,567
    Successfully Sent:   1,234,555
    Failed:              12

  Bulk Requests:
    Total:               2,469
    Successful:          2,469
    Failed:              0

  Throughput:            3,721.45 docs/sec

============================================================
```

## Building from Source

```bash
# Build with version info
VERSION=$(git describe --tags --always --dirty)
COMMIT=$(git rev-parse --short HEAD)
DATE=$(date -u +"%Y-%m-%dT%H:%M:%SZ")

go build -ldflags "-X github.com/battleroid/es-shuttle/cmd.Version=$VERSION \
                   -X github.com/battleroid/es-shuttle/cmd.Commit=$COMMIT \
                   -X github.com/battleroid/es-shuttle/cmd.BuildDate=$DATE" \
         -o es-shuttle .
```

## License

MIT License
