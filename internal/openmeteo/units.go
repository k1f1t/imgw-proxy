package openmeteo

import (
	"fmt"
	"math"

	"imgw-openmeteo-proxy/internal/weather"
)

// UnitPrefs defines the requested Open-Meteo output units.
type UnitPrefs struct {
	Temperature   string // "celsius" (default) | "fahrenheit"
	WindSpeed     string // "kmh" (default) | "ms" | "mph" | "kn"
	Precipitation string // "mm" (default) | "inch"
	TimeFormat    string // "iso8601" (default) | "unixtime"
}

func DefaultUnitPrefs() UnitPrefs {
	return UnitPrefs{
		Temperature:   "celsius",
		WindSpeed:     "kmh",
		Precipitation: "mm",
		TimeFormat:    "iso8601",
	}
}

func (u UnitPrefs) Validate() error {
	switch u.Temperature {
	case "celsius", "fahrenheit":
	default:
		return fmt.Errorf("invalid temperature_unit %q (expected celsius or fahrenheit)", u.Temperature)
	}
	switch u.WindSpeed {
	case "kmh", "ms", "mph", "kn":
	default:
		return fmt.Errorf("invalid wind_speed_unit %q (expected kmh, ms, mph, or kn)", u.WindSpeed)
	}
	switch u.Precipitation {
	case "mm", "inch":
	default:
		return fmt.Errorf("invalid precipitation_unit %q (expected mm or inch)", u.Precipitation)
	}
	switch u.TimeFormat {
	case "iso8601", "unixtime":
	default:
		return fmt.Errorf("invalid timeformat %q (expected iso8601 or unixtime)", u.TimeFormat)
	}
	return nil
}

func (u UnitPrefs) TempUnitLabel() string {
	if u.Temperature == "fahrenheit" {
		return "°F"
	}
	return "°C"
}

func (u UnitPrefs) WindUnitLabel() string {
	switch u.WindSpeed {
	case "ms":
		return "m/s"
	case "mph":
		return "mp/h"
	case "kn":
		return "kn"
	default:
		return "km/h"
	}
}

func (u UnitPrefs) PrecipUnitLabel() string {
	if u.Precipitation == "inch" {
		return "inch"
	}
	return "mm"
}

func (u UnitPrefs) SnowUnitLabel() string {
	if u.Precipitation == "inch" {
		return "inch"
	}
	return "cm"
}

func (u UnitPrefs) ConvertTemp(c *float64) *float64 {
	if c == nil {
		return nil
	}
	v := *c
	if u.Temperature == "fahrenheit" {
		v = v*9.0/5.0 + 32.0
	}
	r := round1(v)
	return &r
}

func (u UnitPrefs) ConvertWind(ms *float64) *float64 {
	if ms == nil {
		return nil
	}
	v := *ms
	switch u.WindSpeed {
	case "kmh":
		v *= 3.6
	case "mph":
		v *= 2.2369362921
	case "kn":
		v *= 1.9438444924
	case "ms":
		// already m/s
	}
	r := round1(v)
	return &r
}

func (u UnitPrefs) ConvertPrecipMM(mm *float64) *float64 {
	if mm == nil {
		return nil
	}
	v := *mm
	if u.Precipitation == "inch" {
		v /= 25.4
		r := round3(v)
		return &r
	}
	r := round2(v)
	return &r
}

func (u UnitPrefs) ConvertSnowCM(cm *float64) *float64 {
	if cm == nil {
		return nil
	}
	v := *cm
	if u.Precipitation == "inch" {
		v /= 2.54
	}
	r := round2(v)
	return &r
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

// WeatherCodeFromIMGWIcon maps IMGW icon strings to WMO weather interpretation codes (0–99).
func WeatherCodeFromIMGWIcon(icon string) (int, bool) {
	return weather.WeatherCodeFromIMGWIcon(icon)
}

// SynthesizeWeatherCode derives a reasonable WMO weather_code when no explicit IMGW icon is present.
func SynthesizeWeatherCode(tempC, precipMM, rainMM, snowCM, cloudPct, humidityPct *float64) int {
	return weather.SynthesizeWeatherCode(tempC, precipMM, rainMM, snowCM, cloudPct, humidityPct)
}
