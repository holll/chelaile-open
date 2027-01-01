package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/holll/chelaile-open/internal/accounts"
)

const accountKey = "chelaile.account"

type accountHTTP struct {
	store        *accounts.Store
	publicOrigin string
	attempts     attemptWindows
	workers      chan struct{}
}

type attemptWindow struct {
	until time.Time
	count int
}

// Bound both password work and limiter memory. Keys use the actual socket IP,
// not caller-controlled forwarding headers.
type attemptWindows struct {
	mu        sync.Mutex
	windows   map[string]attemptWindow
	nextSweep time.Time
}

func (w *attemptWindows) take(key string, max int, now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.windows == nil {
		w.windows = make(map[string]attemptWindow)
	}
	if !now.Before(w.nextSweep) {
		for k, v := range w.windows {
			if !now.Before(v.until) {
				delete(w.windows, k)
			}
		}
		w.nextSweep = now.Add(time.Minute)
	}
	v := w.windows[key]
	if !now.Before(v.until) {
		if v.until.IsZero() && len(w.windows) >= 4096 {
			return false
		}
		v = attemptWindow{until: now.Add(time.Minute)}
	}
	if v.count >= max {
		return false
	}
	v.count++
	w.windows[key] = v
	return true
}

func (a *accountHTTP) origin(req *http.Request) (url.URL, error) {
	if a.publicOrigin != "" {
		return parseOrigin(a.publicOrigin)
	}
	return parseOrigin(originFor(req))
}

func (a *accountHTTP) cookie(req *http.Request) (http.Cookie, error) {
	origin, err := a.origin(req)
	if err != nil {
		return http.Cookie{}, err
	}
	cookie := http.Cookie{Name: "chelaile-session", Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode}
	if origin.Scheme == "https" {
		cookie.Name = "__Host-chelaile-session"
		cookie.Secure = true
	} else {
		// Plain HTTP must not become a LAN login endpoint when no HTTPS proxy is configured.
		host, _, splitErr := net.SplitHostPort(req.RemoteAddr)
		if splitErr != nil || !net.ParseIP(host).IsLoopback() {
			return http.Cookie{}, errors.New("非回环请求需要 HTTPS")
		}
	}
	return cookie, nil
}

func (a *accountHTTP) mutation(c *gin.Context) {
	origin, err := a.origin(c.Request)
	if err != nil {
		c.Abort()
		fail(c, http.StatusForbidden, "请通过 HTTPS 访问（本机回环除外）")
		return
	}
	if _, err := a.cookie(c.Request); err != nil {
		c.Abort()
		fail(c, http.StatusForbidden, "请通过 HTTPS 访问（本机回环除外）")
		return
	}
	if values := c.Request.Header.Values("Origin"); len(values) > 0 && (len(values) != 1 || values[0] != origin.String()) {
		c.Abort()
		fail(c, http.StatusForbidden, "仅支持同源请求")
		return
	}
	media, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || media != "application/json" {
		c.Abort()
		fail(c, http.StatusUnsupportedMediaType, "需要 JSON 请求")
		return
	}
	c.Next()
}

func decodeAccountBody(c *gin.Context, dst any) bool {
	r := http.MaxBytesReader(c.Writer, c.Request.Body, 8<<10)
	decoder := json.NewDecoder(r)
	decoder.DisallowUnknownFields()
	var raw json.RawMessage
	err := decoder.Decode(&raw)
	if err == nil {
		if extra := decoder.Decode(new(json.RawMessage)); extra != io.EOF {
			if extra == nil {
				err = errors.New("unexpected JSON value")
			} else {
				err = extra
			}
		} else if len(raw) == 0 || raw[0] != '{' {
			err = errors.New("expected JSON object")
		} else {
			decoder = json.NewDecoder(bytes.NewReader(raw))
			decoder.DisallowUnknownFields()
			err = decoder.Decode(dst)
		}
	}
	if err == nil {
		return true
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		fail(c, http.StatusRequestEntityTooLarge, "请求体过大")
	} else {
		fail(c, http.StatusBadRequest, "无效 JSON 请求")
	}
	return false
}

func (a *accountHTTP) require(c *gin.Context) {
	cookie, err := a.cookie(c.Request)
	if err != nil {
		c.Abort()
		fail(c, http.StatusForbidden, "请通过 HTTPS 访问（本机回环除外）")
		return
	}
	session, err := c.Request.Cookie(cookie.Name)
	if err != nil {
		denySession(c, "请先登录")
		return
	}
	user, err := a.store.Session(session.Value)
	if err != nil {
		if errors.Is(err, accounts.ErrInvalidSession) {
			denySession(c, "登录已失效，请重新登录")
		} else {
			c.Abort()
			fail(c, http.StatusServiceUnavailable, "暂时无法验证登录状态")
		}
		return
	}
	// A stale PWA tab must not silently use a different account's cookie after a switch.
	if ids := c.Request.Header.Values("X-Chelaile-Account"); len(ids) > 0 && (len(ids) != 1 || ids[0] != user.ID) {
		denySession(c, "登录账号已变更，请刷新页面")
		return
	}
	c.Set(accountKey, user)
	c.Next()
}

func denySession(c *gin.Context, message string) {
	c.Abort()
	c.Header("X-Chelaile-Session", "required")
	fail(c, http.StatusUnauthorized, message)
}

func currentAccount(c *gin.Context) accounts.User {
	v, _ := c.Get(accountKey)
	user, _ := v.(accounts.User)
	return user
}

func limited(c *gin.Context) {
	c.Header("Retry-After", "60")
	fail(c, http.StatusTooManyRequests, "操作太频繁，请稍后重试")
}

func (a *accountHTTP) credentials(c *gin.Context, register bool) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Invite   string `json:"invite,omitempty"`
	}
	if !decodeAccountBody(c, &body) {
		return
	}
	now := time.Now()
	if !a.attempts.take("credentials:ip:"+c.RemoteIP(), 20, now) || !a.attempts.take("credentials:all", 120, now) {
		limited(c)
		return
	}
	select {
	case a.workers <- struct{}{}:
		defer func() { <-a.workers }()
	default:
		c.Header("Retry-After", "1")
		fail(c, http.StatusTooManyRequests, "认证服务繁忙，请稍后重试")
		return
	}
	var user accounts.User
	var err error
	if register {
		user, err = a.store.Register(body.Invite, body.Username, body.Password)
	} else {
		user, err = a.store.Authenticate(body.Username, body.Password)
	}
	if err != nil {
		accountFailure(c, err)
		return
	}
	value, expires, err := a.store.CreateSession(user.ID)
	if err != nil {
		if register {
			fail(c, http.StatusServiceUnavailable, "账号已创建，暂时无法登录，请返回登录页重试")
		} else {
			accountFailure(c, err)
		}
		return
	}
	cookie, _ := a.cookie(c.Request) // Already checked by mutation.
	if old, err := c.Request.Cookie(cookie.Name); err == nil && old.Value != value {
		_ = a.store.DeleteSession(old.Value)
	}
	cookie.Value = value
	cookie.Expires = expires
	cookie.MaxAge = max(1, int(time.Until(expires).Seconds()))
	http.SetCookie(c.Writer, &cookie)
	ok(c, user)
}

func accountFailure(c *gin.Context, err error) {
	switch {
	case errors.Is(err, accounts.ErrInvalidCredentials):
		fail(c, http.StatusUnauthorized, "用户名或密码不正确")
	case errors.Is(err, accounts.ErrInvalidInput):
		fail(c, http.StatusBadRequest, "用户名须为 3–32 位字母、数字、点、下划线或短横线，以字母或数字开头；密码至少 15 个字符，最多 1024 字节")
	case errors.Is(err, accounts.ErrUsernameTaken):
		fail(c, http.StatusConflict, "用户名已被使用，请更换后重试")
	case errors.Is(err, accounts.ErrInvalidInvite):
		fail(c, http.StatusGone, "注册链接无效、已过期或已使用，请向管理员索取新链接")
	case errors.Is(err, accounts.ErrForbidden):
		fail(c, http.StatusForbidden, "仅管理员可生成注册链接")
	default:
		fail(c, http.StatusServiceUnavailable, "账户服务暂不可用")
	}
}

func (a *accountHTTP) logout(c *gin.Context) {
	if !decodeAccountBody(c, &struct{}{}) {
		return
	}
	cookie, _ := a.cookie(c.Request)
	if current, err := c.Request.Cookie(cookie.Name); err == nil {
		if ids := c.Request.Header.Values("X-Chelaile-Account"); len(ids) > 0 {
			user, err := a.store.Session(current.Value)
			if err != nil && !errors.Is(err, accounts.ErrInvalidSession) {
				accountFailure(c, err)
				return
			}
			if len(ids) != 1 || (err == nil && ids[0] != user.ID) {
				fail(c, http.StatusUnauthorized, "登录账号已变更，请刷新页面")
				return
			}
		}
		if err := a.store.DeleteSession(current.Value); err != nil && !errors.Is(err, accounts.ErrInvalidSession) {
			accountFailure(c, err)
			return
		}
	}
	cookie.Expires = time.Unix(1, 0)
	cookie.MaxAge = -1
	http.SetCookie(c.Writer, &cookie)
	ok(c, gin.H{})
}

func (a *accountHTTP) invite(c *gin.Context) {
	user := currentAccount(c)
	if !user.Admin {
		accountFailure(c, accounts.ErrForbidden)
		return
	}
	if !decodeAccountBody(c, &struct{}{}) {
		return
	}
	if !a.attempts.take("invite:"+user.ID, 10, time.Now()) {
		limited(c)
		return
	}
	token, expires, err := a.store.IssueInvite(user.ID)
	if err != nil {
		accountFailure(c, err)
		return
	}
	// Fragment keeps the credential out of HTTP request URLs and reverse proxy logs.
	ok(c, gin.H{"path": "/#/register?invite=" + url.QueryEscape(token), "expiresAt": expires})
}

func (a *accountHTTP) routes(r *gin.RouterGroup) {
	group := r.Group("/account")
	group.GET("/session", a.require, func(c *gin.Context) { ok(c, currentAccount(c)) })
	group.POST("/login", a.mutation, func(c *gin.Context) { a.credentials(c, false) })
	group.POST("/register", a.mutation, func(c *gin.Context) { a.credentials(c, true) })
	group.POST("/logout", a.mutation, a.logout)
	group.POST("/invites", a.mutation, a.require, a.invite)
}
