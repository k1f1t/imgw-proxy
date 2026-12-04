package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseLocationsEnv(t *testing.T) {
	locs, err := ParseLocationsEnv("12375;50.06,19.94;Home:52.23,21.01")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(locs) != 3 {
		t.Fatalf("expected 3 locations, got %d", len(locs))
	}
	if locs[0].StationID != "12375" {
		t.Errorf("expected station_id 12375, got %+v", locs[0])
	}
	if locs[1].Lat != 50.06 || locs[1].Lon != 19.94 {
		t.Errorf("unexpected coords for locs[1]: %+v", locs[1])
	}
	if locs[2].Name != "Home" || locs[2].Lat != 52.23 || locs[2].Lon != 21.01 {
		t.Errorf("unexpected locs[2]: %+v", locs[2])
	}
}

func TestLoadFromYAMLAndEnvOverride(t *testing.T) {
	dir := t.TempDir()
	yamlPath := filepath.Join(dir, "cfg.yaml")
	content := `
listen_addr: "127.0.0.1:9090"
forecast_mode: "selected"
retention_days: 30
forecast_locations:
  - name: "Warszawa"
    station_id: "12375"
`
	if err := os.WriteFile(yamlPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("CONFIG_FILE", yamlPath)
	t.Setenv("RETENTION_DAYS", "45")
	t.Setenv("SYNOP_POLL_INTERVAL", "25m")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.ListenAddr != "127.0.0.1:9090" {
		t.Errorf("expected listen_addr 127.0.0.1:9090, got %s", cfg.ListenAddr)
	}
	if cfg.ForecastMode != ForecastModeSelected {
		t.Errorf("expected selected mode, got %s", cfg.ForecastMode)
	}
	if cfg.AllowOnDemandForecasts() {
		t.Errorf("expected AllowOnDemandForecasts=false by default in selected mode")
	}
	if cfg.RetentionDays != 45 {
		t.Errorf("expected env override retention_days=45, got %d", cfg.RetentionDays)
	}
	if cfg.SynopPollInterval != 25*time.Minute {
		t.Errorf("expected synop_poll_interval=25m, got %v", cfg.SynopPollInterval)
	}
}

func TestValidateRejectsBadForecastMode(t *testing.T) {
	cfg := Default()
	cfg.ForecastMode = "invalid"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected error for invalid forecast_mode")
	}
}

func TestAPIModeAndPirateWeatherKeys(t *testing.T) {
	cfg := Default()
	if cfg.APIMode != APIModeBoth || !cfg.OpenMeteoEnabled() || !cfg.PirateWeatherEnabled() {
		t.Fatalf("expected default api_mode=both with both APIs enabled, got %+v", cfg)
	}

	cfg.APIMode = APIModeOpenMeteo
	if !cfg.OpenMeteoEnabled() || cfg.PirateWeatherEnabled() {
		t.Fatalf("expected only Open-Meteo enabled for api_mode=openmeteo")
	}

	cfg.APIMode = APIModePirateWeather
	if cfg.OpenMeteoEnabled() || !cfg.PirateWeatherEnabled() {
		t.Fatalf("expected only Pirate Weather enabled for api_mode=pirateweather")
	}

	cfg.APIMode = "unknown"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected error for invalid api_mode")
	}

	// Empty key config: reject empty, accept any non-empty key.
	cfg = Default()
	if len(cfg.PirateWeatherAPIKeys()) != 0 {
		t.Fatalf("expected 0 keys by default, got %v", cfg.PirateWeatherAPIKeys())
	}
	if cfg.ValidatePirateWeatherKey("") {
		t.Fatal("expected empty key to be rejected")
	}
	if cfg.ValidatePirateWeatherKey("   ") {
		t.Fatal("expected whitespace-only key to be rejected")
	}
	if !cfg.ValidatePirateWeatherKey("any-local-key") {
		t.Fatal("expected any non-empty key to be accepted when no keys configured")
	}

	// Comma-separated configured keys.
	cfg.PirateWeatherAPIKey = " key1 , , key2,key3 "
	keys := cfg.PirateWeatherAPIKeys()
	if len(keys) != 3 || keys[0] != "key1" || keys[1] != "key2" || keys[2] != "key3" {
		t.Fatalf("unexpected parsed keys: %v", keys)
	}
	if !cfg.ValidatePirateWeatherKey("key1") || !cfg.ValidatePirateWeatherKey("key2") || !cfg.ValidatePirateWeatherKey("key3") {
		t.Fatal("expected configured keys to validate")
	}
	if cfg.ValidatePirateWeatherKey("wrong") || cfg.ValidatePirateWeatherKey("") {
		t.Fatal("expected unconfigured or empty key to fail validation")
	}

	// Env override check.
	t.Setenv("API_MODE", "pirateweather")
	t.Setenv("PIRATEWEATHER_API_KEY", "alpha,beta")
	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if loaded.APIMode != APIModePirateWeather || !loaded.PirateWeatherEnabled() || loaded.OpenMeteoEnabled() {
		t.Fatalf("unexpected api_mode after env override: %s", loaded.APIMode)
	}
	if !loaded.ValidatePirateWeatherKey("beta") || loaded.ValidatePirateWeatherKey("gamma") {
		t.Fatalf("unexpected key validation after env override: %v", loaded.PirateWeatherAPIKeys())
	}
}
