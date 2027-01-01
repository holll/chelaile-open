package chelaile

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testClient(t *testing.T, handler http.Handler, options Options) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	if options.BaseURL == "" {
		options.BaseURL = server.URL
	}
	if options.APIBaseURL == "" {
		options.APIBaseURL = server.URL
	}
	if options.Retries == nil {
		zero := 0
		options.Retries = &zero
	}
	if options.UserID == "" {
		options.UserID = "browser_test"
	}
	if options.Timeout == 0 {
		options.Timeout = 2 * time.Second
	}
	client, err := NewClient(options)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func encryptForTest(t *testing.T, plaintext string) string {
	t.Helper()
	block, err := aes.NewCipher([]byte(aesKey))
	if err != nil {
		t.Fatal(err)
	}
	padding := aes.BlockSize - len(plaintext)%aes.BlockSize
	data := append([]byte(plaintext), bytes.Repeat([]byte{byte(padding)}, padding)...)
	out := make([]byte, len(data))
	for offset := 0; offset < len(data); offset += aes.BlockSize {
		block.Encrypt(out[offset:], data[offset:offset+aes.BlockSize])
	}
	return base64.StdEncoding.EncodeToString(out)
}

func respond(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, body)
}

func respondJSONR(w http.ResponseWriter, data string) {
	respond(w, `**YGKJ{"jsonr":{"status":"00","data":`+data+`}}YGKJ##`)
}

func requireQuery(t *testing.T, got url.Values, key, want string) {
	t.Helper()
	if value := got.Get(key); value != want {
		t.Errorf("query %s = %q, want %q", key, value, want)
	}
}

func TestCryptoSignAndWrapper(t *testing.T) {
	params := map[string]string{
		"lineName": "38", "lineId": "751135962641", "direction": "1",
		"targetOrder": "5", "cityId": "241", "lineNo": "",
	}
	sum := md5.Sum([]byte("lineId=751135962641&lineName=38&direction=1&targetOrder=5" + signSalt))
	if got, want := cryptoSign(params), hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("cryptoSign = %s, want %s", got, want)
	}
	for _, tc := range []struct{ in, want string }{
		{`{"jsonr":{}}`, `{"jsonr":{}}`},
		{"  **YGKJ{\"jsonr\":{}}YGKJ##\n", `{"jsonr":{}}`},
		{`**YGKJ{"jsonr":{}}YGKJ##garbage`, `{"jsonr":{}}`},
	} {
		if got := stripWrapper(tc.in); got != tc.want {
			t.Errorf("stripWrapper(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDecodeRealEncryptedFixture(t *testing.T) {
	raw, err := os.ReadFile("../../tests/fixtures/station-detail.encrypted.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		EncryptResult string `json:"encryptResult"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	envelope := `**YGKJ{"jsonr":{"status":"00","data":{"encryptResult":` +
		mustJSONString(t, fixture.EncryptResult) + `}}}YGKJ##`
	decoded, err := decodeJSONR(envelope, "/api/bus/stop!encryptedPhyStnDetail.action")
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		StationList []struct {
			SN string `json:"sn"`
		} `json:"stationList"`
	}
	if err := json.Unmarshal(decoded, &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.StationList) == 0 || payload.StationList[0].SN != "东堤中路" {
		t.Fatalf("unexpected decrypted station list: %+v", payload.StationList)
	}
}

func mustJSONString(t *testing.T, value string) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestLineRouteRequestAndDecrypt(t *testing.T) {
	var gotQuery url.Values
	client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/bus/line!lineRoute.action" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		gotQuery = r.URL.Query()
		if !strings.HasPrefix(r.Header.Get("User-Agent"), "Mozilla/5.0") ||
			r.Header.Get("Accept") != "application/json, text/plain, */*" ||
			r.Header.Get("Referer") != "http://"+r.Host+"/" {
			t.Errorf("unexpected headers: %+v", r.Header)
		}
		respondJSONR(w, `{"encryptResult":`+mustJSONString(t, encryptForTest(t, `{"stations":[{"sn":"A"}]}`))+`}`)
	}), Options{})
	raw, err := client.GetLineRoute(context.Background(), "L1", "241")
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"stations":[{"sn":"A"}]}` {
		t.Fatalf("decoded payload = %s", raw)
	}
	for key, want := range map[string]string{
		"s": "h5", "v": "9.1.2", "vc": "1", "src": "wechat_shaoguan", "sign": "1",
		"userId": "browser_test", "h5Id": "browser_test", "cityId": "241",
		"geo_lat": "24.813761", "geo_lng": "113.591965", "lat": "24.813761", "lng": "113.591965",
		"gpstype": "wgs", "lineId": "L1",
	} {
		requireQuery(t, gotQuery, key, want)
	}
}

func TestNearbyUsesRequestCoordinatesButDefaultCommonGeo(t *testing.T) {
	var gotQuery url.Values
	client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/bus/stop!encryptedNearlines.action" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		gotQuery = r.URL.Query()
		respondJSONR(w, `{"nearLines":[]}`)
	}), Options{})
	if _, err := client.GetNearbyLines(context.Background(), GeoPoint{Lat: 30.1234, Lng: 120.5678}, ""); err != nil {
		t.Fatal(err)
	}
	requireQuery(t, gotQuery, "cityState", "2")
	requireQuery(t, gotQuery, "cityId", "241")
	requireQuery(t, gotQuery, "lat", "30.1234")
	requireQuery(t, gotQuery, "lng", "120.5678")
	requireQuery(t, gotQuery, "geo_lat", "24.813761")
	requireQuery(t, gotQuery, "geo_lng", "113.591965")
}

func TestListCitiesMergesTwoOrigins(t *testing.T) {
	gooServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/goocity/city/moreCities" {
			t.Errorf("unexpected goocity path %s", r.URL.Path)
		}
		for key, want := range map[string]string{"s": "android", "v": "7.6.8", "vc": "436", "src": "webapp_default"} {
			requireQuery(t, r.URL.Query(), key, want)
		}
		respond(w, `{"jsonr":{"status":"00","data":{"cities":[`+
			`{"cityId":"027","cityName":"武汉","pinyin":"wuhan","cityVersion":10,"hot":5,"supTBS":1},`+
			`{"cityId":"006","cityName":"上海","pinyin":"shanghai","cityVersion":10,"hot":3,"supportSubway":1},`+
			`{"cityId":"040","cityName":"广州","pinyin":"guangzhou","cityVersion":10,"hot":3,"supTBS":0},`+
			`{"cityId":"241","cityName":"韶关","pinyin":"shaoguan","cityVersion":2,"hot":1}`+
			`]}}}`)
	}))
	defer gooServer.Close()
	legacyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cdatasource/citylist" {
			t.Errorf("unexpected legacy path %s", r.URL.Path)
		}
		for key, want := range map[string]string{"type": "all", "s": "android", "v": "3.80.0", "src": "webapp_default"} {
			requireQuery(t, r.URL.Query(), key, want)
		}
		respond(w, `**YGKJ{"data":{"allRealtimeCity":[`+
			`{"cityId":"241","cityName":"旧韶关","pinyin":"old","cityVersion":1,"hot":0,"supportSubway":0},`+
			`{"cityId":"244","cityName":"台北","pinyin":"taibei","cityVersion":1,"hot":1,"supportSubway":0}`+
			`]}}YGKJ##`)
	}))
	defer legacyServer.Close()
	zero := 0
	client, err := NewClient(Options{
		BaseURL: legacyServer.URL, APIBaseURL: gooServer.URL, Retries: &zero, UserID: "browser_test",
	})
	if err != nil {
		t.Fatal(err)
	}
	cities, err := client.ListCities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	gotIDs := make([]string, 0, len(cities))
	for _, city := range cities {
		gotIDs = append(gotIDs, city.CityID)
	}
	wantIDs := []string{"027", "006", "040", "241", "244"}
	if strings.Join(gotIDs, ",") != strings.Join(wantIDs, ",") {
		t.Fatalf("city order = %v, want %v", gotIDs, wantIDs)
	}
	if cities[1].SupportSubway != 1 || cities[2].SupportSubway != 0 {
		t.Fatalf("supportSubway conversion failed: %+v", cities)
	}
	if cities[3].CityName != "韶关" || cities[4].Hot != 0 {
		t.Fatalf("merge priority/hot failed: %+v", cities)
	}
}

func TestListCitiesDegradesWhenOneSourceFails(t *testing.T) {
	gooServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "down", http.StatusInternalServerError)
	}))
	defer gooServer.Close()
	legacyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		respond(w, `{"data":{"allRealtimeCity":[{"cityId":"244","cityName":"台北","pinyin":"taibei","cityVersion":1,"hot":1}]}}`)
	}))
	defer legacyServer.Close()
	zero := 0
	client, err := NewClient(Options{BaseURL: legacyServer.URL, APIBaseURL: gooServer.URL, Retries: &zero, UserID: "browser_test"})
	if err != nil {
		t.Fatal(err)
	}
	cities, err := client.ListCities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(cities) != 1 || cities[0].CityID != "244" || cities[0].Hot != 0 {
		t.Fatalf("unexpected fallback cities: %+v", cities)
	}

	failServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "down", http.StatusInternalServerError)
	}))
	defer failServer.Close()
	client, err = NewClient(Options{BaseURL: failServer.URL, APIBaseURL: failServer.URL, Retries: &zero, UserID: "browser_test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.ListCities(context.Background()); err == nil {
		t.Fatal("expected an error when both city sources fail")
	}
}

func TestLineDetailNonShaoguanFallback(t *testing.T) {
	var detailQuery, timeQuery url.Values
	var timeCalls atomic.Int32
	client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/bus/line!encryptedLineDetail.action":
			detailQuery = r.URL.Query()
			respondJSONR(w, `{"line":{"state":-5,"desc":"暂无车辆","name":"38"},"buses":[],`+
				`"predictionText":"暂无车辆","depDesc":"","targetOrder":0,"realData":false,`+
				`"stations":[{"sn":"A"},{"sn":"B"}]}`)
		case "/api/bus/line!timeTable.action":
			timeCalls.Add(1)
			timeQuery = r.URL.Query()
			respondJSONR(w, `{"buses":[{"distanceToSc":120,"x":1}],"targetOrder":6,`+
				`"line":{"state":1,"desc":"即将到站"},"depDesc":"","predictionText":""}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}), Options{})
	geo := &GeoPoint{Lat: 30.5, Lng: 120.25}
	detail, err := client.GetLineDetail(context.Background(), LineDetailInput{
		LineID: "L1", LineName: "38", Direction: "1", StationName: "东堤", NextStationName: "西堤",
		LineNo: "38", TargetOrder: "0", CityID: "027", Geo: geo,
	})
	if err != nil {
		t.Fatal(err)
	}
	if timeCalls.Load() != 1 {
		t.Fatalf("timeTable calls = %d, want 1", timeCalls.Load())
	}
	for key, want := range map[string]string{
		"lineId": "L1", "lineName": "38", "direction": "1", "stationName": "东堤",
		"nextStationName": "西堤", "lineNo": "38", "targetOrder": "0", "cityId": "027",
		"lat": "30.5", "lng": "120.25", "geo_lat": "30.5", "geo_lng": "120.25",
	} {
		requireQuery(t, detailQuery, key, want)
	}
	if got, want := detailQuery.Get("cryptoSign"), cryptoSign(map[string]string{
		"lineId": "L1", "lineName": "38", "direction": "1", "stationName": "东堤",
		"nextStationName": "西堤", "lineNo": "38", "targetOrder": "0",
	}); got != want {
		t.Fatalf("cryptoSign = %s, want %s", got, want)
	}
	for key, want := range map[string]string{
		"s": "android", "v": "7.6.8", "vc": "436", "src": "android", "sign": "1",
		"userId": "browser_test", "h5Id": "browser_test", "cityId": "027",
		"geo_lat": "30.5", "geo_lng": "120.25", "lat": "30.5", "lng": "120.25",
		"gpstype": "wgs", "lineId": "L1", "lineName": "38", "direction": "1", "targetOrder": "0",
	} {
		requireQuery(t, timeQuery, key, want)
	}
	if timeQuery.Has("cryptoSign") || timeQuery.Has("lineNo") {
		t.Fatalf("timeTable must not carry cryptoSign/lineNo: %v", timeQuery)
	}
	buses, ok := detail["buses"].([]any)
	if !ok || len(buses) != 1 || detail["realData"] != true || detail["targetOrder"] != float64(6) {
		t.Fatalf("fallback did not replace vehicles/target: %+v", detail)
	}
	if detail["predictionText"] != "" || detail["depDesc"] != "即将到站" {
		t.Fatalf("fallback did not update prediction text: %+v", detail)
	}
	line, _ := detail["line"].(map[string]any)
	if line["state"] != float64(1) || line["desc"] != "即将到站" {
		t.Fatalf("fallback did not update line state: %+v", line)
	}
	if bus := buses[0].(map[string]any); bus["distanceToSc"] != float64(120) {
		t.Fatalf("fallback vehicle fields were altered: %+v", bus)
	}
}

func TestLineDetailSkipsFallback(t *testing.T) {
	for _, tc := range []struct {
		name     string
		cityID   string
		buses    string
		wantTime int32
	}{
		{"shaoguan never calls timeTable", "241", `[]`, 0},
		{"existing vehicles skip timeTable", "027", `[{"x":1}]`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var timeCalls atomic.Int32
			client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/bus/line!encryptedLineDetail.action":
					respondJSONR(w, `{"line":{"state":-5,"desc":"暂无车辆"},"buses":`+tc.buses+
						`,"predictionText":"暂无车辆","depDesc":"","targetOrder":0,"realData":false}`)
				case "/api/bus/line!timeTable.action":
					timeCalls.Add(1)
					respondJSONR(w, `{"buses":[{"x":1}],"targetOrder":6,"line":{"state":1,"desc":"即将到站"}}`)
				}
			}), Options{})
			detail, err := client.GetLineDetail(context.Background(), LineDetailInput{
				LineID: "L1", LineName: "38", Direction: "0", TargetOrder: "0", CityID: tc.cityID,
			})
			if err != nil {
				t.Fatal(err)
			}
			if timeCalls.Load() != tc.wantTime {
				t.Fatalf("timeTable calls = %d, want %d", timeCalls.Load(), tc.wantTime)
			}
			if detail["predictionText"] != "暂无车辆" || detail["targetOrder"] != float64(0) {
				t.Fatalf("static detail was modified: %+v", detail)
			}
		})
	}
}

func TestLineDetailFallbackFailureKeepsStaticDetail(t *testing.T) {
	client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/bus/line!timeTable.action" {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		respondJSONR(w, `{"line":{"state":-5,"desc":"暂无车辆"},"buses":[],"predictionText":"暂无车辆",`+
			`"depDesc":"","targetOrder":0,"realData":false}`)
	}), Options{})
	detail, err := client.GetLineDetail(context.Background(), LineDetailInput{
		LineID: "L1", LineName: "38", Direction: "0", TargetOrder: "0", CityID: "027",
	})
	if err != nil {
		t.Fatal(err)
	}
	line, _ := detail["line"].(map[string]any)
	if detail["predictionText"] != "暂无车辆" || detail["targetOrder"] != float64(0) || line["state"] != float64(-5) {
		t.Fatalf("static detail changed after fallback failure: %+v", detail)
	}
}

func TestHTTPErrorIsSanitizedAndNon00Fails(t *testing.T) {
	client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/bus/line!lineRoute.action" {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		respond(w, `{"jsonr":{"status":"01","errmsg":"bad"}}`)
	}), Options{})
	_, err := client.GetLineRoute(context.Background(), "L1", "241")
	if err == nil {
		t.Fatal("expected an HTTP error")
	}
	if text := err.Error(); strings.Contains(text, "browser_test") || strings.Contains(text, "24.813761") || strings.Contains(text, "lineId") {
		t.Fatalf("error leaked request details: %s", text)
	}
	if !strings.Contains(err.Error(), "HTTP 502") {
		t.Fatalf("error should expose only status/path, got %s", err)
	}
	if _, err := client.ListCityLines(context.Background(), "241"); err == nil || !strings.Contains(err.Error(), "non-00") {
		t.Fatalf("expected non-00 failure, got %v", err)
	}
}

func TestUpstreamRedirectIsNotFollowed(t *testing.T) {
	var targetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		respondJSONR(w, `{}`)
	}))
	t.Cleanup(target.Close)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	t.Cleanup(server.Close)
	zero := 0
	client, err := NewClient(Options{BaseURL: server.URL, APIBaseURL: server.URL, Retries: &zero, UserID: "browser_test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.ListCityLines(context.Background(), "241"); err == nil {
		t.Fatal("expected redirect response to fail")
	}
	if targetHits.Load() != 0 {
		t.Fatal("redirect target was requested")
	}
}

func TestBaseURLOptions(t *testing.T) {
	zero := 0
	negative := -1
	for _, options := range []Options{
		{BaseURL: "http://example.test"},
		{BaseURL: "https://example.test/path"},
		{BaseURL: "https://example.test/?x=1"},
		{BaseURL: "https://user:pass@example.test"},
		{APIBaseURL: "ftp://example.test"},
		{Retries: &negative},
	} {
		if _, err := NewClient(options); err == nil {
			t.Errorf("accepted invalid options %+v", options)
		}
	}
	if _, err := NewClient(Options{BaseURL: "http://127.0.0.1:9911", APIBaseURL: "http://localhost:9911", Retries: &zero, UserID: "browser_test"}); err != nil {
		t.Fatalf("rejected loopback test origins: %v", err)
	}
}
