package transit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/holll/chelaile-open/internal/chelaile"
)

const (
	citiesTTL    = 6 * time.Hour
	cityLinesTTL = 30 * time.Minute
	routeTTL     = 30 * time.Minute
	nearTTL      = 15 * time.Second
	stationTTL   = 15 * time.Second
	detailTTL    = 15 * time.Second
)

// ChelaileOptions controls the real-source cache. Tests can inject a clock and
// a small cache.
type ChelaileOptions struct {
	CacheSize int
	Now       func() time.Time
}

// Chelaile is the real transit source backed by the protocol client on main.
type Chelaile struct {
	client *chelaile.Client
	cache  *ttlCache
}

var _ Source = (*Chelaile)(nil)

// NewChelaile wraps a protocol client in the transit source interface.
func NewChelaile(client *chelaile.Client, options ChelaileOptions) *Chelaile {
	maxEntries := options.CacheSize
	if maxEntries <= 0 {
		maxEntries = 800
	}
	return &Chelaile{client: client, cache: newTTLCache(maxEntries, options.Now)}
}

type locateResult struct {
	Name *string        `json:"name"`
	City *chelaile.City `json:"city"`
}

func upstreamError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return fmt.Errorf("%w: %v", ErrUnavailable, err)
}

func defaultCityID(cityID string) string {
	if cityID == "" {
		return chelaile.DefaultCityID
	}
	return cityID
}

func parseCoordinates(query url.Values) (float64, float64, error) {
	if query.Has("lat") != query.Has("lng") {
		return 0, 0, errors.New("coordinates must be paired")
	}
	lat, err := strconv.ParseFloat(query.Get("lat"), 64)
	if err != nil {
		return 0, 0, errors.New("invalid latitude")
	}
	lng, err := strconv.ParseFloat(query.Get("lng"), 64)
	if err != nil {
		return 0, 0, errors.New("invalid longitude")
	}
	return lat, lng, nil
}

func findCityByName(cities []chelaile.City, name string) *chelaile.City {
	trimmed := strings.TrimSpace(name)
	for i := range cities {
		if cities[i].CityName == trimmed {
			return &cities[i]
		}
	}
	for i := range cities {
		if strings.Contains(cities[i].CityName, trimmed) {
			return &cities[i]
		}
	}
	return nil
}

func (s *Chelaile) cities(ctx context.Context) ([]chelaile.City, error) {
	value, err := s.cache.wrap(ctx, "cities", citiesTTL, func(ctx context.Context) (any, error) {
		cities, err := s.client.ListCities(ctx)
		if err != nil {
			return nil, upstreamError(err)
		}
		return cities, nil
	}, time.Time{})
	if err != nil {
		return nil, err
	}
	cities, ok := value.([]chelaile.City)
	if !ok {
		return nil, fmt.Errorf("%w: unexpected cities payload", ErrUnavailable)
	}
	return cities, nil
}

func (s *Chelaile) locate(ctx context.Context, query url.Values) (any, error) {
	lat, lng, err := parseCoordinates(query)
	if err != nil {
		return nil, err
	}
	geo := chelaile.GeoPoint{Lat: lat, Lng: lng}
	key := "locate:" + strconv.FormatFloat(lat, 'f', 3, 64) + "," + strconv.FormatFloat(lng, 'f', 3, 64)
	return s.cache.wrap(ctx, key, citiesTTL, func(ctx context.Context) (any, error) {
		name, ok, err := s.client.LocateCity(ctx, geo)
		if err != nil {
			return nil, upstreamError(err)
		}
		if !ok || name == "" {
			return locateResult{}, nil
		}
		cities, err := s.cities(ctx)
		if err != nil {
			return nil, err
		}
		city := findCityByName(cities, name)
		return locateResult{Name: &name, City: city}, nil
	}, time.Time{})
}

func (s *Chelaile) lines(ctx context.Context, query url.Values) (any, error) {
	cityID := defaultCityID(query.Get("cityId"))
	keyword := query.Get("q")
	limit := 40
	if raw := query.Get("limit"); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value >= 0 {
			limit = value
		}
	}
	key := fmt.Sprintf("lines:%s:%s:%d", cityID, keyword, limit)
	return s.cache.wrap(ctx, key, cityLinesTTL, func(ctx context.Context) (any, error) {
		all, err := s.client.ListCityLines(ctx, cityID)
		if err != nil {
			return nil, upstreamError(err)
		}
		return searchLines(all, keyword, limit), nil
	}, time.Time{})
}

func stringField(entry map[string]any, key string) string {
	value, _ := entry[key].(string)
	return value
}

func utf16Length(value string) int {
	length := 0
	for _, r := range value {
		if r > 0xFFFF {
			length += 2
		} else {
			length++
		}
	}
	return length
}

func searchLines(all []map[string]any, keyword string, limit int) []map[string]any {
	kw := strings.ToLower(strings.TrimSpace(keyword))
	matched := make([]map[string]any, 0, len(all))
	for _, line := range all {
		lineName := stringField(line, "lineName")
		if kw == "" ||
			strings.Contains(strings.ToLower(lineName), kw) ||
			strings.Contains(strings.ToLower(stringField(line, "startStopName")+stringField(line, "endStopName")), kw) {
			matched = append(matched, line)
		}
	}
	comparator := collate.New(language.Chinese, collate.Numeric)
	sort.SliceStable(matched, func(i, j int) bool {
		left := stringField(matched[i], "lineName")
		right := stringField(matched[j], "lineName")
		leftExact, rightExact := strings.ToLower(left) == kw, strings.ToLower(right) == kw
		if leftExact != rightExact {
			return leftExact
		}
		if leftLength, rightLength := utf16Length(left), utf16Length(right); leftLength != rightLength {
			return leftLength < rightLength
		}
		return comparator.CompareString(left, right) < 0
	})
	if limit < 0 {
		limit = 0
	}
	if limit < len(matched) {
		matched = matched[:limit]
	}
	return matched
}

func (s *Chelaile) lineRoute(ctx context.Context, id string, query url.Values) (any, error) {
	cityID := defaultCityID(query.Get("cityId"))
	key := "route:" + cityID + ":" + id
	return s.cache.wrap(ctx, key, routeTTL, func(ctx context.Context) (any, error) {
		route, err := s.client.GetLineRoute(ctx, id, cityID)
		if err != nil {
			return nil, upstreamError(err)
		}
		return route, nil
	}, time.Time{})
}

func (s *Chelaile) nearby(ctx context.Context, query url.Values, stations bool) (any, error) {
	lat, lng, err := parseCoordinates(query)
	if err != nil {
		return nil, err
	}
	geo := chelaile.GeoPoint{Lat: lat, Lng: lng}
	cityID := defaultCityID(query.Get("cityId"))
	prefix := "near:"
	if stations {
		prefix = "nearst:"
	}
	key := prefix + cityID + ":" + strconv.FormatFloat(lat, 'f', 4, 64) + "," + strconv.FormatFloat(lng, 'f', 4, 64)
	return s.cache.wrap(ctx, key, nearTTL, func(ctx context.Context) (any, error) {
		var payload json.RawMessage
		var err error
		if stations {
			payload, err = s.client.GetNearbyStations(ctx, geo, cityID)
		} else {
			payload, err = s.client.GetNearbyLines(ctx, geo, cityID)
		}
		if err != nil {
			return nil, upstreamError(err)
		}
		return payload, nil
	}, time.Time{})
}

func (s *Chelaile) station(ctx context.Context, id string, query url.Values) (any, error) {
	cityID := defaultCityID(query.Get("cityId"))
	name := query.Get("name")
	key := "station:" + cityID + ":" + id + ":" + name
	return s.cache.wrap(ctx, key, stationTTL, func(ctx context.Context) (any, error) {
		payload, err := s.client.GetStationDetail(ctx, id, name, cityID)
		if err != nil {
			return nil, upstreamError(err)
		}
		return payload, nil
	}, time.Time{})
}

func (s *Chelaile) lineDetail(ctx context.Context, id string, query url.Values) (any, error) {
	cityID := defaultCityID(query.Get("cityId"))
	lineName := query.Get("lineName")
	direction := query.Get("direction")
	if direction == "" {
		direction = "0"
	}
	stationName := query.Get("stationName")
	nextStationName := query.Get("nextStationName")
	lineNo := query.Get("lineNo")
	targetOrder := query.Get("targetOrder")
	if targetOrder == "" {
		targetOrder = "0"
	}
	var geo *chelaile.GeoPoint
	if query.Has("lat") || query.Has("lng") {
		lat, lng, err := parseCoordinates(query)
		if err != nil {
			return nil, err
		}
		geo = &chelaile.GeoPoint{Lat: lat, Lng: lng}
	}
	keyParts, _ := json.Marshal([]string{
		cityID, direction, id, targetOrder, lineName, stationName, nextStationName, lineNo,
	})
	key := "detail:" + string(keyParts)
	var minStartedAt time.Time
	if raw := query.Get("maxAgeMs"); raw != "" {
		if millis, err := strconv.Atoi(raw); err == nil && millis >= 0 {
			age := time.Duration(millis) * time.Millisecond
			if age > detailTTL {
				age = detailTTL
			}
			minStartedAt = s.cache.now().Add(-age)
		}
	}
	return s.cache.wrap(ctx, key, detailTTL, func(ctx context.Context) (any, error) {
		detail, err := s.client.GetLineDetail(ctx, chelaile.LineDetailInput{
			LineID: id, LineName: lineName, Direction: direction,
			StationName: stationName, NextStationName: nextStationName,
			LineNo: lineNo, TargetOrder: targetOrder, CityID: cityID, Geo: geo,
		})
		if err != nil {
			return nil, upstreamError(err)
		}
		stripGeoDistances(detail)
		return detail, nil
	}, minStartedAt)
}

func stripGeoDistances(detail map[string]any) {
	if stations, ok := detail["stations"].([]any); ok {
		for _, entry := range stations {
			if station, ok := entry.(map[string]any); ok {
				delete(station, "distanceToSp")
			}
		}
	}
	if buses, ok := detail["buses"].([]any); ok {
		for _, entry := range buses {
			if bus, ok := entry.(map[string]any); ok {
				delete(bus, "distance")
				delete(bus, "distanceToSc")
			}
		}
	}
}

// Query implements Source over the real Chelaile protocol.
func (s *Chelaile) Query(ctx context.Context, req Request) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch req.Resource {
	case "cities":
		return s.cities(ctx)
	case "locate":
		return s.locate(ctx, req.Query)
	case "lines":
		return s.lines(ctx, req.Query)
	case "nearby-lines":
		return s.nearby(ctx, req.Query, false)
	case "nearby-stations":
		return s.nearby(ctx, req.Query, true)
	case "line-route":
		return s.lineRoute(ctx, req.ID, req.Query)
	case "line-detail":
		return s.lineDetail(ctx, req.ID, req.Query)
	case "station-detail":
		return s.station(ctx, req.ID, req.Query)
	default:
		return nil, ErrNotFound
	}
}
