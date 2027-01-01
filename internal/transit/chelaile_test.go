package transit

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/holll/chelaile-open/internal/chelaile"
)

type queryRecorder struct {
	mu     sync.Mutex
	byPath map[string]url.Values
}

func (r *queryRecorder) set(path string, query url.Values) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.byPath == nil {
		r.byPath = make(map[string]url.Values)
	}
	r.byPath[path] = query
}

func (r *queryRecorder) get(path string) url.Values {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.byPath[path]
}

func respondJSONR(w http.ResponseWriter, data string) {
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `**YGKJ{"jsonr":{"status":"00","data":`+data+`}}YGKJ##`)
}

func newTestSource(t *testing.T, handler http.HandlerFunc, now func() time.Time) (*Chelaile, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	zero := 0
	client, err := chelaile.NewClient(chelaile.Options{
		BaseURL: server.URL, APIBaseURL: server.URL, Retries: &zero, UserID: "browser_test",
	})
	if err != nil {
		t.Fatal(err)
	}
	return NewChelaile(client, ChelaileOptions{CacheSize: 32, Now: now}), server
}

func TestChelaileQueryResponses(t *testing.T) {
	recorder := &queryRecorder{}
	source, _ := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		recorder.set(r.URL.Path, q)
		switch r.URL.Path {
		case "/goocity/city/moreCities":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `**YGKJ{"jsonr":{"status":"00","data":{"cities":[`+
				`{"cityId":"241","cityName":"韶关","pinyin":"shaoguan","cityVersion":2,"hot":1,"supTBS":1},`+
				`{"cityId":"027","cityName":"武汉","pinyin":"wuhan","cityVersion":10,"hot":2}`+
				`]}}}YGKJ##`)
		case "/cdatasource/citylist":
			if q.Get("type") == "gpsRealtimeCity" {
				io.WriteString(w, `{"data":{"gpsRealtimeCity":{"cityName":"武汉"}}}`)
				return
			}
			io.WriteString(w, `**YGKJ{"data":{"allRealtimeCity":[`+
				`{"cityId":"244","cityName":"台北","pinyin":"taibei","cityVersion":1,"hot":1}`+
				`]}}YGKJ##`)
		case "/api/bus/cityLineList":
			respondJSONR(w, `{"allLines":{"all":[`+
				`{"lineId":"L2","lineName":"2","startStopName":"甲","endStopName":"乙"},`+
				`{"lineId":"L2R","lineName":"2路","startStopName":"丙","endStopName":"丁"},`+
				`{"lineId":"L32","lineName":"32","startStopName":"戊","endStopName":"己"},`+
				`{"lineId":"L10","lineName":"10路","startStopName":"庚","endStopName":"辛"},`+
				`{"lineId":"L12","lineName":"12路","startStopName":"壬","endStopName":"癸"},`+
				`{"lineId":"L203","lineName":"203路","startStopName":"子","endStopName":"丑"}`+
				`]}}`)
		case "/api/bus/line!lineRoute.action":
			respondJSONR(w, `{"stations":[{"sn":"A"}]}`)
		case "/api/bus/stop!encryptedNearlines.action":
			respondJSONR(w, `{"nearLines":[]}`)
		case "/api/bus/stop!encryptedNearPhysicalStns.action":
			respondJSONR(w, `{"nearStations":[]}`)
		case "/api/bus/stop!encryptedPhyStnDetail.action":
			respondJSONR(w, `{"stationList":[{"sn":"A"}]}`)
		case "/api/bus/line!encryptedLineDetail.action":
			respondJSONR(w, `{"line":{"state":1,"desc":"正常"},"buses":[{"distance":5,"distanceToSc":3,"x":1}],`+
				`"stations":[{"distanceToSp":7,"sn":"A"}],"targetOrder":2,"realData":true}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}, nil)

	ctx := context.Background()
	citiesPayload, err := source.Query(ctx, Request{Resource: "cities"})
	if err != nil {
		t.Fatal(err)
	}
	cities, ok := citiesPayload.([]chelaile.City)
	if !ok || len(cities) != 3 {
		t.Fatalf("cities payload = %#v", citiesPayload)
	}
	if cities[0].CityID != "027" || cities[1].CityID != "241" || cities[1].SupportSubway != 1 || cities[2].Hot != 0 {
		t.Fatalf("unexpected cities: %+v", cities)
	}

	locatePayload, err := source.Query(ctx, Request{Resource: "locate", Query: url.Values{"lat": {"30.5"}, "lng": {"120.2"}}})
	if err != nil {
		t.Fatal(err)
	}
	located, ok := locatePayload.(locateResult)
	if !ok || located.Name == nil || *located.Name != "武汉" || located.City == nil || located.City.CityID != "027" {
		t.Fatalf("locate payload = %#v", locatePayload)
	}

	linesPayload, err := source.Query(ctx, Request{Resource: "lines", Query: url.Values{
		"cityId": {"027"}, "q": {"2"}, "limit": {"3"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	lines, ok := linesPayload.([]map[string]any)
	if !ok || len(lines) != 3 {
		t.Fatalf("lines payload = %#v", linesPayload)
	}
	names := []string{stringField(lines[0], "lineName"), stringField(lines[1], "lineName"), stringField(lines[2], "lineName")}
	if fmt.Sprint(names) != "[2 2路 32]" {
		t.Fatalf("search order = %v, want [2 2路 32]", names)
	}
	if lq := recorder.get("/api/bus/cityLineList"); lq.Get("cityId") != "027" || lq.Get("userId") != "browser_test" {
		t.Fatalf("cityLineList query = %v", lq)
	}

	routePayload, err := source.Query(ctx, Request{Resource: "line-route", ID: "L1", Query: url.Values{"cityId": {"027"}}})
	if err != nil {
		t.Fatal(err)
	}
	if raw, ok := routePayload.(json.RawMessage); !ok || string(raw) != `{"stations":[{"sn":"A"}]}` {
		t.Fatalf("route payload = %#v", routePayload)
	}
	if rq := recorder.get("/api/bus/line!lineRoute.action"); rq.Get("lineId") != "L1" || rq.Get("cityId") != "027" {
		t.Fatalf("lineRoute query = %v", rq)
	}

	nearPayload, err := source.Query(ctx, Request{Resource: "nearby-lines", Query: url.Values{
		"cityId": {"027"}, "lat": {"30.12344"}, "lng": {"120.56784"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if raw, ok := nearPayload.(json.RawMessage); !ok || string(raw) != `{"nearLines":[]}` {
		t.Fatalf("nearby lines payload = %#v", nearPayload)
	}
	if nq := recorder.get("/api/bus/stop!encryptedNearlines.action"); nq.Get("lat") != "30.12344" ||
		nq.Get("geo_lat") != "24.813761" || nq.Get("cityState") != "2" {
		t.Fatalf("nearby lines query = %v", nq)
	}

	stationsPayload, err := source.Query(ctx, Request{Resource: "nearby-stations", Query: url.Values{
		"cityId": {"027"}, "lat": {"30.12344"}, "lng": {"120.56784"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if raw, ok := stationsPayload.(json.RawMessage); !ok || string(raw) != `{"nearStations":[]}` {
		t.Fatalf("nearby stations payload = %#v", stationsPayload)
	}
	if sq := recorder.get("/api/bus/stop!encryptedNearPhysicalStns.action"); sq.Get("lat") != "30.12344" {
		t.Fatalf("nearby stations query = %v", sq)
	}

	stationPayload, err := source.Query(ctx, Request{Resource: "station-detail", ID: "P1", Query: url.Values{
		"cityId": {"027"}, "name": {"东堤"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if raw, ok := stationPayload.(json.RawMessage); !ok || string(raw) != `{"stationList":[{"sn":"A"}]}` {
		t.Fatalf("station payload = %#v", stationPayload)
	}
	if stq := recorder.get("/api/bus/stop!encryptedPhyStnDetail.action"); stq.Get("physicalStId") != "P1" ||
		stq.Get("stnName") != "东堤" || stq.Get("cityId") != "027" {
		t.Fatalf("station query = %v", stq)
	}

	detailPayload, err := source.Query(ctx, Request{Resource: "line-detail", ID: "L1", Query: url.Values{
		"cityId": {"241"}, "direction": {"1"}, "lineName": {"38"}, "stationName": {"s"},
		"nextStationName": {"n"}, "lineNo": {"38"}, "targetOrder": {"2"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	detail, ok := detailPayload.(map[string]any)
	if !ok {
		t.Fatalf("line detail payload = %#v", detailPayload)
	}
	bus := detail["buses"].([]any)[0].(map[string]any)
	station := detail["stations"].([]any)[0].(map[string]any)
	if _, exists := bus["distance"]; exists {
		t.Fatalf("distance was not stripped: %+v", bus)
	}
	if _, exists := bus["distanceToSc"]; exists {
		t.Fatalf("distanceToSc was not stripped: %+v", bus)
	}
	if _, exists := station["distanceToSp"]; exists {
		t.Fatalf("distanceToSp was not stripped: %+v", station)
	}
	if bus["x"] != float64(1) || station["sn"] != "A" {
		t.Fatalf("unexpected retained fields: %+v %+v", bus, station)
	}
	if dq := recorder.get("/api/bus/line!encryptedLineDetail.action"); dq.Get("cryptoSign") == "" ||
		dq.Get("direction") != "1" || dq.Get("lineNo") != "38" {
		t.Fatalf("line detail query = %v", dq)
	}
}

func TestChelaileLineDetailCache(t *testing.T) {
	var detailCalls atomic.Int32
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	current := now
	source, _ := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/bus/line!encryptedLineDetail.action" {
			detailCalls.Add(1)
			respondJSONR(w, `{"line":{"state":1},"buses":[{"x":1}],"stations":[{"sn":"A"}],"realData":true}`)
			return
		}
		t.Errorf("unexpected path %s", r.URL.Path)
		http.NotFound(w, r)
	}, func() time.Time { return current })
	ctx := context.Background()
	call := func(cityID, direction string, query url.Values) {
		t.Helper()
		if query == nil {
			query = url.Values{}
		}
		query.Set("cityId", cityID)
		query.Set("direction", direction)
		query.Set("lineName", "38")
		query.Set("lineNo", "38")
		query.Set("targetOrder", "0")
		if _, err := source.Query(ctx, Request{Resource: "line-detail", ID: "L1", Query: query}); err != nil {
			t.Fatal(err)
		}
	}

	call("241", "0", url.Values{"lat": {"30.1"}, "lng": {"120.1"}})
	call("241", "0", url.Values{"lat": {"30.2"}, "lng": {"120.2"}})
	if got := detailCalls.Load(); got != 1 {
		t.Fatalf("geo variants should share cache: calls = %d", got)
	}
	call("241", "1", nil)
	if got := detailCalls.Load(); got != 2 {
		t.Fatalf("direction should change cache key: calls = %d", got)
	}
	call("027", "0", nil)
	if got := detailCalls.Load(); got != 3 {
		t.Fatalf("city should change cache key: calls = %d", got)
	}

	current = now.Add(5 * time.Second)
	call("241", "0", url.Values{"maxAgeMs": {"3000"}})
	if got := detailCalls.Load(); got != 4 {
		t.Fatalf("stale maxAgeMs should refresh: calls = %d", got)
	}
	call("241", "0", url.Values{"maxAgeMs": {"3000"}})
	if got := detailCalls.Load(); got != 4 {
		t.Fatalf("fresh maxAgeMs should reuse cache: calls = %d", got)
	}
	current = current.Add(detailTTL)
	call("241", "0", url.Values{"maxAgeMs": {"3000"}})
	if got := detailCalls.Load(); got != 5 {
		t.Fatalf("expired line detail should refresh: calls = %d", got)
	}
}

func TestChelaileSearchAndNearbyKeys(t *testing.T) {
	var lineCalls, nearCalls atomic.Int32
	source, _ := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/bus/cityLineList":
			lineCalls.Add(1)
			respondJSONR(w, `{"allLines":{"all":[{"lineName":"2路","startStopName":"甲","endStopName":"乙"},`+
				`{"lineName":"10路","startStopName":"丙","endStopName":"丁"}]}}`)
		case "/api/bus/stop!encryptedNearlines.action":
			nearCalls.Add(1)
			respondJSONR(w, `{"nearLines":[]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}, nil)
	ctx := context.Background()
	query := func(cityID, q, limit string) {
		t.Helper()
		if _, err := source.Query(ctx, Request{Resource: "lines", Query: url.Values{
			"cityId": {cityID}, "q": {q}, "limit": {limit},
		}}); err != nil {
			t.Fatal(err)
		}
	}
	query("027", "2", "3")
	query("027", "2", "3")
	if got := lineCalls.Load(); got != 1 {
		t.Fatalf("same line search should be cached: calls = %d", got)
	}
	query("027", "2", "5")
	query("027", "3", "3")
	if got := lineCalls.Load(); got != 3 {
		t.Fatalf("keyword/limit should change cache key: calls = %d", got)
	}
	near := func(lat string) {
		t.Helper()
		if _, err := source.Query(ctx, Request{Resource: "nearby-lines", Query: url.Values{
			"lat": {lat}, "lng": {"120.56784"},
		}}); err != nil {
			t.Fatal(err)
		}
	}
	near("30.12344")
	near("30.12341")
	if got := nearCalls.Load(); got != 1 {
		t.Fatalf("same rounded nearby coordinate should be cached: calls = %d", got)
	}
	near("30.12346")
	if got := nearCalls.Load(); got != 2 {
		t.Fatalf("different rounded nearby coordinate should refetch: calls = %d", got)
	}
}

func TestTTLCacheInFlightAndLRU(t *testing.T) {
	cache := newTTLCache(2, func() time.Time { return time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC) })
	ctx := context.Background()
	for _, key := range []string{"a", "b"} {
		value, err := cache.wrap(ctx, key, time.Minute, func(context.Context) (any, error) { return key, nil }, time.Time{})
		if err != nil || value != key {
			t.Fatalf("seed %s: %v %v", key, value, err)
		}
	}
	if value, err := cache.wrap(ctx, "a", time.Minute, func(context.Context) (any, error) { return "new", nil }, time.Time{}); err != nil || value != "a" {
		t.Fatalf("reuse a: %v %v", value, err)
	}
	if _, err := cache.wrap(ctx, "c", time.Minute, func(context.Context) (any, error) { return "C", nil }, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := cache.getLocked("b", time.Time{}); ok {
		t.Fatal("least recently used entry b should have been evicted")
	}
	if _, ok := cache.getLocked("a", time.Time{}); !ok {
		t.Fatal("recently used entry a should still be cached")
	}

	release := make(chan struct{})
	var calls atomic.Int32
	started := make(chan struct{}, 1)
	cache = newTTLCache(4, func() time.Time { return time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC) })
	loader := func(context.Context) (any, error) {
		calls.Add(1)
		started <- struct{}{}
		<-release
		return "shared", nil
	}
	results := make(chan any, 2)
	go func() {
		value, _ := cache.wrap(ctx, "k", time.Minute, loader, time.Time{})
		results <- value
	}()
	<-started
	go func() {
		value, _ := cache.wrap(ctx, "k", time.Minute, loader, time.Time{})
		results <- value
	}()
	time.Sleep(20 * time.Millisecond)
	close(release)
	for i := 0; i < 2; i++ {
		if value := <-results; value != "shared" {
			t.Fatalf("shared result = %v", value)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("concurrent requests should share one loader call, got %d", got)
	}
}
