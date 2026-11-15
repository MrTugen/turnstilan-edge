// Package config loads and validates the turnstile-edge runtime configuration
// from environment variables (with optional .env file support). Defaults and
// behaviour mirror the previous Node.js implementation in src/config.js so
// existing operator .env files keep working unchanged.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Config is the fully resolved runtime configuration.
type Config struct {
	NodeEnv  string
	LogLevel string

	HTTP HTTPConfig
	WS   WSConfig

	DBPath     string
	EdgeID     string
	EdgeSecret string

	API APIConfig

	SyncIntervalMs   int
	OutboxIntervalMs int

	DeviceDirections        map[string]string
	UseOpenDoorAfterAllow   bool
	OpenDoorDelayMs         int
	RFIDFormat              string
	ParticipantImageBaseURL string
}

type HTTPConfig struct {
	Host string
	Port int
}

type WSConfig struct {
	Host string
	Port int
}

type APIConfig struct {
	BaseURL              string
	SnapshotFullPath     string
	EventsBatchPath      string
	HealthPath           string
	SnapshotTimeoutMs    int
	EventUploadTimeoutMs int
}

// Load resolves the configuration. It first reads the .env file (if present in
// the current working directory) without overriding any pre-set environment
// variables, then materialises the Config from process env.
func Load() (*Config, error) {
	if err := loadDotEnv(".env"); err != nil {
		return nil, fmt.Errorf("read .env: %w", err)
	}
	return parse()
}

func parse() (*Config, error) {
	dbPath, err := requiredEnv("DB_PATH", "./data/edge.sqlite")
	if err != nil {
		return nil, err
	}
	edgeID, err := requiredEnv("EDGE_ID", "turnstile-edge-01")
	if err != nil {
		return nil, err
	}
	edgeSecret, err := requiredEnv("EDGE_SECRET", "")
	if err != nil {
		return nil, err
	}
	apiBase, err := requiredEnv("API_BASE_URL", "https://api.example.no")
	if err != nil {
		return nil, err
	}
	apiBase = strings.TrimRight(apiBase, "/")

	httpPort, err := intEnv("HTTP_PORT", 8080)
	if err != nil {
		return nil, err
	}
	wsPort, err := intEnv("WS_PORT", 7788)
	if err != nil {
		return nil, err
	}
	snapTimeout, err := intEnv("SNAPSHOT_TIMEOUT_MS", 20000)
	if err != nil {
		return nil, err
	}
	uploadTimeout, err := intEnv("EVENT_UPLOAD_TIMEOUT_MS", 10000)
	if err != nil {
		return nil, err
	}
	syncInterval, err := intEnv("SYNC_INTERVAL_MS", 15000)
	if err != nil {
		return nil, err
	}
	outboxInterval, err := intEnv("OUTBOX_INTERVAL_MS", 5000)
	if err != nil {
		return nil, err
	}
	openDelay, err := intEnv("OPENDOOR_DELAY_MS", 150)
	if err != nil {
		return nil, err
	}

	directions, err := jsonEnv[map[string]string]("DEVICE_DIRECTIONS", map[string]string{})
	if err != nil {
		return nil, err
	}

	return &Config{
		NodeEnv:  envOr("NODE_ENV", "development"),
		LogLevel: envOr("LOG_LEVEL", "info"),
		HTTP: HTTPConfig{
			Host: envOr("HTTP_HOST", "0.0.0.0"),
			Port: httpPort,
		},
		WS: WSConfig{
			Host: envOr("WS_HOST", "0.0.0.0"),
			Port: wsPort,
		},
		DBPath:     dbPath,
		EdgeID:     edgeID,
		EdgeSecret: edgeSecret,
		API: APIConfig{
			BaseURL:              apiBase,
			SnapshotFullPath:     envOr("API_SNAPSHOT_FULL_PATH", "/internal/edge/snapshot/full"),
			EventsBatchPath:      envOr("API_EVENTS_BATCH_PATH", "/internal/edge/events/batch"),
			HealthPath:           envOr("API_HEALTH_PATH", "/internal/edge/health"),
			SnapshotTimeoutMs:    snapTimeout,
			EventUploadTimeoutMs: uploadTimeout,
		},
		SyncIntervalMs:          syncInterval,
		OutboxIntervalMs:        outboxInterval,
		DeviceDirections:        directions,
		UseOpenDoorAfterAllow:   boolEnv("USE_OPENDOOR_AFTER_ALLOW", false),
		OpenDoorDelayMs:         openDelay,
		RFIDFormat:              envOr("RFID_FORMAT", "wiegand34"),
		ParticipantImageBaseURL: envOr("PARTICIPANT_IMAGE_BASE_URL", ""),
	}, nil
}

func envOr(name, fallback string) string {
	if v, ok := os.LookupEnv(name); ok && v != "" {
		return v
	}
	return fallback
}

// requiredEnv returns the env var, falling back to fallback. It only errors if
// both are empty — matching the Node.js `required(name, fallback)` semantics.
func requiredEnv(name, fallback string) (string, error) {
	v, ok := os.LookupEnv(name)
	if !ok || v == "" {
		v = fallback
	}
	if v == "" {
		return "", fmt.Errorf("missing required env var: %s", name)
	}
	return v, nil
}

func intEnv(name string, fallback int) (int, error) {
	v, ok := os.LookupEnv(name)
	if !ok || v == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("invalid integer for %s: %s", name, v)
	}
	return parsed, nil
}

func boolEnv(name string, fallback bool) bool {
	v, ok := os.LookupEnv(name)
	if !ok {
		return fallback
	}
	switch strings.ToLower(v) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func jsonEnv[T any](name string, fallback T) (T, error) {
	v, ok := os.LookupEnv(name)
	if !ok || v == "" {
		return fallback, nil
	}
	var out T
	if err := json.Unmarshal([]byte(v), &out); err != nil {
		return fallback, fmt.Errorf("invalid JSON for %s: %w", name, err)
	}
	return out, nil
}
