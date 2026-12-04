package geo

import (
	"math"
	"testing"
	"time"
)

func TestHaversineKm(t *testing.T) {
	// Warszawa (52.2297, 21.0122) to Kraków (50.0647, 19.9450) is ~252 km.
	d := HaversineKm(52.2297, 21.0122, 50.0647, 19.9450)
	if math.Abs(d-252.0) > 3.0 {
		t.Fatalf("expected ~252 km between Warszawa and Kraków, got %.2f km", d)
	}
	if zero := HaversineKm(52.0, 21.0, 52.0, 21.0); zero != 0 {
		t.Fatalf("expected 0 km for identical coords, got %f", zero)
	}
}

func TestApparentTemperatureC(t *testing.T) {
	// Cold windy weather should feel colder than actual air temperature.
	coldWind := ApparentTemperatureC(2.0, 80.0, 8.0)
	if coldWind >= 2.0 {
		t.Fatalf("expected apparent temp < 2.0°C in wind, got %.2f", coldWind)
	}
	// Warm humid calm weather should feel warmer than actual air temperature.
	hotHumid := ApparentTemperatureC(30.0, 80.0, 0.5)
	if hotHumid <= 30.0 {
		t.Fatalf("expected apparent temp > 30.0°C in humid heat, got %.2f", hotHumid)
	}
}

func TestSunriseSunsetAndIsDay(t *testing.T) {
	// Warszawa on 2026-11-23: sunrise ~06:10 UTC, sunset ~14:34 UTC.
	sr, ss, ok := SunriseSunset(2026, time.November, 23, 52.23, 21.01)
	if !ok {
		t.Fatal("expected valid sunrise/sunset for Warszawa")
	}
	if sr.Hour() != 6 || sr.Minute() < 0 || sr.Minute() > 25 {
		t.Fatalf("unexpected sunrise UTC for Warszawa in Nov: %s", sr.Format(time.RFC3339))
	}
	if ss.Hour() != 14 || ss.Minute() < 20 || ss.Minute() > 50 {
		t.Fatalf("unexpected sunset UTC for Warszawa in Nov: %s", ss.Format(time.RFC3339))
	}
	if !IsDay(time.Date(2026, 11, 23, 11, 0, 0, 0, time.UTC), 52.23, 21.01) {
		t.Fatal("expected 11:00 UTC to be daytime in Warszawa")
	}
	if IsDay(time.Date(2026, 11, 23, 20, 0, 0, 0, time.UTC), 52.23, 21.01) {
		t.Fatal("expected 20:00 UTC to be nighttime in Warszawa")
	}
}

func TestVoivodeshipFromTERYT(t *testing.T) {
	if got := VoivodeshipFromTERYT("1465"); got != "mazowieckie" {
		t.Fatalf("expected mazowieckie, got %q", got)
	}
	if got := VoivodeshipFromTERYT("1261"); got != "małopolskie" {
		t.Fatalf("expected małopolskie, got %q", got)
	}
	if got := VoivodeshipFromTERYT(""); got != "" {
		t.Fatalf("expected empty string, got %q", got)
	}
}

func TestDewPointC(t *testing.T) {
	// At 100% RH, dew point equals temperature.
	if got := DewPointC(20.0, 100.0); math.Abs(got-20.0) > 0.05 {
		t.Fatalf("expected dew point ~20.0 at 100%% RH, got %.2f", got)
	}
	// At 20°C and 50% RH, dew point is ~9.26°C.
	if got := DewPointC(20.0, 50.0); math.Abs(got-9.26) > 0.2 {
		t.Fatalf("expected dew point ~9.26°C at 20°C/50%% RH, got %.2f", got)
	}
	// Clamping rh <= 0 should not return NaN or Inf.
	if got := DewPointC(10.0, 0.0); math.IsNaN(got) || math.IsInf(got, 0) {
		t.Fatalf("expected finite dew point for 0%% RH, got %v", got)
	}
}

func TestMoonPhase(t *testing.T) {
	// Reference New Moon: 2000-01-06 18:14 UTC -> ~0.0.
	newMoon := time.Date(2000, 1, 6, 18, 14, 0, 0, time.UTC)
	if p := MoonPhase(newMoon); p > 0.01 && p < 0.99 {
		t.Fatalf("expected ~0.0 at reference New Moon, got %.4f", p)
	}
	// First Quarter (~7.38 days later) -> ~0.25.
	firstQ := newMoon.Add(time.Duration(7.3826 * float64(24*time.Hour)))
	if p := MoonPhase(firstQ); math.Abs(p-0.25) > 0.02 {
		t.Fatalf("expected ~0.25 at First Quarter, got %.4f", p)
	}
	// Full Moon (~14.765 days later) -> ~0.50.
	fullMoon := newMoon.Add(time.Duration(14.7653 * float64(24*time.Hour)))
	if p := MoonPhase(fullMoon); math.Abs(p-0.50) > 0.02 {
		t.Fatalf("expected ~0.50 at Full Moon, got %.4f", p)
	}
	// Last Quarter (~22.148 days later) -> ~0.75.
	lastQ := newMoon.Add(time.Duration(22.1479 * float64(24*time.Hour)))
	if p := MoonPhase(lastQ); math.Abs(p-0.75) > 0.02 {
		t.Fatalf("expected ~0.75 at Last Quarter, got %.4f", p)
	}
	// Known modern New Moon: 2024-04-08 18:21 UTC (total solar eclipse).
	eclipse := time.Date(2024, 4, 8, 18, 21, 0, 0, time.UTC)
	p := MoonPhase(eclipse)
	if p > 0.03 && p < 0.97 {
		t.Fatalf("expected New Moon (~0.0/1.0) on 2024-04-08, got %.4f", p)
	}
}

func TestDawnDuskAndSolarElevation(t *testing.T) {
	sr, ss, ok1 := SunriseSunset(2026, time.June, 21, 52.23, 21.01)
	dawn, dusk, ok2 := DawnDusk(2026, time.June, 21, 52.23, 21.01)
	if !ok1 || !ok2 {
		t.Fatal("expected valid sunrise/sunset and dawn/dusk in June for Warszawa")
	}
	if !dawn.Before(sr) || !dusk.After(ss) {
		t.Fatalf("expected dawn < sunrise < sunset < dusk, got dawn=%s sr=%s ss=%s dusk=%s", dawn, sr, ss, dusk)
	}
	noonElev := SolarElevationDeg(time.Date(2026, 6, 21, 11, 0, 0, 0, time.UTC), 52.23, 21.01)
	nightElev := SolarElevationDeg(time.Date(2026, 6, 21, 23, 0, 0, 0, time.UTC), 52.23, 21.01)
	if noonElev < 55 || noonElev > 65 {
		t.Fatalf("expected summer solstice solar elevation ~61° in Warszawa, got %.2f", noonElev)
	}
	if nightElev >= 0 {
		t.Fatalf("expected negative solar elevation at night, got %.2f", nightElev)
	}
}
