package pirateweather

import (
	"strings"

	"imgw-openmeteo-proxy/internal/store"
	"imgw-openmeteo-proxy/internal/weather"
)

func normalizeLang(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if strings.HasPrefix(s, "pl") {
		return "pl"
	}
	return "en"
}

// classifyPrecip splits a ForecastPoint's precipitation into Pirate Weather precipType
// ("none", "rain", "snow", "sleet") and liquid/snow/ice rates (mm/h, cm/h, mm/h).
func classifyPrecip(pt store.ForecastPoint, wmoCode int) (precipType string, rainMM, snowCM, iceMM float64) {
	totalMM := 0.0
	if pt.PrecipitationMM != nil && *pt.PrecipitationMM > 0 {
		totalMM = *pt.PrecipitationMM
	}
	if pt.RainMM != nil && *pt.RainMM > 0 {
		rainMM = *pt.RainMM
	}
	if pt.SnowfallCM != nil && *pt.SnowfallCM > 0 {
		snowCM = *pt.SnowfallCM
	}

	// Freezing rain / freezing drizzle / ice pellets WMO codes -> sleet / ice
	isSleetCode := wmoCode == 56 || wmoCode == 57 || wmoCode == 66 || wmoCode == 67 || wmoCode == 77
	isSnowCode := (wmoCode >= 71 && wmoCode <= 75) || wmoCode == 85 || wmoCode == 86
	isRainCode := (wmoCode >= 51 && wmoCode <= 55) || (wmoCode >= 61 && wmoCode <= 65) || (wmoCode >= 80 && wmoCode <= 82) || wmoCode >= 95

	if isSleetCode {
		iceMM = totalMM
		if iceMM == 0 {
			iceMM = rainMM
		}
		rainMM = 0
		return "sleet", rainMM, snowCM, iceMM
	}

	if rainMM > 0 && snowCM > 0 {
		return "sleet", rainMM, snowCM, 0
	}

	if snowCM > 0 || (isSnowCode && (totalMM > 0 || pt.PrecipitationMM == nil)) {
		if snowCM == 0 && totalMM > 0 {
			snowCM = totalMM * 0.7
		}
		return "snow", 0, snowCM, 0
	}

	if rainMM > 0 || totalMM > 0 {
		if pt.TemperatureC != nil && *pt.TemperatureC <= 0.5 && rainMM == 0 {
			return "snow", 0, totalMM * 0.7, 0
		}
		if rainMM == 0 {
			rainMM = totalMM
		}
		return "rain", rainMM, 0, 0
	}

	if isRainCode {
		return "rain", 0, 0, 0
	}
	return "none", 0, 0, 0
}

// iconForPoint returns either a standard Dark Sky icon or a granular Pirate Weather icon (when pirateIcons=true).
func iconForPoint(wmoCode int, cloudCover, windSpeedMS, precipMM, snowCM float64, isDay, pirateIcons bool) string {
	// 1. Thunderstorms
	if wmoCode >= 95 {
		return "thunderstorm"
	}

	// 2. Freezing rain / sleet
	if wmoCode == 56 || wmoCode == 57 || wmoCode == 66 || wmoCode == 67 || wmoCode == 77 {
		return "sleet"
	}

	// 3. Snow
	if (wmoCode >= 71 && wmoCode <= 75) || wmoCode == 85 || wmoCode == 86 || snowCM > 0 {
		if !pirateIcons {
			return "snow"
		}
		switch {
		case wmoCode == 75 || wmoCode == 86 || snowCM >= 2.0 || precipMM >= 4.0:
			return "heavy-snow"
		case wmoCode == 73 || snowCM >= 0.8 || precipMM >= 1.5:
			return "snow"
		case snowCM > 0 && snowCM < 0.2:
			return "flurries"
		default:
			return "light-snow"
		}
	}

	// 4. Drizzle
	if wmoCode >= 51 && wmoCode <= 55 {
		if pirateIcons {
			return "drizzle"
		}
		return "rain"
	}

	// 5. Rain / Showers
	if (wmoCode >= 61 && wmoCode <= 65) || (wmoCode >= 80 && wmoCode <= 82) || precipMM > 0 {
		if !pirateIcons {
			return "rain"
		}
		switch {
		case wmoCode == 65 || wmoCode == 82 || precipMM >= 7.5:
			return "heavy-rain"
		case wmoCode == 63 || wmoCode == 81 || precipMM >= 2.5:
			return "rain"
		case precipMM > 0 && precipMM < 0.3:
			return "drizzle"
		default:
			return "light-rain"
		}
	}

	// 6. Fog
	if wmoCode == 45 || wmoCode == 48 {
		return "fog"
	}

	// 7. Wind (strong winds override clear/partly-cloudy sky icons)
	if pirateIcons {
		if windSpeedMS >= 20.0 {
			return "dangerous-wind"
		}
		if windSpeedMS >= 10.8 {
			return "wind"
		}
		if windSpeedMS >= 8.0 {
			return "breezy"
		}
	} else if windSpeedMS >= 10.8 {
		return "wind"
	}

	// 8. Cloud cover / Clear sky
	suffix := "-night"
	if isDay {
		suffix = "-day"
	}

	if pirateIcons {
		switch {
		case cloudCover >= 0.85 || wmoCode == 3:
			return "cloudy"
		case cloudCover >= 0.65:
			return "mostly-cloudy" + suffix
		case cloudCover >= 0.35 || wmoCode == 2:
			return "partly-cloudy" + suffix
		case cloudCover >= 0.15 || wmoCode == 1:
			return "mostly-clear" + suffix
		default:
			return "clear" + suffix
		}
	}

	switch {
	case cloudCover >= 0.85 || wmoCode == 3:
		return "cloudy"
	case cloudCover >= 0.25 || wmoCode == 1 || wmoCode == 2:
		return "partly-cloudy" + suffix
	default:
		return "clear" + suffix
	}
}

func summaryForPoint(wmoCode int, cloudCover, windSpeedMS, precipMM, snowCM float64, lang string) string {
	pl := lang == "pl"

	switch {
	case wmoCode >= 95:
		if pl {
			return "Burza"
		}
		return "Thunderstorm"
	case wmoCode == 56 || wmoCode == 57 || wmoCode == 66 || wmoCode == 67 || wmoCode == 77:
		if pl {
			return "Marznący deszcz"
		}
		return "Sleet"
	case (wmoCode >= 71 && wmoCode <= 75) || wmoCode == 85 || wmoCode == 86 || snowCM > 0:
		switch {
		case wmoCode == 75 || wmoCode == 86 || snowCM >= 2.0 || precipMM >= 4.0:
			if pl {
				return "Silny śnieg"
			}
			return "Heavy Snow"
		case wmoCode == 73 || snowCM >= 0.8 || precipMM >= 1.5:
			if pl {
				return "Śnieg"
			}
			return "Snow"
		default:
			if pl {
				return "Słaby śnieg"
			}
			return "Light Snow"
		}
	case wmoCode >= 51 && wmoCode <= 55:
		if pl {
			return "Mżawka"
		}
		return "Drizzle"
	case (wmoCode >= 61 && wmoCode <= 65) || (wmoCode >= 80 && wmoCode <= 82) || precipMM > 0:
		switch {
		case wmoCode == 65 || wmoCode == 82 || precipMM >= 7.5:
			if pl {
				return "Silny deszcz"
			}
			return "Heavy Rain"
		case wmoCode == 63 || wmoCode == 81 || precipMM >= 2.5:
			if pl {
				return "Deszcz"
			}
			return "Rain"
		case precipMM > 0 && precipMM < 0.3:
			if pl {
				return "Mżawka"
			}
			return "Drizzle"
		default:
			if pl {
				return "Słaby deszcz"
			}
			return "Light Rain"
		}
	case wmoCode == 45 || wmoCode == 48:
		if pl {
			return "Mgła"
		}
		return "Foggy"
	case windSpeedMS >= 10.8:
		if pl {
			return "Wietrznie"
		}
		return "Windy"
	case windSpeedMS >= 8.0:
		if pl {
			return "Umiarkowany wiatr"
		}
		return "Breezy"
	case cloudCover >= 0.85 || wmoCode == 3:
		if pl {
			return "Pochmurno"
		}
		return "Overcast"
	case cloudCover >= 0.65:
		if pl {
			return "Duże zachmurzenie"
		}
		return "Mostly Cloudy"
	case cloudCover >= 0.35 || wmoCode == 2:
		if pl {
			return "Częściowe zachmurzenie"
		}
		return "Partly Cloudy"
	case cloudCover >= 0.15 || wmoCode == 1:
		if pl {
			return "Przeważnie bezchmurnie"
		}
		return "Mostly Clear"
	default:
		if pl {
			return "Bezchmurnie"
		}
		return "Clear"
	}
}

func dailySummary(wmoCode int, cloudCover, windSpeedMS, precipMM, snowCM float64, lang string) string {
	base := summaryForPoint(wmoCode, cloudCover, windSpeedMS, precipMM, snowCM, lang)
	if lang == "pl" {
		return base + " w ciągu dnia."
	}
	return base + " throughout the day."
}

func minutelySummary(pts []MinutelyPoint, lang string) string {
	hasPrecip := false
	precipType := "rain"
	for _, p := range pts {
		if p.PrecipIntensity > 0 {
			hasPrecip = true
			if p.PrecipType != "" && p.PrecipType != "none" {
				precipType = p.PrecipType
			}
			break
		}
	}
	if lang == "pl" {
		if !hasPrecip {
			return "Bez opadów w ciągu najbliższej godziny."
		}
		switch precipType {
		case "snow":
			return "Opady śniegu w ciągu najbliższej godziny."
		case "sleet":
			return "Opady marznącego deszczu w ciągu najbliższej godziny."
		default:
			return "Opady deszczu w ciągu najbliższej godziny."
		}
	}
	if !hasPrecip {
		return "Clear for the hour."
	}
	switch precipType {
	case "snow":
		return "Snow for the hour."
	case "sleet":
		return "Sleet for the hour."
	default:
		return "Rain for the hour."
	}
}

// dominantBlockIconAndSummary summarizes a sequence of ForecastPoints (for hourly/daily/day_night block headers).
func dominantBlockIconAndSummary(pts []store.ForecastPoint, lang string, isDay, pirateIcons bool, horizon string) (icon string, summary string) {
	if len(pts) == 0 {
		if isDay {
			icon = "clear-day"
		} else {
			icon = "clear-night"
		}
		if lang == "pl" {
			return icon, "Brak danych."
		}
		return icon, "No data."
	}
	maxWMO := -1
	var maxPrecip, maxSnow, maxWind, sumCloud float64
	cloudCount := 0
	for _, p := range pts {
		code := weather.ResolvePointWeatherCode(p)
		if code > maxWMO {
			maxWMO = code
		}
		if p.PrecipitationMM != nil && *p.PrecipitationMM > maxPrecip {
			maxPrecip = *p.PrecipitationMM
		}
		if p.SnowfallCM != nil && *p.SnowfallCM > maxSnow {
			maxSnow = *p.SnowfallCM
		}
		if p.WindSpeedMS != nil && *p.WindSpeedMS > maxWind {
			maxWind = *p.WindSpeedMS
		}
		if p.CloudCoverPct != nil {
			sumCloud += *p.CloudCoverPct / 100.0
			cloudCount++
		}
	}
	avgCloud := 0.0
	if cloudCount > 0 {
		avgCloud = sumCloud / float64(cloudCount)
	}
	if maxWMO < 0 {
		maxWMO = 0
	}

	icon = iconForPoint(maxWMO, avgCloud, maxWind, maxPrecip, maxSnow, isDay, pirateIcons)
	base := summaryForPoint(maxWMO, avgCloud, maxWind, maxPrecip, maxSnow, lang)

	if lang == "pl" {
		switch horizon {
		case "week":
			return icon, base + " w ciągu najbliższego tygodnia."
		default:
			return icon, base + " w ciągu najbliższych godzin."
		}
	}
	switch horizon {
	case "week":
		return icon, base + " throughout the week."
	default:
		return icon, base + " throughout the day."
	}
}
