.PHONY: build clean test lint run

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "none")
BUILD_DATE ?= $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")
LDFLAGS = -ldflags "-X github.com/battleroid/es-shuttle/cmd.Version=$(VERSION) \
                    -X github.com/battleroid/es-shuttle/cmd.Commit=$(COMMIT) \
                    -X github.com/battleroid/es-shuttle/cmd.BuildDate=$(BUILD_DATE)"

# Default target
all: build

# Build the binary
build:
	go build $(LDFLAGS) -o es-shuttle .

# Build for multiple platforms
build-all:
	GOOS=linux GOARCH=amd64 go build $(LDFLAGS) -o es-shuttle-linux-amd64 .
	GOOS=linux GOARCH=arm64 go build $(LDFLAGS) -o es-shuttle-linux-arm64 .
	GOOS=darwin GOARCH=amd64 go build $(LDFLAGS) -o es-shuttle-darwin-amd64 .
	GOOS=darwin GOARCH=arm64 go build $(LDFLAGS) -o es-shuttle-darwin-arm64 .
	GOOS=windows GOARCH=amd64 go build $(LDFLAGS) -o es-shuttle-windows-amd64.exe .

# Run tests
test:
	go test -v ./...

# Run tests with coverage
test-coverage:
	go test -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out -o coverage.html

# Run linter
lint:
	golangci-lint run

# Clean build artifacts
clean:
	rm -f es-shuttle es-shuttle-*
	rm -f coverage.out coverage.html
	rm -rf dlq/

# Run the shuttle (requires config.yaml)
run: build
	./es-shuttle run --config config.yaml

# Validate configuration
validate: build
	./es-shuttle validate --config config.yaml

# Install to GOPATH/bin
install:
	go install $(LDFLAGS) .

# Download dependencies
deps:
	go mod tidy
	go mod download

# Format code
fmt:
	go fmt ./...

# Vet code
vet:
	go vet ./...
