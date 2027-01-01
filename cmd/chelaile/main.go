package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	webassets "github.com/holll/chelaile-open/apps/web"
	"github.com/holll/chelaile-open/internal/chelaile"
	"github.com/holll/chelaile-open/internal/gateway"
	"github.com/holll/chelaile-open/internal/transit"
	"github.com/holll/chelaile-open/internal/webui"
)

func main() {
	if len(os.Args) > 1 {
		if len(os.Args) == 3 && (os.Args[1] == "admin-create" || os.Args[1] == "admin-reset-password") {
			if err := setAdminPassword(os.Args[2], os.Stdin, os.Stderr, os.Args[1] == "admin-reset-password"); err != nil {
				log.Fatal(err)
			}
			return
		}
		log.Fatal("用法: chelaile [admin-create|admin-reset-password 用户名]；密码由终端隐藏输入或标准输入提供")
	}
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

// configureDataSource selects the gateway data source. chelaile is the default;
// authorized remains available only when CHELAILE_DATA_URL is configured.
func configureDataSource(cfg *gateway.Config) error {
	dataURL := os.Getenv("CHELAILE_DATA_URL")
	dataToken := os.Getenv("CHELAILE_DATA_TOKEN")
	if dataURL == "" && dataToken != "" {
		return errors.New("设置 CHELAILE_DATA_TOKEN 前需设置 CHELAILE_DATA_URL")
	}
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("CHELAILE_DATA_MODE")))
	baseURL := os.Getenv("CHELAILE_BASE_URL")
	apiBaseURL := os.Getenv("CHELAILE_API_BASE_URL")
	switch {
	case dataURL != "":
		if mode != "" && mode != gateway.DataModeAuthorized {
			return errors.New("CHELAILE_DATA_URL 与 CHELAILE_DATA_MODE 冲突")
		}
		if baseURL != "" || apiBaseURL != "" {
			return errors.New("CHELAILE_BASE_URL 或 CHELAILE_API_BASE_URL 仅可用于 chelaile 模式")
		}
		endpoint, err := gateway.NewEndpoint(dataURL)
		if err != nil {
			return fmt.Errorf("CHELAILE_DATA_URL: %w", err)
		}
		cfg.Source = gateway.AuthorizedSource(endpoint, dataToken)
		cfg.DataMode = gateway.DataModeAuthorized
	case mode == "" || mode == gateway.DataModeChelaile:
		client, err := chelaile.NewClient(chelaile.Options{BaseURL: baseURL, APIBaseURL: apiBaseURL})
		if err != nil {
			return fmt.Errorf("真实数据源配置: %w", err)
		}
		cfg.Source = transit.NewChelaile(client, transit.ChelaileOptions{})
		cfg.DataMode = gateway.DataModeChelaile
	case mode == gateway.DataModeAuthorized:
		return errors.New("设置 CHELAILE_DATA_MODE=authorized 前需设置 CHELAILE_DATA_URL")
	case mode == "demo":
		return errors.New("CHELAILE_DATA_MODE=demo 已移除，请使用 chelaile（默认）或 authorized")
	default:
		return fmt.Errorf("未知的 CHELAILE_DATA_MODE: %s", mode)
	}
	return nil
}

func run() error {
	gin.SetMode(gin.ReleaseMode)
	staticDir := os.Getenv("CHELAILE_WEB_DIR")
	assets := webassets.Embedded()
	if staticDir != "" {
		root, err := os.OpenRoot(staticDir)
		if err != nil {
			return fmt.Errorf("打开网页静态目录失败（CHELAILE_WEB_DIR）: %w", err)
		}
		defer root.Close()
		assets = root.FS()
	}
	web, err := webui.New(assets)
	if err != nil {
		return fmt.Errorf("初始化网页静态目录失败: %w", err)
	}

	store, err := openAccounts()
	if err != nil {
		return err
	}
	defer store.Close()
	ready, err := store.HasAdmin()
	if err != nil {
		return fmt.Errorf("检查管理员账号: %w", err)
	}
	if !ready {
		return errors.New("请先运行 chelaile admin-create 用户名 初始化管理员（密码由标准输入传入）")
	}
	cfg := gateway.Config{Web: web, Accounts: store, PublicOrigin: os.Getenv("CHELAILE_PUBLIC_ORIGIN")}
	if err := configureDataSource(&cfg); err != nil {
		return err
	}
	if pushURL := os.Getenv("CHELAILE_PUSH_URL"); pushURL != "" {
		cfg.Push, err = gateway.NewEndpoint(pushURL)
		if err != nil {
			return fmt.Errorf("CHELAILE_PUSH_URL: %w", err)
		}
	}
	router, err := gateway.New(cfg)
	if err != nil {
		return err
	}
	addr := os.Getenv("CHELAILE_LISTEN")
	if addr == "" {
		addr = "127.0.0.1:8787"
	}
	srv := &http.Server{
		Addr: addr, Handler: router,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		// 真实源单次请求最长 12 秒并重试 2 次（含退避），写入超时需覆盖整条链路。
		WriteTimeout: 40 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	closed := make(chan error, 1)
	go func() { closed <- srv.ListenAndServe() }()
	log.Printf("Gin 监听 %s（数据源模式：%s，已配置后台提醒：%t）", addr, cfg.DataMode, cfg.Push != nil)
	select {
	case err := <-closed:
		return err
	case <-ctx.Done():
		stop()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdown); err != nil {
			return err
		}
		if err := <-closed; !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}
