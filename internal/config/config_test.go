package config

import (
	"os"
	"path/filepath"
	"testing"
)

// envSandbox clears the env vars used by Load before each test, restores them
// at the end, and chdirs into a temp directory so .env files in the developer
// CWD don't bleed in.
func envSandbox(t *testing.T) {
	t.Helper()
	keys := []string{
		"NODE_ENV", "LOG_LEVEL", "HTTP_HOST", "HTTP_PORT", "WS_HOST", "WS_PORT",
		"DB_PATH", "EDGE_ID", "EDGE_SECRET", "API_BASE_URL",
		"API_SNAPSHOT_FULL_PATH", "API_EVENTS_BATCH_PATH", "API_HEALTH_PATH",
		"SYNC_INTERVAL_MS", "OUTBOX_INTERVAL_MS", "SNAPSHOT_TIMEOUT_MS",
		"EVENT_UPLOAD_TIMEOUT_MS", "DEVICE_DIRECTIONS",
		"USE_OPENDOOR_AFTER_ALLOW", "OPENDOOR_DELAY_MS", "RFID_FORMAT",
		"PARTICIPANT_IMAGE_BASE_URL",
	}
	saved := make(map[string]string, len(keys))
	for _, k := range keys {
		if v, ok := os.LookupEnv(k); ok {
			saved[k] = v
		}
		os.Unsetenv(k)
	}
	t.Cleanup(func() {
		for _, k := range keys {
			os.Unsetenv(k)
		}
		for k, v := range saved {
			os.Setenv(k, v)
		}
	})

	dir := t.TempDir()
	prev, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(prev) })
}

func TestLoadDefaults(t *testing.T) {
	envSandbox(t)
	os.Setenv("EDGE_SECRET", "secret123")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.HTTP.Port != 8080 {
		t.Errorf("HTTP.Port = %d, want 8080", cfg.HTTP.Port)
	}
	if cfg.WS.Port != 7788 {
		t.Errorf("WS.Port = %d, want 7788", cfg.WS.Port)
	}
	if cfg.DBPath != "./data/edge.sqlite" {
		t.Errorf("DBPath = %q", cfg.DBPath)
	}
	if cfg.EdgeID != "turnstile-edge-01" {
		t.Errorf("EdgeID = %q", cfg.EdgeID)
	}
	if cfg.RFIDFormat != "wiegand34" {
		t.Errorf("RFIDFormat = %q", cfg.RFIDFormat)
	}
	if cfg.SyncIntervalMs != 15000 {
		t.Errorf("SyncIntervalMs = %d", cfg.SyncIntervalMs)
	}
	if cfg.OutboxIntervalMs != 5000 {
		t.Errorf("OutboxIntervalMs = %d", cfg.OutboxIntervalMs)
	}
	if cfg.OpenDoorDelayMs != 150 {
		t.Errorf("OpenDoorDelayMs = %d", cfg.OpenDoorDelayMs)
	}
	if cfg.UseOpenDoorAfterAllow {
		t.Error("UseOpenDoorAfterAllow should default to false")
	}
	if got, want := len(cfg.DeviceDirections), 0; got != want {
		t.Errorf("DeviceDirections len = %d, want %d", got, want)
	}
	if cfg.API.BaseURL != "https://api.example.no" {
		t.Errorf("API.BaseURL = %q", cfg.API.BaseURL)
	}
	if cfg.API.SnapshotFullPath != "/internal/edge/snapshot/full" {
		t.Errorf("SnapshotFullPath = %q", cfg.API.SnapshotFullPath)
	}
}

func TestLoadMissingEdgeSecret(t *testing.T) {
	envSandbox(t)
	if _, err := Load(); err == nil {
		t.Fatal("expected error for missing EDGE_SECRET")
	}
}

func TestLoadTrimsTrailingSlashFromBaseURL(t *testing.T) {
	envSandbox(t)
	os.Setenv("EDGE_SECRET", "x")
	os.Setenv("API_BASE_URL", "https://api.example.no/")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.API.BaseURL != "https://api.example.no" {
		t.Errorf("API.BaseURL = %q (slash should be trimmed)", cfg.API.BaseURL)
	}
}

func TestLoadInvalidInt(t *testing.T) {
	envSandbox(t)
	os.Setenv("EDGE_SECRET", "x")
	os.Setenv("HTTP_PORT", "not-a-number")

	if _, err := Load(); err == nil {
		t.Fatal("expected error for invalid HTTP_PORT")
	}
}

func TestLoadDeviceDirectionsJSON(t *testing.T) {
	envSandbox(t)
	os.Setenv("EDGE_SECRET", "x")
	os.Setenv("DEVICE_DIRECTIONS", `{"ABC123":"entry","DEF456":"exit"}`)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DeviceDirections["ABC123"] != "entry" {
		t.Errorf("ABC123 = %q", cfg.DeviceDirections["ABC123"])
	}
	if cfg.DeviceDirections["DEF456"] != "exit" {
		t.Errorf("DEF456 = %q", cfg.DeviceDirections["DEF456"])
	}
}

func TestBoolEnvVariants(t *testing.T) {
	envSandbox(t)
	os.Setenv("EDGE_SECRET", "x")
	for _, v := range []string{"1", "true", "TRUE", "yes", "On"} {
		os.Setenv("USE_OPENDOOR_AFTER_ALLOW", v)
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load %q: %v", v, err)
		}
		if !cfg.UseOpenDoorAfterAllow {
			t.Errorf("USE_OPENDOOR_AFTER_ALLOW=%q should be true", v)
		}
	}
	for _, v := range []string{"0", "false", "no", "off", "anything"} {
		os.Setenv("USE_OPENDOOR_AFTER_ALLOW", v)
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load %q: %v", v, err)
		}
		if cfg.UseOpenDoorAfterAllow {
			t.Errorf("USE_OPENDOOR_AFTER_ALLOW=%q should be false", v)
		}
	}
}

func TestDotEnvDoesNotOverrideExistingEnv(t *testing.T) {
	envSandbox(t)
	os.Setenv("EDGE_SECRET", "from-env")
	dotEnv := "EDGE_SECRET=from-file\nEDGE_ID=from-file\n# comment line\n\nDB_PATH=/var/lib/edge.sqlite\n"
	if err := os.WriteFile(filepath.Join(".", ".env"), []byte(dotEnv), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.EdgeSecret != "from-env" {
		t.Errorf("EdgeSecret = %q, env should win over .env", cfg.EdgeSecret)
	}
	if cfg.EdgeID != "from-file" {
		t.Errorf("EdgeID = %q, .env should fill missing values", cfg.EdgeID)
	}
	if cfg.DBPath != "/var/lib/edge.sqlite" {
		t.Errorf("DBPath = %q", cfg.DBPath)
	}
}
