package chelaile

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const maxResponseBytes = 16 << 20

// GeoPoint is a WGS-84 coordinate.
type GeoPoint struct {
	Lat float64
	Lng float64
}

// Options configures a Chelaile client. Zero values use the defaults mirrored
// from the main branch; URLs, retry count and the HTTP client are injectable
// for offline tests.
type Options struct {
	BaseURL    string
	APIBaseURL string
	Timeout    time.Duration
	Retries    *int
	UserID     string
	CityID     string
	Geo        *GeoPoint
	HTTPClient *http.Client
}

// Client implements the real Chelaile protocol: wrapper stripping, AES
// decryption, city merging and the non-Shaoguan line-detail fallback.
type Client struct {
	baseURL    string
	apiBaseURL string
	userID     string
	cityID     string
	geo        GeoPoint
	httpClient *http.Client
	timeout    time.Duration
	retries    int
}

// NewClient validates endpoint configuration and creates a real-source client.
func NewClient(options Options) (*Client, error) {
	baseURL, err := normalizeBaseURL(options.BaseURL, DefaultBaseURL)
	if err != nil {
		return nil, fmt.Errorf("web base URL: %w", err)
	}
	apiBaseURL, err := normalizeBaseURL(options.APIBaseURL, DefaultAPIBaseURL)
	if err != nil {
		return nil, fmt.Errorf("goocity base URL: %w", err)
	}
	timeout := options.Timeout
	if timeout < 0 {
		return nil, errors.New("timeout must not be negative")
	}
	if timeout == 0 {
		timeout = DefaultTimeout
	}
	retries := DefaultRetries
	if options.Retries != nil {
		retries = *options.Retries
		if retries < 0 || retries > 5 {
			return nil, errors.New("retries must be between 0 and 5")
		}
	}
	userID := options.UserID
	if userID == "" {
		userID, err = randomUserID()
		if err != nil {
			return nil, fmt.Errorf("generate user id: %w", err)
		}
	}
	cityID := options.CityID
	if cityID == "" {
		cityID = DefaultCityID
	}
	geo := GeoPoint{Lat: DefaultLat, Lng: DefaultLng}
	if options.Geo != nil {
		geo = *options.Geo
	}
	if !validGeo(geo) {
		return nil, errors.New("coordinates are out of range")
	}
	baseClient := options.HTTPClient
	if baseClient == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.MaxConnsPerHost = 16
		transport.MaxIdleConns = 32
		baseClient = &http.Client{Transport: transport}
	}
	httpClient := *baseClient
	// Redirects could leak the request's coordinates and device id to another
	// origin, so a 3xx is treated as a failed attempt.
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{
		baseURL: baseURL, apiBaseURL: apiBaseURL, userID: userID, cityID: cityID,
		geo: geo, httpClient: &httpClient, timeout: timeout, retries: retries,
	}, nil
}

func normalizeBaseURL(raw, fallback string) (string, error) {
	if raw == "" {
		raw = fallback
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.Hostname() == "" || u.User != nil || u.RawPath != "" ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return "", errors.New("base URL must be an origin without path, query, fragment or credentials")
	}
	if u.Scheme != "https" {
		host := u.Hostname()
		if u.Scheme != "http" || (host != "localhost" && !isLoopback(host)) {
			return "", errors.New("base URL must use HTTPS (loopback HTTP is allowed for local tests)")
		}
	}
	return u.Scheme + "://" + u.Host, nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func randomUserID() (string, error) {
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyz"
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	for i := range raw {
		raw[i] = alphabet[int(raw[i])%len(alphabet)]
	}
	return "browser_" + string(raw), nil
}

func validGeo(geo GeoPoint) bool {
	return !math.IsNaN(geo.Lat) && !math.IsNaN(geo.Lng) &&
		math.Abs(geo.Lat) <= 90 && math.Abs(geo.Lng) <= 180
}

func formatNumber(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

func addParams(query url.Values, params []string) {
	for i := 0; i+1 < len(params); i += 2 {
		query.Set(params[i], params[i+1])
	}
}

func (c *Client) cityOrDefault(cityID string) string {
	if cityID == "" {
		return c.cityID
	}
	return cityID
}

// DefaultGeo returns the configured fallback coordinate.
func (c *Client) DefaultGeo() GeoPoint { return c.geo }

// UserID returns the client/device identifier sent with H5 requests.
func (c *Client) UserID() string { return c.userID }

func (c *Client) getText(ctx context.Context, rawURL, referer, path string) (string, error) {
	var lastErr error
	for attempt := 0; attempt <= c.retries; attempt++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		attemptCtx, cancel := context.WithTimeout(ctx, c.timeout)
		req, err := http.NewRequestWithContext(attemptCtx, http.MethodGet, rawURL, nil)
		if err != nil {
			cancel()
			return "", fmt.Errorf("%s: invalid request", path)
		}
		req.Header.Set("User-Agent", requestUserAgent)
		req.Header.Set("Accept", "application/json, text/plain, */*")
		req.Header.Set("Referer", referer)
		response, err := c.httpClient.Do(req)
		if err != nil {
			cancel()
			if ctxErr := ctx.Err(); ctxErr != nil {
				return "", ctxErr
			}
			lastErr = fmt.Errorf("%s: request failed", path)
		} else {
			body, readErr := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
			response.Body.Close()
			cancel()
			switch {
			case ctx.Err() != nil:
				return "", ctx.Err()
			case readErr != nil:
				lastErr = fmt.Errorf("%s: read failed", path)
			case len(body) > maxResponseBytes:
				lastErr = fmt.Errorf("%s: response too large", path)
			case response.StatusCode < 200 || response.StatusCode >= 300:
				lastErr = fmt.Errorf("%s: HTTP %d", path, response.StatusCode)
			default:
				return string(body), nil
			}
		}
		if attempt == c.retries {
			break
		}
		timer := time.NewTimer(time.Duration(400*(attempt+1)) * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", ctx.Err()
		case <-timer.C:
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("%s: request failed", path)
	}
	return "", lastErr
}

func (c *Client) getDirect(ctx context.Context, path string, query url.Values, useAPIBase bool) (json.RawMessage, error) {
	base := c.baseURL
	if useAPIBase {
		base = c.apiBaseURL
	}
	text, err := c.getText(ctx, base+path+"?"+query.Encode(), base+"/", path)
	if err != nil {
		return nil, err
	}
	return getDirectJSON(text, path)
}

func (c *Client) h5Query(extra map[string]string, geo GeoPoint) url.Values {
	query := url.Values{}
	addParams(query, h5Params[:])
	query.Set("userId", c.userID)
	query.Set("h5Id", c.userID)
	query.Set("cityId", c.cityID)
	query.Set("geo_lat", formatNumber(geo.Lat))
	query.Set("geo_lng", formatNumber(geo.Lng))
	query.Set("lat", formatNumber(geo.Lat))
	query.Set("lng", formatNumber(geo.Lng))
	query.Set("gpstype", "wgs")
	for key, value := range extra {
		if value != "" {
			query.Set(key, value)
		}
	}
	return query
}

func (c *Client) call(ctx context.Context, path string, extra map[string]string, geo GeoPoint, crypto bool) (json.RawMessage, error) {
	params := make(map[string]string, len(extra)+1)
	for key, value := range extra {
		if value != "" {
			params[key] = value
		}
	}
	if crypto {
		params["cryptoSign"] = cryptoSign(params)
	}
	query := c.h5Query(params, geo)
	text, err := c.getText(ctx, c.baseURL+path+"?"+query.Encode(), c.baseURL+"/", path)
	if err != nil {
		return nil, err
	}
	return decodeJSONR(text, path)
}

type citiesResult struct {
	cities []City
	err    error
}

// ListCities merges the goocity and legacy city lists. A single failing source
// degrades to the other list; both failing returns an error.
func (c *Client) ListCities(ctx context.Context) ([]City, error) {
	gooChan := make(chan citiesResult, 1)
	legacyChan := make(chan citiesResult, 1)
	go func() {
		cities, err := c.listGoocityCities(ctx)
		gooChan <- citiesResult{cities, err}
	}()
	go func() {
		cities, err := c.listLegacyCities(ctx)
		legacyChan <- citiesResult{cities, err}
	}()
	goo := <-gooChan
	legacy := <-legacyChan
	if goo.err != nil && legacy.err != nil {
		return nil, fmt.Errorf("list cities: %w", goo.err)
	}
	return mergeCityLists(goo.cities, legacy.cities), nil
}

func (c *Client) listLegacyCities(ctx context.Context) ([]City, error) {
	query := url.Values{}
	query.Set("type", "all")
	addParams(query, cityParams[:])
	raw, err := c.getDirect(ctx, "/cdatasource/citylist", query, false)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Data *struct {
			AllRealtimeCity []map[string]any `json:"allRealtimeCity"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("/cdatasource/citylist: invalid response")
	}
	cities := make([]City, 0)
	if payload.Data != nil {
		for _, entry := range payload.Data.AllRealtimeCity {
			cities = append(cities, cityFromLegacy(entry))
		}
	}
	return cities, nil
}

func (c *Client) listGoocityCities(ctx context.Context) ([]City, error) {
	query := url.Values{}
	addParams(query, goocityCityParams[:])
	raw, err := c.getDirect(ctx, "/goocity/city/moreCities", query, true)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Jsonr *struct {
			Status *string `json:"status"`
			Data   *struct {
				Cities []map[string]any `json:"cities"`
			} `json:"data"`
		} `json:"jsonr"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("/goocity/city/moreCities: invalid response")
	}
	if payload.Jsonr != nil && payload.Jsonr.Status != nil && *payload.Jsonr.Status != "" && *payload.Jsonr.Status != "00" {
		return nil, fmt.Errorf("/goocity/city/moreCities: upstream returned a non-00 status")
	}
	cities := make([]City, 0)
	if payload.Jsonr != nil && payload.Jsonr.Data != nil {
		for _, entry := range payload.Jsonr.Data.Cities {
			cities = append(cities, cityFromGoocity(entry))
		}
	}
	return cities, nil
}

// LocateCity asks the legacy citylist endpoint for the city name at a point.
func (c *Client) LocateCity(ctx context.Context, geo GeoPoint) (string, bool, error) {
	query := url.Values{}
	query.Set("type", "gpsRealtimeCity")
	query.Set("lat", formatNumber(geo.Lat))
	query.Set("lng", formatNumber(geo.Lng))
	query.Set("gpstype", "wgs")
	addParams(query, cityParams[:])
	raw, err := c.getDirect(ctx, "/cdatasource/citylist", query, false)
	if err != nil {
		return "", false, err
	}
	var payload struct {
		Data *struct {
			GPSRealtimeCity *struct {
				CityName string `json:"cityName"`
			} `json:"gpsRealtimeCity"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", false, fmt.Errorf("/cdatasource/citylist: invalid response")
	}
	if payload.Data == nil || payload.Data.GPSRealtimeCity == nil || payload.Data.GPSRealtimeCity.CityName == "" {
		return "", false, nil
	}
	return payload.Data.GPSRealtimeCity.CityName, true, nil
}

// ListCityLines returns the city's complete line list. Entries are kept as
// maps so fields not known to this server pass through unchanged.
func (c *Client) ListCityLines(ctx context.Context, cityID string) ([]map[string]any, error) {
	cityID = c.cityOrDefault(cityID)
	raw, err := c.call(ctx, "/api/bus/cityLineList", map[string]string{"cityId": cityID}, c.geo, false)
	if err != nil {
		return nil, err
	}
	var payload struct {
		AllLines *struct {
			All []map[string]any `json:"all"`
		} `json:"allLines"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("/api/bus/cityLineList: invalid response")
	}
	if payload.AllLines == nil || payload.AllLines.All == nil {
		return []map[string]any{}, nil
	}
	return payload.AllLines.All, nil
}

// GetLineRoute returns the line's ordered stations and track points.
func (c *Client) GetLineRoute(ctx context.Context, lineID, cityID string) (json.RawMessage, error) {
	cityID = c.cityOrDefault(cityID)
	return c.call(ctx, "/api/bus/line!lineRoute.action", map[string]string{
		"lineId": lineID, "cityId": cityID,
	}, c.geo, false)
}

// GetNearbyLines returns lines near the request coordinate.
func (c *Client) GetNearbyLines(ctx context.Context, geo GeoPoint, cityID string) (json.RawMessage, error) {
	cityID = c.cityOrDefault(cityID)
	return c.call(ctx, "/api/bus/stop!encryptedNearlines.action", map[string]string{
		"cityState": "2", "cityId": cityID,
		"lat": formatNumber(geo.Lat), "lng": formatNumber(geo.Lng),
	}, c.geo, false)
}

// GetNearbyStations returns physical stations near the request coordinate.
func (c *Client) GetNearbyStations(ctx context.Context, geo GeoPoint, cityID string) (json.RawMessage, error) {
	cityID = c.cityOrDefault(cityID)
	return c.call(ctx, "/api/bus/stop!encryptedNearPhysicalStns.action", map[string]string{
		"cityState": "2", "cityId": cityID,
		"lat": formatNumber(geo.Lat), "lng": formatNumber(geo.Lng),
	}, c.geo, false)
}

// GetStationDetail returns all lines and predictions for one physical station.
func (c *Client) GetStationDetail(ctx context.Context, physicalStID, stnName, cityID string) (json.RawMessage, error) {
	cityID = c.cityOrDefault(cityID)
	return c.call(ctx, "/api/bus/stop!encryptedPhyStnDetail.action", map[string]string{
		"physicalStId": physicalStID, "stnName": stnName, "cityId": cityID,
	}, c.geo, false)
}

// LineDetailInput carries the business parameters needed for encrypted line
// detail. Geo, when set, is used for the request's coordinate fields.
type LineDetailInput struct {
	LineID          string
	LineName        string
	Direction       string
	StationName     string
	NextStationName string
	LineNo          string
	TargetOrder     string
	CityID          string
	Geo             *GeoPoint
}

// GetLineDetail fetches the encrypted H5 detail. For non-Shaoguan cities whose
// H5 response has no vehicles, it best-effort enriches the payload from the
// plaintext timeTable endpoint, matching the real adapter on main.
func (c *Client) GetLineDetail(ctx context.Context, input LineDetailInput) (map[string]any, error) {
	cityID := c.cityOrDefault(input.CityID)
	direction := input.Direction
	if direction == "" {
		direction = "0"
	}
	targetOrder := input.TargetOrder
	if targetOrder == "" {
		targetOrder = "0"
	}
	geo := c.geo
	if input.Geo != nil {
		geo = *input.Geo
	}
	path := "/api/bus/line!encryptedLineDetail.action"
	raw, err := c.call(ctx, path, map[string]string{
		"lineId": input.LineID, "lineName": input.LineName, "direction": direction,
		"stationName": input.StationName, "nextStationName": input.NextStationName,
		"lineNo": input.LineNo, "targetOrder": targetOrder, "cityId": cityID,
		"lat": formatNumber(geo.Lat), "lng": formatNumber(geo.Lng),
	}, geo, true)
	if err != nil {
		return nil, err
	}
	var detail map[string]any
	if err := json.Unmarshal(raw, &detail); err != nil || detail == nil {
		return nil, fmt.Errorf("%s: invalid response", path)
	}
	if cityID == DefaultCityID || hasBuses(detail["buses"]) {
		return detail, nil
	}
	dynRaw, err := c.GetLineTimeTable(ctx, LineTimeTableInput{
		LineID: input.LineID, LineName: input.LineName, Direction: direction,
		TargetOrder: targetOrder, CityID: cityID, Geo: &geo,
	})
	if err == nil {
		var dyn map[string]any
		if json.Unmarshal(dynRaw, &dyn) == nil && dyn != nil {
			mergeLineDetail(detail, dyn)
		}
	}
	return detail, nil
}

func hasBuses(value any) bool {
	switch v := value.(type) {
	case []any:
		return len(v) > 0
	case string:
		return len(v) > 0
	default:
		return false
	}
}

func numberValue(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case json.Number:
		n, err := v.Float64()
		return n, err == nil
	default:
		return 0, false
	}
}

func clearNoVehicles(detail map[string]any, key string) {
	if value, ok := detail[key].(string); ok && strings.Contains(value, "暂无车辆") {
		detail[key] = ""
	}
}

func mergeLineDetail(detail, dyn map[string]any) {
	if buses, ok := dyn["buses"].([]any); ok && len(buses) > 0 {
		detail["buses"] = buses
		detail["realData"] = true
		if order, ok := numberValue(detail["targetOrder"]); !ok || order <= 0 {
			if dynOrder, ok := numberValue(dyn["targetOrder"]); ok && dynOrder > 0 {
				detail["targetOrder"] = dyn["targetOrder"]
			}
		}
		clearNoVehicles(detail, "predictionText")
		clearNoVehicles(detail, "depDesc")
	}
	line, ok := detail["line"].(map[string]any)
	if !ok {
		return
	}
	dynLine, ok := dyn["line"].(map[string]any)
	if !ok {
		return
	}
	if state, ok := numberValue(dynLine["state"]); ok {
		line["state"] = state
	}
	dynDesc, _ := dynLine["desc"].(string)
	if dynDesc == "" {
		return
	}
	currentDesc, _ := line["desc"].(string)
	if currentDesc == "" || strings.Contains(currentDesc, "暂无车辆") {
		line["desc"] = dynDesc
	}
	depDesc, _ := detail["depDesc"].(string)
	if depDesc == "" {
		detail["depDesc"] = dynDesc
	}
}

// LineTimeTableInput carries the parameters for the plaintext App endpoint.
type LineTimeTableInput struct {
	LineID      string
	LineName    string
	Direction   string
	TargetOrder string
	CityID      string
	Geo         *GeoPoint
}

// GetLineTimeTable fetches the plaintext real-time vehicle list.
func (c *Client) GetLineTimeTable(ctx context.Context, input LineTimeTableInput) (json.RawMessage, error) {
	cityID := c.cityOrDefault(input.CityID)
	direction := input.Direction
	if direction == "" {
		direction = "0"
	}
	targetOrder := input.TargetOrder
	if targetOrder == "" {
		targetOrder = "0"
	}
	geo := c.geo
	if input.Geo != nil {
		geo = *input.Geo
	}
	query := url.Values{}
	addParams(query, appParams[:])
	query.Set("userId", c.userID)
	query.Set("h5Id", c.userID)
	query.Set("cityId", cityID)
	query.Set("geo_lat", formatNumber(geo.Lat))
	query.Set("geo_lng", formatNumber(geo.Lng))
	query.Set("lat", formatNumber(geo.Lat))
	query.Set("lng", formatNumber(geo.Lng))
	query.Set("gpstype", "wgs")
	query.Set("lineId", input.LineID)
	query.Set("lineName", input.LineName)
	query.Set("direction", direction)
	query.Set("targetOrder", targetOrder)
	path := "/api/bus/line!timeTable.action"
	text, err := c.getText(ctx, c.baseURL+path+"?"+query.Encode(), c.baseURL+"/", path)
	if err != nil {
		return nil, err
	}
	return decodeJSONR(text, path)
}
