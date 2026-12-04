package pirateweather

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"imgw-openmeteo-proxy/internal/config"
	"imgw-openmeteo-proxy/internal/geo"
	"imgw-openmeteo-proxy/internal/store"
	"imgw-openmeteo-proxy/internal/weather"
)

const (
	defaultTimezone   = "Europe/Warsaw"
	defaultOzoneDU    = 300.0
	defaultPressure   = 1013.25
	defaultHumidity   = 0.70
	sentinelMissing   = -999.0
	sentinelMissingI  = -999
	ingestVersionName = "imgw-proxy-1.0"
)

var relOffsetRE = regexp.MustCompile(`^([+-]?\d+)([sShHdD])$`)

var warsawLoc = func() *time.Location {
	loc, err := time.LoadLocation(defaultTimezone)
	if err != nil {
		return time.FixedZone("CET", 3600)
	}
	return loc
}()

// Handler serves Pirate Weather (Dark Sky v1 & v2 compatible) GET /forecast/{apikey}/{location} requests.
type Handler struct {
	cfg      config.Config
	store    *store.Store
	provider weather.ForecastProvider
	nowFunc  func() time.Time
	apiCalls atomic.Int64
}

// NewHandler creates a Pirate Weather drop-in HTTP handler.
func NewHandler(cfg config.Config, st *store.Store, provider weather.ForecastProvider) *Handler {
	return &Handler{
		cfg:      cfg,
		store:    st,
		provider: provider,
		nowFunc:  func() time.Time { return time.Now().UTC() },
	}
}

// ServeHTTP handles GET /forecast/{apikey}/{location}.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	started := time.Now()

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writePWError(w, http.StatusMethodNotAllowed, "detail", "Method not allowed")
		return
	}

	// 1. Authenticate: header `apikey` takes precedence over `{apikey}` path segment.
	apiKey := strings.TrimSpace(r.Header.Get("apikey"))
	if apiKey == "" {
		apiKey = strings.TrimSpace(r.PathValue("apikey"))
	}
	if !h.cfg.ValidatePirateWeatherKey(apiKey) {
		writePWError(w, http.StatusUnauthorized, "message", "Invalid authentication credentials")
		return
	}

	calls := h.apiCalls.Add(1)
	now := h.nowFunc().UTC()

	// 2. Parse `{location}`: "{lat},{lon}" or "{lat},{lon},{time}".
	reqLat, reqLon, tmTime, isTimeMachine, err := parseLocation(r.PathValue("location"), now)
	if err != nil {
		writePWError(w, http.StatusBadRequest, "detail", "Invalid Location Specification")
		return
	}

	// 3. Parse query parameters.
	q := r.URL.Query()
	units, err := ParseUnits(q.Get("units"))
	if err != nil {
		writePWError(w, http.StatusBadRequest, "detail", err.Error())
		return
	}

	excludes := parseCSVSet(q["exclude"])
	includes := parseCSVSet(q["include"])
	extraVars := parseCSVSet(q["extraVars"])

	extendHourly := strings.EqualFold(strings.TrimSpace(q.Get("extend")), "hourly")

	tmHours := 24
	if v := strings.TrimSpace(q.Get("hours")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 192 {
			writePWError(w, http.StatusBadRequest, "detail", "hours must be between 1 and 192")
			return
		}
		tmHours = n
	}

	tmDays := 1
	if v := strings.TrimSpace(q.Get("days")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 8 {
			writePWError(w, http.StatusBadRequest, "detail", "days must be between 1 and 8")
			return
		}
		tmDays = n
	}

	version := 1
	if v := strings.TrimSpace(q.Get("version")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writePWError(w, http.StatusBadRequest, "detail", "version must be a positive integer")
			return
		}
		version = n
	}

	pirateIcons := strings.EqualFold(strings.TrimSpace(q.Get("icon")), "pirate")
	lang := normalizeLang(q.Get("lang"))
	wantStationPressure := extraVars["stationpressure"]
	wantDayNight := includes["day_night_forecast"] && !excludes["day_night"]
	omitSummary := excludes["summary"]

	// 4. Load stations & forecast from SQLite / provider.
	synopStations, err := h.store.ListStations(r.Context(), "synop")
	if err != nil {
		writePWError(w, http.StatusInternalServerError, "detail", "failed to load synoptic stations")
		return
	}
	meteoStations, err := h.store.ListStations(r.Context(), "meteo")
	if err != nil {
		writePWError(w, http.StatusInternalServerError, "detail", "failed to load meteo stations")
		return
	}

	nearestSynop, synopDistKm := weather.FindNearestStation(reqLat, reqLon, synopStations)
	nearestMeteo, meteoDistKm := weather.FindNearestStation(reqLat, reqLon, meteoStations)

	var fc *store.CachedForecast
	if h.provider != nil && (!isTimeMachine || now.Sub(tmTime) <= 72*time.Hour) {
		fc, _ = h.provider.GetForecastForCoords(r.Context(), reqLat, reqLon)
	}

	if nearestSynop == nil && nearestMeteo == nil && fc == nil {
		writePWError(w, http.StatusServiceUnavailable, "detail", "no cached IMGW data available yet")
		return
	}

	// Determine elevation & nearest station metadata.
	elev := 0.0
	if fc != nil && fc.Elevation != nil {
		elev = *fc.Elevation
	} else if nearestMeteo != nil && nearestMeteo.Elevation != nil {
		elev = *nearestMeteo.Elevation
	} else if nearestSynop != nil && nearestSynop.Elevation != nil {
		elev = *nearestSynop.Elevation
	}
	if elev == 0 && nearestSynop != nil && nearestSynop.Elevation != nil {
		elev = *nearestSynop.Elevation
	}

	nearestDistKm := -1.0
	var nearestStation *store.Station
	if nearestSynop != nil && nearestMeteo != nil {
		if meteoDistKm <= synopDistKm {
			nearestDistKm = meteoDistKm
			nearestStation = nearestMeteo
		} else {
			nearestDistKm = synopDistKm
			nearestStation = nearestSynop
		}
	} else if nearestSynop != nil {
		nearestDistKm = synopDistKm
		nearestStation = nearestSynop
	} else if nearestMeteo != nil {
		nearestDistKm = meteoDistKm
		nearestStation = nearestMeteo
	}

	refTime := now
	if isTimeMachine {
		refTime = tmTime
	}
	refLocal := refTime.In(warsawLoc)
	_, utcOffsetSec := refLocal.Zone()

	// 5. Compute master hourly timeline window.
	dayStartLocal := time.Date(refLocal.Year(), refLocal.Month(), refLocal.Day(), 0, 0, 0, 0, warsawLoc)
	hourlyCount := 48
	dailyCount := 8
	hourlyStartUTC := now.UTC().Truncate(time.Hour)
	if !isTimeMachine {
		if extendHourly {
			hourlyCount = 168
		}
	} else {
		hourlyCount = tmHours
		dailyCount = tmDays
		hourlyStartUTC = dayStartLocal.UTC()
	}

	masterStartUTC := dayStartLocal.UTC()
	if hourlyStartUTC.Before(masterStartUTC) {
		masterStartUTC = hourlyStartUTC
	}
	// Cover dailyCount days plus next morning 07:00 for overnight temperatureLow and day_night.
	dailyEndUTC := dayStartLocal.AddDate(0, 0, dailyCount).Add(7 * time.Hour).UTC()
	hourlyEndUTC := hourlyStartUTC.Add(time.Duration(hourlyCount) * time.Hour)
	masterEndUTC := dailyEndUTC
	if hourlyEndUTC.After(masterEndUTC) {
		masterEndUTC = hourlyEndUTC
	}

	timeline := weather.BuildHourlyTimeline(
		r.Context(), h.store,
		masterStartUTC, masterEndUTC,
		nearestSynop, nearestMeteo, fc,
		true, // interpolate 3-hourly GFS gaps into smooth hourly points
	)

	// Build current point.
	var curRaw store.ForecastPoint
	if !isTimeMachine {
		curRaw = weather.BuildCurrentPoint(r.Context(), h.store, now, nearestSynop, nearestMeteo, fc)
		if curRaw.TemperatureC == nil {
			if p := findClosestPopulatedPoint(timeline, now); p != nil {
				curRaw = *p
			}
		}
	} else {
		if p := findClosestPopulatedPoint(timeline, tmTime); p != nil {
			curRaw = *p
		} else {
			curRaw = store.ForecastPoint{Time: tmTime}
		}
		curRaw.Time = tmTime
	}

	// Fill any missing forecast gaps in timeline so extended 168h / 8d forecasts have smooth data.
	fillTimelineGaps(timeline, curRaw)

	// Index timeline by UTC hour unix timestamp for O(1) lookups.
	byHour := make(map[int64]store.ForecastPoint, len(timeline))
	for _, pt := range timeline {
		byHour[pt.Time.UTC().Truncate(time.Hour).Unix()] = pt
	}

	resp := ForecastResponse{
		Latitude:  round4(reqLat),
		Longitude: round4(reqLon),
		Timezone:  defaultTimezone,
		Offset:    float64(utcOffsetSec) / 3600.0,
		Elevation: round1(elev),
	}

	// 6. Currently block.
	if !excludes["currently"] {
		dayLiquidMM, daySnowCM, dayIceMM := computeCurrentDayAccum(timeline, dayStartLocal, refTime)
		dp := buildDataPoint(curRaw, reqLat, reqLon, elev, units, lang, pirateIcons, version, true, wantStationPressure, omitSummary, dayLiquidMM, daySnowCM, dayIceMM)
		resp.Currently = &dp
	}

	// 7. Minutely block (omitted on Time Machine requests).
	if !isTimeMachine && !excludes["minutely"] {
		nextHourTS := now.UTC().Truncate(time.Hour).Add(time.Hour).Unix()
		nextRaw, ok := byHour[nextHourTS]
		if !ok {
			nextRaw = curRaw
		}
		mb := buildMinutelyBlock(now, curRaw, nextRaw, units, lang, pirateIcons, version, omitSummary)
		resp.Minutely = &mb
	}

	// 8. Hourly block.
	if !excludes["hourly"] {
		hourlyRaw := sliceHours(byHour, hourlyStartUTC, hourlyCount, curRaw)
		hb := buildHourlyBlock(hourlyRaw, reqLat, reqLon, elev, units, lang, pirateIcons, version, wantStationPressure, omitSummary)
		resp.Hourly = &hb
	}

	// 9. Daily block.
	if !excludes["daily"] {
		db := buildDailyBlock(byHour, dayStartLocal, dailyCount, reqLat, reqLon, units, lang, pirateIcons, version, omitSummary, curRaw)
		resp.Daily = &db
	}

	// 10. Optional day_night block (`include=day_night_forecast`).
	if wantDayNight {
		dnDays := dailyCount
		if dnDays > 8 {
			dnDays = 8
		}
		dnb := buildDayNightBlock(byHour, dayStartLocal, dnDays, reqLat, reqLon, units, lang, pirateIcons, version, omitSummary, curRaw)
		resp.DayNight = &dnb
	}

	// 11. Alerts block from IMGW meteo + hydro warnings.
	if !excludes["alerts"] {
		alerts := h.buildAlerts(r.Context(), refTime, nearestSynop, nearestMeteo)
		resp.Alerts = &alerts
	}

	// 12. Flags block.
	elapsedMS := float64(time.Since(started).Microseconds()) / 1000.0
	if !excludes["flags"] {
		flags := h.buildFlags(r.Context(), nearestStation, nearestSynop, nearestMeteo, nearestDistKm, fc, units, version, elapsedMS)
		resp.Flags = &flags
	}

	// Set Pirate Weather headers & write JSON response.
	finalMS := float64(time.Since(started).Microseconds()) / 1000.0
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Response-Time", fmt.Sprintf("%.2fms", finalMS))
	w.Header().Set("X-Forecast-API-Calls", strconv.FormatInt(calls, 10))
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

func parseLocation(raw string, now time.Time) (lat, lon float64, tm time.Time, isTM bool, err error) {
	cleaned := strings.TrimSuffix(strings.TrimSpace(raw), "/")
	parts := strings.Split(cleaned, ",")
	if len(parts) != 2 && len(parts) != 3 {
		return 0, 0, time.Time{}, false, fmt.Errorf("expected lat,lon or lat,lon,time")
	}

	lat, err = strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	if err != nil || math.IsNaN(lat) || math.IsInf(lat, 0) || lat < -90 || lat > 90 {
		return 0, 0, time.Time{}, false, fmt.Errorf("invalid latitude")
	}
	lon, err = strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if err != nil || math.IsNaN(lon) || math.IsInf(lon, 0) || lon < -180 || lon > 180 {
		return 0, 0, time.Time{}, false, fmt.Errorf("invalid longitude")
	}

	if len(parts) == 2 {
		return lat, lon, time.Time{}, false, nil
	}

	tm, err = parseTimeMachineParam(strings.TrimSpace(parts[2]), now)
	if err != nil {
		return 0, 0, time.Time{}, false, err
	}
	if tm.After(now.Add(time.Hour)) {
		return 0, 0, time.Time{}, false, fmt.Errorf("time machine timestamp cannot be > 1h in the future")
	}
	return lat, lon, tm, true, nil
}

func parseTimeMachineParam(raw string, now time.Time) (time.Time, error) {
	if raw == "" {
		return time.Time{}, fmt.Errorf("empty time")
	}

	// Relative offset: -86400S, -24H, -1D
	if m := relOffsetRE.FindStringSubmatch(raw); m != nil {
		n, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return time.Time{}, err
		}
		switch strings.ToUpper(m[2]) {
		case "S":
			return now.Add(time.Duration(n) * time.Second).UTC(), nil
		case "H":
			return now.Add(time.Duration(n) * time.Hour).UTC(), nil
		case "D":
			return now.Add(time.Duration(n) * 24 * time.Hour).UTC(), nil
		}
	}

	// UNIX timestamp seconds
	if sec, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return time.Unix(sec, 0).UTC(), nil
	}

	// RFC3339 / ISO8601 UTC (e.g. 2006-01-02T15:04:05Z or with offset)
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UTC(), nil
	}

	// Local ISO8601 in Europe/Warsaw
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, raw, warsawLoc); err == nil {
			return t.UTC(), nil
		}
	}

	return time.Time{}, fmt.Errorf("unrecognized time format %q", raw)
}

func parseCSVSet(values []string) map[string]bool {
	out := make(map[string]bool)
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			s := strings.ToLower(strings.TrimSpace(part))
			if s != "" {
				out[s] = true
			}
		}
	}
	return out
}

func findClosestPopulatedPoint(pts []store.ForecastPoint, target time.Time) *store.ForecastPoint {
	var best *store.ForecastPoint
	bestDiff := time.Duration(math.MaxInt64)
	for i := range pts {
		p := pts[i]
		if p.TemperatureC == nil && p.HumidityPct == nil && p.PressureHPa == nil && p.PrecipitationMM == nil {
			continue
		}
		diff := p.Time.Sub(target)
		if diff < 0 {
			diff = -diff
		}
		if diff < bestDiff {
			bestDiff = diff
			cp := p
			best = &cp
		}
	}
	return best
}

func fillTimelineGaps(timeline []store.ForecastPoint, fallback store.ForecastPoint) {
	// Forward-fill missing trailing hours from the last populated point.
	var lastValid *store.ForecastPoint
	for i := range timeline {
		if isPopulated(timeline[i]) {
			cp := timeline[i]
			lastValid = &cp
		} else if lastValid != nil {
			ts := timeline[i].Time
			timeline[i] = *lastValid
			timeline[i].Time = ts
		}
	}
	// Back-fill leading hours if still empty.
	var nextValid *store.ForecastPoint
	for i := len(timeline) - 1; i >= 0; i-- {
		if isPopulated(timeline[i]) {
			cp := timeline[i]
			nextValid = &cp
		} else if nextValid != nil {
			ts := timeline[i].Time
			timeline[i] = *nextValid
			timeline[i].Time = ts
		} else if isPopulated(fallback) {
			ts := timeline[i].Time
			timeline[i] = fallback
			timeline[i].Time = ts
		}
	}
}

func isPopulated(pt store.ForecastPoint) bool {
	return pt.TemperatureC != nil || pt.HumidityPct != nil || pt.PressureHPa != nil || pt.WindSpeedMS != nil
}

func sliceHours(byHour map[int64]store.ForecastPoint, startUTC time.Time, count int, fallback store.ForecastPoint) []store.ForecastPoint {
	out := make([]store.ForecastPoint, 0, count)
	cur := startUTC.UTC().Truncate(time.Hour)
	for i := 0; i < count; i++ {
		if pt, ok := byHour[cur.Unix()]; ok {
			out = append(out, pt)
		} else {
			cp := fallback
			cp.Time = cur
			out = append(out, cp)
		}
		cur = cur.Add(time.Hour)
	}
	return out
}

func computeCurrentDayAccum(timeline []store.ForecastPoint, dayStartLocal time.Time, refTime time.Time) (liquidMM, snowCM, iceMM float64) {
	startUTC := dayStartLocal.UTC()
	endUTC := refTime.UTC()
	for _, pt := range timeline {
		if pt.Time.Before(startUTC) || pt.Time.After(endUTC) {
			continue
		}
		wmo := weather.ResolvePointWeatherCode(pt)
		_, r, s, ice := classifyPrecip(pt, wmo)
		liquidMM += r
		snowCM += s
		iceMM += ice
	}
	return liquidMM, snowCM, iceMM
}

func resolvePointMetrics(pt store.ForecastPoint, lat, lon float64) (
	tempC, appTempC, dewPtC, humFrac, pressureHPa, windMS, gustMS, windDeg, cloudFrac, precipMM, rainMM, snowCM, iceMM, precipProb, visKm, uv, solarWM2 float64,
	precipType string,
	wmoCode int,
) {
	wmoCode = weather.ResolvePointWeatherCode(pt)
	precipType, rainMM, snowCM, iceMM = classifyPrecip(pt, wmoCode)

	if pt.PrecipitationMM != nil && *pt.PrecipitationMM > 0 {
		precipMM = *pt.PrecipitationMM
	} else {
		precipMM = rainMM + iceMM + snowCM/0.7
	}

	if pt.TemperatureC != nil {
		tempC = *pt.TemperatureC
	}
	if pt.HumidityPct != nil {
		humFrac = clamp01(*pt.HumidityPct / 100.0)
	} else {
		humFrac = defaultHumidity
	}
	if pt.WindSpeedMS != nil && *pt.WindSpeedMS >= 0 {
		windMS = *pt.WindSpeedMS
	}
	if pt.WindGustMS != nil && *pt.WindGustMS >= windMS {
		gustMS = *pt.WindGustMS
	} else {
		gustMS = windMS
	}
	if pt.WindDirDeg != nil {
		windDeg = math.Mod(*pt.WindDirDeg+360.0, 360.0)
	}
	if pt.PressureHPa != nil && *pt.PressureHPa > 0 {
		pressureHPa = *pt.PressureHPa
	} else {
		pressureHPa = defaultPressure
	}
	if pt.ApparentTempC != nil {
		appTempC = *pt.ApparentTempC
	} else {
		appTempC = geo.ApparentTemperatureC(tempC, humFrac*100.0, windMS)
	}
	dewPtC = geo.DewPointC(tempC, humFrac*100.0)

	if pt.CloudCoverPct != nil {
		cloudFrac = clamp01(*pt.CloudCoverPct / 100.0)
	} else {
		cloudFrac = cloudCoverFromWMO(wmoCode)
	}

	if pt.PrecipProbPct != nil {
		precipProb = clamp01(*pt.PrecipProbPct / 100.0)
	} else {
		precipProb = estimatePrecipProb(precipMM, wmoCode)
	}

	visKm = estimateVisibilityKm(wmoCode, precipMM, snowCM, humFrac)
	uv, solarWM2 = estimateUVAndSolar(pt.Time, lat, lon, cloudFrac)
	return
}

func buildDataPoint(
	pt store.ForecastPoint,
	lat, lon, elev float64,
	units Units,
	lang string,
	pirateIcons bool,
	version int,
	isCurrently bool,
	wantStationPressure bool,
	omitSummary bool,
	dayLiquidMM, daySnowCM, dayIceMM float64,
) DataPoint {
	tempC, appTempC, dewPtC, humFrac, pressureHPa, windMS, gustMS, windDeg, cloudFrac, precipMM, rainMM, snowCM, iceMM, precipProb, visKm, uv, solarWM2, precipType, wmoCode := resolvePointMetrics(pt, lat, lon)
	isDay := geo.IsDay(pt.Time, lat, lon)

	summary := ""
	if !omitSummary {
		summary = summaryForPoint(wmoCode, cloudFrac, windMS, precipMM, snowCM, lang)
	}

	dp := DataPoint{
		Time:                pt.Time.UTC().Unix(),
		Summary:             summary,
		Icon:                iconForPoint(wmoCode, cloudFrac, windMS, precipMM, snowCM, isDay, pirateIcons),
		PrecipIntensity:     units.PrecipIntensity(precipMM),
		PrecipProbability:   round2(precipProb),
		PrecipType:          precipType,
		Temperature:         units.Temp(tempC),
		ApparentTemperature: units.Temp(appTempC),
		DewPoint:            units.Temp(dewPtC),
		Humidity:            round2(humFrac),
		Pressure:            units.Pressure(pressureHPa),
		WindSpeed:           units.Wind(windMS),
		WindGust:            units.Wind(gustMS),
		WindBearing:         round1(windDeg),
		CloudCover:          round2(cloudFrac),
		UVIndex:             round2(uv),
		Visibility:          units.Visibility(visKm),
		Ozone:               defaultOzoneDU,
	}

	if wantStationPressure {
		sp := units.Pressure(StationPressureFromMSL(pressureHPa, elev, tempC))
		dp.StationPressure = &sp
	}

	if isCurrently {
		stormDist := sentinelMissing
		stormBearing := sentinelMissing
		if precipMM >= 0.2 {
			stormDist = 0.0
			stormBearing = 0.0
		}
		pErr := 0.0
		dp.NearestStormDistance = &stormDist
		dp.NearestStormBearing = &stormBearing
		dp.PrecipIntensityError = &pErr
	} else {
		accum := units.PrecipAccumMM(precipMM)
		dp.PrecipAccumulation = &accum
	}

	if version >= 2 {
		ri := units.PrecipIntensity(rainMM)
		si := units.SnowIntensity(snowCM)
		ii := units.PrecipIntensity(iceMM)
		smoke := 0.0
		fire := sentinelMissing
		solar := round2(solarWM2)
		zero := 0.0
		aqi := sentinelMissingI

		dp.RainIntensity = &ri
		dp.SnowIntensity = &si
		dp.IceIntensity = &ii
		dp.Smoke = &smoke
		dp.FireIndex = &fire
		dp.Solar = &solar
		dp.CAPE = &zero
		dp.LiftedIndex = &zero
		dp.KIndex = &zero
		dp.VerticalVelocity = &zero
		dp.ConvectiveInhibition = &zero
		dp.AirQualityIndex = &aqi

		if isCurrently {
			cdl := units.PrecipAccumMM(dayLiquidMM)
			cds := units.SnowAccumCM(daySnowCM)
			cdi := units.PrecipAccumMM(dayIceMM)
			dp.CurrentDayLiquid = &cdl
			dp.CurrentDaySnow = &cds
			dp.CurrentDayIce = &cdi
		} else {
			la := units.PrecipAccumMM(rainMM)
			sa := units.SnowAccumCM(snowCM)
			ia := units.PrecipAccumMM(iceMM)
			dp.LiquidAccumulation = &la
			dp.SnowAccumulation = &sa
			dp.IceAccumulation = &ia
		}
	}

	return dp
}

func buildMinutelyBlock(
	now time.Time,
	curRaw, nextRaw store.ForecastPoint,
	units Units,
	lang string,
	pirateIcons bool,
	version int,
	omitSummary bool,
) MinutelyBlock {
	startMin := now.UTC().Truncate(time.Minute)
	wmo0 := weather.ResolvePointWeatherCode(curRaw)
	wmo1 := weather.ResolvePointWeatherCode(nextRaw)
	pType0, r0, s0, i0 := classifyPrecip(curRaw, wmo0)
	pType1, r1, s1, i1 := classifyPrecip(nextRaw, wmo1)

	p0 := 0.0
	if curRaw.PrecipitationMM != nil && *curRaw.PrecipitationMM > 0 {
		p0 = *curRaw.PrecipitationMM
	}
	p1 := 0.0
	if nextRaw.PrecipitationMM != nil && *nextRaw.PrecipitationMM > 0 {
		p1 = *nextRaw.PrecipitationMM
	}
	prob0 := estimatePrecipProb(p0, wmo0)
	if curRaw.PrecipProbPct != nil {
		prob0 = clamp01(*curRaw.PrecipProbPct / 100.0)
	}
	prob1 := estimatePrecipProb(p1, wmo1)
	if nextRaw.PrecipProbPct != nil {
		prob1 = clamp01(*nextRaw.PrecipProbPct / 100.0)
	}

	data := make([]MinutelyPoint, 60)
	for m := 0; m < 60; m++ {
		alpha := float64(m) / 60.0
		pMM := p0*(1.0-alpha) + p1*alpha
		prob := prob0*(1.0-alpha) + prob1*alpha
		rMM := r0*(1.0-alpha) + r1*alpha
		sCM := s0*(1.0-alpha) + s1*alpha
		iceMM := i0*(1.0-alpha) + i1*alpha

		pType := pType0
		if pType == "none" && pMM > 0 {
			pType = pType1
		}
		if pMM == 0 {
			pType = "none"
		}

		mp := MinutelyPoint{
			Time:                 startMin.Add(time.Duration(m) * time.Minute).Unix(),
			PrecipIntensity:      units.PrecipIntensity(pMM),
			PrecipProbability:    round2(prob),
			PrecipIntensityError: 0,
			PrecipType:           pType,
		}
		if version >= 2 {
			ri := units.PrecipIntensity(rMM)
			si := units.SnowIntensity(sCM)
			ii := units.PrecipIntensity(iceMM)
			mp.RainIntensity = &ri
			mp.SnowIntensity = &si
			mp.IceIntensity = &ii
		}
		data[m] = mp
	}

	cloud0 := cloudCoverFromWMO(wmo0)
	if curRaw.CloudCoverPct != nil {
		cloud0 = clamp01(*curRaw.CloudCoverPct / 100.0)
	}
	wind0 := 0.0
	if curRaw.WindSpeedMS != nil {
		wind0 = *curRaw.WindSpeedMS
	}

	summary := ""
	if !omitSummary {
		summary = minutelySummary(data, lang)
	}

	return MinutelyBlock{
		Summary: summary,
		Icon:    iconForPoint(wmo0, cloud0, wind0, p0, s0, true, pirateIcons),
		Data:    data,
	}
}

func buildHourlyBlock(
	pts []store.ForecastPoint,
	lat, lon, elev float64,
	units Units,
	lang string,
	pirateIcons bool,
	version int,
	wantStationPressure bool,
	omitSummary bool,
) HourlyBlock {
	data := make([]DataPoint, 0, len(pts))
	for _, pt := range pts {
		data = append(data, buildDataPoint(pt, lat, lon, elev, units, lang, pirateIcons, version, false, wantStationPressure, omitSummary, 0, 0, 0))
	}

	sample := pts
	if len(sample) > 24 {
		sample = sample[:24]
	}
	icon, summary := dominantBlockIconAndSummary(sample, lang, true, pirateIcons, "day")
	if omitSummary {
		summary = ""
	}
	return HourlyBlock{
		Summary: summary,
		Icon:    icon,
		Data:    data,
	}
}

func buildDailyBlock(
	byHour map[int64]store.ForecastPoint,
	startDayLocal time.Time,
	days int,
	lat, lon float64,
	units Units,
	lang string,
	pirateIcons bool,
	version int,
	omitSummary bool,
	fallback store.ForecastPoint,
) DailyBlock {
	data := make([]DailyPoint, 0, days)
	allPts := make([]store.ForecastPoint, 0, days*24)

	for d := 0; d < days; d++ {
		dayLocal := startDayLocal.AddDate(0, 0, d)
		nextDayLocal := startDayLocal.AddDate(0, 0, d+1)

		calPts := collectWindowPoints(byHour, dayLocal.UTC(), nextDayLocal.UTC(), fallback)
		daytimeStart := time.Date(dayLocal.Year(), dayLocal.Month(), dayLocal.Day(), 7, 0, 0, 0, warsawLoc)
		daytimeEnd := time.Date(dayLocal.Year(), dayLocal.Month(), dayLocal.Day(), 19, 0, 0, 0, warsawLoc)
		overnightEnd := time.Date(nextDayLocal.Year(), nextDayLocal.Month(), nextDayLocal.Day(), 7, 0, 0, 0, warsawLoc)

		daytimePts := collectWindowPoints(byHour, daytimeStart.UTC(), daytimeEnd.UTC(), fallback)
		overnightPts := collectWindowPoints(byHour, daytimeEnd.UTC(), overnightEnd.UTC(), fallback)

		allPts = append(allPts, calPts...)
		dp := aggregateDailyPoint(dayLocal, calPts, daytimePts, overnightPts, lat, lon, units, lang, pirateIcons, version, omitSummary)
		data = append(data, dp)
	}

	icon, summary := dominantBlockIconAndSummary(allPts, lang, true, pirateIcons, "week")
	if omitSummary {
		summary = ""
	}
	return DailyBlock{
		Summary: summary,
		Icon:    icon,
		Data:    data,
	}
}

func buildDayNightBlock(
	byHour map[int64]store.ForecastPoint,
	startDayLocal time.Time,
	days int,
	lat, lon float64,
	units Units,
	lang string,
	pirateIcons bool,
	version int,
	omitSummary bool,
	fallback store.ForecastPoint,
) DayNightBlock {
	data := make([]DayNightPoint, 0, days*2)
	allPts := make([]store.ForecastPoint, 0, days*24)

	for d := 0; d < days; d++ {
		dayLocal := startDayLocal.AddDate(0, 0, d)
		nextDayLocal := startDayLocal.AddDate(0, 0, d+1)

		dayStart := time.Date(dayLocal.Year(), dayLocal.Month(), dayLocal.Day(), 6, 0, 0, 0, warsawLoc)
		nightStart := time.Date(dayLocal.Year(), dayLocal.Month(), dayLocal.Day(), 18, 0, 0, 0, warsawLoc)
		nightEnd := time.Date(nextDayLocal.Year(), nextDayLocal.Month(), nextDayLocal.Day(), 6, 0, 0, 0, warsawLoc)

		dayPts := collectWindowPoints(byHour, dayStart.UTC(), nightStart.UTC(), fallback)
		nightPts := collectWindowPoints(byHour, nightStart.UTC(), nightEnd.UTC(), fallback)
		allPts = append(allPts, dayPts...)
		allPts = append(allPts, nightPts...)

		data = append(data, aggregateDayNightPoint(dayStart, dayPts, true, lat, lon, units, lang, pirateIcons, version, omitSummary))
		data = append(data, aggregateDayNightPoint(nightStart, nightPts, false, lat, lon, units, lang, pirateIcons, version, omitSummary))
	}

	icon, summary := dominantBlockIconAndSummary(allPts, lang, true, pirateIcons, "week")
	if omitSummary {
		summary = ""
	}
	return DayNightBlock{
		Summary: summary,
		Icon:    icon,
		Data:    data,
	}
}

func collectWindowPoints(byHour map[int64]store.ForecastPoint, startUTC, endUTC time.Time, fallback store.ForecastPoint) []store.ForecastPoint {
	var out []store.ForecastPoint
	for cur := startUTC.UTC().Truncate(time.Hour); cur.Before(endUTC.UTC()); cur = cur.Add(time.Hour) {
		if pt, ok := byHour[cur.Unix()]; ok {
			out = append(out, pt)
		}
	}
	if len(out) == 0 {
		cp := fallback
		cp.Time = startUTC.UTC().Truncate(time.Hour)
		out = append(out, cp)
	}
	return out
}

func aggregateDailyPoint(
	dayLocal time.Time,
	calPts, daytimePts, overnightPts []store.ForecastPoint,
	lat, lon float64,
	units Units,
	lang string,
	pirateIcons bool,
	version int,
	omitSummary bool,
) DailyPoint {
	sr, ss, srOK := geo.SunriseSunset(dayLocal.Year(), dayLocal.Month(), dayLocal.Day(), lat, lon)
	var srUnix, ssUnix int64
	if srOK {
		srUnix = sr.UTC().Unix()
		ssUnix = ss.UTC().Unix()
	}
	noonUTC := time.Date(dayLocal.Year(), dayLocal.Month(), dayLocal.Day(), 12, 0, 0, 0, time.UTC)
	moon := round2(geo.MoonPhase(noonUTC))

	agg := aggregateMetrics(calPts, lat, lon)
	dayHighTemp, dayHighTime, dayHighApp, dayHighAppTime := maxTemps(daytimePts, lat, lon)
	nightLowTemp, nightLowTime, nightLowApp, nightLowAppTime := minTemps(overnightPts, lat, lon)

	summary := ""
	if !omitSummary {
		summary = dailySummary(agg.maxWMO, agg.avgCloud, agg.maxWind, agg.maxPrecipMM, agg.maxSnowCM, lang)
	}

	dp := DailyPoint{
		Time:                        dayLocal.UTC().Unix(),
		Summary:                     summary,
		Icon:                        iconForPoint(agg.maxWMO, agg.avgCloud, agg.maxWind, agg.maxPrecipMM, agg.maxSnowCM, true, pirateIcons),
		SunriseTime:                 srUnix,
		SunsetTime:                  ssUnix,
		MoonPhase:                   moon,
		PrecipIntensity:             units.PrecipIntensity(agg.avgPrecipMM),
		PrecipIntensityMax:          units.PrecipIntensity(agg.maxPrecipMM),
		PrecipIntensityMaxTime:      agg.maxPrecipTime,
		PrecipProbability:           round2(agg.maxPrecipProb),
		PrecipAccumulation:          units.PrecipAccumMM(agg.sumPrecipMM),
		PrecipType:                  agg.precipType,
		TemperatureHigh:             units.Temp(dayHighTemp),
		TemperatureHighTime:         dayHighTime,
		TemperatureLow:              units.Temp(nightLowTemp),
		TemperatureLowTime:          nightLowTime,
		ApparentTemperatureHigh:     units.Temp(dayHighApp),
		ApparentTemperatureHighTime: dayHighAppTime,
		ApparentTemperatureLow:      units.Temp(nightLowApp),
		ApparentTemperatureLowTime:  nightLowAppTime,
		DewPoint:                    units.Temp(agg.avgDewPtC),
		Humidity:                    round2(agg.avgHumFrac),
		Pressure:                    units.Pressure(agg.avgPressureHPa),
		WindSpeed:                   units.Wind(agg.avgWindMS),
		WindGust:                    units.Wind(agg.maxGustMS),
		WindGustTime:                agg.maxGustTime,
		WindBearing:                 round1(agg.windBearing),
		CloudCover:                  round2(agg.avgCloud),
		UVIndex:                     round2(agg.maxUV),
		UVIndexTime:                 agg.maxUVTime,
		Visibility:                  units.Visibility(agg.avgVisKm),
		Ozone:                       defaultOzoneDU,
		TemperatureMin:              units.Temp(agg.minTempC),
		TemperatureMinTime:          agg.minTempTime,
		TemperatureMax:              units.Temp(agg.maxTempC),
		TemperatureMaxTime:          agg.maxTempTime,
		ApparentTemperatureMin:      units.Temp(agg.minAppTempC),
		ApparentTemperatureMinTime:  agg.minAppTempTime,
		ApparentTemperatureMax:      units.Temp(agg.maxAppTempC),
		ApparentTemperatureMaxTime:  agg.maxAppTempTime,
	}

	if version >= 2 {
		dawn, dusk, ddOK := geo.DawnDusk(dayLocal.Year(), dayLocal.Month(), dayLocal.Day(), lat, lon)
		var dawnUnix, duskUnix int64
		if ddOK {
			dawnUnix = dawn.UTC().Unix()
			duskUnix = dusk.UTC().Unix()
		} else {
			dawnUnix = srUnix
			duskUnix = ssUnix
		}
		la := units.PrecipAccumMM(agg.sumRainMM)
		sa := units.SnowAccumCM(agg.sumSnowCM)
		ia := units.PrecipAccumMM(agg.sumIceMM)
		ri := units.PrecipIntensity(agg.avgRainMM)
		rim := units.PrecipIntensity(agg.maxRainMM)
		si := units.SnowIntensity(agg.avgSnowCM)
		sim := units.SnowIntensity(agg.maxSnowCM)
		ii := units.PrecipIntensity(agg.avgIceMM)
		iim := units.PrecipIntensity(agg.maxIceMM)
		fireMax := sentinelMissing
		aqi := sentinelMissingI

		dp.DawnTime = &dawnUnix
		dp.DuskTime = &duskUnix
		dp.LiquidAccumulation = &la
		dp.SnowAccumulation = &sa
		dp.IceAccumulation = &ia
		dp.RainIntensity = &ri
		dp.RainIntensityMax = &rim
		dp.SnowIntensity = &si
		dp.SnowIntensityMax = &sim
		dp.IceIntensity = &ii
		dp.IceIntensityMax = &iim
		dp.FireIndexMax = &fireMax
		dp.AirQualityIndex = &aqi
	}

	return dp
}

func aggregateDayNightPoint(
	periodStart time.Time,
	pts []store.ForecastPoint,
	isDay bool,
	lat, lon float64,
	units Units,
	lang string,
	pirateIcons bool,
	version int,
	omitSummary bool,
) DayNightPoint {
	agg := aggregateMetrics(pts, lat, lon)

	summary := ""
	if !omitSummary {
		summary = summaryForPoint(agg.maxWMO, agg.avgCloud, agg.maxWind, agg.maxPrecipMM, agg.maxSnowCM, lang)
	}

	repTemp := agg.maxTempC
	repAppTemp := agg.maxAppTempC
	if !isDay {
		repTemp = agg.minTempC
		repAppTemp = agg.minAppTempC
	}

	p := DayNightPoint{
		Time:                        periodStart.UTC().Unix(),
		Summary:                     summary,
		Icon:                        iconForPoint(agg.maxWMO, agg.avgCloud, agg.maxWind, agg.maxPrecipMM, agg.maxSnowCM, isDay, pirateIcons),
		PrecipIntensity:             units.PrecipIntensity(agg.avgPrecipMM),
		PrecipIntensityMax:          units.PrecipIntensity(agg.maxPrecipMM),
		PrecipIntensityMaxTime:      agg.maxPrecipTime,
		PrecipProbability:           round2(agg.maxPrecipProb),
		PrecipAccumulation:          units.PrecipAccumMM(agg.sumPrecipMM),
		PrecipType:                  agg.precipType,
		Temperature:                 units.Temp(repTemp),
		TemperatureHigh:             units.Temp(agg.maxTempC),
		TemperatureHighTime:         agg.maxTempTime,
		TemperatureLow:              units.Temp(agg.minTempC),
		TemperatureLowTime:          agg.minTempTime,
		ApparentTemperature:         units.Temp(repAppTemp),
		ApparentTemperatureHigh:     units.Temp(agg.maxAppTempC),
		ApparentTemperatureHighTime: agg.maxAppTempTime,
		ApparentTemperatureLow:      units.Temp(agg.minAppTempC),
		ApparentTemperatureLowTime:  agg.minAppTempTime,
		DewPoint:                    units.Temp(agg.avgDewPtC),
		Humidity:                    round2(agg.avgHumFrac),
		Pressure:                    units.Pressure(agg.avgPressureHPa),
		WindSpeed:                   units.Wind(agg.avgWindMS),
		WindGust:                    units.Wind(agg.maxGustMS),
		WindGustTime:                agg.maxGustTime,
		WindBearing:                 round1(agg.windBearing),
		CloudCover:                  round2(agg.avgCloud),
		UVIndex:                     round2(agg.maxUV),
		Visibility:                  units.Visibility(agg.avgVisKm),
		Ozone:                       defaultOzoneDU,
	}

	if version >= 2 {
		la := units.PrecipAccumMM(agg.sumRainMM)
		sa := units.SnowAccumCM(agg.sumSnowCM)
		ia := units.PrecipAccumMM(agg.sumIceMM)
		ri := units.PrecipIntensity(agg.avgRainMM)
		rim := units.PrecipIntensity(agg.maxRainMM)
		si := units.SnowIntensity(agg.avgSnowCM)
		sim := units.SnowIntensity(agg.maxSnowCM)
		ii := units.PrecipIntensity(agg.avgIceMM)
		iim := units.PrecipIntensity(agg.maxIceMM)

		p.LiquidAccumulation = &la
		p.SnowAccumulation = &sa
		p.IceAccumulation = &ia
		p.RainIntensity = &ri
		p.RainIntensityMax = &rim
		p.SnowIntensity = &si
		p.SnowIntensityMax = &sim
		p.IceIntensity = &ii
		p.IceIntensityMax = &iim
	}

	return p
}

type windowAggregate struct {
	minTempC, maxTempC       float64
	minTempTime, maxTempTime int64
	minAppTempC, maxAppTempC float64
	minAppTempTime           int64
	maxAppTempTime           int64
	avgDewPtC                float64
	avgHumFrac               float64
	avgPressureHPa           float64
	avgWindMS                float64
	maxWind                  float64
	maxGustMS                float64
	maxGustTime              int64
	windBearing              float64
	avgCloud                 float64
	maxUV                    float64
	maxUVTime                int64
	avgVisKm                 float64
	avgPrecipMM              float64
	maxPrecipMM              float64
	maxPrecipTime            int64
	sumPrecipMM              float64
	maxPrecipProb            float64
	sumRainMM                float64
	avgRainMM                float64
	maxRainMM                float64
	sumSnowCM                float64
	avgSnowCM                float64
	maxSnowCM                float64
	sumIceMM                 float64
	avgIceMM                 float64
	maxIceMM                 float64
	precipType               string
	maxWMO                   int
}

func aggregateMetrics(pts []store.ForecastPoint, lat, lon float64) windowAggregate {
	var a windowAggregate
	a.precipType = "none"
	if len(pts) == 0 {
		return a
	}

	var sumDew, sumHum, sumPress, sumWind, sumCloud, sumVis float64
	hasRain, hasSnow, hasSleet := false, false, false

	for i, pt := range pts {
		tempC, appTempC, dewPtC, humFrac, pressureHPa, windMS, gustMS, _, cloudFrac, precipMM, rainMM, snowCM, iceMM, precipProb, visKm, uv, _, pType, wmo := resolvePointMetrics(pt, lat, lon)
		ts := pt.Time.UTC().Unix()

		if i == 0 || tempC < a.minTempC {
			a.minTempC = tempC
			a.minTempTime = ts
		}
		if i == 0 || tempC > a.maxTempC {
			a.maxTempC = tempC
			a.maxTempTime = ts
		}
		if i == 0 || appTempC < a.minAppTempC {
			a.minAppTempC = appTempC
			a.minAppTempTime = ts
		}
		if i == 0 || appTempC > a.maxAppTempC {
			a.maxAppTempC = appTempC
			a.maxAppTempTime = ts
		}
		if i == 0 || gustMS > a.maxGustMS {
			a.maxGustMS = gustMS
			a.maxGustTime = ts
		}
		if windMS > a.maxWind {
			a.maxWind = windMS
		}
		if i == 0 || uv > a.maxUV {
			a.maxUV = uv
			a.maxUVTime = ts
		}
		if i == 0 || precipMM > a.maxPrecipMM {
			a.maxPrecipMM = precipMM
			a.maxPrecipTime = ts
		}
		if precipProb > a.maxPrecipProb {
			a.maxPrecipProb = precipProb
		}
		if rainMM > a.maxRainMM {
			a.maxRainMM = rainMM
		}
		if snowCM > a.maxSnowCM {
			a.maxSnowCM = snowCM
		}
		if iceMM > a.maxIceMM {
			a.maxIceMM = iceMM
		}
		if wmo > a.maxWMO {
			a.maxWMO = wmo
		}

		switch pType {
		case "sleet":
			hasSleet = true
		case "snow":
			hasSnow = true
		case "rain":
			hasRain = true
		}

		sumDew += dewPtC
		sumHum += humFrac
		sumPress += pressureHPa
		sumWind += windMS
		sumCloud += cloudFrac
		sumVis += visKm
		a.sumPrecipMM += precipMM
		a.sumRainMM += rainMM
		a.sumSnowCM += snowCM
		a.sumIceMM += iceMM
	}

	n := float64(len(pts))
	a.avgDewPtC = sumDew / n
	a.avgHumFrac = sumHum / n
	a.avgPressureHPa = sumPress / n
	a.avgWindMS = sumWind / n
	a.avgCloud = sumCloud / n
	a.avgVisKm = sumVis / n
	a.avgPrecipMM = a.sumPrecipMM / n
	a.avgRainMM = a.sumRainMM / n
	a.avgSnowCM = a.sumSnowCM / n
	a.avgIceMM = a.sumIceMM / n

	if d := weather.DominantWindDir(pts); d != nil {
		a.windBearing = *d
	}

	switch {
	case hasSleet || (hasRain && hasSnow):
		a.precipType = "sleet"
	case hasSnow:
		a.precipType = "snow"
	case hasRain:
		a.precipType = "rain"
	default:
		a.precipType = "none"
	}
	return a
}

func maxTemps(pts []store.ForecastPoint, lat, lon float64) (maxT float64, maxTTime int64, maxApp float64, maxAppTime int64) {
	for i, pt := range pts {
		t, app, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _ := resolvePointMetrics(pt, lat, lon)
		ts := pt.Time.UTC().Unix()
		if i == 0 || t > maxT {
			maxT = t
			maxTTime = ts
		}
		if i == 0 || app > maxApp {
			maxApp = app
			maxAppTime = ts
		}
	}
	return
}

func minTemps(pts []store.ForecastPoint, lat, lon float64) (minT float64, minTTime int64, minApp float64, minAppTime int64) {
	for i, pt := range pts {
		t, app, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _ := resolvePointMetrics(pt, lat, lon)
		ts := pt.Time.UTC().Unix()
		if i == 0 || t < minT {
			minT = t
			minTTime = ts
		}
		if i == 0 || app < minApp {
			minApp = app
			minAppTime = ts
		}
	}
	return
}

func (h *Handler) buildAlerts(ctx context.Context, refTime time.Time, nearestSynop, nearestMeteo *store.Station) []Alert {
	alerts := make([]Alert, 0)
	warnings, err := h.store.ListWarnings(ctx, "all")
	if err != nil || len(warnings) == 0 {
		return alerts
	}

	teryt := ""
	voiv := ""
	if nearestSynop != nil {
		teryt = strings.TrimSpace(nearestSynop.TERYT)
		voiv = strings.ToLower(strings.TrimSpace(nearestSynop.Voivodeship))
	}
	if voiv == "" && len(teryt) >= 2 {
		voiv = strings.ToLower(geo.VoivodeshipFromTERYT(teryt))
	}
	if voiv == "" && nearestMeteo != nil {
		voiv = strings.ToLower(strings.TrimSpace(nearestMeteo.Voivodeship))
	}

	for _, w := range warnings {
		// Skip expired warnings relative to refTime.
		if w.ValidTo != nil && refTime.After(*w.ValidTo) {
			continue
		}
		if w.Type == "meteo" {
			if teryt == "" || !weather.MatchesTERYT(w.TERYTs, teryt) {
				continue
			}
		} else if w.Type == "hydro" {
			if voiv == "" || !weather.MatchesVoivodeship(w.Areas, voiv) {
				continue
			}
		}

		startUnix := w.FetchedAt.UTC().Unix()
		if w.ValidFrom != nil {
			startUnix = w.ValidFrom.UTC().Unix()
		} else if w.PublishedAt != nil {
			startUnix = w.PublishedAt.UTC().Unix()
		}
		expiresUnix := int64(sentinelMissingI)
		if w.ValidTo != nil {
			expiresUnix = w.ValidTo.UTC().Unix()
		}

		regions := make([]string, 0)
		if w.Type == "meteo" {
			if voiv != "" {
				regions = append(regions, voiv)
			}
			regions = append(regions, w.TERYTs...)
		} else {
			for _, area := range w.Areas {
				if area.Description != "" {
					regions = append(regions, area.Description)
				} else if area.Voivodeship != "" {
					regions = append(regions, area.Voivodeship)
				}
			}
		}

		desc := strings.TrimSpace(w.Content)
		if c := strings.TrimSpace(w.Comment); c != "" {
			if desc != "" {
				desc += " " + c
			} else {
				desc = c
			}
		}
		if desc == "" {
			desc = w.Event
		}

		uri := "https://meteo.imgw.pl/"
		if w.Type == "hydro" {
			uri = "https://hydro.imgw.pl/"
		}

		alerts = append(alerts, Alert{
			Title:       w.Event,
			Regions:     regions,
			Severity:    mapWarningSeverity(w.Level),
			Time:        startUnix,
			Expires:     expiresUnix,
			Description: desc,
			URI:         uri,
		})
	}
	return alerts
}

func mapWarningSeverity(level string) string {
	switch strings.TrimSpace(level) {
	case "-1", "0":
		return "Minor"
	case "1":
		return "Moderate"
	case "2":
		return "Severe"
	case "3":
		return "Extreme"
	default:
		return "Unknown"
	}
}

func (h *Handler) buildFlags(
	ctx context.Context,
	nearestStation, nearestSynop, nearestMeteo *store.Station,
	nearestDistKm float64,
	fc *store.CachedForecast,
	units Units,
	version int,
	elapsedMS float64,
) Flags {
	sources := make([]string, 0, 3)
	sourceTimes := make(map[string]string)

	if nearestSynop != nil {
		sources = append(sources, "imgw-synop")
		if obs, err := h.store.LatestMeteoObservation(ctx, "synop", nearestSynop.ID); err == nil && obs != nil {
			sourceTimes["imgw-synop"] = obs.ObservedAt.UTC().Format("2006-01-02 15:04Z")
		} else {
			sourceTimes["imgw-synop"] = nearestSynop.UpdatedAt.UTC().Format("2006-01-02 15:04Z")
		}
	}
	if nearestMeteo != nil {
		sources = append(sources, "imgw-meteo")
		if obs, err := h.store.LatestMeteoObservation(ctx, "meteo", nearestMeteo.ID); err == nil && obs != nil {
			sourceTimes["imgw-meteo"] = obs.ObservedAt.UTC().Format("2006-01-02 15:04Z")
		} else {
			sourceTimes["imgw-meteo"] = nearestMeteo.UpdatedAt.UTC().Format("2006-01-02 15:04Z")
		}
	}
	if fc != nil {
		src := "imgw-forecast"
		if fc.Model != "" {
			src = "imgw-" + strings.ToLower(fc.Model)
		}
		sources = append(sources, src)
		sourceTimes[src] = fc.FetchedAt.UTC().Format("2006-01-02 15:04Z")
	}

	nearestDistOut := sentinelMissing
	if nearestDistKm >= 0 {
		nearestDistOut = units.Distance(nearestDistKm)
	}

	verStr := "V1.0 (imgw-proxy)"
	if version >= 2 {
		verStr = "V2.0 (imgw-proxy)"
	}

	flags := Flags{
		Sources:         sources,
		SourceTimes:     sourceTimes,
		NearestStation:  nearestDistOut,
		Units:           units.Code,
		Version:         verStr,
		Attribution:     weather.AttributionSourcePL,
		ProcessedNotice: weather.AttributionProcessedPL,
	}

	if version >= 2 {
		pt := round2(elapsedMS)
		flags.ProcessTime = &pt
		flags.IngestVersion = ingestVersionName
		flags.NearestCountry = "Poland"

		if nearestStation != nil {
			flags.NearestCity = nearestStation.Name
		} else if fc != nil && fc.Name != "" {
			flags.NearestCity = fc.Name
		}

		sub := ""
		if nearestSynop != nil {
			sub = nearestSynop.Voivodeship
			if sub == "" && nearestSynop.TERYT != "" {
				sub = geo.VoivodeshipFromTERYT(nearestSynop.TERYT)
			}
		}
		if sub == "" && nearestMeteo != nil {
			sub = nearestMeteo.Voivodeship
		}
		flags.NearestSubNational = sub
	}

	return flags
}

func cloudCoverFromWMO(code int) float64 {
	switch {
	case code == 0:
		return 0.0
	case code == 1:
		return 0.25
	case code == 2:
		return 0.55
	case code == 3:
		return 0.95
	case code >= 45:
		return 0.9
	default:
		return 0.2
	}
}

func estimatePrecipProb(precipMM float64, wmoCode int) float64 {
	if precipMM >= 2.0 {
		return 0.95
	}
	if precipMM >= 0.5 {
		return 0.80
	}
	if precipMM > 0 {
		return 0.60
	}
	if wmoCode >= 51 {
		return 0.45
	}
	if wmoCode == 3 {
		return 0.15
	}
	return 0.0
}

func estimateVisibilityKm(wmoCode int, precipMM, snowCM, humFrac float64) float64 {
	if wmoCode == 45 || wmoCode == 48 {
		return 0.5
	}
	if snowCM >= 1.5 || precipMM >= 7.5 || wmoCode >= 95 {
		return 4.0
	}
	if snowCM >= 0.3 || precipMM >= 2.0 {
		return 8.0
	}
	if precipMM > 0 {
		return 11.0
	}
	if humFrac >= 0.95 {
		return 6.0
	}
	return 16.0
}

func estimateUVAndSolar(t time.Time, lat, lon, cloudFrac float64) (uv float64, solarWM2 float64) {
	elevDeg := geo.SolarElevationDeg(t, lat, lon)
	if elevDeg <= 0 {
		return 0, 0
	}
	sinElev := math.Sin(elevDeg * math.Pi / 180.0)
	cloudAtten := 1.0 - 0.75*math.Pow(clamp01(cloudFrac), 3.4)
	clearSkySolar := 1050.0 * math.Pow(sinElev, 1.2)
	solarWM2 = math.Max(0, clearSkySolar*cloudAtten)
	uv = math.Max(0, 11.0*math.Pow(sinElev, 1.3)*cloudAtten)
	return uv, solarWM2
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func writePWError(w http.ResponseWriter, status int, field, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{field: msg})
}
