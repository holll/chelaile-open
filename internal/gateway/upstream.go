package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/holll/chelaile-open/internal/transit"
)

const maxResponseBytes = 4 << 20

// Endpoint is an operator-configured origin, never selected by API callers.
type Endpoint struct {
	origin url.URL
	client *http.Client
}

func NewEndpoint(raw string) (*Endpoint, error) {
	u, err := parseOrigin(raw)
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.MaxConnsPerHost = 8
	return &Endpoint{origin: u, client: &http.Client{
		Transport:     transport,
		Timeout:       8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func parseOrigin(raw string) (url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.Hostname() == "" || u.User != nil || u.RawPath != "" ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return url.URL{}, errors.New("必须提供不带路径、查询、片段或凭据的服务 origin")
	}
	if u.Scheme != "https" {
		host := u.Hostname()
		if u.Scheme != "http" || (host != "localhost" && !net.ParseIP(host).IsLoopback()) {
			return url.URL{}, errors.New("服务 origin 必须使用 HTTPS（本机回环测试除外）")
		}
	}
	u.Path = ""
	return *u, nil
}

type upstreamEnvelope struct {
	OK   *bool           `json:"ok"`
	Data json.RawMessage `json:"data"`
}

func (e *Endpoint) request(ctx context.Context, method, path string, query url.Values, body []byte, authorization string) (int, json.RawMessage, upstreamEnvelope, string, error) {
	u := e.origin
	u.Path = path
	u.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return 0, nil, upstreamEnvelope{}, "", transit.ErrUnavailable
	}
	req.Header.Set("Accept", "application/json")
	if len(body) != 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	res, err := e.client.Do(req)
	if err != nil {
		return 0, nil, upstreamEnvelope{}, "", transit.ErrUnavailable
	}
	defer res.Body.Close()
	status := res.StatusCode
	if (status >= 300 && status < 400) || status >= 500 || status < 200 {
		return 0, nil, upstreamEnvelope{}, "", transit.ErrUnavailable
	}
	if method == http.MethodHead || status == http.StatusNoContent {
		return status, nil, upstreamEnvelope{}, "", nil
	}
	mimeType, _, mimeErr := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if mimeErr != nil || mimeType != "application/json" {
		return 0, nil, upstreamEnvelope{}, "", transit.ErrUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	var envelope upstreamEnvelope
	if err != nil || len(data) > maxResponseBytes || json.Unmarshal(data, &envelope) != nil || envelope.OK == nil {
		return 0, nil, upstreamEnvelope{}, "", transit.ErrUnavailable
	}
	return status, data, envelope, res.Header.Get("Retry-After"), nil
}

type authorizedSource struct {
	endpoint *Endpoint
	token    string
}

// AuthorizedSource consumes a normalized /api source that the operator has permission to use.
// It never accepts an origin, credential or arbitrary URL from the browser.
func AuthorizedSource(endpoint *Endpoint, token string) transit.Source {
	return &authorizedSource{endpoint: endpoint, token: token}
}

func (s *authorizedSource) Query(ctx context.Context, req transit.Request) (any, error) {
	var path string
	switch req.Resource {
	case "cities", "locate", "lines":
		path = "/api/" + req.Resource
	case "nearby-lines":
		path = "/api/nearby/lines"
	case "nearby-stations":
		path = "/api/nearby/stations"
	case "line-route", "line-detail", "station-detail":
		if !validID(req.ID) {
			return nil, transit.ErrNotFound
		}
		switch req.Resource {
		case "line-route":
			path = "/api/line/" + req.ID + "/route"
		case "line-detail":
			path = "/api/line/" + req.ID + "/detail"
		case "station-detail":
			path = "/api/station/" + req.ID
		}
	default:
		return nil, transit.ErrNotFound
	}
	auth := ""
	if s.token != "" {
		auth = "Bearer " + s.token
	}
	status, _, envelope, _, err := s.endpoint.request(ctx, http.MethodGet, path, req.Query, nil, auth)
	if err != nil {
		return nil, err
	}
	if status == http.StatusNotFound {
		return nil, transit.ErrNotFound
	}
	if status == http.StatusTooManyRequests {
		return nil, ErrSourceBusy
	}
	if status != http.StatusOK || envelope.OK == nil || !*envelope.OK || len(envelope.Data) == 0 || bytes.Equal(envelope.Data, []byte("null")) {
		return nil, fmt.Errorf("%w: invalid response", transit.ErrUnavailable)
	}
	return envelope.Data, nil
}
