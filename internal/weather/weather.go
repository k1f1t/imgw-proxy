package weather

import (
	"context"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"imgw-openmeteo-proxy/internal/geo"
	"imgw-openmeteo-proxy/internal/store"
)

const (
	// AttributionSourcePL is the mandatory IMGW-PIB data source attribution (§ 5 ust. 3 Regulaminu).
	AttributionSourcePL = "Źródłem pochodzenia danych jest Instytut Meteorologii i Gospodarki Wodnej – Państwowy Instytut Badawczy"
	// AttributionProcessedPL is the mandatory IMGW-PIB processed data notice (§ 5 ust. 4 Regulaminu).
	AttributionProcessedPL = "Dane Instytutu Meteorologii i Gospodarki Wodnej – Państwowego Instytutu Badawczego zostały przetworzone"
)

// ForecastProvider resolves a forecast bundle for a coordinate pair (serving from SQLite
// or optionally fetching on-demand according to ForecastMode).
type ForecastProvider interface {
	GetForecastForCoords(ctx context.Context, lat, lon float64) (*store.CachedForecast, error)
}

// FindNearestStation returns the station closest to (lat, lon) and its distance in km.
func FindNearestStation(lat, lon float64, stations []store.Station) (*store.Station, float64) {
	if len(stations) == 0 {
		return nil, math.MaxFloat64
	}
	bestIdx := 0
	bestDist := geo.HaversineKm(lat, lon, stations[0].Lat, stations[0].Lon)
	for i := 1; i < len(stations); i++ {
		d := geo.HaversineKm(lat, lon, stations[i].Lat, stations[i].Lon)
		if d < bestDist {
			bestDist = d
			bestIdx = i
		}
	}
	st := stations[bestIdx]
	return &st, bestDist
}

// FindClosestForecastPoint finds the point in pts nearest to target within 6 hours.
func FindClosestForecastPoint(pts []store.ForecastPoint, target time.Time) *store.ForecastPoint {
	if len(pts) == 0 {
		return nil
	}
	bestIdx := 0
	bestDiff := absDuration(pts[0].Time.Sub(target))
	for i := 1; i < len(pts); i++ {
		d := absDuration(pts[i].Time.Sub(target))
		if d < bestDiff {
			bestDiff = d
			bestIdx = i
		}
	}
	if bestDiff > 6*time.Hour {
		return nil
	}
	pt := pts[bestIdx]
	return &pt
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// BuildCurrentPoint builds a unified current observation point by blending 10-minute automatic
// meteo readings, hourly synoptic measurements, and the closest forecast point for cloud/icon/code.
func BuildCurrentPoint(
	ctx context.Context,
	st *store.Store,
	now time.Time,
	nearestSynop, nearestMeteo *store.Station,
	fc *store.CachedForecast,
) store.ForecastPoint {
	pt := store.ForecastPoint{Time: now.Truncate(time.Minute)}

	var synopObs *store.MeteoObservation
	if st != nil && nearestSynop != nil {
		synopObs, _ = st.LatestMeteoObservation(ctx, "synop", nearestSynop.ID)
	}
	var meteoObs *store.MeteoObservation
	if st != nil && nearestMeteo != nil {
		meteoObs, _ = st.LatestMeteoObservation(ctx, "meteo", nearestMeteo.ID)
	}

	// Prefer 10-min automatic meteo station if fresh (<= 3h), then enrich from synop.
	if meteoObs != nil && now.Sub(meteoObs.ObservedAt) <= 3*time.Hour {
		pt.Time = meteoObs.ObservedAt
		pt.TemperatureC = meteoObs.TemperatureC
		pt.HumidityPct = meteoObs.HumidityPct
		pt.WindSpeedMS = meteoObs.WindSpeedMS
		pt.WindGustMS = meteoObs.WindGustMS
		pt.WindDirDeg = meteoObs.WindDirDeg
		// Sum last-hour 10-min precipitation readings from this meteo station so precipitation
		// matches an hourly precipitation rate rather than a single 10-min bucket.
		recent, err := st.ListMeteoObservations(ctx, "meteo", nearestMeteo.ID, meteoObs.ObservedAt.Add(-50*time.Minute), meteoObs.ObservedAt)
		if err == nil && len(recent) > 0 {
			var sum float64
			hasPrecip := false
			for _, r := range recent {
				if r.PrecipitationMM != nil {
					sum += *r.PrecipitationMM
					hasPrecip = true
				}
			}
			if hasPrecip {
				pt.PrecipitationMM = &sum
			}
		} else {
			pt.PrecipitationMM = meteoObs.PrecipitationMM
		}
	}

	var synopPrecipFallback *float64
	if synopObs != nil && now.Sub(synopObs.ObservedAt) <= 6*time.Hour {
		if pt.TemperatureC == nil {
			pt.TemperatureC = synopObs.TemperatureC
			pt.Time = synopObs.ObservedAt
		}
		if pt.HumidityPct == nil {
			pt.HumidityPct = synopObs.HumidityPct
		}
		if pt.WindSpeedMS == nil {
			pt.WindSpeedMS = synopObs.WindSpeedMS
		}
		if pt.WindDirDeg == nil {
			pt.WindDirDeg = synopObs.WindDirDeg
		}
		if pt.PressureHPa == nil {
			pt.PressureHPa = synopObs.PressureHPa
		}
		// Keep synop suma_opadu only as a last-resort fallback since IMGW synop reports
		// cumulative precipitation since 06:00 UTC rather than a 1-hour rate.
		synopPrecipFallback = synopObs.PrecipitationMM
	}

	// Enrich missing fields (cloud cover, weather_code, rain/snow split, apparent temp) from closest forecast hour.
	if fc != nil && len(fc.Hourly) > 0 {
		closest := FindClosestForecastPoint(fc.Hourly, now)
		if closest != nil {
			if pt.TemperatureC == nil {
				pt.TemperatureC = closest.TemperatureC
				pt.Time = closest.Time
			}
			if pt.HumidityPct == nil {
				pt.HumidityPct = closest.HumidityPct
			}
			if pt.WindSpeedMS == nil {
				pt.WindSpeedMS = closest.WindSpeedMS
			}
			if pt.WindGustMS == nil {
				pt.WindGustMS = closest.WindGustMS
			}
			if pt.WindDirDeg == nil {
				pt.WindDirDeg = closest.WindDirDeg
			}
			if pt.PrecipitationMM == nil {
				pt.PrecipitationMM = closest.PrecipitationMM
			}
			if pt.PressureHPa == nil {
				pt.PressureHPa = closest.PressureHPa
			}
			pt.CloudCoverPct = closest.CloudCoverPct
			pt.RainMM = closest.RainMM
			pt.SnowfallCM = closest.SnowfallCM
			pt.PrecipProbPct = closest.PrecipProbPct
			pt.IconCode = closest.IconCode
			pt.WeatherCode = closest.WeatherCode
			if pt.ApparentTempC == nil {
				pt.ApparentTempC = closest.ApparentTempC
			}
		}
	}

	if pt.PrecipitationMM == nil {
		pt.PrecipitationMM = synopPrecipFallback
	}

	EnrichDerivedPoint(&pt)
	return pt
}

// BuildHourlyTimeline constructs a contiguous hourly timeline for [fromUTC, toUTC] by blending
// cached forecast points with observed synop and 10-minute meteo history.
// When interpolateGaps is true, short forecast gaps (2–6h, such as 3-hourly GFS steps)
// are linearly interpolated into smooth hourly points.
func BuildHourlyTimeline(
	ctx context.Context,
	st *store.Store,
	fromUTC, toUTC time.Time,
	nearestSynop, nearestMeteo *store.Station,
	fc *store.CachedForecast,
	interpolateGaps bool,
) []store.ForecastPoint {
	byHour := make(map[int64]store.ForecastPoint)

	// 1. Seed with forecast points first.
	if fc != nil {
		if interpolateGaps {
			seedInterpolatedForecast(byHour, fc.Hourly, fromUTC, toUTC)
		} else {
			for _, p := range fc.Hourly {
				ts := p.Time.UTC().Truncate(time.Hour)
				if ts.Before(fromUTC) || ts.After(toUTC) {
					continue
				}
				p.Time = ts
				byHour[ts.Unix()] = p
			}
		}
	}

	// 2. Overlay observed synop history for past hours (authoritative measurements).
	// Note: IMGW /synop suma_opadu is cumulative since 06:00 UTC, so derive hourly delta
	// between consecutive hours when available instead of overwriting hourly slots with a multi-hour sum.
	if st != nil && nearestSynop != nil {
		synopHist, err := st.ListMeteoObservations(ctx, "synop", nearestSynop.ID, fromUTC.Add(-time.Hour), toUTC)
		if err == nil {
			var prev *store.MeteoObservation
			for i := range synopHist {
				o := synopHist[i]
				ts := o.ObservedAt.UTC().Truncate(time.Hour)
				if !ts.Before(fromUTC) && !ts.After(toUTC) {
					pt := byHour[ts.Unix()]
					pt.Time = ts
					if o.TemperatureC != nil {
						pt.TemperatureC = o.TemperatureC
					}
					if o.HumidityPct != nil {
						pt.HumidityPct = o.HumidityPct
					}
					if o.WindSpeedMS != nil {
						pt.WindSpeedMS = o.WindSpeedMS
					}
					if o.WindDirDeg != nil {
						pt.WindDirDeg = o.WindDirDeg
					}
					if o.PressureHPa != nil {
						pt.PressureHPa = o.PressureHPa
					}
					if o.PrecipitationMM != nil {
						if prev != nil && prev.PrecipitationMM != nil &&
							ts.Sub(prev.ObservedAt.UTC().Truncate(time.Hour)) == time.Hour &&
							ts.Hour() != 6 && *o.PrecipitationMM >= *prev.PrecipitationMM {
							delta := *o.PrecipitationMM - *prev.PrecipitationMM
							pt.PrecipitationMM = &delta
						} else if pt.PrecipitationMM == nil && ts.Hour() == 6 {
							// 06:00 UTC starts a fresh accumulation window.
							v := *o.PrecipitationMM
							pt.PrecipitationMM = &v
						}
					}
					byHour[ts.Unix()] = pt
				}
				cur := o
				prev = &cur
			}
		}
	}

	// 3. Overlay meteo automatic station 10-minute observations:
	// sum opad_10min across all intervals in the hour for accurate hourly precipitation,
	// take max wind gust, and fill missing temp/humidity/wind fields.
	if st != nil && nearestMeteo != nil {
		meteoHist, err := st.ListMeteoObservations(ctx, "meteo", nearestMeteo.ID, fromUTC, toUTC.Add(59*time.Minute))
		if err == nil {
			precipSum := make(map[int64]float64)
			hasPrecip := make(map[int64]bool)
			for _, o := range meteoHist {
				ts := o.ObservedAt.UTC().Truncate(time.Hour)
				if ts.Before(fromUTC) || ts.After(toUTC) {
					continue
				}
				hk := ts.Unix()
				pt := byHour[hk]
				pt.Time = ts
				if pt.TemperatureC == nil && o.TemperatureC != nil {
					pt.TemperatureC = o.TemperatureC
				}
				if pt.HumidityPct == nil && o.HumidityPct != nil {
					pt.HumidityPct = o.HumidityPct
				}
				if pt.WindSpeedMS == nil && o.WindSpeedMS != nil {
					pt.WindSpeedMS = o.WindSpeedMS
				}
				if o.WindGustMS != nil {
					if pt.WindGustMS == nil || *o.WindGustMS > *pt.WindGustMS {
						v := *o.WindGustMS
						pt.WindGustMS = &v
					}
				}
				if pt.WindDirDeg == nil && o.WindDirDeg != nil {
					pt.WindDirDeg = o.WindDirDeg
				}
				if o.PrecipitationMM != nil {
					precipSum[hk] += *o.PrecipitationMM
					hasPrecip[hk] = true
				}
				byHour[hk] = pt
			}
			for hk, sum := range precipSum {
				if hasPrecip[hk] {
					pt := byHour[hk]
					v := sum
					pt.PrecipitationMM = &v
					byHour[hk] = pt
				}
			}
		}
	}

	// Emit full contiguous requested [fromUTC, toUTC] hourly grid.
	start := fromUTC.UTC().Truncate(time.Hour)
	end := toUTC.UTC().Truncate(time.Hour)
	if end.Before(start) {
		return nil
	}

	out := make([]store.ForecastPoint, 0, int(end.Sub(start)/time.Hour)+1)
	for cur := start; !cur.After(end); cur = cur.Add(time.Hour) {
		pt, ok := byHour[cur.Unix()]
		if !ok {
			pt = store.ForecastPoint{Time: cur}
		}
		EnrichDerivedPoint(&pt)
		out = append(out, pt)
	}
	return out
}

func seedInterpolatedForecast(byHour map[int64]store.ForecastPoint, raw []store.ForecastPoint, fromUTC, toUTC time.Time) {
	if len(raw) == 0 {
		return
	}
	pts := make([]store.ForecastPoint, len(raw))
	for i, p := range raw {
		p.Time = p.Time.UTC().Truncate(time.Hour)
		pts[i] = p
	}
	sort.Slice(pts, func(i, j int) bool {
		return pts[i].Time.Before(pts[j].Time)
	})

	start := fromUTC.UTC().Truncate(time.Hour)
	end := toUTC.UTC().Truncate(time.Hour)

	for i := range pts {
		p := pts[i]
		if !p.Time.Before(start) && !p.Time.After(end) {
			byHour[p.Time.Unix()] = p
		}
		if i+1 >= len(pts) {
			continue
		}
		next := pts[i+1]
		gapHours := int(next.Time.Sub(p.Time) / time.Hour)
		if gapHours < 2 || gapHours > 6 {
			continue
		}
		for step := 1; step < gapHours; step++ {
			ts := p.Time.Add(time.Duration(step) * time.Hour)
			if ts.Before(start) || ts.After(end) {
				continue
			}
			alpha := float64(step) / float64(gapHours)
			interp := interpolatePoint(p, next, ts, alpha)
			byHour[ts.Unix()] = interp
		}
	}
}

func interpolatePoint(a, b store.ForecastPoint, ts time.Time, alpha float64) store.ForecastPoint {
	pt := store.ForecastPoint{
		Time:            ts,
		TemperatureC:    lerpFloatPtr(a.TemperatureC, b.TemperatureC, alpha),
		ApparentTempC:   lerpFloatPtr(a.ApparentTempC, b.ApparentTempC, alpha),
		HumidityPct:     lerpFloatPtr(a.HumidityPct, b.HumidityPct, alpha),
		WindSpeedMS:     lerpFloatPtr(a.WindSpeedMS, b.WindSpeedMS, alpha),
		WindGustMS:      lerpFloatPtr(a.WindGustMS, b.WindGustMS, alpha),
		WindDirDeg:      lerpAnglePtr(a.WindDirDeg, b.WindDirDeg, alpha),
		PrecipitationMM: lerpFloatPtr(a.PrecipitationMM, b.PrecipitationMM, alpha),
		RainMM:          lerpFloatPtr(a.RainMM, b.RainMM, alpha),
		SnowfallCM:      lerpFloatPtr(a.SnowfallCM, b.SnowfallCM, alpha),
		PrecipProbPct:   lerpFloatPtr(a.PrecipProbPct, b.PrecipProbPct, alpha),
		PressureHPa:     lerpFloatPtr(a.PressureHPa, b.PressureHPa, alpha),
		CloudCoverPct:   lerpFloatPtr(a.CloudCoverPct, b.CloudCoverPct, alpha),
	}
	if alpha < 0.5 {
		pt.IconCode = a.IconCode
		if a.WeatherCode != nil {
			c := *a.WeatherCode
			pt.WeatherCode = &c
		}
	} else {
		pt.IconCode = b.IconCode
		if b.WeatherCode != nil {
			c := *b.WeatherCode
			pt.WeatherCode = &c
		}
	}
	return pt
}

func lerpFloatPtr(a, b *float64, alpha float64) *float64 {
	if a == nil && b == nil {
		return nil
	}
	if a == nil {
		v := *b
		return &v
	}
	if b == nil {
		v := *a
		return &v
	}
	v := *a*(1.0-alpha) + *b*alpha
	return &v
}

func lerpAnglePtr(a, b *float64, alpha float64) *float64 {
	if a == nil && b == nil {
		return nil
	}
	if a == nil {
		v := *b
		return &v
	}
	if b == nil {
		v := *a
		return &v
	}
	diff := math.Mod(*b-*a+540.0, 360.0) - 180.0
	ang := math.Mod(*a+diff*alpha+360.0, 360.0)
	return &ang
}

// EnrichDerivedPoint populates derived fields (apparent temperature, rain/snow split, WMO weather code)
// when they are missing from raw measurements or forecast data.
func EnrichDerivedPoint(pt *store.ForecastPoint) {
	if pt.ApparentTempC == nil && pt.TemperatureC != nil {
		rh := 65.0
		if pt.HumidityPct != nil {
			rh = *pt.HumidityPct
		}
		ws := 0.0
		if pt.WindSpeedMS != nil {
			ws = *pt.WindSpeedMS
		}
		at := geo.ApparentTemperatureC(*pt.TemperatureC, rh, ws)
		pt.ApparentTempC = &at
	}
	if pt.RainMM == nil && pt.SnowfallCM == nil && pt.PrecipitationMM != nil {
		p := *pt.PrecipitationMM
		if pt.TemperatureC != nil && *pt.TemperatureC <= 0.5 {
			zero := 0.0
			snow := p * 0.7 // ~7mm snow depth per 1mm liquid water equivalent
			pt.RainMM = &zero
			pt.SnowfallCM = &snow
		} else {
			rain := p
			zero := 0.0
			pt.RainMM = &rain
			pt.SnowfallCM = &zero
		}
	}
	if pt.WeatherCode == nil {
		if code, ok := WeatherCodeFromIMGWIcon(pt.IconCode); ok {
			pt.WeatherCode = &code
		} else if pt.TemperatureC != nil || pt.PrecipitationMM != nil || pt.CloudCoverPct != nil {
			code := SynthesizeWeatherCode(pt.TemperatureC, pt.PrecipitationMM, pt.RainMM, pt.SnowfallCM, pt.CloudCoverPct, pt.HumidityPct)
			pt.WeatherCode = &code
		}
	}
}

// ResolvePointWeatherCode returns the WMO weather code for a forecast point,
// synthesizing one if none is set.
func ResolvePointWeatherCode(pt store.ForecastPoint) int {
	if pt.WeatherCode != nil {
		return *pt.WeatherCode
	}
	return SynthesizeWeatherCode(pt.TemperatureC, pt.PrecipitationMM, pt.RainMM, pt.SnowfallCM, pt.CloudCoverPct, pt.HumidityPct)
}

// WeatherCodeFromIMGWIcon maps IMGW icon strings (e.g. "n4z61d", "n0z00d", "n8z71n",
// or numeric strings) to WMO weather interpretation codes (0–99).
func WeatherCodeFromIMGWIcon(icon string) (int, bool) {
	s := strings.TrimSpace(strings.ToLower(icon))
	if s == "" {
		return 0, false
	}

	// Standard IMGW format: n{octas}z{wmo2digits}{d|n} e.g. n4z61d or n8z00n
	if len(s) >= 5 && s[0] == 'n' && s[2] == 'z' {
		cloud, err1 := strconv.Atoi(s[1:2])
		precipStr := s[3:5]
		precip, err2 := strconv.Atoi(precipStr)
		if err1 == nil && err2 == nil {
			if precip > 0 {
				return normalizeWMOCode(precip), true
			}
			return cloudOctasToWMO(cloud), true
		}
	}

	// Some IMGW endpoints return pure numeric WMO codes as strings.
	if code, err := strconv.Atoi(s); err == nil && code >= 0 && code <= 99 {
		return normalizeWMOCode(code), true
	}

	return 0, false
}

// SynthesizeWeatherCode derives a reasonable WMO weather_code when no explicit IMGW icon is present.
func SynthesizeWeatherCode(tempC, precipMM, rainMM, snowCM, cloudPct, humidityPct *float64) int {
	p := 0.0
	if precipMM != nil {
		p = *precipMM
	}
	rain := 0.0
	if rainMM != nil {
		rain = *rainMM
	}
	snow := 0.0
	if snowCM != nil {
		snow = *snowCM
	}

	if snow > 0 || (p > 0 && tempC != nil && *tempC <= 0.5 && rain == 0) {
		switch {
		case snow >= 2.0 || p >= 4.0:
			return 75 // Heavy snow fall
		case snow >= 0.5 || p >= 1.0:
			return 73 // Moderate snow fall
		default:
			return 71 // Slight snow fall
		}
	}

	if rain > 0 || p > 0 {
		amt := math.Max(rain, p)
		switch {
		case amt >= 7.5:
			return 65 // Heavy rain
		case amt >= 2.5:
			return 63 // Moderate rain
		case amt >= 0.3:
			return 61 // Slight rain
		default:
			return 51 // Light drizzle
		}
	}

	if cloudPct != nil {
		switch {
		case *cloudPct >= 85:
			return 3 // Overcast
		case *cloudPct >= 45:
			return 2 // Partly cloudy
		case *cloudPct >= 15:
			return 1 // Mainly clear
		default:
			return 0 // Clear sky
		}
	}

	if humidityPct != nil && *humidityPct >= 97 {
		return 45 // Fog
	}
	return 1 // Mainly clear fallback when cloud cover is unavailable
}

func cloudOctasToWMO(octas int) int {
	switch {
	case octas <= 1:
		return 0 // Clear sky
	case octas <= 3:
		return 1 // Mainly clear
	case octas <= 5:
		return 2 // Partly cloudy
	default:
		return 3 // Overcast
	}
}

func normalizeWMOCode(code int) int {
	switch {
	case code >= 95:
		if code == 96 || code == 99 {
			return code
		}
		return 95
	case code >= 85 && code <= 86:
		return code
	case code >= 80 && code <= 82:
		return code
	case code >= 83 && code <= 84:
		return 80
	case code >= 77 && code <= 79:
		return 77
	case code >= 75:
		return 75
	case code >= 73:
		return 73
	case code >= 70:
		return 71
	case code >= 66 && code <= 67:
		return code
	case code >= 65:
		return 65
	case code >= 63:
		return 63
	case code >= 60:
		return 61
	case code >= 56 && code <= 57:
		return code
	case code >= 55:
		return 55
	case code >= 53:
		return 53
	case code >= 50:
		return 51
	case code >= 45 && code <= 49:
		if code == 48 {
			return 48
		}
		return 45
	case code >= 40 && code <= 44:
		return 45
	case code >= 3:
		return 3
	case code >= 0:
		return code
	default:
		return 0
	}
}

// DominantWindDir computes the wind-speed-weighted circular mean wind bearing in degrees [0, 360).
func DominantWindDir(pts []store.ForecastPoint) *float64 {
	var sumSin, sumCos float64
	count := 0
	for _, p := range pts {
		if p.WindDirDeg == nil {
			continue
		}
		weight := 1.0
		if p.WindSpeedMS != nil && *p.WindSpeedMS > 0 {
			weight = *p.WindSpeedMS
		}
		rad := *p.WindDirDeg * math.Pi / 180.0
		sumSin += math.Sin(rad) * weight
		sumCos += math.Cos(rad) * weight
		count++
	}
	if count == 0 {
		return nil
	}
	deg := math.Atan2(sumSin, sumCos) * 180.0 / math.Pi
	if deg < 0 {
		deg += 360.0
	}
	res := math.Mod(math.Round(deg), 360.0)
	return &res
}

// MatchesTERYT reports whether target matches any TERYT code in teryts (exact match or 2-digit prefix).
func MatchesTERYT(teryts []string, target string) bool {
	for _, t := range teryts {
		if t == target || (len(target) == 2 && strings.HasPrefix(t, target)) {
			return true
		}
	}
	return false
}

// MatchesVoivodeship reports whether any HydroArea matches voiv (case-insensitive).
func MatchesVoivodeship(areas []store.HydroArea, voiv string) bool {
	for _, a := range areas {
		if strings.EqualFold(strings.TrimSpace(a.Voivodeship), voiv) {
			return true
		}
	}
	return false
}
