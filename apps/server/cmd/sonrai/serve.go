package main

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"sonrai/internal/config"
	"sonrai/internal/db"
	"sonrai/internal/httpapi"
	"sonrai/internal/model"
	"sonrai/internal/scanner"
	"sonrai/internal/watcher"
)

// runServe：HTTP 服务 + 后台扫描（§4 旅程 1：扫描未结束即可浏览）。
func runServe(cfg *config.Config, logger *slog.Logger, static fs.FS) int {
	warnSelfCheck(cfg, logger)

	database, err := db.Open(cfg.DataDir)
	if err != nil {
		logger.Error("打开数据库失败", "err", err)
		return 1
	}
	defer database.Close()

	srv := httpapi.New(cfg, database, logger, static)
	defer srv.Close()
	// 升级老库：用 SONRAI_SUBSONIC_USER / SONRAI_SUBSONIC_PASSWORD 为既有账号
	// 补写 Subsonic token+salt 所需的加密口令副本（校验主argon2通过后才写入）。
	if u, p := os.Getenv("SONRAI_SUBSONIC_USER"), os.Getenv("SONRAI_SUBSONIC_PASSWORD"); u != "" && p != "" {
		if err := srv.AuthStore().BackfillSubsonicSecret(u, p); err != nil {
			logger.Warn("补写 Subsonic token 凭据失败", "err", err)
		} else {
			logger.Info("已补写 Subsonic token 凭据", "user", u)
		}
	}
	handler := srv.Router()
	if cfg.BaseURL != "" {
		mux := http.NewServeMux()
		mux.Handle(cfg.BaseURL+"/", http.StripPrefix(cfg.BaseURL, handler))
		mux.HandleFunc(cfg.BaseURL, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, cfg.BaseURL+"/", http.StatusFound)
		})
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, cfg.BaseURL+"/", http.StatusFound)
		})
		handler = mux
	}

	httpSrv := &http.Server{
		Addr:              net.JoinHostPort(cfg.Host, fmt.Sprint(cfg.Port)),
		Handler:           withCSRF(withCSP(handler)), // USR-06：CSRF 同源 + 安全头
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// LIB-02 / DEP-14：fsnotify 事件监听 + 挂载探测 + 轮询降级
	if cfg.WatchEnabled {
		wm := watcher.New(database, cfg, logger, srv.Scanner())
		wm.Start(ctx)
		defer wm.Stop()
		srv.WithWatcher(wm)
	}

	if cfg.ScanOnStart {
		go periodicScan(ctx, cfg, database, logger)
	}
	if cfg.ScanInterval > 0 {
		go func() {
			t := time.NewTicker(cfg.ScanInterval)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					scanAll(cfg, database, logger, "incremental", 0)
				}
			}
		}()
	}

	logger.Info("sonrai starting", "version", Version, "addr", httpSrv.Addr, "dataDir", cfg.DataDir,
		"baseURL", cfg.BaseURL, "transcodeSlots", cfg.TranscodeMaxConcurrency, "go", runtime.Version())

	initBanner(cfg, database, logger)

	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutting down")
	case err := <-errCh:
		logger.Error("http server failed", "err", err)
		return 1
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	return 0
}

// initBanner：首启提示（DEP-18）。
func initBanner(cfg *config.Config, database *sql.DB, logger *slog.Logger) {
	if init, err := db.IsInitialized(database); err == nil && !init {
		logger.Info("首次启动：打开向导完成初始化", "url", fmt.Sprintf("http://localhost:%d", cfg.Port))
	}
}

// warnSelfCheck：DEP-09 启动自检（路径可读、FFmpeg 可用、数据目录可写、端口空闲）。
func warnSelfCheck(cfg *config.Config, logger *slog.Logger) {
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		logger.Warn("自检：数据目录不可写", "path", cfg.DataDir, "err", err)
	}
	if !existsInPath(cfg.FFmpegPath) || !existsInPath(cfg.FFprobePath) {
		logger.Warn("自检：FFmpeg/FFprobe 不可用 —— 扫描与转码将失败（DEP-03 镜像已内置）",
			"ffmpeg", cfg.FFmpegPath, "ffprobe", cfg.FFprobePath)
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(cfg.Host, fmt.Sprint(cfg.Port)))
	if err != nil {
		logger.Warn("自检：端口不可用", "port", cfg.Port, "err", err)
	} else {
		_ = ln.Close()
	}
	for _, l := range cfg.Libraries {
		if _, err := os.Stat(l.Path); err != nil {
			logger.Warn("自检：配置的库目录不可读", "path", l.Path, "err", err)
		}
	}
}

func existsInPath(bin string) bool {
	if strings.ContainsAny(bin, "/") {
		_, err := os.Stat(bin)
		return err == nil
	}
	_, err := exec.LookPath(bin)
	return err == nil
}

// periodicScan：启动后按配置库自动扫描一次（首启向导创建库后由 httpapi 直接触发）。
func periodicScan(ctx context.Context, cfg *config.Config, database *sql.DB, logger *slog.Logger) {
	libs, err := model.ListLibraries(database)
	if err != nil || len(libs) == 0 {
		return
	}
	mode := "full"
	for _, l := range libs {
		if l.LastScanAt > 0 {
			mode = "incremental"
		}
	}
	go scanAll(cfg, database, logger, mode, 0)
}

func scanAll(cfg *config.Config, database *sql.DB, logger *slog.Logger, mode string, onlyLib int64) {
	libs, err := model.ListLibraries(database)
	if err != nil {
		logger.Warn("扫描：读取库失败", "err", err)
		return
	}
	sc := scanner.New(database, cfg, logger)
	for _, l := range libs {
		if onlyLib != 0 && l.ID != onlyLib {
			continue
		}
		sc.ScanLibrary(l, mode)
	}
}
