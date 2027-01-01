package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/holll/chelaile-open/internal/accounts"
)

var upgradeID = regexp.MustCompile(`^[0-9a-f]{32}$`)

func pushHandler(endpoint *Endpoint, publicOrigin string, store *accounts.Store) gin.HandlerFunc {
	return func(c *gin.Context) {
		if endpoint == nil {
			fail(c, 503, "未配置后台提醒服务，可使用前台提醒")
			return
		}
		req := c.Request
		origin := publicOrigin
		if origin == "" {
			origin = originFor(req)
		}
		if values := req.Header.Values("Origin"); len(values) > 0 && (len(values) != 1 || values[0] != origin) {
			fail(c, 403, "仅支持同源请求")
			return
		}
		path := c.FullPath()
		if id := c.Param("id"); id != "" {
			if !validID(id) || (strings.HasPrefix(path, "/api/reminder-upgrades/") && !upgradeID.MatchString(id)) {
				fail(c, 400, "无效标识")
				return
			}
			path = strings.Replace(path, ":id", id, 1)
		}
		if req.URL.RawQuery != "" {
			fail(c, 400, "提醒接口不接受查询参数")
			return
		}
		var body []byte
		if req.Method == http.MethodPost {
			media, _, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
			if err != nil || media != "application/json" {
				fail(c, 415, "需要 JSON 请求")
				return
			}
			body, err = io.ReadAll(http.MaxBytesReader(c.Writer, req.Body, 32<<10))
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				fail(c, 413, "请求体过大")
				return
			}
			body = bytes.TrimSpace(body)
			if err != nil || len(body) == 0 || body[0] != '{' || !json.Valid(body) {
				fail(c, 400, "无效 JSON 请求")
				return
			}
		}
		user := currentAccount(c)
		var auth string
		if path != "/api/client/register" && path != "/api/push/vapid-public-key" {
			if values := req.Header.Values("Authorization"); len(values) == 1 && len(values[0]) <= 4096 && strings.HasPrefix(values[0], "Bearer ") {
				auth = values[0]
			}
			if auth == "" {
				fail(c, 401, "需要客户端身份凭据")
				return
			}
			owned, err := store.OwnsPushToken(user.ID, strings.TrimPrefix(auth, "Bearer "))
			if errors.Is(err, accounts.ErrInvalidInput) {
				fail(c, 401, "客户端身份凭据已失效")
				return
			}
			if err != nil {
				fail(c, 503, "暂时无法核对客户端身份")
				return
			}
			if !owned {
				fail(c, 401, "客户端身份凭据已失效")
				return
			}
		}
		status, raw, envelope, retryAfter, err := endpoint.request(req.Context(), req.Method, path, nil, body, auth)
		if err != nil {
			fail(c, 502, "后台提醒服务暂不可用")
			return
		}
		if status >= 200 && status < 300 && (path == "/api/client/register" || path == "/api/client/refresh") {
			var credential struct {
				ClientID string `json:"clientId"`
				Token    string `json:"token"`
			}
			if envelope.OK == nil || !*envelope.OK || json.Unmarshal(envelope.Data, &credential) != nil || credential.ClientID == "" || credential.Token == "" || len(credential.Token) > 4096 || strings.ContainsAny(credential.Token, " \t\r\n") {
				fail(c, 502, "后台提醒服务返回了无效凭据")
				return
			}
			if err := store.BindPushToken(user.ID, credential.Token); err != nil {
				fail(c, 502, "无法绑定后台提醒凭据")
				return
			}
		}
		if status == http.StatusTooManyRequests && retryAfter != "" {
			c.Header("Retry-After", retryAfter)
		}
		if status == http.StatusNoContent || req.Method == http.MethodHead {
			c.Status(status)
			return
		}
		c.Data(status, "application/json; charset=utf-8", raw)
	}
}
