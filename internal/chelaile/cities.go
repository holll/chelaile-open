package chelaile

import (
	"encoding/json"
	"sort"
	"strconv"
)

// City is the normalized city entry exposed by listCities.
type City struct {
	CityID        string `json:"cityId"`
	CityName      string `json:"cityName"`
	Pinyin        string `json:"pinyin"`
	CityVersion   int    `json:"cityVersion"`
	Hot           int    `json:"hot"`
	SupportSubway int    `json:"supportSubway"`
}

func anyString(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case json.Number:
		return v.String()
	case bool:
		return strconv.FormatBool(v)
	default:
		return ""
	}
}

func anyInt(value any) int {
	switch v := value.(type) {
	case float64:
		return int(v)
	case json.Number:
		n, _ := strconv.Atoi(v.String())
		return n
	case string:
		n, _ := strconv.Atoi(v)
		return n
	default:
		return 0
	}
}

func cityFromGoocity(raw map[string]any) City {
	subway := anyInt(raw["supportSubway"])
	if value, ok := raw["supTBS"]; ok && value != nil {
		subway = anyInt(value)
	}
	return City{
		CityID:        anyString(raw["cityId"]),
		CityName:      anyString(raw["cityName"]),
		Pinyin:        anyString(raw["pinyin"]),
		CityVersion:   anyInt(raw["cityVersion"]),
		Hot:           anyInt(raw["hot"]),
		SupportSubway: subway,
	}
}

func cityFromLegacy(raw map[string]any) City {
	return City{
		CityID:        anyString(raw["cityId"]),
		CityName:      anyString(raw["cityName"]),
		Pinyin:        anyString(raw["pinyin"]),
		CityVersion:   anyInt(raw["cityVersion"]),
		Hot:           anyInt(raw["hot"]),
		SupportSubway: anyInt(raw["supportSubway"]),
	}
}

// mergeCityLists gives goocity priority for duplicate IDs, keeps legacy-only
// cities with hot=0, and sorts the result by hot descending with stable order.
func mergeCityLists(goocity, legacy []City) []City {
	merged := make([]City, 0, len(goocity)+len(legacy))
	index := make(map[string]int, len(goocity)+len(legacy))
	for _, city := range goocity {
		if city.CityID == "" || city.CityName == "" {
			continue
		}
		if at, ok := index[city.CityID]; ok {
			merged[at] = city
			continue
		}
		index[city.CityID] = len(merged)
		merged = append(merged, city)
	}
	for _, city := range legacy {
		if city.CityID == "" || city.CityName == "" {
			continue
		}
		if _, ok := index[city.CityID]; ok {
			continue
		}
		city.Hot = 0
		index[city.CityID] = len(merged)
		merged = append(merged, city)
	}
	sort.SliceStable(merged, func(i, j int) bool { return merged[i].Hot > merged[j].Hot })
	return merged
}
