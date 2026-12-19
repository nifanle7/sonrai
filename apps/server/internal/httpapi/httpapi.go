// Package httpapi 提供原生 JSON REST API（API-01，REST 决策见 §13 开放问题 2）。
// 同时承载首启向导（DEP-18）、静态 Web 客户端与健康/指标端点（DEP-12）。
package httpapi

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"sonrai/internal/artwork"
	"sonrai/internal/auth"
	"sonrai/internal/config"
	"sonrai/internal/db"
	"sonrai/internal/enrich"
	"sonrai/internal/events"
	"sonrai/internal/lyrics"
	"sonrai/internal/model"
	"sonrai/internal/norm"
	"sonrai/internal/plugins"
	"sonrai/internal/scanner"
	"sonrai/internal/share"
	"sonrai/internal/stream"
	"sonrai/internal/subsonic"
)

// Version 由构建注入（ldflags）或回退默认。
var Version = "0.3.8"

type Server struct {
	cfg     *config.Config
	db      *sql.DB
	log     *slog.Logger
	auth    *auth.Store
	scan    *scanner.Scanner
	stream  *stream.Engine
	art     *artwork.Store
	enrich  *enrich.Engine // 元数据刮削（LIB-06/10、ABD-14）
	plugins *plugins.Store // 播放样式插件（PLG-01~16）
	static  fs.FS          // 内嵌 Web 客户端

	mu        sync.RWMutex
	nq        map[int64]*NowPlaying // 活跃播放会话（PLA-06）
	progressQ *progressBatcher      // 进度批量合并写（ABD-16）

	startedAt time.Time
	sub       *subsonic.Handler
	watch     statusSource // 可选：监听状态（DEP-14）
	hub       *events.Hub
}

// statusSource 抽象 watcher 状态，避免包循环依赖。
type statusSource interface {
	Status() []map[string]any
}

// WithWatcher 注入监听管理器（serve 启动时调用）。
func (s *Server) WithWatcher(w statusSource) { s.watch = w }

// AuthStore 暴露认证存储，供启动阶段的凭据补齐使用。
func (s *Server) AuthStore() *auth.Store { return s.auth }

// Close 停止后台任务并刷盘（进度零丢失承诺，§11）。
func (s *Server) Close() {
	if s.progressQ != nil {
		s.progressQ.Close()
	}
}

func New(cfg *config.Config, database *sql.DB, log *slog.Logger, static fs.FS) *Server {
	s := &Server{
		cfg: cfg, db: database, log: log, static: static,
		auth:      auth.NewStoreWithDataDir(database, log, cfg.Auth.LoginMaxAttempts, cfg.Auth.LoginWindow, cfg.DataDir),
		scan:      scanner.New(database, cfg, log),
		stream:    stream.NewEngine(cfg, log),
		art:       artwork.NewStore(filepath.Join(cfg.DataDir, "artwork"), cfg.FFmpegPath),
		nq:        map[int64]*NowPlaying{},
		startedAt: time.Now(),
	}
	s.progressQ = newProgressBatcher(database, log, cfg.Progress.BatchWindow)
	s.progressQ.Start()
	if pstore, err := plugins.New(database, cfg.DataDir, plugins.Options{
		MaxPlugins: cfg.Plugins.MaxCount, MaxZipBytes: cfg.Plugins.MaxZipBytes,
		AllowedHosts: cfg.Plugins.AllowedHosts,
	}); err != nil {
		log.Warn("插件存储初始化失败", "err", err)
	} else {
		// 镜像构建期预装的插件：扫描数据目录补登记（不覆盖用户已有状态）。
		if err := pstore.SyncFromDisk(); err != nil {
			log.Warn("预装插件扫描失败", "err", err)
		}
		s.plugins = pstore
	}
	s.sub = subsonic.NewHandler(database, log, s.auth, s.stream, s.art)
	s.hub = events.NewHub(database, log)
	s.scan.PublishEvent = func(typ string, data map[string]any) {
		s.hub.Publish(events.Event{Type: typ, Data: data})
	}
	return s
}

// Hub 暴露事件总线（serve 注入 watcher 后可供 progress flush 发布事件）。
func (s *Server) Hub() *events.Hub { return s.hub }

// Router 组装 HTTP 路由（含 BaseURL 子路径，DEP-13）。
func (s *Server) Router() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", s.hHealth)
	mux.HandleFunc("GET /metrics", s.hMetrics)

	api := http.NewServeMux()
	api.HandleFunc("GET /setup/status", s.hSetupStatus)
	api.HandleFunc("POST /setup", s.hSetup)
	api.HandleFunc("POST /auth/login", s.hLogin)
	api.HandleFunc("POST /auth/logout", s.hLogout)
	api.HandleFunc("GET /me", s.authz(s.hMe))
	api.HandleFunc("PATCH /me", s.authz(s.hPatchMe))
	api.HandleFunc("POST /me/api-keys", s.authz(s.hCreateKey))
	api.HandleFunc("GET /me/api-keys", s.authz(s.hListKeys))
	api.HandleFunc("DELETE /me/api-keys/{id}", s.authz(s.hRevokeKey))
	api.HandleFunc("POST /me/password", s.authz(s.hChangeMyPassword))
	api.HandleFunc("POST /me/subsonic-credentials", s.authz(s.hRefreshSubsonicCredentials))

	api.HandleFunc("GET /libraries", s.authz(s.hLibraries))
	api.HandleFunc("POST /libraries", s.authzAdmin(s.hAddLibrary))
	api.HandleFunc("POST /libraries/{id}/scan", s.authzAdmin(s.hScanLibrary))
	api.HandleFunc("PATCH /libraries/{id}", s.authzAdmin(s.hPatchLibrary))
	api.HandleFunc("DELETE /libraries/{id}", s.authzAdmin(s.hDeleteLibrary))
	api.HandleFunc("GET /scan/status", s.authz(s.hScanStatus))
	api.HandleFunc("GET /watch/status", s.authz(s.hWatchStatus))
	api.HandleFunc("GET /events", s.authz(s.hEvents))
	api.HandleFunc("GET /webhooks", s.authzAdmin(s.hListWebhooks))
	api.HandleFunc("POST /webhooks", s.authzAdmin(s.hAddWebhook))
	api.HandleFunc("DELETE /webhooks/{id}", s.authzAdmin(s.hDeleteWebhook))
	api.HandleFunc("POST /me/shares", s.authz(s.hCreateShare))
	api.HandleFunc("GET /me/shares", s.authz(s.hListShares))
	api.HandleFunc("DELETE /me/shares/{token}", s.authz(s.hRevokeShare))

	api.HandleFunc("GET /collections", s.authz(s.hCollections))
	api.HandleFunc("GET /collections/groups", s.authz(s.hCollectionGroups))
	api.HandleFunc("GET /collections/{id}", s.authz(s.hCollectionDetail))
	api.HandleFunc("GET /media-items", s.authz(s.hItems))
	api.HandleFunc("GET /recent", s.authz(s.hRecent))
	api.HandleFunc("GET /search", s.authz(s.hSearch))

	api.HandleFunc("GET /me/progress/{collectionId}", s.authz(s.hGetProgress))
	api.HandleFunc("PUT /me/progress/{collectionId}", s.authz(s.hPutProgress))
	api.HandleFunc("POST /me/progress/beacon", s.hBeacon) // sendBeacon：text/plain，自行解析 token
	api.HandleFunc("POST /me/play", s.authz(s.hRecordPlay))

	api.HandleFunc("GET /me/bookmarks", s.authz(s.hListBookmarks))
	api.HandleFunc("POST /me/bookmarks", s.authz(s.hCreateBookmark))
	api.HandleFunc("DELETE /me/bookmarks/{id}", s.authz(s.hDeleteBookmark))

	api.HandleFunc("PUT /me/favorite/{type}/{id}", s.authz(s.hSetFavorite))
	api.HandleFunc("GET /me/favorite/{type}/{id}", s.authz(s.hGetFavorite))
	api.HandleFunc("GET /me/favorites", s.authz(s.hListFavorites))

	api.HandleFunc("GET /me/playback", s.authz(s.hGetPlayback))
	api.HandleFunc("PUT /me/playback", s.authz(s.hPutPlayback))

	api.HandleFunc("GET /me/nowplaying", s.authz(s.hNowPlaying))
	api.HandleFunc("POST /radio", s.authz(s.hRadio))

	// 用户管理（USR-01/03/08、ABD-15）
	api.HandleFunc("GET /users", s.authzAdmin(s.hListUsers))
	api.HandleFunc("POST /users", s.authzAdmin(s.hCreateUser))
	api.HandleFunc("PATCH /users/{id}", s.authzAdmin(s.hPatchUser))
	api.HandleFunc("DELETE /users/{id}", s.authzAdmin(s.hDeleteUser))
	api.HandleFunc("POST /users/{id}/reset-progress", s.authzAdmin(s.hResetUserProgress))

	// 评分（BRS-02/03）
	api.HandleFunc("PUT /me/rating/{type}/{id}", s.authz(s.hSetRating))

	// 统计与历史（BRS-13 / ABD-17）
	api.HandleFunc("GET /me/stats", s.authz(s.hMyStats))
	api.HandleFunc("GET /me/history", s.authz(s.hMyHistory))

	// 刮削（LIB-06/10、ABD-14）
	api.HandleFunc("GET /enrich/status", s.authz(s.hEnrichStatus))
	api.HandleFunc("POST /enrich/collection/{id}", s.authzAdmin(s.hEnrichCollection))
	api.HandleFunc("POST /enrich/batch", s.authzAdmin(s.hEnrichBatch))
	api.HandleFunc("PATCH /enrich/settings", s.authzAdmin(s.hEnrichSettings))

	// 下载（PLA-10）
	api.HandleFunc("GET /download/collection/{id}", s.authz(s.hDownloadCollection))
	api.HandleFunc("GET /download/playlist/{id}", s.authz(s.hDownloadPlaylist))
	api.HandleFunc("PUT /me/nowplaying", s.authz(s.hPutNowPlaying))

	api.HandleFunc("GET /stream/{itemId}", s.authz(s.hStreamItem))
	api.HandleFunc("GET /stream/book/{collectionId}", s.authz(s.hStreamBook))
	api.HandleFunc("GET /artwork/{collectionId}", s.authz(s.hArtwork))
	// 系统 UI（车机天际屏/锁屏）加载 Media Session artwork 时不带浏览器 cookie，
	// 提供仅返回封面图的免认证端点（限定尺寸，不暴露路径或元数据；USR-06 隐私边界）。
	api.HandleFunc("GET /artwork-public/{collectionId}", s.hPublicArtwork)

	api.HandleFunc("GET /playlists", s.authz(s.hListPlaylists))
	api.HandleFunc("POST /playlists", s.authz(s.hCreatePlaylist))
	api.HandleFunc("GET /playlists/{id}", s.authz(s.hGetPlaylist))
	api.HandleFunc("PATCH /playlists/{id}", s.authz(s.hPatchPlaylist))
	api.HandleFunc("DELETE /playlists/{id}", s.authz(s.hDeletePlaylist))
	api.HandleFunc("POST /playlists/{id}/tracks", s.authz(s.hAddPlaylistTracks))
	api.HandleFunc("DELETE /playlists/{id}/tracks/{itemId}", s.authz(s.hRemovePlaylistTrack))
	api.HandleFunc("PUT /playlists/{id}/order", s.authz(s.hReorderPlaylist))
	api.HandleFunc("GET /playlists/{id}/export.m3u", s.authz(s.hExportPlaylist))
	api.HandleFunc("POST /playlists/{id}/import.m3u", s.authz(s.hImportPlaylistM3U))
	api.HandleFunc("GET /playlists/{id}/export.json", s.authz(s.hExportPlaylistJSON))

	api.HandleFunc("GET /me/lyrics/{itemId}", s.authz(s.hLyrics))
	api.HandleFunc("PUT /me/lyrics/{itemId}/offset", s.authz(s.hLyricsOffset))

	// 播放样式插件管理（PLG-01~16）：列表全员可读，写操作仅管理员。
	api.HandleFunc("GET /player-plugins", s.authz(s.hListPlugins))
	api.HandleFunc("POST /player-plugins/install", s.authzAdmin(s.hInstallPlugin))
	api.HandleFunc("DELETE /player-plugins/{id}", s.authzAdmin(s.hUninstallPlugin))
	api.HandleFunc("POST /player-plugins/{id}/enable", s.authzAdmin(s.hEnablePlugin))
	api.HandleFunc("POST /player-plugins/{id}/disable", s.authzAdmin(s.hDisablePlugin))
	api.HandleFunc("POST /player-plugins/{id}/rollback", s.authzAdmin(s.hRollbackPlugin))
	// 插件配置账号级同步（PLG-11）与管理员锁定（PLG-12）
	api.HandleFunc("GET /player-plugin-index", s.authz(s.hPluginIndex))
	api.HandleFunc("GET /player-plugin-config/status", s.authz(s.hPluginConfigStatus))
	api.HandleFunc("GET /player-plugins/{id}/config", s.authz(s.hGetPluginConfig))
	api.HandleFunc("PUT /player-plugins/{id}/config", s.authz(s.hPutPluginConfig))
	api.HandleFunc("POST /player-plugins/{id}/config/import", s.authz(s.hImportPluginConfig))
	api.HandleFunc("PUT /player-plugins/{id}/lock/{key}", s.authzAdmin(s.hLockPluginConfig))
	api.HandleFunc("DELETE /player-plugins/{id}/lock/{key}", s.authzAdmin(s.hUnlockPluginConfig))

	// 播放端点允许 ?u=&t=/&s= 凭据（无法设 header 的客户端，Subsonic 习惯）
	api.HandleFunc("GET /subsonic/stream/{itemId}", s.hStreamItemSubsonicCred)

	mux.Handle("/api/v1/", http.StripPrefix("/api/v1", api))

	// 公开分享（USR-05）：/s/{token} 与 /api/v1/s/{token}/...，不要求账号
	share := http.NewServeMux()
	share.HandleFunc("GET /{token}", s.hSharePage)
	share.HandleFunc("GET /{token}/meta", s.hShareMeta)
	share.HandleFunc("GET /{token}/stream/{itemId}", s.hShareStream)
	share.HandleFunc("GET /{token}/artwork/{cid}", s.hShareArtwork)
	mux.Handle("/api/v1/s/", http.StripPrefix("/api/v1/s", share))
	mux.HandleFunc("GET /s/{token}", s.hSharePage)

	// Subsonic 兼容层（API-02）：/rest/*.view 与 /rest/*
	s.sub.Register(mux, "")

	// 播放样式插件静态资源（同源、无敏感数据；PLG-16）
	if s.plugins != nil {
		mux.HandleFunc("GET /plugins/{id}/{rest...}", s.hPluginAsset)
	}

	// 客户端页面
	if s.static != nil {
		mux.Handle("/", s.spaHandler())
	}
	return mux
}

// ---------- 认证中间件 ----------

type ctxKeyUser struct{}

func userFrom(r *http.Request) *auth.User {
	u, _ := r.Context().Value(ctxKeyUser{}).(*auth.User)
	return u
}

// authz 解析会话 Cookie / Bearer / ?u&t& / ?s=（Subsonic 风格），注入用户。
func (s *Server) authz(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := s.identify(r)
		if u == nil {
			s.json(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		if _, err := s.restrictUserLibraries(w, u); err != nil {
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKeyUser{}, u)))
	}
}

func (s *Server) authzAdmin(next http.HandlerFunc) http.HandlerFunc {
	return s.authz(func(w http.ResponseWriter, r *http.Request) {
		if u := userFrom(r); u == nil || !u.IsAdmin {
			s.json(w, http.StatusForbidden, map[string]string{"error": "需要管理员权限（USR-01）"})
			return
		}
		next(w, r)
	})
}

func (s *Server) identify(r *http.Request) *auth.User {
	// 0) 反代头部 SSO（USR-02）：仅当直连客户端位于 TrustedProxies 时信任 X-Forwarded-User。
	if name := r.Header.Get("X-Forwarded-User"); name != "" && s.trustedProxy(r) {
		if u, err := s.auth.EnsureSSOUser(name); err == nil {
			return u
		}
	}
	// 1) session cookie
	if c, err := r.Cookie("sonrai_session"); err == nil {
		if u, err := s.auth.SessionUser(c.Value); err == nil {
			return u
		}
	}
	// 2) Bearer（会话 token 或 API Key）
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		tok := strings.TrimPrefix(h, "Bearer ")
		if u, err := s.auth.SessionUser(tok); err == nil {
			return u
		}
		if u, err := s.auth.APIKeyUser(tok); err == nil {
			return u
		}
	}
	// 3) query 凭据 u + t（token）或 u + p（密码，Subsonic 兼容）
	q := r.URL.Query()
	if user := q.Get("u"); user != "" {
		if t := q.Get("t"); t != "" {
			if u, err := s.auth.SessionUser(t); err == nil && u.Username == user {
				return u
			}
			if u, err := s.auth.APIKeyUser(t); err == nil && u.Username == user {
				return u
			}
		}
		if p := q.Get("p"); p != "" {
			if u, err := s.auth.CheckLogin(user, p, clientIP(r)); err == nil {
				return u
			}
		}
	}
	return nil
}

// restrictUserLibraries：非管理员只能看到授权库内的数据（USR-01/ABD-15/USR-08）。
func (s *Server) restrictUserLibraries(w http.ResponseWriter, u *auth.User) ([]int64, error) {
	ids, err := s.auth.UserLibraryIDs(u.ID, u.IsAdmin)
	if err != nil {
		s.json(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return nil, err
	}
	return ids, nil
}

func (s *Server) hLogin(w http.ResponseWriter, r *http.Request) {
	var body struct{ Username, Password, Device string }
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": "请求体无效"})
		return
	}
	u, err := s.auth.CheckLogin(body.Username, body.Password, clientIP(r))
	if err != nil {
		s.json(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
		return
	}
	token, err := s.auth.CreateSession(u.ID, body.Device, s.cfg.Auth.SessionTTL)
	if err != nil {
		s.json(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: "sonrai_session", Value: token, Path: s.cookiePath(),
		HttpOnly: true, Secure: s.isTLS(r), SameSite: http.SameSiteLaxMode,
		Expires: time.Now().Add(s.cfg.Auth.SessionTTL),
	})
	s.json(w, http.StatusOK, u)
}

func (s *Server) hLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("sonrai_session"); err == nil {
		_ = s.auth.DestroySession(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: "sonrai_session", Value: "", Path: s.cookiePath(), MaxAge: -1})
	s.json(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) hCreateKey(w http.ResponseWriter, r *http.Request) {
	var body struct{ Name string }
	_ = json.NewDecoder(r.Body).Decode(&body)
	key, err := s.auth.CreateAPIKey(userFrom(r).ID, body.Name)
	if err != nil {
		s.json(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.json(w, http.StatusCreated, map[string]string{"key": key, "name": body.Name})
}

// hListKeys 当前用户的有效 API Key 列表（USR-02）。
// hChangeMyPassword：当前用户自助修改密码（USR-04）。
// 改密后自动刷新 Subsonic token+salt 所需的加密口令副本，
// 第三方客户端（音流等）随即可用新密码登录，无需手动配置环境变量。
func (s *Server) hChangeMyPassword(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var body struct {
		OldPassword string `json:"oldPassword"`
		NewPassword string `json:"newPassword"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": "参数无效"})
		return
	}
	if body.OldPassword == "" || body.NewPassword == "" {
		s.json(w, http.StatusBadRequest, map[string]string{"error": "旧密码与新密码均必填"})
		return
	}
	// 校验旧密码，避免拿到会话的人直接改密。
	if _, err := s.auth.CheckLogin(u.Username, body.OldPassword, clientIP(r)); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": "旧密码不正确"})
		return
	}
	if _, err := s.auth.UpdateUser(u.ID, nil, body.NewPassword); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.json(w, http.StatusOK, map[string]string{"status": "ok"})
}

// hRefreshSubsonicCredentials：验证密码后重写 Subsonic token+salt 凭据副本。
// 用于密钥变更导致第三方客户端无法登录时，用户在设置页自助修复。
func (s *Server) hRefreshSubsonicCredentials(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Password == "" {
		s.json(w, http.StatusBadRequest, map[string]string{"error": "密码必填"})
		return
	}
	if err := s.auth.RefreshSubsonicSecret(u.Username, body.Password); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.json(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) hListKeys(w http.ResponseWriter, r *http.Request) {
	keys, err := s.auth.ListAPIKeys(userFrom(r).ID)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, keys)
}

// hRevokeKey 撤销自己的 API Key。
func (s *Server) hRevokeKey(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.auth.RevokeAPIKey(id, userFrom(r).ID); err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- 首启向导（DEP-18） ----------

func (s *Server) hSetupStatus(w http.ResponseWriter, r *http.Request) {
	init, err := db.IsInitialized(s.db)
	if err != nil {
		// 查询失败不能当作“未初始化”，否则已建管理员的实例会被拉回首启向导
		s.serverErr(w, err)
		return
	}
	libs, _ := model.ListLibraries(s.db)
	w.Header().Set("Cache-Control", "no-store")
	s.json(w, http.StatusOK, map[string]any{"initialized": init, "libraries": libs})
}

type setupLibrary struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	ContentType string `json:"contentType"`
}

// autoSetupLibraries 在首启向导未指定目录时，自动收集已配置/已挂载的标准媒体目录。
// 只纳入实际存在且可读的目录，不因缺失目录阻断向导；用户之后仍可在设置页增删曲库。
func (s *Server) autoSetupLibraries() []setupLibrary {
	var out []setupLibrary
	seen := map[string]bool{}
	add := func(name, p, ct string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			return
		}
		if ct != model.ContentTypeMusic && ct != model.ContentTypeAudiobook && ct != model.ContentTypePodcast {
			return
		}
		fi, err := os.Stat(p)
		if err != nil || !fi.IsDir() {
			return
		}
		d, err := os.Open(p)
		if err != nil {
			return
		}
		_ = d.Close()
		seen[p] = true
		out = append(out, setupLibrary{Name: name, Path: p, ContentType: ct})
	}
	for _, l := range s.cfg.Libraries {
		add(l.Name, l.Path, l.ContentType)
	}
	// 容器/NAS 部署最常见的挂载点（compose 默认 /music + /books；部分脚本用 /audiobooks）
	add("音乐", "/music", model.ContentTypeMusic)
	add("有声书", "/books", model.ContentTypeAudiobook)
	add("有声书", "/audiobooks", model.ContentTypeAudiobook)
	return out
}

func (s *Server) hSetup(w http.ResponseWriter, r *http.Request) {
	if init, _ := db.IsInitialized(s.db); init {
		s.json(w, http.StatusConflict, map[string]string{"error": "已完成初始化"})
		return
	}
	var body struct {
		Admin struct {
			Username string `json:"username"`
			Password string `json:"password"`
		} `json:"admin"`
		Libraries []setupLibrary `json:"libraries"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	u, err := s.auth.CreateUser(body.Admin.Username, body.Admin.Password, true)
	if err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	libs := body.Libraries
	if len(libs) == 0 {
		libs = s.autoSetupLibraries()
	}
	created := []model.Library{}
	for _, l := range libs {
		ct := l.ContentType
		if ct != model.ContentTypeMusic && ct != model.ContentTypeAudiobook && ct != model.ContentTypePodcast {
			s.json(w, http.StatusBadRequest, map[string]string{"error": "content_type 必须是 music / audiobook"})
			return
		}
		if _, err := os.Stat(l.Path); err != nil {
			s.json(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("目录不存在或不可读：%s", l.Path)})
			return
		}
		id, err := model.CreateLibrary(s.db, l.Name, l.Path, ct)
		if err != nil {
			s.json(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		lib, _ := model.GetLibrary(s.db, id)
		if lib != nil {
			created = append(created, *lib)
		}
	}
	// 建完管理员即签发会话，向导完成直接进入应用
	token, _ := s.auth.CreateSession(u.ID, "setup", s.cfg.Auth.SessionTTL)
	http.SetCookie(w, &http.Cookie{Name: "sonrai_session", Value: token, Path: s.cookiePath(),
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Expires: time.Now().Add(s.cfg.Auth.SessionTTL)})

	// 后台开始扫描（扫描未结束即可浏览，§4 旅程 1）
	go func() {
		// 先同步 watcher（库已入库；否则其启动快照为空，新库要到 5m 心跳才被监听）
		if sy, ok := s.watch.(interface{ SyncAndScan() }); ok {
			sy.SyncAndScan() // 新库首扫由 watcher 触发（避免与周期扫描双开）
			return
		}
		s.notifyWatcher()
		for _, l := range created {
			s.scan.ScanLibrary(l, "full")
		}
	}()
	s.json(w, http.StatusOK, map[string]any{"user": u, "libraries": created, "scanning": len(created) > 0})
}

func (s *Server) hMe(w http.ResponseWriter, r *http.Request) {
	s.json(w, http.StatusOK, userFrom(r))
}

func (s *Server) hPatchMe(w http.ResponseWriter, r *http.Request) {
	var body map[string]json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	u := userFrom(r)
	set := map[string]any{}
	// 白名单字段（USR-03）
	allowed := map[string]bool{"theme": true, "lang": true, "max_bitrate": true, "book_default_rate": true,
		"book_skip_fwd": true, "book_skip_back": true, "sleep_default_min": true,
		"silence_skip_db": true, "silence_skip_sec": true, "clean_name_filter": true,
		"replaygain_mode": true, "replaygain_pregain": true,
		"nav_hidden": true, "home_modules": true}
	for k, v := range body {
		if !allowed[k] {
			continue
		}
		var sv string
		_ = json.Unmarshal(v, &sv)
		if sv == "" {
			var nv json.Number
			_ = json.Unmarshal(v, &nv)
			sv = nv.String()
		}
		set[k] = sv
	}
	if len(set) == 0 {
		s.json(w, http.StatusOK, u)
		return
	}
	var cols []string
	var args []any
	for k, v := range set {
		cols = append(cols, k+"=?")
		args = append(args, v)
	}
	args = append(args, u.ID)
	if _, err := s.db.Exec(`UPDATE users SET `+strings.Join(cols, ",")+` WHERE id=?`, args...); err != nil {
		s.json(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	nu, _ := s.auth.GetUser(u.ID)
	s.json(w, http.StatusOK, nu)
}

// ---------- 库与扫描 ----------

func (s *Server) hLibraries(w http.ResponseWriter, r *http.Request) {
	libs, err := model.ListLibraries(s.db)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, libs)
}

func (s *Server) hAddLibrary(w http.ResponseWriter, r *http.Request) {
	var body struct{ Name, Path, ContentType string }
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if body.ContentType == "" {
		body.ContentType = model.ContentTypeMusic
	}
	if _, err := os.Stat(body.Path); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": "目录不存在或不可读：" + body.Path})
		return
	}
	id, err := model.CreateLibrary(s.db, body.Name, body.Path, body.ContentType)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	lib, _ := model.GetLibrary(s.db, id)
	s.notifyWatcher()
	s.json(w, http.StatusCreated, lib)
}

func (s *Server) hPatchLibrary(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	lib, err := model.GetLibrary(s.db, id)
	if err != nil || lib == nil {
		s.json(w, http.StatusNotFound, map[string]string{"error": "曲库不存在"})
		return
	}
	var body struct{ Name, Path, ContentType string }
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if body.Path != "" {
		if _, err := os.Stat(body.Path); err != nil {
			s.json(w, http.StatusBadRequest, map[string]string{"error": "目录不存在或不可读：" + body.Path})
			return
		}
	}
	if err := model.UpdateLibrary(s.db, id, body.Name, body.Path, body.ContentType); err != nil {
		s.serverErr(w, err)
		return
	}
	s.notifyWatcher()
	updated, _ := model.GetLibrary(s.db, id)
	s.json(w, http.StatusOK, updated)
}

func (s *Server) hDeleteLibrary(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	lib, _ := model.GetLibrary(s.db, id)
	if lib == nil {
		s.json(w, http.StatusNotFound, map[string]string{"error": "曲库不存在"})
		return
	}
	if err := model.DeleteLibrary(s.db, id); err != nil {
		s.serverErr(w, err)
		return
	}
	s.notifyWatcher()
	s.json(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) hScanLibrary(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	lib, err := model.GetLibrary(s.db, id)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	if lib == nil {
		s.json(w, http.StatusNotFound, map[string]string{"error": "库不存在"})
		return
	}
	mode := r.URL.Query().Get("mode")
	if mode == "" {
		mode = "incremental"
	}
	go s.scan.ScanLibrary(*lib, mode)
	s.json(w, http.StatusAccepted, map[string]string{"status": "running", "mode": mode})
}

func (s *Server) hScanStatus(w http.ResponseWriter, r *http.Request) {
	scanStates := s.scan.SnapshotAll()
	type out struct {
		LibraryID int64            `json:"libraryId"`
		Name      string           `json:"name"`
		Status    string           `json:"status"`
		Mode      string           `json:"mode"`
		Total     int              `json:"total"`
		Done      int              `json:"done"`
		Errors    int              `json:"errors"`
		Pct       int              `json:"pct"`
		Reports   []map[string]any `json:"reports,omitempty"`
	}
	var res []out
	for _, st := range scanStates {
		o := out{LibraryID: st.LibraryID, Name: st.Name, Status: st.Status, Mode: st.Mode,
			Total: st.Total, Done: st.Done, Errors: st.Errors, Pct: st.ProgressPct()}
		rows, _ := s.db.Query(`SELECT level,kind,path,message FROM scan_reports WHERE library_id=?
			ORDER BY id DESC LIMIT 50`, st.LibraryID)
		if rows != nil {
			for rows.Next() {
				var lvl, kind, p, msg string
				if rows.Scan(&lvl, &kind, &p, &msg) == nil {
					o.Reports = append(o.Reports, map[string]any{"level": lvl, "kind": kind, "path": p, "message": msg})
				}
			}
			rows.Close()
		}
		res = append(res, o)
	}
	s.json(w, http.StatusOK, res)
}

// ---------- 浏览 ----------

func (s *Server) hCollections(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	q := collectionQuery(r, u)
	// ABD-15：非管理员按内容分级上限过滤（空=不限）
	if !u.IsAdmin && u.ContentRatingMax != "" {
		q.MaxRating = u.ContentRatingMax
	}
	if !u.IsAdmin {
		// USR-01：非管理员仅授权库
		ids, err := s.auth.UserLibraryIDs(u.ID, false)
		if err != nil {
			s.serverErr(w, err)
			return
		}
		q.AllowedLibs = ids
	}
	if q.Favorite {
		ids, _ := model.ListFavorites(s.db, u.ID, "collection")
		q.FavoriteIDs = ids
	}
	items, total, err := model.ListCollections(s.db, q)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	s.attachProgress(u.ID, items)
	s.attachRatings(u.ID, items)
	model.AttachSampleTracks(s.db, items)
	s.json(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

// hCollectionGroups 有声书的系列/作者/朗读者聚合视图（ABD-10）。
func (s *Server) hCollectionGroups(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	groupBy := r.URL.Query().Get("groupBy")
	ct := r.URL.Query().Get("contentType")
	if ct == "" {
		ct = "audiobook"
	}
	valid := map[string]bool{"series": true, "author": true, "narrator": true, "artist": true}
	if !valid[groupBy] {
		s.json(w, http.StatusBadRequest, map[string]string{"error": "groupBy 必须是 series/author/narrator/artist"})
		return
	}
	var libs []int64
	if !u.IsAdmin {
		ids, err := s.auth.UserLibraryIDs(u.ID, false)
		if err != nil {
			s.serverErr(w, err)
			return
		}
		libs = ids
	}
	groups, err := model.GroupCollections(s.db, ct, groupBy, libs)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, groups)
}

func collectionQuery(r *http.Request, u *auth.User) model.CollectionQuery {
	q := r.URL.Query()
	parseInt := func(k string) int { n, _ := strconv.Atoi(q.Get(k)); return n }
	out := model.CollectionQuery{
		UserID:      u.ID,
		ContentType: q.Get("contentType"),
		Artist:      q.Get("artist"),
		Genre:       q.Get("genre"),
		Series:      q.Get("series"),
		YearFrom:    parseInt("yearFrom"),
		YearTo:      parseInt("yearTo"),
		Favorite:    q.Get("favorite") == "1",
		SortBy:      q.Get("sortBy"),
		Order:       q.Get("order"),
		Limit:       intDefault(parseInt("limit"), 40),
		Offset:      parseInt("offset"),
	}
	if lid := parseInt("libraryId"); lid != 0 {
		out.LibraryID = int64(lid)
	}
	return out
}

func (s *Server) hCollectionDetail(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	c, err := model.GetCollection(s.db, id)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	if c == nil {
		s.json(w, http.StatusNotFound, map[string]string{"error": "不存在"})
		return
	}
	if !s.userCanAccessLibrary(u, c.LibraryID) {
		s.json(w, http.StatusForbidden, map[string]string{"error": "无权访问该曲库（USR-01）"})
		return
	}
	c.Items, _ = model.ListItems(s.db, id)
	// 校正统计：历史数据里 num_items/duration_sec 可能与真实曲目不一致（如文件被清理后），
	// 以实际曲目为准，避免详情页头部显示"4 首"但曲目表为空。
	if c.NumItems != len(c.Items) {
		var sum float64
		for _, it := range c.Items {
			sum += it.DurationSec
		}
		_, _ = s.db.Exec(`UPDATE collections SET num_items=?,duration_sec=? WHERE id=?`, len(c.Items), sum, id)
		c.NumItems = len(c.Items)
		c.DurationSec = sum
	}
	c.Chapters, _ = model.ListChapters(s.db, id)
	c.Progress, _ = model.GetProgress(s.db, u.ID, id)
	c.Rating = model.GetRating(s.db, u.ID, "collection", id)
	s.json(w, http.StatusOK, c)
}

func (s *Server) hItems(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cid, _ := strconv.ParseInt(q.Get("collectionId"), 10, 64)
	if cid != 0 {
		items, err := model.ListItems(s.db, cid)
		if err != nil {
			s.serverErr(w, err)
			return
		}
		s.json(w, http.StatusOK, items)
		return
	}
	// 无 collectionId：全局歌曲列表（音乐视图用），分页 + 排序
	ctype := q.Get("contentType")
	if ctype == "" {
		ctype = model.ContentTypeMusic
	}
	limit := atoiDefaultStr(q.Get("limit"))
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	// 总数（供前端分页/无限滚动显示"共 N 首"）
	total := model.CountAllItems(s.db, ctype)
	items, err := model.ListAllItems(s.db, ctype, limit, offset)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

func (s *Server) hRecent(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	progs, err := model.ListRecent(s.db, u.ID, intDefault(atoiDefaultStr(r.URL.Query().Get("limit")), 20))
	if err != nil {
		s.serverErr(w, err)
		return
	}
	type entry struct {
		*model.Progress
		Collection *model.Collection `json:"collection"`
	}
	var out []entry
	for _, p := range progs {
		c, err := model.GetCollection(s.db, p.CollectionID)
		if err != nil || c == nil {
			continue
		}
		if !s.userCanAccessLibrary(u, c.LibraryID) {
			continue
		}
		out = append(out, entry{p, c})
	}
	s.json(w, http.StatusOK, out)
}

func (s *Server) hSearch(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		s.json(w, http.StatusOK, map[string]any{})
		return
	}
	type hits struct {
		Collections []*model.Collection `json:"collections"`
		Items       []*model.MediaItem  `json:"mediaItems"`
		Books       []*model.Collection `json:"books"`
	}
	var res hits
	like := "%" + strings.ToLower(q) + "%"

	// 高级语法（BRS-04）：artist: / author: / narrator: / series: / genre: / year:
	fields := map[string]string{}
	terms := strings.Fields(q)
	var free []string
	for _, t := range terms {
		if i := strings.Index(t, ":"); i > 0 {
			fields[strings.ToLower(t[:i])] = strings.ToLower(t[i+1:])
		} else {
			free = append(free, t)
		}
	}
	fq := strings.Join(free, " ")
	flike := "%" + strings.ToLower(fq) + "%"
	variants := norm.Variants(fq) // BRS-04：繁简/去空格变体（collections 与 media_items 共用）

	where := []string{"1=1"}
	args := []any{}
	if fq != "" {
		// BRS-04：原字段 + 归一化 sort_title + 繁简互换变体（兼容旧库未重扫的 sort_title）
		nlike := norm.Like(fq)
		vconds, vargs := []string{}, []any{}
		for _, v := range variants {
			if v == "" {
				continue
			}
			p := "%" + strings.ToLower(v) + "%"
			vconds = append(vconds, `(lower(title) LIKE ? OR lower(album_artist) LIKE ? OR lower(authors) LIKE ? OR lower(narrators) LIKE ? OR lower(series) LIKE ?)`)
			vargs = append(vargs, p, p, p, p, p)
		}
		cond := `lower(title) LIKE ? OR lower(album_artist) LIKE ? OR lower(authors) LIKE ? OR lower(narrators) LIKE ? OR lower(series) LIKE ? OR sort_title LIKE ?`
		cargs := []any{flike, flike, flike, flike, flike, nlike}
		if len(vconds) > 0 {
			cond += " OR (" + strings.Join(vconds, " OR ") + ")"
			cargs = append(cargs, vargs...)
		}
		where = append(where, "("+cond+")")
		args = append(args, cargs...)
	}
	for k, v := range fields {
		lk := "%" + v + "%"
		switch k {
		case "artist", "albumartist":
			where = append(where, `(lower(album_artist) LIKE ? OR lower(artists) LIKE ?)`)
			args = append(args, lk, lk)
		case "author":
			where = append(where, `lower(authors) LIKE ?`)
			args = append(args, lk)
		case "narrator":
			where = append(where, `lower(narrators) LIKE ?`)
			args = append(args, lk)
		case "series":
			where = append(where, `lower(series) LIKE ?`)
			args = append(args, lk)
		case "genre":
			where = append(where, `lower(genres) LIKE ?`)
			args = append(args, lk)
		case "album":
			where = append(where, `lower(title) LIKE ?`)
			args = append(args, lk)
		case "year":
			where = append(where, `CAST(year AS TEXT) LIKE ?`)
			args = append(args, "%"+v+"%")
		}
	}
	clause := "WHERE " + strings.Join(where, " AND ")
	// BRS-04：相关度排序——标题前缀(0) > 标题包含(1) > 艺术家/作者命中(2) > 其它(3)，组内按名称。
	rel := `CASE WHEN lower(title)=? OR lower(title) LIKE ? THEN 0
		WHEN lower(title) LIKE ? THEN 1
		WHEN lower(album_artist) LIKE ? OR lower(authors) LIKE ? OR lower(narrators) LIKE ? THEN 2 ELSE 3 END ASC`
	relArgs := []any{strings.ToLower(fq), strings.ToLower(fq) + "%", flike, flike, flike, flike}
	rows, err := s.db.Query(`SELECT id,library_id,content_type,title,album_artist,artists,year,genres,duration_sec,num_items,added_at,artwork_item_id,compilation,authors,narrators,series,series_position,asin_isbn,publisher,pub_year,language,content_rating,synopsis,chapter_source,duration_total FROM collections `+clause+
		` ORDER BY `+rel+`, content_type, sort_title LIMIT 30`, append(args, relArgs...)...)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	for rows.Next() {
		c, err := scanCollectionRows(rows)
		if err != nil {
			continue
		}
		if !s.userCanAccessLibrary(u, c.LibraryID) {
			continue
		}
		if c.ContentType == model.ContentTypeAudiobook {
			res.Books = append(res.Books, c)
		} else {
			res.Collections = append(res.Collections, c)
		}
	}
	rows.Close()

	// BRS-04：曲目查询也加繁简变体（WHERE 在前，ORDER BY 参数在后）
	itemWhere := `lower(sort_title) LIKE ? OR lower(artist_display) LIKE ?`
	itemArgs := []any{like, like}
	for _, v := range variants {
		if v == "" {
			continue
		}
		pv := "%" + strings.ToLower(v) + "%"
		itemWhere += ` OR lower(title) LIKE ? OR lower(artist_display) LIKE ?`
		itemArgs = append(itemArgs, pv, pv)
	}
	irows, err := s.db.Query(`SELECT id,collection_id,library_id,content_type,path,title,artist_display,album_artist,artists,track_num,disc_num,position_in_container,offset_sec,duration_sec,bitrate_kbps,format,codec,sample_rate,channels,bits_per_sample,year,genres,size_bytes,has_embedded_artwork,embedded_chapters,protected,incomplete_metadata,replaygain_track_gain,replaygain_track_peak,replaygain_album_gain,replaygain_album_peak,isrc FROM media_items WHERE `+itemWhere+`
		ORDER BY CASE WHEN lower(title)=? OR lower(title) LIKE ? THEN 0 WHEN lower(title) LIKE ? THEN 1 WHEN lower(artist_display) LIKE ? THEN 2 ELSE 3 END ASC, content_type, sort_title LIMIT 30`,
		append(itemArgs, strings.ToLower(fq), strings.ToLower(fq)+"%", flike, flike)...)
	// CJK：归一化查询再补一轮（繁简/空格/标点差异也能命中）
	if normKey := norm.Key(fq); normKey != "" && normKey != strings.ToLower(fq) {
		nrows, nerr := s.db.Query(`SELECT id,collection_id,library_id,content_type,path,title,artist_display,album_artist,artists,track_num,disc_num,position_in_container,offset_sec,duration_sec,bitrate_kbps,format,codec,sample_rate,channels,bits_per_sample,year,genres,size_bytes,has_embedded_artwork,embedded_chapters,protected,incomplete_metadata,replaygain_track_gain,replaygain_track_peak,replaygain_album_gain,replaygain_album_peak,isrc FROM media_items WHERE sort_title LIKE ? LIMIT 30`, "%"+normKey+"%")
		if nerr == nil {
			seen := map[int64]bool{}
			for _, m := range res.Items {
				seen[m.ID] = true
			}
			for nrows.Next() {
				m, e := scanItemRows(nrows)
				if e != nil || m == nil || seen[m.ID] {
					continue
				}
				seen[m.ID] = true
				if s.userCanAccessLibrary(u, m.LibraryID) {
					res.Items = append(res.Items, m)
				}
			}
			nrows.Close()
		}
	}
	if err == nil {
		for irows.Next() {
			m, err := scanItemRows(irows)
			if err != nil {
				continue
			}
			if !s.userCanAccessLibrary(u, m.LibraryID) {
				continue
			}
			res.Items = append(res.Items, m)
		}
		irows.Close()
	}
	s.json(w, http.StatusOK, res)
}

// ---------- 进度（ABD-04） ----------

func (s *Server) hGetProgress(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	cid, _ := strconv.ParseInt(r.PathValue("collectionId"), 10, 64)
	p, err := model.GetProgress(s.db, u.ID, cid)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, p) // 可能为 null：从未听过
}

type progressBody struct {
	MediaItemID  int64   `json:"mediaItemId"`
	ContentType  string  `json:"contentType"`
	PositionSec  float64 `json:"positionSec"`
	ChapterIndex int     `json:"chapterIndex"`
	Completed    bool    `json:"completed"`
	Reset        bool    `json:"reset"`
	Device       string  `json:"device"`
	ClientTS     int64   `json:"clientTs"`
}

func (s *Server) hPutProgress(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	cid, _ := strconv.ParseInt(r.PathValue("collectionId"), 10, 64)
	var body progressBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	ok, err := s.submitProgress(u.ID, cid, &body)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	if !ok {
		// ABD-04 误触保护：客户端需确认后带 reset=true 重发
		s.json(w, http.StatusConflict, map[string]any{"error": "position_regression", "confirmRequired": true})
		return
	}
	s.json(w, http.StatusOK, map[string]bool{"ok": true})
}

// hBeacon 接收 navigator.sendBeacon 的进度（页面关闭/切后台，ABD-04）。
// sendBeacon 的 Content-Type 常为 text/plain，token 走 query。
func (s *Server) hBeacon(w http.ResponseWriter, r *http.Request) {
	u := s.identify(r)
	if u == nil {
		s.json(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	cid, _ := strconv.ParseInt(r.URL.Query().Get("collectionId"), 10, 64)
	var body progressBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&body); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	_, _ = s.submitProgress(u.ID, cid, &body)
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) submitProgress(userID, collectionID int64, body *progressBody) (bool, error) {
	if body.ContentType == "" {
		if c, err := model.GetCollection(s.db, collectionID); err == nil && c != nil {
			body.ContentType = c.ContentType
		}
	}
	p := &model.Progress{
		UserID: userID, CollectionID: collectionID, MediaItemID: body.MediaItemID,
		ContentType: body.ContentType, PositionSec: body.PositionSec, ChapterIndex: body.ChapterIndex,
		Completed: body.Completed, Device: body.Device, UpdatedAt: time.Now().Unix(),
	}
	// 批量合并写（ABD-16：均摊 < 5 ms）；completed/reset 走同步写以保证语义即时
	if body.Completed || body.Reset {
		ok, err := model.SaveProgress(s.db, p, body.Reset)
		if err == nil && body.Completed && p.ContentType == model.ContentTypeAudiobook {
			s.hub.Publish(events.Event{Type: "book_finished", UserID: userID, Data: map[string]any{
				"collectionId": collectionID,
			}})
		}
		return ok, err
	}
	s.progressQ.Enqueue(p)
	return true, nil
}

// ---------- 播放统计（BRS-14） ----------

func (s *Server) hRecordPlay(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var body struct {
		MediaItemID  int64  `json:"mediaItemId"`
		CollectionID int64  `json:"collectionId"`
		ContentType  string `json:"contentType"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	// 有声书不重复计次（BRS-14）：进度事件已足够
	if body.ContentType == model.ContentTypeAudiobook {
		s.json(w, http.StatusOK, map[string]bool{"skipped": true})
		return
	}
	if body.MediaItemID == 0 {
		s.json(w, http.StatusBadRequest, map[string]string{"error": "mediaItemId 必填"})
		return
	}
	if body.CollectionID == 0 {
		if m, err := model.GetItem(s.db, body.MediaItemID); err == nil && m != nil {
			body.CollectionID = m.CollectionID
		}
	}
	// 防刷去重：同一用户同一曲目 5 分钟内只记一次（BRS-14）
	var last int64
	_ = s.db.QueryRow(`SELECT played_at FROM plays WHERE user_id=? AND media_item_id=? ORDER BY played_at DESC LIMIT 1`,
		u.ID, body.MediaItemID).Scan(&last)
	if time.Now().Unix()-last < 300 {
		s.json(w, http.StatusOK, map[string]bool{"ok": true, "deduped": true})
		return
	}
	if err := model.RecordPlay(s.db, u.ID, body.MediaItemID, body.CollectionID); err != nil {
		s.serverErr(w, err)
		return
	}
	s.hub.Publish(events.Event{Type: "play", UserID: u.ID, Data: map[string]any{
		"mediaItemId": body.MediaItemID, "collectionId": body.CollectionID, "contentType": body.ContentType,
	}})
	s.json(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- 书签（ABD-09） ----------

func (s *Server) hListBookmarks(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	cid, _ := strconv.ParseInt(r.URL.Query().Get("collectionId"), 10, 64)
	items, err := model.ListBookmarks(s.db, u.ID, cid)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, items)
}

func (s *Server) hCreateBookmark(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var body struct {
		CollectionID int64   `json:"collectionId"`
		MediaItemID  int64   `json:"mediaItemId"`
		PositionSec  float64 `json:"positionSec"`
		ChapterIndex int     `json:"chapterIndex"`
		Comment      string  `json:"comment"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	bm := &model.Bookmark{User: u.ID, CollectionID: body.CollectionID, MediaItemID: body.MediaItemID,
		PositionSec: body.PositionSec, ChapterIndex: body.ChapterIndex, Comment: body.Comment}
	id, err := model.CreateBookmark(s.db, bm)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusCreated, map[string]int64{"id": id})
}

func (s *Server) hDeleteBookmark(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := model.DeleteBookmark(s.db, u.ID, id); err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- 收藏（BRS-12） ----------

// hListFavorites 当前用户收藏的歌曲列表（"我的收藏"页）。
func (s *Server) hListFavorites(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := model.ListFavoriteItems(s.db, u.ID, limit)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, items)
}

// hGetFavorite 查询当前用户对某条目的收藏状态（跨设备同步；localStorage 仅本地兜底）。
func (s *Server) hGetFavorite(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	typ := r.PathValue("type")
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if typ != "collection" && typ != "media_item" && typ != "artist" {
		s.json(w, http.StatusBadRequest, map[string]string{"error": "type 无效"})
		return
	}
	s.json(w, http.StatusOK, map[string]bool{"favorite": model.IsFavorite(s.db, u.ID, typ, id)})
}

func (s *Server) hSetFavorite(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	typ := r.PathValue("type")
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var body struct {
		Favorite bool `json:"favorite"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		body.Favorite = true
	}
	if typ != "collection" && typ != "media_item" && typ != "artist" {
		s.json(w, http.StatusBadRequest, map[string]string{"error": "type 无效"})
		return
	}
	if err := model.SetFavorite(s.db, u.ID, typ, id, body.Favorite); err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, map[string]bool{"favorite": body.Favorite})
}

// ---------- 多端播放状态同步（PLA-13） ----------

type playbackState struct {
	Source           string       `json:"source"` // queue | radio | book
	Queue            []queueEntry `json:"queue"`
	QueueID          string       `json:"queueId"`
	Shuffle          bool         `json:"shuffle"`
	Seed             int64        `json:"seed"`   // 每队列独立随机种子（PLA-04）
	Repeat           string       `json:"repeat"` // off | all | one
	CurrentIdx       int          `json:"currentIndex"`
	CurrentItemID    int64        `json:"currentItemId"`
	BookCollectionID int64        `json:"bookCollectionId"`
	BookChapterIdx   int          `json:"bookChapterIndex"`
	PositionSec      float64      `json:"positionSec"`
	Playing          bool         `json:"playing"`
	Rate             float64      `json:"rate"`
	Device           string       `json:"device"`
	UpdatedAt        int64        `json:"updatedAt"`
}

type queueEntry struct {
	MediaItemID  int64  `json:"mediaItemId"`
	CollectionID int64  `json:"collectionId"`
	ContentType  string `json:"contentType"`
	Title        string `json:"title"`
	Artist       string `json:"artist"`
}

func (s *Server) playbackKey(userID int64) string { return fmt.Sprintf("pb:%d", userID) }

func (s *Server) hGetPlayback(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	st, ok := s.loadPlayback(u.ID)
	if !ok {
		s.json(w, http.StatusOK, nil)
		return
	}
	s.json(w, http.StatusOK, st)
}

func (s *Server) hPutPlayback(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var st playbackState
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&st); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	st.Device = clientIP(r)
	st.UpdatedAt = time.Now().Unix()
	if err := s.savePlayback(u.ID, &st); err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, &st)
}

func (s *Server) loadPlayback(userID int64) (*playbackState, bool) {
	var raw string
	err := s.db.QueryRow(`SELECT state FROM play_queue WHERE user_id=?`, userID).Scan(&raw)
	if err != nil || raw == "" {
		return nil, false
	}
	var st playbackState
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return nil, false
	}
	// 队列里若残留已删除的 item（文件移动/删除后清理的旧条目），在恢复时过滤掉，
	// 否则播放器会尝试播放不存在的流，表现为"切着切着播不出来"。
	if len(st.Queue) > 0 {
		valid := st.Queue[:0]
		for _, q := range st.Queue {
			var n int
			if s.db.QueryRow(`SELECT COUNT(*) FROM media_items WHERE id=?`, q.MediaItemID).Scan(&n) == nil && n > 0 {
				valid = append(valid, q)
			}
		}
		st.Queue = valid
		if st.CurrentIdx >= len(st.Queue) {
			st.CurrentIdx = 0
		}
	}
	return &st, true
}

func (s *Server) savePlayback(userID int64, st *playbackState) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO play_queue(user_id,state,updated_at) VALUES(?,?,?)
		ON CONFLICT(user_id) DO UPDATE SET state=excluded.state,updated_at=excluded.updated_at`,
		userID, string(b), st.UpdatedAt)
	return err
}

// ---------- 正在播放（PLA-06） ----------

type NowPlaying struct {
	UserID       int64   `json:"-"`
	Username     string  `json:"username"`
	Device       string  `json:"device"`
	IP           string  `json:"ip"`
	Title        string  `json:"title"`
	Artist       string  `json:"artist"`
	CollectionID int64   `json:"collectionId"`
	MediaItemID  int64   `json:"mediaItemId"`
	ContentType  string  `json:"contentType"`
	ChapterIdx   int     `json:"chapterIndex"`
	PositionSec  float64 `json:"positionSec"`
	DurationSec  float64 `json:"durationSec"`
	Rate         float64 `json:"rate"`
	Transcoded   bool    `json:"transcoded"`
	BitrateKbps  int     `json:"bitrateKbps"`
	UpdatedAt    int64   `json:"updatedAt"`
}

func (s *Server) hPutNowPlaying(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var np NowPlaying
	if err := json.NewDecoder(r.Body).Decode(&np); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	np.UserID = u.ID
	np.Username = u.Username
	np.IP = clientIP(r)
	np.UpdatedAt = time.Now().Unix()
	s.mu.Lock()
	if np.Title == "" && np.CollectionID == 0 {
		delete(s.nq, u.ID)
	} else {
		s.nq[u.ID] = &np
	}
	s.mu.Unlock()
	s.json(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) hNowPlaying(w http.ResponseWriter, r *http.Request) {
	cutoff := time.Now().Unix() - 120
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*NowPlaying, 0) // 始终返回 []，避免 null 导致前端 .length 崩溃
	for _, np := range s.nq {
		if np.UpdatedAt >= cutoff {
			out = append(out, np)
		}
	}
	s.json(w, http.StatusOK, out)
}

// ---------- 串流（PLA-01..03 / ABD-16） ----------

func (s *Server) hStreamItem(w http.ResponseWriter, r *http.Request) {
	s.streamItem(w, r)
}

func (s *Server) hStreamItemSubsonicCred(w http.ResponseWriter, r *http.Request) {
	// Subsonic 客户端用 ?u=&t=/&p=；authz 已覆盖，此处直接复用
	s.streamItem(w, r)
}

func (s *Server) streamItem(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("itemId"), 10, 64)
	u := userFrom(r)
	if u == nil {
		u = s.identify(r)
	}
	if u == nil {
		s.json(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	m, err := model.GetItem(s.db, id)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	if m == nil {
		s.json(w, http.StatusNotFound, map[string]string{"error": "曲目不存在"})
		return
	}
	if !s.userCanAccessLibrary(u, m.LibraryID) {
		s.json(w, http.StatusForbidden, map[string]string{"error": "无权访问该曲库"})
		return
	}
	if m.Protected {
		s.json(w, http.StatusUnsupportedMediaType, map[string]any{
			"error":   "DRM_PROTECTED",
			"message": "受保护（DRM）文件，不解析、不转码、不播放；请在购买平台合法导出为 MP3/M4B（ABD-13）",
			"docs":    "/docs/drm",
		})
		return
	}
	q := r.URL.Query()
	want := q.Get("format")
	bitrate := bitrateFromRequest(q, u)
	ext := strings.ToLower(filepath.Ext(m.Path))
	target := defaultTranscodeTarget(ext)

	// 客户端 seek（秒）→ 文件内偏移
	offset := num(q.Get("offsetSec"))
	tempo := num(q.Get("tempo"))

	w.Header().Set("X-Sonrai-Content-Type", m.ContentType)
	if err := s.stream.ServeItem(w, r, m.Path, ext, offset, want, target, bitrate, tempo); err != nil {
		s.streamErr(w, err)
	}
}

// hStreamBook 书级串流：以「书 + 全局秒」为键，跨文件对客户端透明（ABD-02/16）。
func (s *Server) hStreamBook(w http.ResponseWriter, r *http.Request) {
	cid, _ := strconv.ParseInt(r.PathValue("collectionId"), 10, 64)
	u := userFrom(r)
	if u == nil {
		u = s.identify(r)
	}
	if u == nil {
		s.json(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	c, err := model.GetCollection(s.db, cid)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	if c == nil || c.ContentType != model.ContentTypeAudiobook {
		s.json(w, http.StatusNotFound, map[string]string{"error": "书不存在"})
		return
	}
	if !s.userCanAccessLibrary(u, c.LibraryID) {
		s.json(w, http.StatusForbidden, map[string]string{"error": "无权访问该曲库"})
		return
	}

	q := r.URL.Query()
	position := num(q.Get("positionSec"))
	if position <= 0 {
		if p, _ := model.GetProgress(s.db, u.ID, cid); p != nil {
			position = p.PositionSec // 默认续听（§4 旅程 4）
		}
	}
	chapters, _ := model.ListChapters(s.db, cid)
	items, _ := model.ListItems(s.db, cid)
	segments, chapterIdx := buildSegments(chapters, items, position)
	if len(segments) == 0 {
		s.json(w, http.StatusNotFound, map[string]string{"error": "无法定位章节"})
		return
	}
	w.Header().Set("X-Sonrai-Chapter-Index", strconv.Itoa(chapterIdx))
	w.Header().Set("X-Sonrai-Content-Type", model.ContentTypeAudiobook)

	// 单段：直出或转码；多段：concat 串联（跨章无缝，PLA-03）
	if len(segments) == 1 {
		ext := strings.ToLower(filepath.Ext(segments[0].Path))
		target := defaultTranscodeTarget(ext)
		if err := s.stream.ServeItem(w, r, segments[0].Path, ext, segments[0].FileOffset,
			q.Get("format"), target, bitrateFromRequest(q, u), num(q.Get("tempo"))); err != nil {
			s.streamErr(w, err)
		}
		return
	}
	target := q.Get("format")
	if target == "" || target == "raw" {
		target = "opus" // 跨文件必须统一容器
	}
	if err := s.stream.ServeConcat(w, r, segments, target, bitrateFromRequest(q, u)); err != nil {
		s.streamErr(w, err)
	}
}

// buildSegments 从全局秒构造播放片段序列（含后续章节，供跨文件连续播放）。
func buildSegments(chapters []model.Chapter, items []*model.MediaItem, position float64) ([]stream.Segment, int) {
	byID := map[int64]*model.MediaItem{}
	for _, it := range items {
		byID[it.ID] = it
	}
	var segs []stream.Segment
	idx := 0
	started := false
	for i, ch := range chapters {
		if !started && ch.EndSec <= position {
			idx = i
			continue
		}
		it := byID[ch.MediaItemID]
		if it == nil {
			continue
		}
		off := ch.FileOffsetSec
		if !started {
			off = ch.FileOffsetSec + (position - ch.StartSec)
			idx = i
			started = true
		}
		segs = append(segs, stream.Segment{Path: it.Path, Duration: ch.EndSec - ch.StartSec, FileOffset: round2(off)})
		if !started {
			break
		}
		// 串联后续章节，限制一次最多 20 段（ABD-16：40 小时/2000 章不爆内存）
		if len(segs) >= 20 {
			break
		}
	}
	if len(segs) == 0 && len(chapters) > 0 {
		if it := byID[chapters[0].MediaItemID]; it != nil {
			segs = append(segs, stream.Segment{Path: it.Path})
		}
	}
	return segs, idx
}

func (s *Server) streamErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, stream.ErrProtected):
		s.json(w, http.StatusUnsupportedMediaType, map[string]string{"error": err.Error()})
	case errors.Is(err, stream.ErrNotFound):
		s.json(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, stream.ErrQueueFull):
		w.Header().Set("Retry-After", "3")
		s.json(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
	default:
		s.json(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}
}

// ---------- 封面（LIB-06） ----------

func (s *Server) hArtwork(w http.ResponseWriter, r *http.Request) {
	cid, _ := strconv.ParseInt(r.PathValue("collectionId"), 10, 64)
	var path string
	// 1) 扫描时记录的真实封面路径（含 OpenCD_Folder.jpg / Booklet/ 等目录图）
	_ = s.db.QueryRow(`SELECT artwork_path FROM collections WHERE id=?`, cid).Scan(&path)
	if strings.HasPrefix(path, "embedded:") {
		// 内嵌封面 → 解析回 media_item 的 path（由 artwork.Get 抽帧）
		path = ""
	}
	// 2) 内嵌封面：取带 attached_pic 的条目原文件
	if path == "" {
		_ = s.db.QueryRow(`SELECT m.path FROM collections c JOIN media_items m ON m.id=c.artwork_item_id
			WHERE c.id=? AND c.artwork_item_id!=0`, cid).Scan(&path)
	}
	// 3) 兜底：实时扫描目录（兼容旧库/新放入的图）
	if path == "" {
		var p string
		_ = s.db.QueryRow(`SELECT path FROM media_items WHERE collection_id=? ORDER BY position_in_container LIMIT 1`, cid).Scan(&p)
		if p != "" {
			path = scanner.FindArtwork(filepath.Dir(p))
		}
	}
	if path == "" {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.WriteHeader(http.StatusNotFound)
		return
	}
	size := artworkSize(r.URL.Query().Get("size"))
	data, ctype, err := s.art.Get(path, size)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	_, _ = w.Write(data)
}

// ---------- 健康与指标（DEP-12） ----------

func (s *Server) hHealth(w http.ResponseWriter, r *http.Request) {
	dbOK := s.db.Ping() == nil
	scanning := 0
	for _, st := range s.scan.SnapshotAll() {
		if st.Status == "running" {
			scanning++
		}
	}
	ffmpegOK := fileExistsAbs(s.cfg.FFmpegPath)
	diskFree := diskFreeBytes(s.cfg.DataDir)
	status := "ok"
	code := http.StatusOK
	if !dbOK || !ffmpegOK {
		status = "degraded"
		code = http.StatusServiceUnavailable
	}
	s.json(w, code, map[string]any{
		"status": status, "db": dbOK, "ffmpeg": ffmpegOK,
		"scanning": scanning, "diskFreeBytes": diskFree,
		"uptimeSeconds": int(time.Since(s.startedAt).Seconds()),
		"version":       Version,
	})
}

func (s *Server) hMetrics(w http.ResponseWriter, r *http.Request) {
	var b strings.Builder
	writeMetric := func(name, help, typ string, v any) {
		fmt.Fprintf(&b, "# HELP sonrai_%s %s\n# TYPE sonrai_%s %s\nsonrai_%s %v\n", name, help, name, typ, name, v)
	}
	count := func(q string) int64 {
		var n int64
		_ = s.db.QueryRow(q).Scan(&n)
		return n
	}
	writeMetric("media_items_total", "媒体条目总数", "gauge", count(`SELECT COUNT(*) FROM media_items`))
	writeMetric("collections_total", "专辑/书总数", "gauge", count(`SELECT COUNT(*) FROM collections`))
	writeMetric("chapters_total", "章节映射条目数", "gauge", count(`SELECT COUNT(*) FROM chapters`))
	writeMetric("books_total", "有声书数", "gauge", count(`SELECT COUNT(*) FROM collections WHERE content_type='audiobook'`))
	writeMetric("progress_rows_total", "进度记录数", "gauge", count(`SELECT COUNT(*) FROM listen_progress`))
	writeMetric("scan_running", "进行中的扫描数", "gauge", func() int64 {
		var n int64
		for _, st := range s.scan.SnapshotAll() {
			if st.Status == "running" {
				n++
			}
		}
		return n
	}())
	writeMetric("transcode_slots", "转码并发上限", "gauge", s.cfg.TranscodeMaxConcurrency)
	writeMetric("uptime_seconds", "运行时长", "counter", int(time.Since(s.startedAt).Seconds()))
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	_, _ = io.WriteString(w, b.String())
}

// ---------- SPA ----------

func (s *Server) spaHandler() http.Handler {
	sub, err := fs.Sub(s.static, ".")
	if err != nil {
		sub = s.static
	}
	fileServer := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := filepath.Clean(strings.TrimPrefix(r.URL.Path, "/"))
		if p == "." || p == "/" {
			p = "index.html"
		}
		if f, err := sub.Open(p); err == nil {
			_ = f.Close()
			if r.URL.Path == "/index.html" {
				http.Redirect(w, r, "./", http.StatusFound)
				return
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		// 客户端路由回退（SPA）
		index, err := fs.ReadFile(sub, "index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(index)
	})
}

// ---------- 小工具 ----------

func (s *Server) json(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) serverErr(w http.ResponseWriter, err error) {
	s.log.Error("API 错误", "err", err)
	s.json(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
}

// attachRatings 批量填充当前用户评分（避免 N+1）。
func (s *Server) attachRatings(userID int64, items []*model.Collection) {
	m := model.RatingMap(s.db, userID, "collection")
	for _, c := range items {
		if v, ok := m[c.ID]; ok {
			c.Rating = v
		}
	}
}

func (s *Server) attachProgress(userID int64, items []*model.Collection) {
	for _, c := range items {
		p, err := model.GetProgress(s.db, userID, c.ID)
		if err == nil {
			c.Progress = p
		}
	}
}

func (s *Server) userCanAccessLibrary(u *auth.User, libID int64) bool {
	if u.IsAdmin {
		return true
	}
	ids, err := s.auth.UserLibraryIDs(u.ID, false)
	if err != nil {
		return false
	}
	for _, id := range ids {
		if id == libID {
			return true
		}
	}
	return false
}

func (s *Server) isTLS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (s *Server) cookiePath() string {
	if s.cfg.BaseURL != "" {
		return s.cfg.BaseURL
	}
	return "/"
}

// trustedProxy 判断请求是否来自配置的可信反代（USR-02）。
// 支持精确 IP 与 CIDR；未配置 TrustedProxies 时一律不信任头部。
func (s *Server) trustedProxy(r *http.Request) bool {
	proxies := s.cfg.Auth.TrustedProxies
	if len(proxies) == 0 {
		return false
	}
	ip := net.ParseIP(clientIP(r))
	if ip == nil {
		return false
	}
	for _, entry := range proxies {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if strings.Contains(entry, "/") {
			if _, cidr, err := net.ParseCIDR(entry); err == nil && cidr.Contains(ip) {
				return true
			}
		} else if net.ParseIP(entry) != nil && net.ParseIP(entry).Equal(ip) {
			return true
		}
	}
	return false
}

func clientIP(r *http.Request) string {
	if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
		if i := strings.Index(fwd, ","); i > 0 {
			return strings.TrimSpace(fwd[:i])
		}
		return strings.TrimSpace(fwd)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func defaultTranscodeTarget(ext string) string {
	switch strings.ToLower(ext) {
	case ".m4b", ".m4a", ".mp3", ".ogg", ".oga", ".opus":
		return "opus"
	default:
		return "opus"
	}
}

func bitrateFromRequest(q map[string][]string, u *auth.User) int {
	v := firstQuery(q, "bitrate")
	if n, err := strconv.Atoi(v); err == nil && n > 0 {
		if u.MaxBitrate > 0 && n > u.MaxBitrate {
			return u.MaxBitrate // 用户档位上限（PLA-01 / USR-03）
		}
		return n
	}
	if u.MaxBitrate > 0 {
		return u.MaxBitrate
	}
	return 0
}

func firstQuery(q map[string][]string, k string) string {
	if v, ok := q[k]; ok && len(v) > 0 {
		return v[0]
	}
	return ""
}

func num(s string) float64 {
	f, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return f
}

func intDefault(v, def int) int {
	if v <= 0 {
		return def
	}
	return v
}

func round2(v float64) float64 { return float64(int64(v*100+0.5)) / 100 }

func artworkSize(v string) int {
	switch v {
	case "small", "thumb":
		return 160
	case "medium":
		return 400
	default:
		return 800
	}
}

func atoiDefaultStr(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

func fileExistsAbs(p string) bool {
	if strings.ContainsAny(p, "/") {
		_, err := os.Stat(p)
		return err == nil
	}
	_, err := exec.LookPath(p)
	return err == nil
}

func scanCollectionRows(rows *sql.Rows) (*model.Collection, error) {
	var c model.Collection
	var artists, genres, authors, narrators string
	var comp int
	if err := rows.Scan(&c.ID, &c.LibraryID, &c.ContentType, &c.Title, &c.AlbumArtist, &artists, &c.Year, &genres,
		&c.DurationSec, &c.NumItems, &c.AddedAt, &c.ArtworkItemID, &comp,
		&authors, &narrators, &c.Series, &c.SeriesPosition, &c.AsinIsbn, &c.Publisher, &c.PubYear,
		&c.Language, &c.ContentRating, &c.Synopsis, &c.ChapterSource, &c.DurationTotal); err != nil {
		return nil, err
	}
	c.Artists = decodeStrings(artists)
	c.Genres = decodeStrings(genres)
	c.Authors = decodeStrings(authors)
	c.Narrators = decodeStrings(narrators)
	c.Compilation = comp != 0
	return &c, nil
}

func scanItemRows(rows *sql.Rows) (*model.MediaItem, error) {
	var m model.MediaItem
	var artists, genres string
	var art, emb, prot, inc int
	var rgTG, rgTP, rgAG, rgAP sql.NullFloat64
	if err := rows.Scan(&m.ID, &m.CollectionID, &m.LibraryID, &m.ContentType, &m.Path, &m.Title, &m.ArtistDisplay,
		&m.AlbumArtist, &artists, &m.TrackNumber, &m.DiscNumber, &m.PositionInContainer, &m.OffsetSec, &m.DurationSec,
		&m.BitrateKbps, &m.Format, &m.Codec, &m.SampleRate, &m.Channels, &m.BitsPerSample, &m.Year, &genres,
		&m.SizeBytes, &art, &emb, &prot, &inc, &rgTG, &rgTP, &rgAG, &rgAP, &m.ISRC); err != nil {
		return nil, err
	}
	m.Artists = decodeStrings(artists)
	m.Genres = decodeStrings(genres)
	m.HasArtwork = art != 0
	m.EmbeddedChapters = emb != 0
	m.Protected = prot != 0
	m.IncompleteMetadata = inc != 0
	return &m, nil
}

func decodeStrings(s string) []string {
	var out []string
	if s != "" {
		_ = json.Unmarshal([]byte(s), &out)
	}
	return out
}

func randomID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// ---------- 歌单与智能歌单（PLS-01/02、BRS-07） ----------

func (s *Server) hListPlaylists(w http.ResponseWriter, r *http.Request) {
	items, err := model.ListPlaylists(s.db, userFrom(r).ID)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, items)
}

func (s *Server) hCreatePlaylist(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var body struct {
		Name  string            `json:"name"`
		Rules *model.SmartRules `json:"rules"` // 非空 → 智能歌单
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Name) == "" {
		s.json(w, http.StatusBadRequest, map[string]string{"error": "name 必填"})
		return
	}
	rules := ""
	if body.Rules != nil {
		b, _ := json.Marshal(body.Rules)
		rules = string(b)
	}
	id, err := model.CreatePlaylist(s.db, u.ID, body.Name, rules)
	if err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.json(w, http.StatusCreated, map[string]int64{"id": id})
}

func (s *Server) ownPlaylist(w http.ResponseWriter, r *http.Request) *model.Playlist {
	u := userFrom(r)
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var p model.Playlist
	var rules string
	var pub int
	err := s.db.QueryRow(`SELECT id,user_id,name,rules,is_public,created_at,updated_at FROM playlists WHERE id=?`, id).
		Scan(&p.ID, &p.UserID, &p.Name, &rules, &pub, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		s.json(w, http.StatusNotFound, map[string]string{"error": "歌单不存在"})
		return nil
	}
	// 公开歌单所有人可读；私有仅 owner（USR-08 隔离精神）
	if p.UserID != u.ID && pub == 0 {
		s.json(w, http.StatusForbidden, map[string]string{"error": "无权访问该歌单"})
		return nil
	}
	p.Rules = rules
	p.IsSmart = rules != ""
	p.IsPublic = pub != 0
	return &p
}

func (s *Server) hGetPlaylist(w http.ResponseWriter, r *http.Request) {
	p := s.ownPlaylist(w, r)
	if p == nil {
		return
	}
	items, err := model.GetPlaylistItems(s.db, p, p.UserID)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, map[string]any{"playlist": p, "items": items})
}

func (s *Server) hPatchPlaylist(w http.ResponseWriter, r *http.Request) {
	p := s.ownPlaylist(w, r)
	if p == nil || p.UserID != userFrom(r).ID {
		if p != nil {
			s.json(w, http.StatusForbidden, map[string]string{"error": "仅创建者可修改"})
		}
		return
	}
	var body struct {
		Name     *string           `json:"name"`
		IsPublic *bool             `json:"isPublic"`
		Rules    *model.SmartRules `json:"rules"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if body.Name != nil && strings.TrimSpace(*body.Name) != "" {
		_ = model.RenamePlaylist(s.db, p.UserID, p.ID, strings.TrimSpace(*body.Name))
	}
	if body.IsPublic != nil {
		_, _ = s.db.Exec(`UPDATE playlists SET is_public=? WHERE id=?`, b2i(*body.IsPublic), p.ID)
	}
	if body.Rules != nil {
		b, _ := json.Marshal(body.Rules)
		_, _ = s.db.Exec(`UPDATE playlists SET rules=?,updated_at=? WHERE id=?`, string(b), time.Now().Unix(), p.ID)
	}
	s.json(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) hDeletePlaylist(w http.ResponseWriter, r *http.Request) {
	p := s.ownPlaylist(w, r)
	if p == nil {
		return
	}
	if p.UserID != userFrom(r).ID {
		s.json(w, http.StatusForbidden, map[string]string{"error": "仅创建者可删除"})
		return
	}
	if err := model.DeletePlaylist(s.db, p.UserID, p.ID); err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) hAddPlaylistTracks(w http.ResponseWriter, r *http.Request) {
	p := s.ownPlaylist(w, r)
	if p == nil {
		return
	}
	if p.UserID != userFrom(r).ID {
		s.json(w, http.StatusForbidden, map[string]string{"error": "仅创建者可编辑"})
		return
	}
	if p.IsSmart {
		s.json(w, http.StatusBadRequest, map[string]string{"error": "智能歌单按规则动态求值，不能手动加曲"})
		return
	}
	var body struct {
		MediaItemIDs []int64 `json:"mediaItemIds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.MediaItemIDs) == 0 {
		s.json(w, http.StatusBadRequest, map[string]string{"error": "mediaItemIds 必填"})
		return
	}
	if err := model.AddTracks(s.db, p.ID, body.MediaItemIDs); err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) hRemovePlaylistTrack(w http.ResponseWriter, r *http.Request) {
	p := s.ownPlaylist(w, r)
	if p == nil || p.UserID != userFrom(r).ID {
		return
	}
	itemID, _ := strconv.ParseInt(r.PathValue("itemId"), 10, 64)
	if err := model.RemoveTrack(s.db, p.ID, itemID); err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) hReorderPlaylist(w http.ResponseWriter, r *http.Request) {
	p := s.ownPlaylist(w, r)
	if p == nil || p.UserID != userFrom(r).ID {
		return
	}
	var body struct {
		MediaItemIDs []int64 `json:"mediaItemIds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := model.ReorderTracks(s.db, p.ID, body.MediaItemIDs); err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) hExportPlaylist(w http.ResponseWriter, r *http.Request) {
	p := s.ownPlaylist(w, r)
	if p == nil {
		return
	}
	m3u, err := model.ExportM3U(s.db, p)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "audio/x-mpegurl; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.m3u"`, db.Slug(p.Name)))
	_, _ = io.WriteString(w, m3u)
}

// hExportPlaylistJSON 导出歌单为 JSON（PLS-01）：含曲目元数据与路径，便于备份/迁移。
func (s *Server) hExportPlaylistJSON(w http.ResponseWriter, r *http.Request) {
	p := s.ownPlaylist(w, r)
	if p == nil {
		return
	}
	items, err := model.GetPlaylistItems(s.db, p, p.UserID)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	type track struct {
		ID       int64   `json:"id"`
		Title    string  `json:"title"`
		Artist   string  `json:"artist"`
		Album    string  `json:"album,omitempty"`
		Path     string  `json:"path"`
		Duration float64 `json:"durationSec"`
	}
	out := make([]track, 0, len(items))
	for _, m := range items {
		out = append(out, track{ID: m.ID, Title: m.Title, Artist: m.ArtistDisplay, Path: m.Path, Duration: m.DurationSec})
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.json"`, db.Slug(p.Name)))
	s.json(w, http.StatusOK, map[string]any{
		"name": p.Name, "isSmart": p.IsSmart, "createdAt": p.CreatedAt, "tracks": out,
	})
}

// hImportPlaylistM3U 从 M3U 文本导入曲目（PLS-01）：按文件路径匹配曲库中的 media_items。
func (s *Server) hImportPlaylistM3U(w http.ResponseWriter, r *http.Request) {
	p := s.ownPlaylist(w, r)
	if p == nil {
		return
	}
	if p.UserID != userFrom(r).ID {
		s.json(w, http.StatusForbidden, map[string]string{"error": "仅创建者可编辑"})
		return
	}
	if p.IsSmart {
		s.json(w, http.StatusBadRequest, map[string]string{"error": "智能歌单不能手动导入"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20)) // 上限 8MB
	if err != nil {
		s.serverErr(w, err)
		return
	}
	var ids []int64
	seen := map[int64]bool{}
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// 兼容 file:// URI 与相对/绝对路径
		path := line
		if strings.HasPrefix(path, "file://") {
			path = strings.TrimPrefix(path, "file://")
		}
		var id int64
		if s.db.QueryRow(`SELECT id FROM media_items WHERE path=? LIMIT 1`, path).Scan(&id) == nil && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		s.json(w, http.StatusBadRequest, map[string]string{"error": "未匹配到曲库中的曲目"})
		return
	}
	if err := model.AddTracks(s.db, p.ID, ids); err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, map[string]any{"added": len(ids)})
}

// ---------- 歌词（LYR-01/02） ----------

// hLyrics：优先内嵌/同名 .lrc/.txt，其次影子校正表叠加 offset。
func (s *Server) hLyrics(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	id, _ := strconv.ParseInt(r.PathValue("itemId"), 10, 64)
	m, _ := model.GetItem(s.db, id)
	if m == nil || m.ContentType == model.ContentTypeAudiobook {
		s.json(w, http.StatusNotFound, map[string]string{"error": "无歌词"})
		return
	}
	text := ""
	// 1) 同名 .lrc / .txt（LIB-11）
	dir := filepath.Dir(m.Path)
	base := strings.TrimSuffix(filepath.Base(m.Path), filepath.Ext(m.Path))
	for _, cand := range []string{base + ".lrc", base + ".txt", "lyrics.lrc"} {
		if b, err := os.ReadFile(filepath.Join(dir, cand)); err == nil {
			text = string(b)
			break
		}
	}
	if text == "" {
		// 2) 内嵌 USLT（ffprobe 标签）
		if pr, err := s.probeFile(m.Path); err == nil {
			t := pr.MergedTags()
			text = firstNonEmptyStr(t["lyrics"], t["lyrics-eng"], t["unsynced lyrics"])
		}
	}
	if text == "" {
		s.json(w, http.StatusNotFound, map[string]string{"error": "无歌词"})
		return
	}
	parsed := lyrics.Parse(text)
	// 3) 影子 offset（LYR-02，绝不写回文件）
	var shift int64
	_ = s.db.QueryRow(`SELECT shift_ms FROM lyrics_corrections WHERE user_id=? AND media_item_id=?`, u.ID, id).Scan(&shift)
	parsed.Shift(shift)
	s.json(w, http.StatusOK, parsed)
}

func (s *Server) hLyricsOffset(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	id, _ := strconv.ParseInt(r.PathValue("itemId"), 10, 64)
	var body struct {
		DeltaMs  int64 `json:"deltaMs"` // ±200ms 步进（LYR-02）
		Absolute bool  `json:"absolute"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if body.Absolute {
		_, _ = s.db.Exec(`INSERT INTO lyrics_corrections(user_id,media_item_id,shift_ms,updated_at) VALUES(?,?,?,?)
			ON CONFLICT(user_id,media_item_id) DO UPDATE SET shift_ms=excluded.shift_ms,updated_at=excluded.updated_at`,
			u.ID, id, body.DeltaMs, time.Now().Unix())
	} else {
		_, _ = s.db.Exec(`INSERT INTO lyrics_corrections(user_id,media_item_id,shift_ms,updated_at) VALUES(?,?,?,?)
			ON CONFLICT(user_id,media_item_id) DO UPDATE SET shift_ms=lyrics_corrections.shift_ms+excluded.shift_ms,updated_at=excluded.updated_at`,
			u.ID, id, body.DeltaMs, time.Now().Unix())
	}
	s.json(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) probeFile(path string) (*scanner.ProbeResult, error) {
	return scanner.ProbeWith(s.cfg.FFprobePath, path)
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// hWatchStatus：每库监听模式与挂载类型（DEP-14 设置页展示）。
func (s *Server) hWatchStatus(w http.ResponseWriter, r *http.Request) {
	if s.watch == nil {
		s.json(w, http.StatusOK, []map[string]any{})
		return
	}
	s.json(w, http.StatusOK, s.watch.Status())
}

// Scanner 暴露扫描器（watcher 复用同一实例避免并发扫描打架）。
func (s *Server) Scanner() *scanner.Scanner { return s.scan }

type syncer interface{ SyncLibraries() }

// notifyWatcher 库集合变化后让监听器对齐（DEP-14：新库立即进入事件监听）。
func (s *Server) notifyWatcher() {
	if sy, ok := s.watch.(syncer); ok {
		go sy.SyncLibraries()
	}
}

// ---------- 事件流（API-03） ----------

func (s *Server) hEvents(w http.ResponseWriter, r *http.Request) { s.hub.ServeSSE(w, r) }

// ---------- 分享链接（USR-05） ----------

func (s *Server) hCreateShare(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var body struct {
		Kind        string  `json:"kind"`
		ItemID      int64   `json:"itemId"`
		Password    string  `json:"password"`
		TTLSecs     int64   `json:"ttlSeconds"`
		PreviewSecs float64 `json:"previewSecs"` // 书：>0 限制试听秒数；-1=整本
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	// 书默认仅试听第一章（PRD 默认），可用 previewSecs=-1 显式整本
	if body.PreviewSecs == 0 {
		if body.Kind == "collection" {
			if c, _ := model.GetCollection(s.db, body.ItemID); c != nil && c.ContentType == model.ContentTypeAudiobook {
				if chs, _ := model.ListChapters(s.db, c.ID); len(chs) > 0 {
					body.PreviewSecs = chs[0].EndSec
				}
			}
		}
	} else if body.PreviewSecs < 0 {
		body.PreviewSecs = 0
	}
	lnk, err := share.Create(s.db, u.ID, body.Kind, body.ItemID, body.Password, body.TTLSecs, body.PreviewSecs)
	if err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	base := strings.TrimRight(s.cfg.BaseURL, "/")
	s.json(w, http.StatusCreated, map[string]any{"token": lnk.Token, "url": base + "/s/" + lnk.Token})
}

func (s *Server) hListShares(w http.ResponseWriter, r *http.Request) {
	items, err := share.ListByUser(s.db, userFrom(r).ID)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	base := strings.TrimRight(s.cfg.BaseURL, "/")
	type out struct {
		*share.Link
		URL string `json:"url"`
	}
	var res []out
	for i := range items {
		res = append(res, out{&items[i], base + "/s/" + items[i].Token})
	}
	s.json(w, http.StatusOK, res)
}

func (s *Server) hRevokeShare(w http.ResponseWriter, r *http.Request) {
	if err := share.Delete(s.db, userFrom(r).ID, r.PathValue("token")); err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, map[string]bool{"ok": true})
}

// shareResolve 公共解析：token → link + 权限校验（可选 ?p= 密码）。
func (s *Server) shareResolve(w http.ResponseWriter, r *http.Request) (*share.Link, bool) {
	lnk, err := share.Get(s.db, r.PathValue("token"))
	if err != nil {
		s.json(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return nil, false
	}
	if err := lnk.Authorize(r.URL.Query().Get("p")); err != nil {
		s.json(w, http.StatusForbidden, map[string]string{"error": err.Error()})
		return nil, false
	}
	share.Touch(s.db, lnk.Token)
	return lnk, true
}

func (s *Server) hSharePage(w http.ResponseWriter, r *http.Request) {
	// 分享落地页：交给 SPA（index.html），由前端读 /api/v1/s/{token}/meta
	if s.static == nil {
		http.NotFound(w, r)
		return
	}
	r2 := r.Clone(r.Context())
	r2.URL.Path = "/"
	s.spaHandler().ServeHTTP(w, r2)
}

func (s *Server) hShareMeta(w http.ResponseWriter, r *http.Request) {
	lnk, ok := s.shareResolve(w, r)
	if !ok {
		return
	}
	resp := map[string]any{"kind": lnk.Kind, "previewSecs": lnk.PreviewSecs, "listenOnly": true}
	switch lnk.Kind {
	case "collection":
		c, err := model.GetCollection(s.db, lnk.ItemID)
		if err != nil || c == nil {
			s.json(w, http.StatusNotFound, map[string]string{"error": "内容不存在"})
			return
		}
		// 分享页只暴露必要字段：标题/艺术家/曲目（含时长），不暴露路径与库结构
		items, _ := model.ListItems(s.db, c.ID)
		resp["title"] = c.Title
		resp["artist"] = c.AlbumArtist
		resp["contentType"] = c.ContentType
		resp["synopsis"] = c.Synopsis
		resp["chapters"] = c.Chapters
		if c.Chapters == nil && len(c.Chapters) == 0 && c.ContentType == model.ContentTypeAudiobook {
			resp["chapters"], _ = model.ListChapters(s.db, c.ID)
		}
		type pubItem struct {
			ID       int64   `json:"id"`
			Title    string  `json:"title"`
			Duration float64 `json:"durationSec"`
		}
		var pi []pubItem
		for _, m := range items {
			pi = append(pi, pubItem{m.ID, m.Title, m.DurationSec})
		}
		resp["items"] = pi
		if lnk.PreviewSecs > 0 && c.ContentType == model.ContentTypeAudiobook {
			resp["note"] = fmt.Sprintf("试听预览：前 %d 秒", int(lnk.PreviewSecs))
		}
	case "playlist":
		var p model.Playlist
		var rules string
		var pub int
		if err := s.db.QueryRow(`SELECT id,name,rules,is_public FROM playlists WHERE id=?`, lnk.ItemID).Scan(&p.ID, &p.Name, &rules, &pub); err != nil {
			s.json(w, http.StatusNotFound, map[string]string{"error": "歌单不存在"})
			return
		}
		p.Rules = rules
		p.IsSmart = rules != ""
		items, _ := model.GetPlaylistItems(s.db, &p, p.UserID)
		resp["title"] = p.Name
		type pubItem struct {
			ID       int64   `json:"id"`
			Title    string  `json:"title"`
			Artist   string  `json:"artist"`
			Duration float64 `json:"durationSec"`
			Kind     string  `json:"contentType"`
		}
		var pi []pubItem
		for _, m := range items {
			pi = append(pi, pubItem{m.ID, m.Title, m.ArtistDisplay, m.DurationSec, m.ContentType})
		}
		resp["items"] = pi
	}
	s.json(w, http.StatusOK, resp)
}

// hShareStream 分享流：仅转码输出（只听不下载，PLA-10/USR-05）；书受 previewSecs 截断。
func (s *Server) hShareStream(w http.ResponseWriter, r *http.Request) {
	lnk, ok := s.shareResolve(w, r)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("itemId"), 10, 64)
	m, err := model.GetItem(s.db, id)
	if err != nil || m == nil {
		s.json(w, http.StatusNotFound, map[string]string{"error": "曲目不存在"})
		return
	}
	// 归属校验：条目必须属于分享对象
	if lnk.Kind == "collection" && m.CollectionID != lnk.ItemID {
		s.json(w, http.StatusForbidden, map[string]string{"error": "不属于该分享"})
		return
	}
	if lnk.Kind == "playlist" {
		var n int
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM playlist_tracks WHERE playlist_id=? AND media_item_id=?`, lnk.ItemID, id).Scan(&n)
		if n == 0 {
			s.json(w, http.StatusForbidden, map[string]string{"error": "不属于该分享"})
			return
		}
	}
	ext := strings.ToLower(filepath.Ext(m.Path))
	if ext == ".m4b" {
		ext = ".m4a" // 书章节文件对浏览器按 m4a 直出
	}
	q := r.URL.Query()
	format := q.Get("format")
	if format == "" || format == "raw" {
		format = "opus" // 分享强制转码：不可获得原始文件
	}
	w.Header().Set("Cache-Control", "no-store")
	lim := lnk.PreviewSecs
	if m.ContentType == model.ContentTypeAudiobook && lim <= 0 {
		// 书的分享默认在 collection 级 previewSecs（首章），此处若为 0 且为分享态 → 仍按首章限制
		if c, _ := model.GetCollection(s.db, m.CollectionID); c != nil {
			if chs, _ := model.ListChapters(s.db, c.ID); len(chs) > 0 {
				lim = chs[0].EndSec
			}
		}
	}
	if lim > 0 {
		w.Header().Set("X-Sonrai-Preview-Seconds", strconv.FormatFloat(lim, 'f', 0, 64))
	}
	if err := s.stream.ServeItemLimited(w, r, m.Path, ext, 0, format, "opus", 96, 0, lim); err != nil {
		s.streamErr(w, err)
	}
}

func (s *Server) hShareArtwork(w http.ResponseWriter, r *http.Request) {
	lnk, ok := s.shareResolve(w, r)
	if !ok {
		return
	}
	if lnk.Kind != "collection" {
		http.NotFound(w, r)
		return
	}
	r2 := r.Clone(r.Context())
	r2.URL.Path = "/api/v1/artwork/" + r.PathValue("cid")
	// 临时把 token 校验转成内部 artwork 处理：直接复用（分享 artwork 无敏感路径信息）
	s.hArtworkAs(lnk, w, r, r.PathValue("cid"))
}

// hPublicArtwork 免认证封面：仅供 Media Session 系统 UI 加载（车机天际屏/锁屏）。
// 复用 hArtwork 的封面解析（目录图/内嵌抽帧），仅输出图片本身、限定尺寸，不暴露路径或元数据。
func (s *Server) hPublicArtwork(w http.ResponseWriter, r *http.Request) {
	cid, _ := strconv.ParseInt(r.PathValue("collectionId"), 10, 64)
	if cid <= 0 {
		http.NotFound(w, r)
		return
	}
	// 车机封面诊断：记录系统 UI 是否真的来取封面（UA + 尺寸），便于定位"天际屏不显示封面"
	if s.cfg.LogLevel == "debug" {
		s.log.Debug("系统UI取封面", "cid", cid, "size", r.URL.Query().Get("size"), "ua", r.UserAgent())
	}
	var path string
	_ = s.db.QueryRow(`SELECT artwork_path FROM collections WHERE id=?`, cid).Scan(&path)
	if strings.HasPrefix(path, "embedded:") {
		path = ""
	}
	if path == "" {
		_ = s.db.QueryRow(`SELECT m.path FROM collections c JOIN media_items m ON m.id=c.artwork_item_id
			WHERE c.id=? AND c.artwork_item_id!=0`, cid).Scan(&path)
	}
	if path == "" {
		var p string
		_ = s.db.QueryRow(`SELECT path FROM media_items WHERE collection_id=? ORDER BY position_in_container LIMIT 1`, cid).Scan(&p)
		if p != "" {
			path = scanner.FindArtwork(filepath.Dir(p))
		}
	}
	if path == "" {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.WriteHeader(http.StatusNotFound)
		return
	}
	size := artworkSize(r.URL.Query().Get("size"))
	data, ctype, err := s.art.Get(path, size)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

// hArtworkAs 以分享上下文渲染 artwork（等价 hArtwork 但走分享权限）。
func (s *Server) hArtworkAs(_ *share.Link, w http.ResponseWriter, _ *http.Request, cidStr string) {
	cid, _ := strconv.ParseInt(cidStr, 10, 64)
	var path string
	_ = s.db.QueryRow(`SELECT m.path FROM collections c JOIN media_items m ON m.id=c.artwork_item_id WHERE c.id=?`, cid).Scan(&path)
	if path == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	data, ctype, err := s.art.Get(path, 400)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(data)
}

// ---------- Webhook 管理（API-03，管理员） ----------

func (s *Server) hListWebhooks(w http.ResponseWriter, _ *http.Request) {
	items, err := s.hub.ListWebhooks()
	if err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, items)
}

func (s *Server) hAddWebhook(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL    string   `json:"url"`
		Events []string `json:"events"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !strings.HasPrefix(body.URL, "http") {
		s.json(w, http.StatusBadRequest, map[string]string{"error": "url 必填（http/https）"})
		return
	}
	// 隐私边界（USR-06）：默认零外呼 —— webhook 是管理员显式创建的目标，事件仅含 id 不含标题
	id, err := s.hub.AddWebhook(body.URL, body.Events)
	if err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.json(w, http.StatusCreated, map[string]int64{"id": id})
}

func (s *Server) hDeleteWebhook(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.hub.DeleteWebhook(id); err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- 电台/混搭（BRS-08，仅音乐） ----------

// POST /radio {seed:{artist,genre,albumId,favorite,recent}, nonce?, limit?} → items（带 contentType=music 保证）
func (s *Server) hRadio(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var body struct {
		Seed  model.RadioSeed `json:"seed"`
		Nonce string          `json:"nonce"`
		Limit int             `json:"limit"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if body.Nonce == "" {
		body.Nonce = randomID() // "刷新换一批" = 新 nonce
	}
	items, err := model.Radio(s.db, u.ID, body.Seed, body.Nonce, body.Limit)
	if err != nil {
		s.json(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
		return
	}
	s.hub.Publish(events.Event{Type: "radio_start", UserID: u.ID, Data: map[string]any{"count": len(items), "seed": body.Seed}})
	s.json(w, http.StatusOK, map[string]any{"items": items, "nonce": body.Nonce})
}

// ---------- 用户管理（USR-01/03/08、ABD-15） ----------

func (s *Server) hListUsers(w http.ResponseWriter, _ *http.Request) {
	users, err := s.auth.ListUsers()
	if err != nil {
		s.serverErr(w, err)
		return
	}
	// 补库授权（USR-01：每个成员可访问哪些库）
	type out struct {
		*auth.User
	}
	var res []*auth.User
	for _, u := range users {
		ids, _ := s.auth.UserLibraryIDs(u.ID, u.IsAdmin)
		u.LibraryIDs = ids
		res = append(res, u)
	}
	s.json(w, http.StatusOK, res)
}

func (s *Server) hCreateUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username   string  `json:"username"`
		Password   string  `json:"password"`
		Name       string  `json:"name"`
		IsAdmin    bool    `json:"isAdmin"`
		LibraryIDs []int64 `json:"libraryIds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	u, err := s.auth.CreateManagedUser(body.Username, body.Password, body.Name, body.IsAdmin, body.LibraryIDs)
	if err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	ids, _ := s.auth.UserLibraryIDs(u.ID, u.IsAdmin)
	u.LibraryIDs = ids
	s.hub.Publish(events.Event{Type: "user_created", Data: map[string]any{"userId": u.ID}})
	s.json(w, http.StatusCreated, u)
}

func (s *Server) hPatchUser(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	pw, _ := body["password"].(string)
	delete(body, "password")
	// libraryIds 单独处理（USR-01 库授权）
	var libIDs []int64
	if raw, ok := body["libraryIds"]; ok {
		if arr, ok2 := raw.([]any); ok2 {
			for _, v := range arr {
				if f, ok3 := v.(float64); ok3 {
					libIDs = append(libIDs, int64(f))
				}
			}
		}
		delete(body, "libraryIds")
	}
	u, err := s.auth.UpdateUser(id, body, pw)
	if err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if libIDs != nil {
		if err := s.auth.SetUserLibraries(id, libIDs); err != nil {
			s.serverErr(w, err)
			return
		}
		ids, _ := s.auth.UserLibraryIDs(id, u.IsAdmin)
		u.LibraryIDs = ids
	}
	s.json(w, http.StatusOK, u)
}

func (s *Server) hDeleteUser(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if u := userFrom(r); u != nil && u.ID == id {
		s.json(w, http.StatusBadRequest, map[string]string{"error": "不能删除自己"})
		return
	}
	if err := s.auth.DeleteUser(id); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.json(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) hResetUserProgress(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.auth.ResetUserProgress(id); err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- 评分（BRS-02/03） ----------

func (s *Server) hSetRating(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	typ := r.PathValue("type")
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var body struct {
		Stars int `json:"stars"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if typ != "collection" && typ != "media_item" {
		s.json(w, http.StatusBadRequest, map[string]string{"error": "type 无效"})
		return
	}
	if err := model.SetRating(s.db, u.ID, typ, id, body.Stars); err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, map[string]int{"stars": body.Stars})
}

// ---------- 统计（BRS-13 / ABD-17） ----------

func (s *Server) hMyStats(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	st, err := model.StatsFor(s.db, u.ID, days)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, st)
}

func (s *Server) hMyHistory(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := model.History(s.db, u.ID, limit)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	s.json(w, http.StatusOK, items)
}
