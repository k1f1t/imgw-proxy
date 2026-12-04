package pirateweather

// ForecastResponse is the top-level Pirate Weather / Dark Sky compatible API response.
type ForecastResponse struct {
	Latitude  float64        `json:"latitude"`
	Longitude float64        `json:"longitude"`
	Timezone  string         `json:"timezone"`
	Offset    float64        `json:"offset"`
	Elevation float64        `json:"elevation"`
	Currently *DataPoint     `json:"currently,omitempty"`
	Minutely  *MinutelyBlock `json:"minutely,omitempty"`
	Hourly    *HourlyBlock   `json:"hourly,omitempty"`
	Daily     *DailyBlock    `json:"daily,omitempty"`
	DayNight  *DayNightBlock `json:"day_night,omitempty"`
	Alerts    *[]Alert       `json:"alerts,omitempty"`
	Flags     *Flags         `json:"flags,omitempty"`
}

// DataPoint represents a `currently` or `hourly.data[i]` observation/forecast point.
type DataPoint struct {
	Time                 int64    `json:"time"`
	Summary              string   `json:"summary,omitempty"`
	Icon                 string   `json:"icon"`
	NearestStormDistance *float64 `json:"nearestStormDistance,omitempty"`
	NearestStormBearing  *float64 `json:"nearestStormBearing,omitempty"`
	PrecipIntensity      float64  `json:"precipIntensity"`
	PrecipIntensityError *float64 `json:"precipIntensityError,omitempty"`
	PrecipProbability    float64  `json:"precipProbability"`
	PrecipType           string   `json:"precipType"`
	PrecipAccumulation   *float64 `json:"precipAccumulation,omitempty"`
	Temperature          float64  `json:"temperature"`
	ApparentTemperature  float64  `json:"apparentTemperature"`
	DewPoint             float64  `json:"dewPoint"`
	Humidity             float64  `json:"humidity"`
	Pressure             float64  `json:"pressure"`
	StationPressure      *float64 `json:"stationPressure,omitempty"`
	WindSpeed            float64  `json:"windSpeed"`
	WindGust             float64  `json:"windGust"`
	WindBearing          float64  `json:"windBearing"`
	CloudCover           float64  `json:"cloudCover"`
	UVIndex              float64  `json:"uvIndex"`
	Visibility           float64  `json:"visibility"`
	Ozone                float64  `json:"ozone"`

	// Pirate Weather v2 fields
	RainIntensity        *float64 `json:"rainIntensity,omitempty"`
	SnowIntensity        *float64 `json:"snowIntensity,omitempty"`
	IceIntensity         *float64 `json:"iceIntensity,omitempty"`
	LiquidAccumulation   *float64 `json:"liquidAccumulation,omitempty"`
	SnowAccumulation     *float64 `json:"snowAccumulation,omitempty"`
	IceAccumulation      *float64 `json:"iceAccumulation,omitempty"`
	CurrentDayLiquid     *float64 `json:"currentDayLiquid,omitempty"`
	CurrentDaySnow       *float64 `json:"currentDaySnow,omitempty"`
	CurrentDayIce        *float64 `json:"currentDayIce,omitempty"`
	Smoke                *float64 `json:"smoke,omitempty"`
	FireIndex            *float64 `json:"fireIndex,omitempty"`
	Solar                *float64 `json:"solar,omitempty"`
	CAPE                 *float64 `json:"cape,omitempty"`
	LiftedIndex          *float64 `json:"liftedIndex,omitempty"`
	KIndex               *float64 `json:"kIndex,omitempty"`
	VerticalVelocity     *float64 `json:"verticalVelocity,omitempty"`
	ConvectiveInhibition *float64 `json:"convectiveInhibition,omitempty"`
	AirQualityIndex      *int     `json:"airQualityIndex,omitempty"`
}

// MinutelyBlock holds minute-by-minute precipitation data for the next hour.
type MinutelyBlock struct {
	Summary string          `json:"summary,omitempty"`
	Icon    string          `json:"icon"`
	Data    []MinutelyPoint `json:"data"`
}

// MinutelyPoint represents one minute in the `minutely.data` array.
type MinutelyPoint struct {
	Time                 int64    `json:"time"`
	PrecipIntensity      float64  `json:"precipIntensity"`
	PrecipProbability    float64  `json:"precipProbability"`
	PrecipIntensityError float64  `json:"precipIntensityError"`
	PrecipType           string   `json:"precipType"`
	RainIntensity        *float64 `json:"rainIntensity,omitempty"`
	SnowIntensity        *float64 `json:"snowIntensity,omitempty"`
	IceIntensity         *float64 `json:"iceIntensity,omitempty"`
}

// HourlyBlock holds hourly forecast points.
type HourlyBlock struct {
	Summary string      `json:"summary,omitempty"`
	Icon    string      `json:"icon"`
	Data    []DataPoint `json:"data"`
}

// DailyBlock holds daily forecast summaries.
type DailyBlock struct {
	Summary string       `json:"summary,omitempty"`
	Icon    string       `json:"icon"`
	Data    []DailyPoint `json:"data"`
}

// DailyPoint represents one calendar day in `daily.data`.
type DailyPoint struct {
	Time                        int64   `json:"time"`
	Summary                     string  `json:"summary,omitempty"`
	Icon                        string  `json:"icon"`
	SunriseTime                 int64   `json:"sunriseTime"`
	SunsetTime                  int64   `json:"sunsetTime"`
	MoonPhase                   float64 `json:"moonPhase"`
	PrecipIntensity             float64 `json:"precipIntensity"`
	PrecipIntensityMax          float64 `json:"precipIntensityMax"`
	PrecipIntensityMaxTime      int64   `json:"precipIntensityMaxTime"`
	PrecipProbability           float64 `json:"precipProbability"`
	PrecipAccumulation          float64 `json:"precipAccumulation"`
	PrecipType                  string  `json:"precipType"`
	TemperatureHigh             float64 `json:"temperatureHigh"`
	TemperatureHighTime         int64   `json:"temperatureHighTime"`
	TemperatureLow              float64 `json:"temperatureLow"`
	TemperatureLowTime          int64   `json:"temperatureLowTime"`
	ApparentTemperatureHigh     float64 `json:"apparentTemperatureHigh"`
	ApparentTemperatureHighTime int64   `json:"apparentTemperatureHighTime"`
	ApparentTemperatureLow      float64 `json:"apparentTemperatureLow"`
	ApparentTemperatureLowTime  int64   `json:"apparentTemperatureLowTime"`
	DewPoint                    float64 `json:"dewPoint"`
	Humidity                    float64 `json:"humidity"`
	Pressure                    float64 `json:"pressure"`
	WindSpeed                   float64 `json:"windSpeed"`
	WindGust                    float64 `json:"windGust"`
	WindGustTime                int64   `json:"windGustTime"`
	WindBearing                 float64 `json:"windBearing"`
	CloudCover                  float64 `json:"cloudCover"`
	UVIndex                     float64 `json:"uvIndex"`
	UVIndexTime                 int64   `json:"uvIndexTime"`
	Visibility                  float64 `json:"visibility"`
	Ozone                       float64 `json:"ozone"`
	TemperatureMin              float64 `json:"temperatureMin"`
	TemperatureMinTime          int64   `json:"temperatureMinTime"`
	TemperatureMax              float64 `json:"temperatureMax"`
	TemperatureMaxTime          int64   `json:"temperatureMaxTime"`
	ApparentTemperatureMin      float64 `json:"apparentTemperatureMin"`
	ApparentTemperatureMinTime  int64   `json:"apparentTemperatureMinTime"`
	ApparentTemperatureMax      float64 `json:"apparentTemperatureMax"`
	ApparentTemperatureMaxTime  int64   `json:"apparentTemperatureMaxTime"`

	// Pirate Weather v2 fields
	DawnTime           *int64   `json:"dawnTime,omitempty"`
	DuskTime           *int64   `json:"duskTime,omitempty"`
	LiquidAccumulation *float64 `json:"liquidAccumulation,omitempty"`
	SnowAccumulation   *float64 `json:"snowAccumulation,omitempty"`
	IceAccumulation    *float64 `json:"iceAccumulation,omitempty"`
	RainIntensity      *float64 `json:"rainIntensity,omitempty"`
	RainIntensityMax   *float64 `json:"rainIntensityMax,omitempty"`
	SnowIntensity      *float64 `json:"snowIntensity,omitempty"`
	SnowIntensityMax   *float64 `json:"snowIntensityMax,omitempty"`
	IceIntensity       *float64 `json:"iceIntensity,omitempty"`
	IceIntensityMax    *float64 `json:"iceIntensityMax,omitempty"`
	FireIndexMax       *float64 `json:"fireIndexMax,omitempty"`
	AirQualityIndex    *int     `json:"airQualityIndex,omitempty"`
}

// DayNightBlock holds alternating 12-hour day (06:00-18:00) and night (18:00-06:00) summaries.
type DayNightBlock struct {
	Summary string          `json:"summary,omitempty"`
	Icon    string          `json:"icon"`
	Data    []DayNightPoint `json:"data"`
}

// DayNightPoint represents a single 12-hour day or night forecast window.
type DayNightPoint struct {
	Time                        int64    `json:"time"`
	Summary                     string   `json:"summary,omitempty"`
	Icon                        string   `json:"icon"`
	PrecipIntensity             float64  `json:"precipIntensity"`
	PrecipIntensityMax          float64  `json:"precipIntensityMax"`
	PrecipIntensityMaxTime      int64    `json:"precipIntensityMaxTime"`
	PrecipProbability           float64  `json:"precipProbability"`
	PrecipAccumulation          float64  `json:"precipAccumulation"`
	PrecipType                  string   `json:"precipType"`
	Temperature                 float64  `json:"temperature"`
	TemperatureHigh             float64  `json:"temperatureHigh"`
	TemperatureHighTime         int64    `json:"temperatureHighTime"`
	TemperatureLow              float64  `json:"temperatureLow"`
	TemperatureLowTime          int64    `json:"temperatureLowTime"`
	ApparentTemperature         float64  `json:"apparentTemperature"`
	ApparentTemperatureHigh     float64  `json:"apparentTemperatureHigh"`
	ApparentTemperatureHighTime int64    `json:"apparentTemperatureHighTime"`
	ApparentTemperatureLow      float64  `json:"apparentTemperatureLow"`
	ApparentTemperatureLowTime  int64    `json:"apparentTemperatureLowTime"`
	DewPoint                    float64  `json:"dewPoint"`
	Humidity                    float64  `json:"humidity"`
	Pressure                    float64  `json:"pressure"`
	WindSpeed                   float64  `json:"windSpeed"`
	WindGust                    float64  `json:"windGust"`
	WindGustTime                int64    `json:"windGustTime"`
	WindBearing                 float64  `json:"windBearing"`
	CloudCover                  float64  `json:"cloudCover"`
	UVIndex                     float64  `json:"uvIndex"`
	Visibility                  float64  `json:"visibility"`
	Ozone                       float64  `json:"ozone"`

	// Pirate Weather v2 fields
	LiquidAccumulation *float64 `json:"liquidAccumulation,omitempty"`
	SnowAccumulation   *float64 `json:"snowAccumulation,omitempty"`
	IceAccumulation    *float64 `json:"iceAccumulation,omitempty"`
	RainIntensity      *float64 `json:"rainIntensity,omitempty"`
	RainIntensityMax   *float64 `json:"rainIntensityMax,omitempty"`
	SnowIntensity      *float64 `json:"snowIntensity,omitempty"`
	SnowIntensityMax   *float64 `json:"snowIntensityMax,omitempty"`
	IceIntensity       *float64 `json:"iceIntensity,omitempty"`
	IceIntensityMax    *float64 `json:"iceIntensityMax,omitempty"`
}

// Alert represents a Pirate Weather / Dark Sky weather alert mapped from IMGW warnings.
type Alert struct {
	Title       string   `json:"title"`
	Regions     []string `json:"regions"`
	Severity    string   `json:"severity"`
	Time        int64    `json:"time"`
	Expires     int64    `json:"expires"`
	Description string   `json:"description"`
	URI         string   `json:"uri"`
}

// Flags contains metadata, source attribution, and Pirate Weather v2 diagnostic fields.
type Flags struct {
	Sources         []string          `json:"sources"`
	SourceTimes     map[string]string `json:"sourceTimes"`
	NearestStation  float64           `json:"nearest-station"`
	Units           string            `json:"units"`
	Version         string            `json:"version"`
	Attribution     string            `json:"attribution"`
	ProcessedNotice string            `json:"processed_notice"`

	// Pirate Weather v2 fields
	ProcessTime        *float64 `json:"processTime,omitempty"`
	IngestVersion      string   `json:"ingestVersion,omitempty"`
	NearestCity        string   `json:"nearestCity,omitempty"`
	NearestCountry     string   `json:"nearestCountry,omitempty"`
	NearestSubNational string   `json:"nearestSubNational,omitempty"`
}
