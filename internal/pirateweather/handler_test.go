package pirateweather

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"imgw-openmeteo-proxy/internal/config"
	"imgw-openmeteo-proxy/internal/store"
	"imgw-openmeteo-proxy/internal/weather"
)

type stubProvider struct {
	fc *store.CachedForecast
}

func (p stubProvider) GetForecastForCoords(ctx context.Context, lat, lon float64) (*store.CachedForecast, error) {
	return p.fc, nil
}

func fptr(v float64) *float64 { return &v }

func setupTestEnv(t *testing.T, cfg config.Config, fixedNow time.Time) (*http.ServeMux, *Handler, *store.Store) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "pw.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	elev := 106.0
	if err := st.UpsertStations(ctx, []store.Station{
		{
			Source:      "synop",
			ID:          "12375",
			Name:        "Warszawa",
			Lat:         52.1628,
			Lon:         20.9611,
			Elevation:   &elev,
			TERYT:       "1465",
			Voivodeship: "mazowieckie",
			UpdatedAt:   fixedNow,
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Insert historical synop observations for yesterday (for Time Machine tests) and today.
	yesterday := fixedNow.Add(-24 * time.Hour).Truncate(time.Hour)
	obs := make([]store.MeteoObservation, 0, 30)
	for h := -12; h <= 12; h++ {
		ts := yesterday.Add(time.Duration(h) * time.Hour)
		obs = append(obs, store.MeteoObservation{
			Source:          "synop",
			StationID:       "12375",
			ObservedAt:      ts,
			TemperatureC:    fptr(3.0 + float64(h%6)*0.5),
			HumidityPct:     fptr(75.0),
			WindSpeedMS:     fptr(4.0),
			WindDirDeg:      fptr(250.0),
			PrecipitationMM: fptr(0.0),
			PressureHPa:     fptr(1018.0),
			FetchedAt:       fixedNow,
		})
	}
	// Current observation at fixedNow: 10.0°C, 80% RH, 10.0 m/s wind, 1015.0 hPa, 2.0 mm precip.
	obs = append(obs, store.MeteoObservation{
		Source:          "synop",
		StationID:       "12375",
		ObservedAt:      fixedNow,
		TemperatureC:    fptr(10.0),
		HumidityPct:     fptr(80.0),
		WindSpeedMS:     fptr(10.0),
		WindDirDeg:      fptr(270.0),
		PrecipitationMM: fptr(2.0),
		PressureHPa:     fptr(1015.0),
		FetchedAt:       fixedNow,
	})
	if err := st.UpsertMeteoObservations(ctx, obs); err != nil {
		t.Fatal(err)
	}

	// Active meteo warning (TERYT 1465) + hydro warning (mazowieckie) + non-matching warning (TERYT 1261) + expired warning.
	validFrom := fixedNow.Add(-2 * time.Hour)
	validTo := fixedNow.Add(6 * time.Hour)
	expiredTo := fixedNow.Add(-1 * time.Hour)
	if err := st.ReplaceWarnings(ctx, "meteo", []store.Warning{
		{
			Type:      "meteo",
			ID:        "w-meteo-1",
			Event:     "Silny wiatr",
			Level:     "2",
			ValidFrom: &validFrom,
			ValidTo:   &validTo,
			Content:   "Prognozuje się wystąpienie silnego wiatru.",
			TERYTs:    []string{"1465"},
			FetchedAt: fixedNow,
		},
		{
			Type:      "meteo",
			ID:        "w-meteo-other",
			Event:     "Upał",
			Level:     "3",
			ValidFrom: &validFrom,
			ValidTo:   &validTo,
			TERYTs:    []string{"1261"},
			FetchedAt: fixedNow,
		},
		{
			Type:      "meteo",
			ID:        "w-meteo-expired",
			Event:     "Przymrozki",
			Level:     "1",
			ValidFrom: &validFrom,
			ValidTo:   &expiredTo,
			TERYTs:    []string{"1465"},
			FetchedAt: fixedNow,
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceWarnings(ctx, "hydro", []store.Warning{
		{
			Type:      "hydro",
			ID:        "w-hydro-1",
			Event:     "Wezbranie z przekroczeniem stanów ostrzegawczych",
			Level:     "1",
			ValidFrom: &validFrom,
			ValidTo:   nil, // test -999 sentinel for missing expires
			Content:   "Wzrost poziomu wody w Wiśle.",
			Areas: []store.HydroArea{
				{Voivodeship: "mazowieckie", Description: "Wisła od Modlina do Włocławka"},
			},
			FetchedAt: fixedNow,
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Build 7.5 days of forecast: hourly for first 48h, then 3-hourly GFS steps up to 192h (to verify interpolation).
	hourlyPts := make([]store.ForecastPoint, 0, 120)
	for h := 0; h <= 48; h++ {
		ts := fixedNow.Add(time.Duration(h) * time.Hour)
		temp := 10.0 + 4.0*math.Sin(float64(h)*math.Pi/12.0)
		precip := 0.0
		icon := "n4z00d"
		if h == 0 {
			precip = 2.0
			icon = "n8z61d"
		} else if h%12 == 3 {
			precip = 1.5
			icon = "n8z61d"
		}
		hourlyPts = append(hourlyPts, store.ForecastPoint{
			Time:            ts,
			TemperatureC:    fptr(temp),
			HumidityPct:     fptr(80.0),
			WindSpeedMS:     fptr(5.0),
			WindGustMS:      fptr(8.0),
			WindDirDeg:      fptr(260.0),
			PrecipitationMM: fptr(precip),
			PressureHPa:     fptr(1015.0),
			CloudCoverPct:   fptr(60.0),
			IconCode:        icon,
		})
	}
	for h := 51; h <= 198; h += 3 {
		ts := fixedNow.Add(time.Duration(h) * time.Hour)
		temp := 8.0 + 3.0*math.Sin(float64(h)*math.Pi/12.0)
		hourlyPts = append(hourlyPts, store.ForecastPoint{
			Time:            ts,
			TemperatureC:    fptr(temp),
			HumidityPct:     fptr(70.0),
			WindSpeedMS:     fptr(4.5),
			WindGustMS:      fptr(7.0),
			WindDirDeg:      fptr(240.0),
			PrecipitationMM: fptr(0.3),
			PressureHPa:     fptr(1018.0),
			CloudCoverPct:   fptr(50.0),
			IconCode:        "n4z00d",
		})
	}

	fc := &store.CachedForecast{
		LocationKey: "synop:12375",
		Lat:         52.1628,
		Lon:         20.9611,
		Elevation:   &elev,
		Model:       "HYBRID+GFS",
		FetchedAt:   fixedNow,
		ExpiresAt:   fixedNow.Add(2 * time.Hour),
		Hourly:      hourlyPts,
	}

	h := NewHandler(cfg, st, stubProvider{fc: fc})
	h.nowFunc = func() time.Time { return fixedNow }

	mux := http.NewServeMux()
	mux.Handle("GET /forecast/{apikey}/{location}", h)
	mux.Handle("GET /forecast/{apikey}/{location}/{$}", h)
	return mux, h, st
}

func TestPirateWeatherAuth(t *testing.T) {
	fixedNow := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)

	// 1. Comma-separated keys configured.
	cfg := config.Default()
	cfg.PirateWeatherAPIKey = "key1, key2"
	mux, _, _ := setupTestEnv(t, cfg, fixedNow)

	// Valid path key 1.
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/forecast/key1/52.23,21.01", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for key1, got %d: %s", rec.Code, rec.Body.String())
	}

	// Valid path key 2.
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/forecast/key2/52.23,21.01", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for key2, got %d", rec.Code)
	}

	// Invalid path key -> 401 with Pirate Weather JSON message.
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/forecast/badkey/52.23,21.01", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for badkey, got %d", rec.Code)
	}
	var errBody map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil || errBody["message"] != "Invalid authentication credentials" {
		t.Fatalf("unexpected 401 JSON body: %s", rec.Body.String())
	}

	// Header `apikey` overrides dummy path key.
	req := httptest.NewRequest(http.MethodGet, "/forecast/dummy/52.23,21.01", nil)
	req.Header.Set("apikey", "key2")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with apikey header override, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Empty config: accepts any non-empty key, rejects whitespace-only key.
	cfgOpen := config.Default()
	cfgOpen.PirateWeatherAPIKey = ""
	muxOpen, _, _ := setupTestEnv(t, cfgOpen, fixedNow)

	rec = httptest.NewRecorder()
	muxOpen.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/forecast/any-key-works/52.23,21.01", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with open config and non-empty key, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	muxOpen.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/forecast/%20/52.23,21.01", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for whitespace-only key, got %d", rec.Code)
	}
}

func TestPirateWeatherUnits(t *testing.T) {
	fixedNow := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	cfg := config.Default()
	mux, _, _ := setupTestEnv(t, cfg, fixedNow)

	fetch := func(unitParam string) ForecastResponse {
		t.Helper()
		url := "/forecast/local/52.23,21.01"
		if unitParam != "" {
			url += "?units=" + unitParam
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("units=%q expected 200, got %d: %s", unitParam, rec.Code, rec.Body.String())
		}
		var resp ForecastResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// Default -> US (10°C = 50°F, 10 m/s = 22.37 mph, 2.0 mm/h = 0.0787 in/h).
	us := fetch("")
	if us.Flags.Units != "us" {
		t.Errorf("expected default units=us, got %q", us.Flags.Units)
	}
	if math.Abs(us.Currently.Temperature-50.0) > 0.1 {
		t.Errorf("expected 50°F in us units, got %.2f", us.Currently.Temperature)
	}
	if math.Abs(us.Currently.WindSpeed-22.37) > 0.1 {
		t.Errorf("expected ~22.37 mph in us units, got %.2f", us.Currently.WindSpeed)
	}
	if math.Abs(us.Currently.PrecipIntensity-2.0/25.4) > 0.002 {
		t.Errorf("expected ~0.0787 in/h in us units, got %.4f", us.Currently.PrecipIntensity)
	}
	if us.Currently.Visibility > 10.0 {
		t.Errorf("expected us visibility <= 10 mi, got %.2f", us.Currently.Visibility)
	}

	// SI (10°C, 10 m/s, 2.0 mm/h, precipAccumulation = 0.2 cm, humidity 0.8, cloudCover 0.6).
	si := fetch("si")
	if si.Flags.Units != "si" {
		t.Errorf("expected units=si, got %q", si.Flags.Units)
	}
	if math.Abs(si.Currently.Temperature-10.0) > 0.05 {
		t.Errorf("expected 10°C in si, got %.2f", si.Currently.Temperature)
	}
	if math.Abs(si.Currently.WindSpeed-10.0) > 0.05 {
		t.Errorf("expected 10 m/s in si, got %.2f", si.Currently.WindSpeed)
	}
	if math.Abs(si.Currently.Humidity-0.8) > 0.01 {
		t.Errorf("expected humidity 0.8 (0-1 ratio), got %.2f", si.Currently.Humidity)
	}
	if math.Abs(si.Currently.CloudCover-0.6) > 0.01 {
		t.Errorf("expected cloudCover 0.6 (0-1 ratio), got %.2f", si.Currently.CloudCover)
	}
	if si.Hourly == nil || len(si.Hourly.Data) != 48 {
		t.Fatalf("expected 48 hourly items by default, got %d", len(si.Hourly.Data))
	}
	// Hour 0 has 2.0 mm precip -> 0.2 cm in si!
	if si.Hourly.Data[0].PrecipAccumulation == nil || math.Abs(*si.Hourly.Data[0].PrecipAccumulation-0.2) > 0.001 {
		t.Errorf("expected hourly[0].precipAccumulation=0.2 cm in si, got %v", si.Hourly.Data[0].PrecipAccumulation)
	}

	// CA: same as SI except wind in km/h (10 m/s = 36 km/h).
	ca := fetch("ca")
	if ca.Flags.Units != "ca" {
		t.Errorf("expected units=ca, got %q", ca.Flags.Units)
	}
	if math.Abs(ca.Currently.WindSpeed-36.0) > 0.1 {
		t.Errorf("expected 36 km/h in ca, got %.2f", ca.Currently.WindSpeed)
	}

	// UK vs UK2: both have mph wind & miles visibility, but uk has km nearest-station while uk2 has miles.
	uk := fetch("uk")
	uk2 := fetch("uk2")
	if math.Abs(uk.Currently.WindSpeed-22.37) > 0.1 || math.Abs(uk2.Currently.WindSpeed-22.37) > 0.1 {
		t.Errorf("expected mph wind in uk/uk2, got uk=%.2f uk2=%.2f", uk.Currently.WindSpeed, uk2.Currently.WindSpeed)
	}
	if math.Abs(uk.Flags.NearestStation-si.Flags.NearestStation) > 0.05 {
		t.Errorf("expected uk nearest-station in km (matching si=%.2f), got %.2f", si.Flags.NearestStation, uk.Flags.NearestStation)
	}
	if math.Abs(uk2.Flags.NearestStation-us.Flags.NearestStation) > 0.05 {
		t.Errorf("expected uk2 nearest-station in mi (matching us=%.2f), got %.2f", us.Flags.NearestStation, uk2.Flags.NearestStation)
	}

	// auto resolves to si for Poland.
	auto := fetch("auto")
	if auto.Flags.Units != "si" {
		t.Errorf("expected auto to resolve to si, got %q", auto.Flags.Units)
	}
}

func TestHomeAssistantV2FullRequest(t *testing.T) {
	fixedNow := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	cfg := config.Default()
	mux, _, _ := setupTestEnv(t, cfg, fixedNow)

	req := httptest.NewRequest(
		http.MethodGet,
		"/forecast/ha-key/52.23,21.01?units=si&extend=hourly&version=2&lang=pl&include=day_night_forecast&extraVars=stationPressure",
		nil,
	)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// Verify response headers.
	if rec.Header().Get("X-Response-Time") == "" {
		t.Errorf("expected X-Response-Time header")
	}
	if rec.Header().Get("X-Forecast-API-Calls") != "1" {
		t.Errorf("expected X-Forecast-API-Calls=1, got %q", rec.Header().Get("X-Forecast-API-Calls"))
	}

	var resp ForecastResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	if resp.Timezone != "Europe/Warsaw" || resp.Offset != 1.0 {
		t.Errorf("expected Europe/Warsaw offset 1, got tz=%q offset=%v", resp.Timezone, resp.Offset)
	}
	if resp.Currently == nil {
		t.Fatal("expected non-nil currently")
	}
	if resp.Currently.FireIndex == nil || *resp.Currently.FireIndex != -999 {
		t.Errorf("expected currently.fireIndex=-999, got %v", resp.Currently.FireIndex)
	}
	if resp.Currently.AirQualityIndex == nil || *resp.Currently.AirQualityIndex != -999 {
		t.Errorf("expected currently.airQualityIndex=-999, got %v", resp.Currently.AirQualityIndex)
	}
	if resp.Currently.RainIntensity == nil || resp.Currently.SnowIntensity == nil || resp.Currently.IceIntensity == nil {
		t.Errorf("expected v2 intensity fields on currently")
	}
	if resp.Currently.CurrentDayLiquid == nil || resp.Currently.CurrentDaySnow == nil || resp.Currently.CurrentDayIce == nil {
		t.Errorf("expected v2 currentDay* fields on currently")
	}
	if resp.Currently.Solar == nil || resp.Currently.CAPE == nil || resp.Currently.LiftedIndex == nil || resp.Currently.KIndex == nil || resp.Currently.VerticalVelocity == nil || resp.Currently.ConvectiveInhibition == nil || resp.Currently.Smoke == nil {
		t.Errorf("expected all v2 atmospheric fields on currently")
	}
	if resp.Currently.StationPressure == nil || *resp.Currently.StationPressure >= resp.Currently.Pressure {
		t.Errorf("expected stationPressure < MSL pressure at elev 106m, got sp=%v msl=%.2f", resp.Currently.StationPressure, resp.Currently.Pressure)
	}

	// Minutely: 60 entries.
	if resp.Minutely == nil || len(resp.Minutely.Data) != 60 {
		t.Fatalf("expected 60 minutely items, got %v", resp.Minutely)
	}

	// Hourly: 168 items with smooth interpolation across 3-hourly GFS steps.
	if resp.Hourly == nil || len(resp.Hourly.Data) != 168 {
		t.Fatalf("expected 168 hourly items, got %d", len(resp.Hourly.Data))
	}
	if resp.Hourly.Data[60].LiquidAccumulation == nil || resp.Hourly.Data[60].FireIndex == nil || *resp.Hourly.Data[60].FireIndex != -999 {
		t.Errorf("expected v2 fields on hourly[60]")
	}

	// Daily: 8 days with v2 fields.
	if resp.Daily == nil || len(resp.Daily.Data) != 8 {
		t.Fatalf("expected 8 daily items, got %d", len(resp.Daily.Data))
	}
	d0 := resp.Daily.Data[0]
	if d0.DawnTime == nil || d0.DuskTime == nil || *d0.DawnTime >= d0.SunriseTime || *d0.DuskTime <= d0.SunsetTime {
		t.Errorf("expected dawn < sunrise and dusk > sunset on daily[0], got dawn=%v sr=%d ss=%d dusk=%v", d0.DawnTime, d0.SunriseTime, d0.SunsetTime, d0.DuskTime)
	}
	if d0.FireIndexMax == nil || *d0.FireIndexMax != -999 || d0.AirQualityIndex == nil || *d0.AirQualityIndex != -999 {
		t.Errorf("expected v2 -999 sentinels on daily[0]")
	}
	if d0.LiquidAccumulation == nil || d0.SnowAccumulation == nil || d0.IceAccumulation == nil || d0.RainIntensityMax == nil {
		t.Errorf("expected v2 precip fields on daily[0]")
	}

	// Day/Night: 16 alternating items.
	if resp.DayNight == nil || len(resp.DayNight.Data) != 16 {
		t.Fatalf("expected 16 day_night items, got %v", resp.DayNight)
	}

	// Alerts: should have 2 matching alerts (meteo w-meteo-1 severity Severe + hydro w-hydro-1 severity Moderate, expires -999).
	if resp.Alerts == nil || len(*resp.Alerts) != 2 {
		t.Fatalf("expected 2 matching alerts, got %+v", resp.Alerts)
	}
	foundMeteo, foundHydro := false, false
	for _, a := range *resp.Alerts {
		if a.Title == "Silny wiatr" && a.Severity == "Severe" {
			foundMeteo = true
		}
		if a.Title == "Wezbranie z przekroczeniem stanów ostrzegawczych" && a.Severity == "Moderate" && a.Expires == -999 {
			foundHydro = true
		}
	}
	if !foundMeteo || !foundHydro {
		t.Fatalf("unexpected mapped alerts: %+v", *resp.Alerts)
	}

	// Flags v2 + IMGW attribution.
	if resp.Flags == nil {
		t.Fatal("expected flags block")
	}
	if resp.Flags.NearestCountry != "Poland" || resp.Flags.NearestSubNational != "mazowieckie" || resp.Flags.NearestCity != "Warszawa" {
		t.Errorf("unexpected v2 flags geo fields: %+v", resp.Flags)
	}
	if resp.Flags.ProcessTime == nil || resp.Flags.IngestVersion == "" {
		t.Errorf("expected processTime and ingestVersion on v2 flags: %+v", resp.Flags)
	}
	if resp.Flags.Attribution != weather.AttributionSourcePL || resp.Flags.ProcessedNotice != weather.AttributionProcessedPL {
		t.Errorf("expected IMGW attribution in flags")
	}
}

func TestExcludeAndPirateIcons(t *testing.T) {
	fixedNow := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	cfg := config.Default()
	mux, _, _ := setupTestEnv(t, cfg, fixedNow)

	// Exclude everything except currently + ignore unknown model name.
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(
		http.MethodGet,
		"/forecast/k/52.23,21.01?units=si&exclude=minutely,hourly,daily,alerts,flags,gfs_model,summary",
		nil,
	))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, omitted := range []string{"minutely", "hourly", "daily", "alerts", "flags"} {
		if _, exists := raw[omitted]; exists {
			t.Errorf("expected excluded block %q to be omitted", omitted)
		}
	}
	cur := raw["currently"].(map[string]any)
	if _, hasSummary := cur["summary"]; hasSummary {
		t.Errorf("expected summary to be omitted when exclude=summary")
	}

	// Compare standard Dark Sky icon vs icon=pirate for light rain (n8z61d, 2.0 mm/h).
	recStd := httptest.NewRecorder()
	mux.ServeHTTP(recStd, httptest.NewRequest(http.MethodGet, "/forecast/k/52.23,21.01?units=si&exclude=minutely,hourly,daily,alerts,flags", nil))
	var respStd ForecastResponse
	_ = json.Unmarshal(recStd.Body.Bytes(), &respStd)
	if respStd.Currently.Icon != "rain" {
		t.Errorf("expected standard Dark Sky icon 'rain', got %q", respStd.Currently.Icon)
	}

	recPirate := httptest.NewRecorder()
	mux.ServeHTTP(recPirate, httptest.NewRequest(http.MethodGet, "/forecast/k/52.23,21.01?units=si&icon=pirate&exclude=minutely,hourly,daily,alerts,flags", nil))
	var respPirate ForecastResponse
	_ = json.Unmarshal(recPirate.Body.Bytes(), &respPirate)
	if respPirate.Currently.Icon != "light-rain" {
		t.Errorf("expected pirate icon 'light-rain', got %q", respPirate.Currently.Icon)
	}

	// Direct icon mapping unit checks for granular pirate icons.
	if got := iconForPoint(1, 0.20, 2.0, 0, 0, true, true); got != "mostly-clear-day" {
		t.Errorf("expected mostly-clear-day, got %q", got)
	}
	if got := iconForPoint(2, 0.70, 2.0, 0, 0, false, true); got != "mostly-cloudy-night" {
		t.Errorf("expected mostly-cloudy-night, got %q", got)
	}
	if got := iconForPoint(51, 0.90, 2.0, 0.2, 0, true, true); got != "drizzle" {
		t.Errorf("expected drizzle, got %q", got)
	}
	if got := iconForPoint(65, 1.0, 4.0, 9.0, 0, true, true); got != "heavy-rain" {
		t.Errorf("expected heavy-rain, got %q", got)
	}
	if got := iconForPoint(71, 1.0, 3.0, 0.5, 0.4, true, true); got != "light-snow" {
		t.Errorf("expected light-snow, got %q", got)
	}
	if got := iconForPoint(75, 1.0, 3.0, 5.0, 3.5, true, true); got != "heavy-snow" {
		t.Errorf("expected heavy-snow, got %q", got)
	}
	if got := iconForPoint(0, 0.1, 9.0, 0, 0, true, true); got != "breezy" {
		t.Errorf("expected breezy, got %q", got)
	}
}

func TestTimeMachineAndValidation(t *testing.T) {
	fixedNow := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	cfg := config.Default()
	mux, _, _ := setupTestEnv(t, cfg, fixedNow)

	yesterdayUnix := fixedNow.Add(-24 * time.Hour).Unix()

	// 1. UNIX timestamp Time Machine request.
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(
		http.MethodGet,
		fmt.Sprintf("/forecast/k/52.23,21.01,%d?units=si", yesterdayUnix),
		nil,
	))
	if rec.Code != http.StatusOK {
		t.Fatalf("Time Machine unix expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp ForecastResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Minutely != nil {
		t.Errorf("expected minutely omitted on Time Machine request")
	}
	if resp.Currently == nil || resp.Currently.Time != yesterdayUnix {
		t.Errorf("expected currently.time=%d, got %+v", yesterdayUnix, resp.Currently)
	}
	if resp.Hourly == nil || len(resp.Hourly.Data) != 24 {
		t.Errorf("expected 24 hourly items on default Time Machine, got %v", resp.Hourly)
	}
	if resp.Daily == nil || len(resp.Daily.Data) != 1 {
		t.Errorf("expected 1 daily item on default Time Machine, got %v", resp.Daily)
	}

	// 2. ISO8601 UTC + custom hours & days.
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(
		http.MethodGet,
		"/forecast/k/52.23,21.01,2026-11-22T12:00:00Z?units=si&hours=36&days=2",
		nil,
	))
	if rec.Code != http.StatusOK {
		t.Fatalf("Time Machine ISO8601 expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var respISO ForecastResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &respISO)
	if len(respISO.Hourly.Data) != 36 || len(respISO.Daily.Data) != 2 {
		t.Errorf("expected 36 hours and 2 days, got %d hours, %d days", len(respISO.Hourly.Data), len(respISO.Daily.Data))
	}

	// 3. Relative offset (-24H, -1D, -86400S) and local ISO8601.
	for _, spec := range []string{"-24H", "-1D", "-86400S", "2026-11-22T13:00:00"} {
		rec = httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(
			http.MethodGet,
			"/forecast/k/52.23,21.01,"+spec+"?units=si",
			nil,
		))
		if rec.Code != http.StatusOK {
			t.Fatalf("Time Machine %q expected 200, got %d: %s", spec, rec.Code, rec.Body.String())
		}
	}

	// 4. Future timestamp (> 1h ahead) -> 400 Invalid Location Specification.
	futureUnix := fixedNow.Add(2 * time.Hour).Unix()
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(
		http.MethodGet,
		fmt.Sprintf("/forecast/k/52.23,21.01,%d", futureUnix),
		nil,
	))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for future Time Machine timestamp, got %d", rec.Code)
	}
	var errObj map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &errObj); err != nil || errObj["detail"] != "Invalid Location Specification" {
		t.Fatalf("expected Invalid Location Specification, got %s", rec.Body.String())
	}

	// 5. Invalid coords -> 400.
	for _, bad := range []string{"95,21", "52,190", "NaN,21", "52.23"} {
		rec = httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/forecast/k/"+bad, nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for bad location %q, got %d", bad, rec.Code)
		}
	}
}
