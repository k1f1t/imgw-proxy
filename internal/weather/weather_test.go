package weather

import (
	"context"
	"math"
	"testing"
	"time"

	"imgw-openmeteo-proxy/internal/store"
)

func fptr(v float64) *float64 { return &v }

func TestBuildHourlyTimelineInterpolate3HourGFSGaps(t *testing.T) {
	base := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	fc := &store.CachedForecast{
		Hourly: []store.ForecastPoint{
			{
				Time:            base,
				TemperatureC:    fptr(10.0),
				HumidityPct:     fptr(60.0),
				WindSpeedMS:     fptr(3.0),
				WindDirDeg:      fptr(350.0),
				PressureHPa:     fptr(1010.0),
				CloudCoverPct:   fptr(30.0),
				PrecipitationMM: fptr(0.0),
				IconCode:        "n2z00d",
			},
			{
				Time:            base.Add(3 * time.Hour),
				TemperatureC:    fptr(16.0),
				HumidityPct:     fptr(90.0),
				WindSpeedMS:     fptr(6.0),
				WindDirDeg:      fptr(20.0), // wraps across 0°
				PressureHPa:     fptr(1013.0),
				CloudCoverPct:   fptr(90.0),
				PrecipitationMM: fptr(3.0),
				IconCode:        "n8z63d",
			},
		},
	}

	tl := BuildHourlyTimeline(context.Background(), nil, base, base.Add(3*time.Hour), nil, nil, fc, true)
	if len(tl) != 4 {
		t.Fatalf("expected 4 hourly points, got %d", len(tl))
	}

	// Hour +1: 1/3 interpolation -> temp 12.0, humidity 70.0, wind 4.0, dir 0.0 (350 + 10 = 360 -> 0)
	h1 := tl[1]
	if h1.TemperatureC == nil || math.Abs(*h1.TemperatureC-12.0) > 0.01 {
		t.Fatalf("expected interpolated temp 12.0 at +1h, got %v", h1.TemperatureC)
	}
	if h1.HumidityPct == nil || math.Abs(*h1.HumidityPct-70.0) > 0.01 {
		t.Fatalf("expected interpolated humidity 70.0 at +1h, got %v", h1.HumidityPct)
	}
	if h1.WindDirDeg == nil || (math.Abs(*h1.WindDirDeg-0.0) > 0.5 && math.Abs(*h1.WindDirDeg-360.0) > 0.5) {
		t.Fatalf("expected circularly interpolated wind dir ~0° at +1h, got %v", h1.WindDirDeg)
	}
	// Hour +2: 2/3 interpolation -> temp 14.0, wind dir 10.0
	h2 := tl[2]
	if h2.TemperatureC == nil || math.Abs(*h2.TemperatureC-14.0) > 0.01 {
		t.Fatalf("expected interpolated temp 14.0 at +2h, got %v", h2.TemperatureC)
	}
	if h2.WindDirDeg == nil || math.Abs(*h2.WindDirDeg-10.0) > 0.5 {
		t.Fatalf("expected circularly interpolated wind dir ~10° at +2h, got %v", h2.WindDirDeg)
	}

	// Without interpolation, middle hours remain nil.
	tlNoInterp := BuildHourlyTimeline(context.Background(), nil, base, base.Add(3*time.Hour), nil, nil, fc, false)
	if tlNoInterp[1].TemperatureC != nil || tlNoInterp[2].TemperatureC != nil {
		t.Fatalf("expected nil temperatures when interpolateGaps=false")
	}
}
