package pirateweather

import (
	"fmt"
	"math"
	"strings"
)

const (
	UnitsUS  = "us"
	UnitsSI  = "si"
	UnitsCA  = "ca"
	UnitsUK  = "uk"
	UnitsUK2 = "uk2"

	msToMPH   = 2.2369362921
	msToKMH   = 3.6
	kmToMiles = 0.6213711922
	mmToInch  = 1.0 / 25.4
	cmToInch  = 1.0 / 2.54
)

// Units encapsulates Pirate Weather / Dark Sky unit conversions.
type Units struct {
	Code string // resolved: "us", "si", "ca", "uk", "uk2"
}

// ParseUnits resolves the requested `units` query parameter.
// Empty defaults to "us" (Dark Sky / Pirate Weather specification); "auto" resolves to "si" for Poland.
func ParseUnits(raw string) (Units, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return Units{Code: UnitsUS}, nil
	}
	switch s {
	case UnitsUS, UnitsSI, UnitsCA, UnitsUK, UnitsUK2:
		return Units{Code: s}, nil
	case "auto":
		return Units{Code: UnitsSI}, nil
	default:
		return Units{}, fmt.Errorf("invalid units parameter %q", raw)
	}
}

func (u Units) Temp(c float64) float64 {
	if u.Code == UnitsUS {
		return round2(c*9.0/5.0 + 32.0)
	}
	return round2(c)
}

func (u Units) Wind(ms float64) float64 {
	switch u.Code {
	case UnitsUS, UnitsUK, UnitsUK2:
		return round2(ms * msToMPH)
	case UnitsCA:
		return round2(ms * msToKMH)
	default:
		return round2(ms)
	}
}

// PrecipIntensity converts liquid-equivalent precipitation rate from mm/h to in/h (us) or mm/h (metric).
func (u Units) PrecipIntensity(mmPerHour float64) float64 {
	if mmPerHour < 0 {
		mmPerHour = 0
	}
	if u.Code == UnitsUS {
		return round4(mmPerHour * mmToInch)
	}
	return round4(mmPerHour)
}

// SnowIntensity converts snow depth rate from cm/h to in/h (us) or cm/h (metric).
func (u Units) SnowIntensity(cmPerHour float64) float64 {
	if cmPerHour < 0 {
		cmPerHour = 0
	}
	if u.Code == UnitsUS {
		return round4(cmPerHour * cmToInch)
	}
	return round4(cmPerHour)
}

// PrecipAccumMM converts liquid-equivalent accumulation from mm to in (us) or cm (si/ca/uk/uk2).
func (u Units) PrecipAccumMM(mm float64) float64 {
	if mm < 0 {
		mm = 0
	}
	if u.Code == UnitsUS {
		return round4(mm * mmToInch)
	}
	// Pirate Weather / Dark Sky metric accumulation is in centimeters (mm / 10).
	return round4(mm / 10.0)
}

// SnowAccumCM converts snow depth accumulation from cm to in (us) or cm (si/ca/uk/uk2).
func (u Units) SnowAccumCM(cm float64) float64 {
	if cm < 0 {
		cm = 0
	}
	if u.Code == UnitsUS {
		return round4(cm * cmToInch)
	}
	return round4(cm)
}

// Visibility converts visibility from km to miles (us/uk/uk2, capped at 10 mi)
// or km (si/ca, capped at 16 km).
func (u Units) Visibility(km float64) float64 {
	if km < 0 {
		km = 0
	}
	switch u.Code {
	case UnitsUS, UnitsUK, UnitsUK2:
		mi := km * kmToMiles
		if mi > 10.0 {
			mi = 10.0
		}
		return round2(mi)
	default:
		if km > 16.0 {
			km = 16.0
		}
		return round2(km)
	}
}

// Distance converts distance (nearest-station, nearestStormDistance) from km to mi (us/uk2) or km (si/ca/uk).
func (u Units) Distance(km float64) float64 {
	if km < 0 {
		km = 0
	}
	switch u.Code {
	case UnitsUS, UnitsUK2:
		return round2(km * kmToMiles)
	default:
		return round2(km)
	}
}

func (u Units) Pressure(hpa float64) float64 {
	return round2(hpa)
}

// StationPressureFromMSL estimates station pressure (hPa) from sea-level pressure,
// elevation (meters), and air temperature (°C).
func StationPressureFromMSL(mslHPa, elevM, tempC float64) float64 {
	if elevM <= 0 {
		return round2(mslHPa)
	}
	tempK := tempC + 273.15
	if tempK < 180 {
		tempK = 288.15
	}
	factor := 1.0 - (0.0065*elevM)/(tempK+0.0065*elevM)
	if factor <= 0 {
		return round2(mslHPa)
	}
	return round2(mslHPa * math.Pow(factor, 5.257))
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round4(v float64) float64 { return math.Round(v*10000) / 10000 }
