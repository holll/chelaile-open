package gateway

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/holll/chelaile-open/internal/accounts"
	"github.com/holll/chelaile-open/internal/transit"
)

var ErrSourceBusy = errors.New("transit source is rate limited")
var idPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

const (
	DataModeAuthorized = "authorized"
	DataModeChelaile   = "chelaile"
)

func validID(id string) bool { return idPattern.MatchString(id) }

type Config struct {
	Source       transit.Source
	DataMode     string
	Web          http.Handler
	Push         *Endpoint
	PublicOrigin string
	Accounts     *accounts.Store
}

// New binds the same-origin web app and the finite /api route set to Gin.
func New(cfg Config) (*gin.Engine, error) {
	if cfg.DataMode == "" {
		cfg.DataMode = DataModeChelaile
	}
	if cfg.Source == nil || (cfg.DataMode != DataModeAuthorized && cfg.DataMode != DataModeChelaile) {
		return nil, errors.New("必须配置公交数据源及受支持的模式（chelaile 或 authorized）")
	}
	if cfg.Web == nil {
		return nil, errors.New("必须配置网页托管处理器")
	}
	if cfg.Accounts == nil {
		return nil, errors.New("必须配置网页账户存储")
	}
	var publicOrigin string
	if cfg.PublicOrigin != "" {
		origin, err := parseOrigin(cfg.PublicOrigin)
		if err != nil {
			return nil, err
		}
		publicOrigin = origin.String()
	}
	r := gin.New()
	r.RedirectTrailingSlash = false
	r.HandleMethodNotAllowed = true
	if err := r.SetTrustedProxies(nil); err != nil {
		return nil, err
	}
	r.Use(headers)
	// Do not dump request URLs or headers when a handler fails.
	r.Use(gin.CustomRecoveryWithWriter(io.Discard, func(c *gin.Context, _ any) {
		c.Abort()
		if !c.Writer.Written() {
			fail(c, 500, "服务内部错误")
		}
	}))
	account := &accountHTTP{store: cfg.Accounts, publicOrigin: publicOrigin, workers: make(chan struct{}, 2)}
	api := r.Group("/api", sameOriginAPI)
	account.routes(api)
	business := api.Group("", account.require)
	read := func(path string, handler gin.HandlerFunc) {
		business.GET(path, handler)
		business.HEAD(path, handler)
	}
	read("/health", func(c *gin.Context) {
		ok(c, gin.H{"status": "ok", "time": time.Now().UTC().Format(time.RFC3339Nano),
			"dataMode": cfg.DataMode, "pushConfigured": cfg.Push != nil})
	})
	for _, route := range []struct{ path, resource string }{
		{"/cities", "cities"}, {"/locate", "locate"}, {"/lines", "lines"},
		{"/nearby/lines", "nearby-lines"}, {"/nearby/stations", "nearby-stations"},
		{"/line/:id/route", "line-route"}, {"/line/:id/detail", "line-detail"},
		{"/station/:id", "station-detail"},
	} {
		read(route.path, transitHandler(cfg.Source, route.resource))
	}

	push := pushHandler(cfg.Push, publicOrigin, cfg.Accounts)
	read("/push/vapid-public-key", push)
	business.GET("/reminders", push)
	for _, path := range []string{"/client/register", "/client/refresh", "/push/test", "/push/refresh-subscription", "/reminders", "/reminder-upgrades", "/reminder-upgrades/:id/claim"} {
		business.POST(path, push)
	}
	business.DELETE("/reminders/:id", push)
	business.DELETE("/reminder-upgrades/:id", push)

	r.NoRoute(func(c *gin.Context) {
		if isAPI(c.Request.URL.Path) {
			fail(c, 404, "未知接口")
			return
		}
		// Gin initializes NoRoute to 404; leave final status to the static handler.
		c.Status(http.StatusOK)
		cfg.Web.ServeHTTP(c.Writer, c.Request)
	})
	r.NoMethod(func(c *gin.Context) { fail(c, 405, "不支持此请求方法") })
	return r, nil
}

func isAPI(path string) bool { return path == "/api" || strings.HasPrefix(path, "/api/") }

func headers(c *gin.Context) {
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("X-Frame-Options", "DENY")
	c.Header("Content-Security-Policy", "frame-ancestors 'none'; object-src 'none'; base-uri 'none'; connect-src 'self'")
	c.Header("Cross-Origin-Resource-Policy", "same-origin")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("Permissions-Policy", "geolocation=(self)")
	if isAPI(c.Request.URL.Path) {
		c.Header("Cache-Control", "no-store")
	}
	c.Next()
}

func sameOriginAPI(c *gin.Context) {
	c.Writer.Header().Add("Vary", "Sec-Fetch-Site")
	site := c.GetHeader("Sec-Fetch-Site")
	if site != "" && site != "same-origin" && site != "none" {
		c.Abort()
		fail(c, 403, "仅支持同源请求")
		return
	}
	c.Next()
}

func writeJSON(c *gin.Context, status int, body any) {
	if c.Request.Method == http.MethodHead {
		c.Header("Content-Type", "application/json; charset=utf-8")
		c.Status(status)
		return
	}
	c.JSON(status, body)
}

func ok(c *gin.Context, data any) { writeJSON(c, 200, gin.H{"ok": true, "data": data}) }
func fail(c *gin.Context, status int, msg string) {
	writeJSON(c, status, gin.H{"ok": false, "error": msg})
}

func transitHandler(source transit.Source, resource string) gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.Param("id")
		if id != "" && !validID(id) {
			fail(c, 400, "无效标识")
			return
		}
		query, err := validatedQuery(resource, c.Request.URL.RawQuery)
		if err != nil {
			fail(c, 400, "无效查询参数")
			return
		}
		// Older browser builds sent lineId in both the URL and query. The URL stays canonical.
		if queryID := query.Get("lineId"); queryID != "" {
			if queryID != id {
				fail(c, 400, "线路标识不一致")
				return
			}
			query.Del("lineId")
		}
		data, err := source.Query(c.Request.Context(), transit.Request{Resource: resource, ID: id, Query: query})
		switch {
		case errors.Is(err, transit.ErrNotFound):
			fail(c, 404, "找不到公交数据")
		case errors.Is(err, ErrSourceBusy):
			fail(c, 429, "数据服务请求过多，请稍后重试")
		case err != nil:
			fail(c, 502, "公交数据服务暂不可用")
		default:
			ok(c, data)
		}
	}
}

func originFor(req *http.Request) string {
	scheme := "http"
	if req.TLS != nil {
		scheme = "https"
	}
	return (&url.URL{Scheme: scheme, Host: req.Host}).String()
}
