package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/holll/chelaile-open/internal/accounts"
	"github.com/holll/chelaile-open/internal/transit"
)

type stubSource struct{}

func (stubSource) Query(_ context.Context, req transit.Request) (any, error) {
	if req.ID == "missing" {
		return nil, transit.ErrNotFound
	}
	switch req.Resource {
	case "cities":
		return []map[string]string{{"cityId": "test-city"}}, nil
	case "locate":
		return map[string]any{"name": "测试城市", "city": map[string]string{"cityId": "test-city"}}, nil
	case "lines":
		return []map[string]string{{"lineId": "test-line"}}, nil
	case "nearby-lines":
		return map[string]any{"nearLines": []any{}}, nil
	case "nearby-stations":
		return map[string]any{"nearStations": []any{}}, nil
	case "line-route":
		return map[string]any{"stations": []any{}}, nil
	case "line-detail":
		return map[string]any{"realData": false}, nil
	case "station-detail":
		return map[string]any{"stationList": []any{}}, nil
	default:
		return nil, transit.ErrNotFound
	}
}

const testPassword = "a Synthetic account password 9"

func testAccounts(t *testing.T) (*accounts.Store, accounts.User) {
	t.Helper()
	store, err := accounts.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	admin, err := store.BootstrapAdmin("test-admin", testPassword)
	if err != nil {
		t.Fatal(err)
	}
	return store, admin
}

func rawTestRouter(t *testing.T, source transit.Source, push *Endpoint, store *accounts.Store) http.Handler {
	t.Helper()
	r, err := New(Config{Source: source, Push: push, PublicOrigin: "https://app.example.test", Accounts: store, Web: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "static sentinel")
	})})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func testRouter(t *testing.T, source transit.Source, push *Endpoint) http.Handler {
	t.Helper()
	store, admin := testAccounts(t)
	token, _, err := store.CreateSession(admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.BindPushToken(admin.ID, "browser-token"); err != nil {
		t.Fatal(err)
	}
	raw := rawTestRouter(t, source, push, store)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.AddCookie(&http.Cookie{Name: "__Host-chelaile-session", Value: token})
		raw.ServeHTTP(w, r)
	})
}

func request(t *testing.T, h http.Handler, method, path string, headers map[string]string, body string, want int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s = %d want %d: %s", method, path, w.Code, want, w.Body)
	}
	return w
}

func TestSourceRoutes(t *testing.T) {
	r := testRouter(t, stubSource{}, nil)
	for path, key := range map[string]string{
		"/api/health": `"dataMode":"chelaile"`, "/api/cities": `"test-city"`,
		"/api/locate?lat=0&lng=0": `"test-city"`, "/api/lines?cityId=test-city&q=2&limit=1": `"test-line"`,
		"/api/nearby/lines?lat=0&lng=0": `"nearLines"`, "/api/nearby/stations?lat=0&lng=0": `"nearStations"`,
		"/api/line/test-line/route": `"stations"`, "/api/line/test-line/detail?targetOrder=2": `"realData":false`,
		"/api/station/test-stop-center": `"stationList"`,
	} {
		w := request(t, r, "GET", path, nil, "", 200)
		if !json.Valid(w.Body.Bytes()) || !strings.Contains(w.Body.String(), key) || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("invalid response for %s: %v %s", path, w.Header(), w.Body)
		}
	}
	if out := request(t, r, "HEAD", "/api/cities", nil, "", 200); out.Body.Len() != 0 {
		t.Fatal("HEAD sent a body")
	}
	if out := request(t, r, "GET", "/", nil, "", 200); out.Body.String() != "static sentinel" || out.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("wrong static routing or headers: %v %s", out.Header(), out.Body)
	}
	for _, path := range []string{"/api", "/api/missing", "/api/line/missing/route"} {
		w := request(t, r, "GET", path, nil, "", 404)
		if !json.Valid(w.Body.Bytes()) {
			t.Fatal("API error routed to static handler")
		}
	}
	request(t, r, "POST", "/api/cities", nil, "", 405)
	request(t, r, "GET", "/api/cities", map[string]string{"Sec-Fetch-Site": "cross-site"}, "", 403)
	request(t, r, "GET", "/api/push/vapid-public-key", nil, "", 503)
	request(t, r, "GET", "/api/line/test-line/detail?lineId=test-line&targetOrder=2&lat=24.8&lng=113.5", nil, "", 200)
	request(t, r, "GET", "/api/line/test-line/detail?lineId=other-line", nil, "", 400)
	for _, path := range []string{"/api/locate?lat=0", "/api/locate?lat=91&lng=0", "/api/locate?lat=NaN&lng=0", "/api/lines?limit=101", "/api/lines?q=x&q=y", "/api/lines?url=x", "/api/line/x/detail?lat=0", "/api/station/abc.def"} {
		request(t, r, "GET", path, nil, "", 400)
	}
}

func TestAuthorizedSourceAndRelay(t *testing.T) {
	var called, redirected atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { redirected.Add(1) }))
	defer other.Close()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/lines":
			if r.Header.Get("Authorization") != "Bearer access-token" || r.Header.Get("Cookie") != "" || r.URL.Query().Get("limit") != "40" {
				t.Error("authorized transit service did not get the expected gateway-supplied request")
			}
			io.WriteString(w, `{"ok":true,"data":[{"lineName":"mock-line"}]}`)
		case "/api/cities":
			http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
		case "/api/reminders":
			if r.Header.Get("Authorization") != "Bearer browser-token" || r.Header.Get("Cookie") != "" || r.Header.Get("Origin") != "" {
				t.Error("invalid push request headers")
			}
			w.Header().Set("Set-Cookie", "disallowed=1")
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.WriteHeader(201)
			io.WriteString(w, `{"ok":true,"data":{"reminder":{"id":"mock-reminder"}}}`)
		default:
			t.Errorf("unexpected upstream path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer up.Close()
	endpoint, err := NewEndpoint(up.URL)
	if err != nil {
		t.Fatal(err)
	}
	r := testRouter(t, AuthorizedSource(endpoint, "access-token"), endpoint)
	incoming := map[string]string{"Origin": "https://app.example.test", "Authorization": "Bearer browser-token", "Cookie": "ignore=1", "Content-Type": "application/json"}
	w := request(t, r, "GET", "/api/lines?q=foo", incoming, "", 200)
	if !strings.Contains(w.Body.String(), "mock-line") {
		t.Fatal(w.Body.String())
	}
	request(t, r, "GET", "/api/cities", nil, "", 502)
	if redirected.Load() != 0 {
		t.Fatal("gateway followed an upstream redirect")
	}
	w = request(t, r, "POST", "/api/reminders", incoming, `{"lineId":"mock-line"}`, 201)
	if !strings.Contains(w.Body.String(), "mock-reminder") || w.Header().Get("Set-Cookie") != "" || w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("invalid relayed response: %v %s", w.Header(), w.Body)
	}
	request(t, r, "POST", "/api/reminders", incoming, `{"p":"`+strings.Repeat("a", 33<<10)+`"}`, 413)
	request(t, r, "POST", "/api/reminders", incoming, `[]`, 400)
	request(t, r, "POST", "/api/reminders", map[string]string{"Origin": "https://untrusted.example.test"}, `{}`, 403)
	request(t, r, "GET", "/api/reminders", nil, "", 401)
	request(t, r, "POST", "/api/reminder-upgrades/invalid/claim", incoming, `{}`, 400)
	if called.Load() != 3 {
		t.Fatalf("unexpected upstream count: %d", called.Load())
	}
}

func TestDataModeSelection(t *testing.T) {
	web := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "static sentinel") })
	store, admin := testAccounts(t)
	token, _, err := store.CreateSession(admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, mode, want string
		wantErr          bool
	}{
		{name: "default", want: "chelaile"},
		{name: "chelaile", mode: "chelaile", want: "chelaile"},
		{name: "authorized", mode: "authorized", want: "authorized"},
		{name: "demo removed", mode: "demo", wantErr: true},
		{name: "unknown", mode: "real", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := New(Config{Source: stubSource{}, DataMode: tc.mode, Web: web, Accounts: store, PublicOrigin: "https://app.example.test"})
			if tc.wantErr {
				if err == nil {
					t.Fatal("unsupported data mode must be rejected")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			w := request(t, r, "GET", "/api/health", map[string]string{"Cookie": "__Host-chelaile-session=" + token}, "", 200)
			if !strings.Contains(w.Body.String(), `"dataMode":"`+tc.want+`"`) {
				t.Fatalf("health did not report %s mode: %s", tc.want, w.Body)
			}
		})
	}
	if _, err := New(Config{Source: nil, DataMode: "chelaile", Web: web}); err == nil {
		t.Fatal("missing source must be rejected")
	}
}

func TestEndpointConfiguration(t *testing.T) {
	for _, raw := range []string{"", "//example.test", "http://example.test", "https://user:secret@example.test", "https://example.test/path", "https://example.test/?", "https://example.test/#"} {
		if _, err := NewEndpoint(raw); err == nil {
			t.Errorf("accepted invalid origin %q", raw)
		}
	}
	for _, raw := range []string{"https://example.test/", "http://127.0.0.1:9911", "http://[::1]:9911"} {
		if _, err := NewEndpoint(raw); err != nil {
			t.Errorf("rejected valid origin %q: %v", raw, err)
		}
	}
}
