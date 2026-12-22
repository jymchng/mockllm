// Package config loads MockLLM configuration from defaults, an optional YAML
// file, and MOCKLLM_* environment variable overrides.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-viper/mapstructure/v2"
	"github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/env"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/v2"
)

// Supported storage drivers.
const (
	DriverSQLite   = "sqlite"
	DriverPostgres = "postgres"
	DriverMemory   = "memory"
	DriverLocalFS  = "local"
)

// Supported replay matching modes.
const (
	MatchModeStrict     = "strict"
	MatchModeNormalized = "normalized"
	MatchModeOrdered    = "ordered"
	MatchModeKeyed      = "keyed"
)

type ServerConfig struct {
	Host            string        `koanf:"host"`
	Port            int           `koanf:"port"`
	ReadTimeout     time.Duration `koanf:"read_timeout"`
	WriteTimeout    time.Duration `koanf:"write_timeout"`
	IdleTimeout     time.Duration `koanf:"idle_timeout"`
	ShutdownTimeout time.Duration `koanf:"shutdown_timeout"`
}

type DatabaseConfig struct {
	Driver             string `koanf:"driver"`
	DSN                string `koanf:"dsn"`
	SQLitePath         string `koanf:"sqlite_path"`
	MaxOpenConnections int    `koanf:"max_open_connections"`
	MaxIdleConnections int    `koanf:"max_idle_connections"`
}

// EffectiveDSN returns the connection string to use for the configured
// driver, deriving a SQLite DSN from SQLitePath when DSN is empty.
func (c DatabaseConfig) EffectiveDSN() string {
	if c.DSN != "" {
		return c.DSN
	}
	if c.Driver == DriverSQLite {
		return fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)", c.SQLitePath)
	}
	return ""
}

type BlobStorageConfig struct {
	Driver string `koanf:"driver"`
	Path   string `koanf:"path"`
}

type RecordingConfig struct {
	Enabled                bool  `koanf:"enabled"`
	CaptureRequests        bool  `koanf:"capture_requests"`
	CaptureResponses       bool  `koanf:"capture_responses"`
	CaptureHeaders         bool  `koanf:"capture_headers"`
	CaptureStreaming       bool  `koanf:"capture_streaming"`
	CaptureTiming          bool  `koanf:"capture_timing"`
	ContinueOnCaptureError bool  `koanf:"continue_on_capture_error"`
	MaxBodySize            int64 `koanf:"max_body_size"`
	QueueSize              int   `koanf:"queue_size"`
}

type MatchingConfig struct {
	IgnoredHeaders     []string `koanf:"ignored_headers"`
	IgnoredJSONPaths   []string `koanf:"ignored_json_paths"`
	DefaultSessionName string   `koanf:"default_session_name"`
}

type ReplayConfig struct {
	Enabled                bool           `koanf:"enabled"`
	DefaultMode            string         `koanf:"default_mode"`
	StrictMatching         bool           `koanf:"strict_matching"`
	PreserveStreamTiming   bool           `koanf:"preserve_stream_timing"`
	FallbackToUpstream     bool           `koanf:"fallback_to_upstream"`
	DefaultSpeedMultiplier float64        `koanf:"default_speed_multiplier"`
	Matching               MatchingConfig `koanf:"matching"`
}

type ProviderConfig struct {
	BaseURL string        `koanf:"base_url"`
	Timeout time.Duration `koanf:"timeout"`
}

type SecurityConfig struct {
	RedactHeaders   []string `koanf:"redact_headers"`
	RedactJSONPaths []string `koanf:"redact_json_paths"`
}

type ObservabilityConfig struct {
	LogLevel string `koanf:"log_level"`
	Logging  bool   `koanf:"logging"`
	Metrics  bool   `koanf:"metrics"`
	Tracing  bool   `koanf:"tracing"`
}

type Config struct {
	Server        ServerConfig              `koanf:"server"`
	Database      DatabaseConfig            `koanf:"database"`
	BlobStorage   BlobStorageConfig         `koanf:"blob_storage"`
	Recording     RecordingConfig           `koanf:"recording"`
	Replay        ReplayConfig              `koanf:"replay"`
	Providers     map[string]ProviderConfig `koanf:"providers"`
	Security      SecurityConfig            `koanf:"security"`
	Observability ObservabilityConfig       `koanf:"observability"`
	Tenant        string                    `koanf:"tenant"`
}

// Defaults returns the built-in configuration, matching configs/config.yaml.
func Defaults() *Config {
	return &Config{
		Server: ServerConfig{
			Host:            "0.0.0.0",
			Port:            8080,
			ReadTimeout:     30 * time.Second,
			WriteTimeout:    0,
			IdleTimeout:     120 * time.Second,
			ShutdownTimeout: 30 * time.Second,
		},
		Database: DatabaseConfig{
			Driver:             DriverSQLite,
			SQLitePath:         "./data/mockllm.db",
			MaxOpenConnections: 25,
			MaxIdleConnections: 10,
		},
		BlobStorage: BlobStorageConfig{Driver: DriverLocalFS, Path: "./data/blobs"},
		Recording: RecordingConfig{
			Enabled:                true,
			CaptureRequests:        true,
			CaptureResponses:       true,
			CaptureHeaders:         true,
			CaptureStreaming:       true,
			CaptureTiming:          true,
			ContinueOnCaptureError: true,
			MaxBodySize:            52428800,
			QueueSize:              1000,
		},
		Replay: ReplayConfig{
			Enabled:                true,
			DefaultMode:            "strict",
			StrictMatching:         true,
			PreserveStreamTiming:   true,
			FallbackToUpstream:     false,
			DefaultSpeedMultiplier: 1.0,
			Matching: MatchingConfig{
				IgnoredHeaders:     []string{"authorization", "x-request-id"},
				IgnoredJSONPaths:   []string{},
				DefaultSessionName: "default",
			},
		},
		Providers: map[string]ProviderConfig{
			"openai":    {BaseURL: "https://api.openai.com", Timeout: 120 * time.Second},
			"anthropic": {BaseURL: "https://api.anthropic.com", Timeout: 120 * time.Second},
		},
		Security: SecurityConfig{
			RedactHeaders:   []string{"authorization", "x-api-key", "api-key", "cookie", "set-cookie"},
			RedactJSONPaths: []string{},
		},
		Observability: ObservabilityConfig{LogLevel: "info", Logging: true, Metrics: true, Tracing: true},
		Tenant:        "default",
	}
}

// Load builds the effective configuration: defaults, overlaid by the YAML
// file at path (when path is non-empty and exists), overlaid by
// MOCKLLM_* environment variables (MOCKLLM_SERVER__PORT -> server.port).
func Load(path string) (*Config, error) {
	cfg := Defaults()
	k := koanf.New(".")

	if path != "" {
		if _, err := os.Stat(path); err == nil {
			if err := k.Load(file.Provider(path), yaml.Parser()); err != nil {
				return nil, fmt.Errorf("load config file %s: %w", path, err)
			}
		}
	}

	// Environment overrides.
	k.Load(env.Provider("MOCKLLM_", ".", func(s string) string {
		return strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(s, "MOCKLLM_")), "__", ".")
	}), nil)

	if err := k.UnmarshalWithConf("", cfg, koanf.UnmarshalConf{
		Tag: "koanf",
		DecoderConfig: &mapstructure.DecoderConfig{
			DecodeHook: mapstructure.ComposeDecodeHookFunc(
				mapstructure.StringToTimeDurationHookFunc(),
			),
			Result:           cfg,
			WeaklyTypedInput: true,
			TagName:          "koanf",
		},
	}); err != nil {
		return nil, fmt.Errorf("decode config: %w", err)
	}

	expandSecrets(cfg)
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// expandSecrets resolves ${VAR} references inside string configuration
// values (e.g. database DSN) from the process environment.
func expandSecrets(cfg *Config) {
	if strings.Contains(cfg.Database.DSN, "${") {
		cfg.Database.DSN = os.ExpandEnv(cfg.Database.DSN)
	}
	if strings.Contains(cfg.BlobStorage.Path, "${") {
		cfg.BlobStorage.Path = os.ExpandEnv(cfg.BlobStorage.Path)
	}
	if strings.Contains(cfg.Database.SQLitePath, "${") {
		cfg.Database.SQLitePath = os.ExpandEnv(cfg.Database.SQLitePath)
	}
}

// Validate checks driver and mode values.
func (c *Config) Validate() error {
	switch c.Database.Driver {
	case DriverSQLite, DriverPostgres, DriverMemory:
	default:
		return fmt.Errorf("database.driver must be one of: sqlite, postgres, memory (got %q)", c.Database.Driver)
	}
	switch c.BlobStorage.Driver {
	case DriverLocalFS, "memory":
	default:
		return fmt.Errorf("blob_storage.driver must be one of: local, memory (got %q)", c.BlobStorage.Driver)
	}
	switch c.Replay.DefaultMode {
	case "strict", "normalized", "ordered", "keyed":
	default:
		return fmt.Errorf("replay.default_mode must be one of: strict, normalized, ordered, keyed (got %q)", c.Replay.DefaultMode)
	}
	if c.Recording.MaxBodySize <= 0 {
		return fmt.Errorf("recording.max_body_size must be positive")
	}
	if c.Server.Port <= 0 || c.Server.Port > 65535 {
		return fmt.Errorf("server.port must be in range 1-65535")
	}
	if len(c.Providers) == 0 {
		return fmt.Errorf("at least one provider must be configured")
	}
	return nil
}

// EnsureDirs creates the data directories referenced by the configuration.
func (c *Config) EnsureDirs() error {
	if c.Database.Driver == DriverSQLite && c.Database.DSN == "" {
		if err := os.MkdirAll(filepath.Dir(c.Database.SQLitePath), 0o755); err != nil {
			return err
		}
	}
	if c.BlobStorage.Driver == DriverLocalFS {
		if err := os.MkdirAll(c.BlobStorage.Path, 0o755); err != nil {
			return err
		}
	}
	return nil
}
