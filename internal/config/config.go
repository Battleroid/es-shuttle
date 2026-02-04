package config

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/viper"
)

// Config holds all configuration for es-shuttle
type Config struct {
	Source      ClusterConfig `mapstructure:"source"`
	Destination ClusterConfig `mapstructure:"destination"`
	Indices     []string      `mapstructure:"indices"`
	Scroll      ScrollConfig  `mapstructure:"scroll"`
	Bulk        BulkConfig    `mapstructure:"bulk"`
	Retry       RetryConfig   `mapstructure:"retry"`
	DLQ         DLQConfig     `mapstructure:"dlq"`
	Logging     LogConfig     `mapstructure:"logging"`
}

// ClusterConfig holds configuration for an OpenSearch cluster
type ClusterConfig struct {
	URL      string `mapstructure:"url"`
	Username string `mapstructure:"username"`
	Password string `mapstructure:"password"`
	Insecure bool   `mapstructure:"insecure"` // Skip TLS verification
}

// ScrollConfig holds scroll API configuration
type ScrollConfig struct {
	Size    int           `mapstructure:"size"`
	Timeout time.Duration `mapstructure:"timeout"`
}

// BulkConfig holds bulk indexing configuration
type BulkConfig struct {
	BatchSize   int           `mapstructure:"batch_size"`
	FlushBytes  int           `mapstructure:"flush_bytes"`
	Workers     int           `mapstructure:"workers"`
	Timeout     time.Duration `mapstructure:"timeout"`
	PreserveIDs bool          `mapstructure:"preserve_ids"`
}

// RetryConfig holds retry configuration
type RetryConfig struct {
	MaxRetries  int           `mapstructure:"max_retries"`
	InitialWait time.Duration `mapstructure:"initial_wait"`
	MaxWait     time.Duration `mapstructure:"max_wait"`
	Multiplier  float64       `mapstructure:"multiplier"`
}

// DLQConfig holds dead letter queue configuration
type DLQConfig struct {
	Enabled   bool   `mapstructure:"enabled"`
	Directory string `mapstructure:"directory"`
}

// LogConfig holds logging configuration
type LogConfig struct {
	Level  string `mapstructure:"level"`
	Format string `mapstructure:"format"` // "json" or "console"
}

// DefaultConfig returns a configuration with sensible defaults
func DefaultConfig() *Config {
	return &Config{
		Scroll: ScrollConfig{
			Size:    1000,
			Timeout: 5 * time.Minute,
		},
		Bulk: BulkConfig{
			BatchSize:   500,
			FlushBytes:  5 * 1024 * 1024, // 5MB
			Workers:     2,
			Timeout:     60 * time.Second,
			PreserveIDs: true,
		},
		Retry: RetryConfig{
			MaxRetries:  5,
			InitialWait: 1 * time.Second,
			MaxWait:     30 * time.Second,
			Multiplier:  2.0,
		},
		DLQ: DLQConfig{
			Enabled:   true,
			Directory: "./dlq",
		},
		Logging: LogConfig{
			Level:  "info",
			Format: "console",
		},
	}
}

// Load loads configuration from file, environment variables, and CLI flags
func Load(configFile string) (*Config, error) {
	cfg := DefaultConfig()

	v := viper.New()

	// Set defaults
	setDefaults(v)

	// Config file
	if configFile != "" {
		v.SetConfigFile(configFile)
	} else {
		v.SetConfigName("config")
		v.SetConfigType("yaml")
		v.AddConfigPath(".")
		v.AddConfigPath("$HOME/.es-shuttle")
		v.AddConfigPath("/etc/es-shuttle")
	}

	// Environment variables
	v.SetEnvPrefix("ES_SHUTTLE")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	// Bind specific env vars for sensitive data
	bindEnvVars(v)

	// Read config file (optional)
	if err := v.ReadInConfig(); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); !ok {
			return nil, fmt.Errorf("error reading config file: %w", err)
		}
		// Config file not found is okay, we can use env vars and CLI flags
	}

	// Unmarshal into struct
	if err := v.Unmarshal(cfg); err != nil {
		return nil, fmt.Errorf("error unmarshaling config: %w", err)
	}

	// Override with environment variables for sensitive fields
	overrideFromEnv(cfg)

	return cfg, nil
}

func setDefaults(v *viper.Viper) {
	// Scroll defaults
	v.SetDefault("scroll.size", 1000)
	v.SetDefault("scroll.timeout", "5m")

	// Bulk defaults
	v.SetDefault("bulk.batch_size", 500)
	v.SetDefault("bulk.flush_bytes", 5*1024*1024)
	v.SetDefault("bulk.workers", 2)
	v.SetDefault("bulk.timeout", "60s")
	v.SetDefault("bulk.preserve_ids", true)

	// Retry defaults
	v.SetDefault("retry.max_retries", 5)
	v.SetDefault("retry.initial_wait", "1s")
	v.SetDefault("retry.max_wait", "30s")
	v.SetDefault("retry.multiplier", 2.0)

	// DLQ defaults
	v.SetDefault("dlq.enabled", true)
	v.SetDefault("dlq.directory", "./dlq")

	// Logging defaults
	v.SetDefault("logging.level", "info")
	v.SetDefault("logging.format", "console")
}

func bindEnvVars(v *viper.Viper) {
	// Source cluster
	v.BindEnv("source.url", "ES_SHUTTLE_SOURCE_URL")
	v.BindEnv("source.username", "ES_SHUTTLE_SOURCE_USERNAME")
	v.BindEnv("source.password", "ES_SHUTTLE_SOURCE_PASSWORD")
	v.BindEnv("source.insecure", "ES_SHUTTLE_SOURCE_INSECURE")

	// Destination cluster
	v.BindEnv("destination.url", "ES_SHUTTLE_DEST_URL")
	v.BindEnv("destination.username", "ES_SHUTTLE_DEST_USERNAME")
	v.BindEnv("destination.password", "ES_SHUTTLE_DEST_PASSWORD")
	v.BindEnv("destination.insecure", "ES_SHUTTLE_DEST_INSECURE")
}

func overrideFromEnv(cfg *Config) {
	// Source cluster overrides
	if url := os.Getenv("ES_SHUTTLE_SOURCE_URL"); url != "" {
		cfg.Source.URL = url
	}
	if username := os.Getenv("ES_SHUTTLE_SOURCE_USERNAME"); username != "" {
		cfg.Source.Username = username
	}
	if password := os.Getenv("ES_SHUTTLE_SOURCE_PASSWORD"); password != "" {
		cfg.Source.Password = password
	}

	// Destination cluster overrides
	if url := os.Getenv("ES_SHUTTLE_DEST_URL"); url != "" {
		cfg.Destination.URL = url
	}
	if username := os.Getenv("ES_SHUTTLE_DEST_USERNAME"); username != "" {
		cfg.Destination.Username = username
	}
	if password := os.Getenv("ES_SHUTTLE_DEST_PASSWORD"); password != "" {
		cfg.Destination.Password = password
	}
}

// Validate validates the configuration
func (c *Config) Validate() error {
	if c.Source.URL == "" {
		return fmt.Errorf("source URL is required")
	}
	if c.Destination.URL == "" {
		return fmt.Errorf("destination URL is required")
	}
	if len(c.Indices) == 0 {
		return fmt.Errorf("at least one index is required")
	}
	if c.Scroll.Size <= 0 {
		return fmt.Errorf("scroll size must be positive")
	}
	if c.Bulk.BatchSize <= 0 {
		return fmt.Errorf("bulk batch size must be positive")
	}
	if c.Bulk.Workers <= 0 {
		return fmt.Errorf("bulk workers must be positive")
	}
	return nil
}
