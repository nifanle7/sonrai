// 播放样式插件管理端点（PLG-01~16）。
package httpapi

import (
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"sonrai/internal/plugins"
)

func (s *Server) pluginStore() (*plugins.Store, bool) {
	if s.plugins == nil { return nil, false }
	return s.plugins, true
}

func (s *Server) plugUnavailable(w http.ResponseWriter) bool {
	if _, ok := s.pluginStore(); !ok {
		s.json(w, http.StatusServiceUnavailable, map[string]string{"error": "插件功能不可用"})
		return true
	}
	return false
}

// GET /api/v1/player-plugins → 已安装插件列表（内置插件由前端注册表提供）。
func (s *Server) hListPlugins(w http.ResponseWriter, _ *http.Request) {
	if s.plugUnavailable(w) { return }
	list, err := s.plugins.List()
	if err != nil { s.serverErr(w, err); return }
	s.json(w, http.StatusOK, list)
}

// POST /api/v1/player-plugins/install
// 两种来源：multipart 文件字段 "file"，或 JSON {"url":"...", "conflict":"replace"|"error"}。
func (s *Server) hInstallPlugin(w http.ResponseWriter, r *http.Request) {
	if s.plugUnavailable(w) { return }
	conflict := r.URL.Query().Get("conflict")
	if conflict == "" { conflict = "error" }

	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			s.json(w, http.StatusBadRequest, map[string]string{"error": "表单解析失败"}); return
		}
		f, _, err := r.FormFile("file")
		if err != nil { s.json(w, http.StatusBadRequest, map[string]string{"error": "缺少 file 字段"}); return }
		defer f.Close()
		rec, err := s.plugins.InstallZip(f, "upload", conflict)
		s.installResult(w, rec, err)
		return
	}

	var body struct {
		URL      string `json:"url"`
		Conflict string `json:"conflict"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.URL == "" {
		s.json(w, http.StatusBadRequest, map[string]string{"error": "url 必填"}); return
	}
	if body.Conflict != "" { conflict = body.Conflict }
	rec, err := s.plugins.InstallURL(body.URL, conflict)
	s.installResult(w, rec, err)
}

func (s *Server) installResult(w http.ResponseWriter, rec *plugins.Record, err error) {
	if err == nil {
		s.json(w, http.StatusCreated, rec); return
	}
	var conflict plugins.InstallConflict
	if errors.As(err, &conflict) {
		s.json(w, http.StatusConflict, map[string]any{
			"error": err.Error(), "id": conflict.ID, "oldVersion": conflict.OldVersion, "newVersion": conflict.NewVersion,
		})
		return
	}
	s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
}

func (s *Server) hUninstallPlugin(w http.ResponseWriter, r *http.Request) {
	if s.plugUnavailable(w) { return }
	if err := s.plugins.Uninstall(r.PathValue("id")); err != nil {
		s.json(w, http.StatusNotFound, map[string]string{"error": err.Error()}); return
	}
	s.json(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) hEnablePlugin(w http.ResponseWriter, r *http.Request)  { s.setPluginEnabled(w, r, true) }
func (s *Server) hDisablePlugin(w http.ResponseWriter, r *http.Request) { s.setPluginEnabled(w, r, false) }

func (s *Server) setPluginEnabled(w http.ResponseWriter, r *http.Request, enabled bool) {
	if s.plugUnavailable(w) { return }
	if err := s.plugins.SetEnabled(r.PathValue("id"), enabled); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()}); return
	}
	s.json(w, http.StatusOK, map[string]bool{"ok": true, "enabled": enabled})
}

func (s *Server) hRollbackPlugin(w http.ResponseWriter, r *http.Request) {
	if s.plugUnavailable(w) { return }
	if err := s.plugins.Rollback(r.PathValue("id")); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()}); return
	}
	rec, _ := s.plugins.Get(r.PathValue("id"))
	s.json(w, http.StatusOK, rec)
}

// ---------- 插件配置（PLG-11 / PLG-12） ----------

func (s *Server) configSyncEnabled() bool { return s.cfg != nil && s.cfg.Plugins.ConfigSync }

func (s *Server) hPluginConfigStatus(w http.ResponseWriter, _ *http.Request) {
	s.json(w, http.StatusOK, map[string]bool{"syncEnabled": s.configSyncEnabled()})
}

// GET /api/v1/player-plugin-index → 官方插件索引（供设置页展示与一键安装）。
func (s *Server) hPluginIndex(w http.ResponseWriter, _ *http.Request) {
	idx := plugins.GetIndex()
	if idx == nil { s.json(w, http.StatusServiceUnavailable, map[string]string{"error": "索引不可用"}); return }
	s.json(w, http.StatusOK, idx)
}

// GET /api/v1/player-plugins/{id}/config → 合并后的有效配置 + 锁定项 + 同步开关。
func (s *Server) hGetPluginConfig(w http.ResponseWriter, r *http.Request) {
	if s.plugUnavailable(w) { return }
	resp, err := s.plugins.GetConfig(userFrom(r).ID, r.PathValue("id"), s.configSyncEnabled())
	if err != nil { s.json(w, http.StatusNotFound, map[string]string{"error": err.Error()}); return }
	s.json(w, http.StatusOK, resp)
}

// PUT /api/v1/player-plugins/{id}/config → 保存用户配置（锁定字段忽略）。
func (s *Server) hPutPluginConfig(w http.ResponseWriter, r *http.Request) {
	if s.plugUnavailable(w) { return }
	if !s.configSyncEnabled() { s.json(w, http.StatusBadRequest, map[string]string{"error": "账号级配置同步未启用"}); return }
	var patch map[string]any
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil || patch == nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": "配置需为 JSON 对象"}); return
	}
	resp, err := s.plugins.PutConfig(userFrom(r).ID, r.PathValue("id"), patch, true)
	if err != nil { s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()}); return }
	s.json(w, http.StatusOK, resp)
}

// POST /api/v1/player-plugins/{id}/config/import → 整体导入配置（锁定字段忽略）。
func (s *Server) hImportPluginConfig(w http.ResponseWriter, r *http.Request) {
	if s.plugUnavailable(w) { return }
	if !s.configSyncEnabled() { s.json(w, http.StatusBadRequest, map[string]string{"error": "账号级配置同步未启用"}); return }
	var full map[string]any
	if err := json.NewDecoder(r.Body).Decode(&full); err != nil || full == nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": "配置需为 JSON 对象"}); return
	}
	resp, err := s.plugins.ImportConfig(userFrom(r).ID, r.PathValue("id"), full, true)
	if err != nil { s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()}); return }
	s.json(w, http.StatusOK, resp)
}

// PUT /api/v1/player-plugins/{id}/lock/{key} → 管理员锁定配置项（body: {"value": ...}）。
func (s *Server) hLockPluginConfig(w http.ResponseWriter, r *http.Request) {
	if s.plugUnavailable(w) { return }
	var body struct{ Value any `json:"value"` }
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": "请求体需含 value"}); return
	}
	if err := s.plugins.SetLock(r.PathValue("id"), r.PathValue("key"), body.Value); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()}); return
	}
	s.json(w, http.StatusOK, map[string]bool{"ok": true})
}

// DELETE /api/v1/player-plugins/{id}/lock/{key} → 解除锁定。
func (s *Server) hUnlockPluginConfig(w http.ResponseWriter, r *http.Request) {
	if s.plugUnavailable(w) { return }
	if err := s.plugins.RemoveLock(r.PathValue("id"), r.PathValue("key")); err != nil {
		s.serverErr(w, err); return
	}
	s.json(w, http.StatusOK, map[string]bool{"ok": true})
}

// GET /plugins/<id>/* → 插件包内静态资源（带正确 MIME 与缓存头）。
func (s *Server) hPluginAsset(w http.ResponseWriter, r *http.Request) {
	if s.plugUnavailable(w) { return }
	id := r.PathValue("id")
	rel := r.PathValue("rest")
	full, ok := s.plugins.File(id, rel)
	if !ok {
		http.NotFound(w, r); return
	}
	ext := strings.ToLower(filepath.Ext(full))
	if ct := mime.TypeByExtension(ext); ct != "" { w.Header().Set("Content-Type", ct) }
	switch ext {
	case ".js", ".css", ".json", ".webp", ".png", ".jpg", ".jpeg", ".gif", ".svg", ".glb", ".gltf":
		w.Header().Set("Cache-Control", "public, max-age=3600")
	default:
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	f, err := os.Open(full)
	if err != nil { http.NotFound(w, r); return }
	defer f.Close()
	modTime := time.Time{}
	if st, err := f.Stat(); err == nil { modTime = st.ModTime() }
	http.ServeContent(w, r, filepath.Base(full), modTime, f)
}
