package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestAccountAccessAndInvitation(t *testing.T) {
	store, admin := testAccounts(t)
	r := rawTestRouter(t, stubSource{}, nil, store)
	for _, item := range []struct{ method, path string }{
		{"GET", "/api/cities"}, {"HEAD", "/api/cities"}, {"GET", "/api/health"},
		{"GET", "/api/nearby/stations?lat=0&lng=0"}, {"GET", "/api/reminders"},
		{"POST", "/api/client/register"}, {"DELETE", "/api/reminders/example"}, {"GET", "/api/account/session"},
	} {
		w := request(t, r, item.method, item.path, nil, "", http.StatusUnauthorized)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("caching enabled for %s", item.path)
		}
	}
	request(t, r, "GET", "/", nil, "", 200)
	post := map[string]string{"Origin": "https://app.example.test", "Content-Type": "application/json"}
	cross := map[string]string{"Origin": "https://other.example.test", "Content-Type": "application/json"}
	loginBody := `{"username":"test-admin","password":"` + testPassword + `"}`
	request(t, r, "POST", "/api/account/login", cross, loginBody, 403)
	request(t, r, "POST", "/api/account/login", map[string]string{"Sec-Fetch-Site": "cross-site", "Content-Type": "application/json"}, loginBody, 403)
	request(t, r, "POST", "/api/account/login", nil, loginBody, 415)
	request(t, r, "POST", "/api/account/login", post, `null`, 400)
	request(t, r, "POST", "/api/account/login", post, `{"username":"test-admin","password":"bad"}`, 401)
	request(t, r, "POST", "/api/account/invites", post, `{}`, 401)
	request(t, r, "POST", "/api/account/register", post, `{"username":"regular","password":"`+testPassword+`"}`, 410)
	out := request(t, r, "POST", "/api/account/login", post, loginBody, 200)
	cookies := out.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "__Host-chelaile-session" || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].Domain != "" || cookies[0].Path != "/" || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("wrong HTTPS session cookie: %+v", cookies)
	}
	if strings.Contains(out.Body.String(), cookies[0].Value) {
		t.Fatal("raw session returned in JSON")
	}
	post["Cookie"] = cookies[0].Name + "=" + cookies[0].Value
	request(t, r, "GET", "/api/cities", post, "", 200)
	post["X-Chelaile-Account"] = "unexpected"
	request(t, r, "GET", "/api/cities", post, "", 401)
	request(t, r, "POST", "/api/account/logout", post, `{}`, 401)
	post["X-Chelaile-Account"] = admin.ID
	invite := request(t, r, "POST", "/api/account/invites", post, `{}`, 200)
	var envelope struct{ Data struct{ Path string } }
	if err := json.Unmarshal(invite.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	_, query, ok := strings.Cut(envelope.Data.Path, "/#/register?")
	if !ok {
		t.Fatal("invite must put the secret in a fragment")
	}
	q, err := url.ParseQuery(query)
	if err != nil || q.Get("invite") == "" {
		t.Fatal("missing invite")
	}
	register := func(username string) string {
		body, _ := json.Marshal(map[string]any{"username": username, "password": testPassword, "invite": q.Get("invite")})
		return string(body)
	}
	newUser := map[string]string{"Content-Type": "application/json"}
	request(t, r, "POST", "/api/account/register", newUser, register("test-admin"), 409)
	result := request(t, r, "POST", "/api/account/register", newUser, register("test-member"), 200)
	if !strings.Contains(result.Body.String(), `"admin":false`) {
		t.Fatalf("unexpected member identity: %s", result.Body)
	}
	cookie := result.Result().Cookies()[0]
	newUser["Cookie"] = cookie.Name + "=" + cookie.Value
	request(t, r, "POST", "/api/account/invites", newUser, `{}`, 403)
	request(t, r, "POST", "/api/account/register", newUser, register("reuse-member"), 410)
	request(t, r, "GET", "/api/cities", newUser, "", 200)
	out = request(t, r, "POST", "/api/account/logout", newUser, `{}`, 200)
	if got := out.Result().Cookies(); len(got) != 1 || got[0].MaxAge >= 0 || got[0].Name != cookie.Name || !got[0].Secure {
		t.Fatalf("logout did not expire session cookie: %+v", got)
	}
	request(t, r, "GET", "/api/cities", newUser, "", 401)
	request(t, r, "GET", "/api/cities", post, "", 200)
}

func TestGatewayPushCredentialBelongsToAccount(t *testing.T) {
	store, admin := testAccounts(t)
	var called atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/client/register":
			io.WriteString(w, `{"ok":true,"data":{"clientId":"mock","token":"token-first"}}`)
		case "/api/client/refresh":
			io.WriteString(w, `{"ok":true,"data":{"clientId":"mock","token":"token-refreshed"}}`)
		case "/api/reminders":
			io.WriteString(w, `{"ok":true,"data":{"reminders":[]}}`)
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
	}))
	defer upstream.Close()
	endpoint, err := NewEndpoint(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	r := rawTestRouter(t, stubSource{}, endpoint, store)
	headersFor := func(id string) map[string]string {
		t.Helper()
		s, _, err := store.CreateSession(id)
		if err != nil {
			t.Fatal(err)
		}
		return map[string]string{"Content-Type": "application/json", "Cookie": "__Host-chelaile-session=" + s}
	}
	invite, _, err := store.IssueInvite(admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	member, err := store.Register(invite, "member", testPassword)
	if err != nil {
		t.Fatal(err)
	}
	a, b := headersFor(admin.ID), headersFor(member.ID)
	request(t, r, "POST", "/api/client/register", nil, `{}`, 401)
	request(t, r, "POST", "/api/client/register", a, `{}`, 200)
	a["Authorization"] = "Bearer token-first"
	b["Authorization"] = a["Authorization"]
	request(t, r, "GET", "/api/reminders", a, "", 200)
	request(t, r, "GET", "/api/reminders", b, "", 401)
	request(t, r, "POST", "/api/client/refresh", b, `{}`, 401)
	request(t, r, "POST", "/api/client/refresh", a, `{}`, 200)
	a["Authorization"] = "Bearer token-refreshed"
	request(t, r, "GET", "/api/reminders", a, "", 200)
	request(t, r, "POST", "/api/client/register", b, `{}`, 502) // Upstream tries to reuse A's token.
	if called.Load() != 5 {
		t.Fatalf("unexpected relayed request count: %d", called.Load())
	}
}

func TestAccountHTTPRestrictedTransportAndRate(t *testing.T) {
	store, _ := testAccounts(t)
	r, err := New(Config{Source: stubSource{}, Accounts: store, Web: http.NotFoundHandler()})
	if err != nil {
		t.Fatal(err)
	}
	login := func(target, remote string, want int) *httptest.ResponseRecorder {
		t.Helper()
		q := httptest.NewRequest("POST", target, strings.NewReader(`{"username":"test-admin","password":"bad"}`))
		q.Header.Set("Content-Type", "application/json")
		q.RemoteAddr = remote
		w := httptest.NewRecorder()
		r.ServeHTTP(w, q)
		if w.Code != want {
			t.Fatalf("login = %d, want %d", w.Code, want)
		}
		return w
	}
	login("http://192.0.2.10/api/account/login", "127.0.0.1:5678", 403)
	login("http://localhost/api/account/login", "192.0.2.20:5678", 403)
	for range 20 {
		login("http://localhost/api/account/login", "127.0.0.1:5678", 401)
	}
	if w := login("http://localhost/api/account/login", "127.0.0.1:9876", 429); w.Header().Get("Retry-After") == "" {
		t.Fatal("rate limit has no retry guidance")
	}
}
