package gateway

import (
	"errors"
	"math"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var errQuery = errors.New("invalid query")

type queryCheck func(string) bool

func textValue(s string) bool {
	return len(s) <= 256 && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}

func intRange(min, max int) queryCheck {
	return func(s string) bool {
		n, err := strconv.Atoi(s)
		return err == nil && n >= min && n <= max
	}
}

func coord(max float64) queryCheck {
	return func(s string) bool {
		n, err := strconv.ParseFloat(s, 64)
		return err == nil && math.Abs(n) <= max
	}
}

var (
	geoChecks    = map[string]queryCheck{"lat": coord(90), "lng": coord(180)}
	nearChecks   = map[string]queryCheck{"cityId": validID, "lat": coord(90), "lng": coord(180)}
	cityChecks   = map[string]queryCheck{"cityId": validID}
	lineChecks   = map[string]queryCheck{"cityId": validID, "q": textValue, "limit": intRange(1, 100)}
	detailChecks = map[string]queryCheck{
		"cityId": validID, "lineId": validID, "lat": coord(90), "lng": coord(180),
		"lineName": textValue, "lineNo": textValue, "stationName": textValue, "nextStationName": textValue,
		"direction": intRange(0, 20), "targetOrder": intRange(0, 10000), "maxAgeMs": intRange(0, 600000),
	}
	stationChecks = map[string]queryCheck{"cityId": validID, "name": textValue}
)

func validatedQuery(resource, raw string) (url.Values, error) {
	if len(raw) > 4096 {
		return nil, errQuery
	}
	query, err := url.ParseQuery(raw)
	if err != nil {
		return nil, errQuery
	}
	var rules map[string]queryCheck
	switch resource {
	case "locate":
		rules = geoChecks
	case "nearby-lines", "nearby-stations":
		rules = nearChecks
	case "lines":
		rules = lineChecks
	case "line-route":
		rules = cityChecks
	case "line-detail":
		rules = detailChecks
	case "station-detail":
		rules = stationChecks
	}
	for key, values := range query {
		valid := rules[key]
		if valid == nil || len(values) != 1 || !valid(values[0]) {
			return nil, errQuery
		}
	}
	if query.Has("lat") != query.Has("lng") {
		return nil, errQuery
	}
	switch resource {
	case "locate", "nearby-lines", "nearby-stations":
		if !query.Has("lat") {
			return nil, errQuery
		}
	case "lines":
		if !query.Has("limit") {
			query.Set("limit", "40")
		}
	}
	return query, nil
}
