// Package plugins 实现播放样式插件的服务端管理（PLG-01~16）。
// 插件落盘 DATA_DIR/plugins/<id>/，元数据入 plugins 表；管理员上传 zip 或 URL 拉取，
// 安装前做清单校验与配额检查，不执行任何插件代码。
package plugins

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// 默认配额（PLG-04 / PLG-14）。
const (
	DefaultMaxPlugins = 50
	DefaultMaxZip     = 10 << 20  // 10 MB 压缩前
	DefaultMaxUnzip   = 40 << 20  // 40 MB 解压后
	DefaultFetchSize  = 10 << 20  // URL 拉取上限
	DefaultFetchSecs  = 30
)

var idRe = regexp.MustCompile(`^[a-z0-9._-]+$`)

// allowedCapabilities 与前端 SDK 对齐（PLG-04）。
var allowedCapabilities = map[string]bool{
	"assets": true, "raf": true, "audio-analysis": true, "storage": true, "lyrics": true,
}
var allowedSlots = map[string]bool{
	"stage": true, "backdrop": true, "overlay": true, "headerAction": true,
}
var allowedMedia = map[string]bool{"music": true, "audiobook": true, "both": true}

// Manifest 插件清单（与 web SDK 的 PluginManifest 对应）。
type Manifest struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Description  string            `json:"description"`
	Version      string            `json:"version"`
	Author       string            `json:"author"`
	License      string            `json:"license"`
	SDK          string            `json:"sdk"`
	Engine       map[string]any    `json:"engine,omitempty"`
	Entry        string            `json:"entry,omitempty"`
	Capabilities []string          `json:"capabilities"`
	Slots        []string          `json:"slots"`
	Media        string            `json:"media"`
	Icon         string            `json:"icon,omitempty"`
	ConfigSchema map[string]any    `json:"configSchema,omitempty"`
	Defaults     map[string]any    `json:"defaults,omitempty"`
	Fallback     string            `json:"fallback,omitempty"`
}

// Record 列表项（返回前端）。
type Record struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Author       string   `json:"author"`
	License      string   `json:"license"`
	Description  string   `json:"description"`
	Icon         string   `json:"icon"`
	SDK          string   `json:"sdk"`
	Capabilities []string `json:"capabilities"`
	Slots        []string `json:"slots"`
	Media        string   `json:"media"`
	Builtin      bool     `json:"builtin"`
	Enabled      bool     `json:"enabled"`
	Path         string   `json:"path"`
	Source       string   `json:"source"`
	InstalledAt  int64    `json:"installedAt"`
	UpdatedAt    int64    `json:"updatedAt"`
	HasBackup    bool     `json:"hasBackup"`
	Manifest     any      `json:"manifest,omitempty"`
}

// Store 管理插件元数据与文件。
type Store struct {
	db        *sql.DB
	dataDir   string
	dir       string // DATA_DIR/plugins
	maxCount  int
	maxZip    int64
	client    *http.Client
	allowHost map[string]bool // URL 拉取白名单；空表示不限制
}

// Options 允许注入测试/部署配置。
type Options struct {
	MaxPlugins  int
	MaxZipBytes int64
	AllowedHosts []string // 非空时仅允许这些 host（PLG-02）
}

func New(db *sql.DB, dataDir string, opt Options) (*Store, error) {
	dir := filepath.Join(dataDir, "plugins")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	maxN := opt.MaxPlugins
	if maxN <= 0 { maxN = DefaultMaxPlugins }
	maxZip := opt.MaxZipBytes
	if maxZip <= 0 { maxZip = DefaultMaxZip }
	s := &Store{
		db: db, dataDir: dataDir, dir: dir, maxCount: maxN, maxZip: maxZip,
		client: &http.Client{Timeout: time.Duration(DefaultFetchSecs) * time.Second},
		allowHost: map[string]bool{},
	}
	for _, h := range opt.AllowedHosts {
		h = strings.ToLower(strings.TrimSpace(h))
		if h != "" { s.allowHost[h] = true }
	}
	return s, nil
}

// SyncFromDisk 扫描 DATA_DIR/plugins/*/manifest.json，把未登记的目录补入 plugins 表（镜像构建期预装用）。
// 已登记的插件不覆盖（避免把用户禁用/升级状态重置）。
func (s *Store) SyncFromDisk() error {
	entries, err := os.ReadDir(s.dir)
	if err != nil { return err }
	for _, e := range entries {
		if !e.IsDir() || strings.HasSuffix(e.Name(), ".bak") || strings.HasPrefix(e.Name(), ".") { continue }
		id := e.Name()
		var exists int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM plugins WHERE id=?`, id).Scan(&exists); err != nil { return err }
		if exists > 0 { continue }
		raw, err := os.ReadFile(filepath.Join(s.dir, id, "manifest.json"))
		if err != nil { continue }
		var m Manifest
		if json.Unmarshal(raw, &m) != nil || m.ID != id || Validate(&m) != nil { continue }
		caps, _ := json.Marshal(m.Capabilities)
		slots, _ := json.Marshal(m.Slots)
		manifestRaw, _ := json.Marshal(m)
		now := time.Now().Unix()
		_, err = s.db.Exec(`INSERT OR IGNORE INTO plugins
			(id,name,version,author,license,description,icon,sdk,capabilities,slots,media,manifest,path,source,enabled,installed_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			m.ID, m.Name, m.Version, m.Author, m.License, m.Description, m.Icon, m.SDK,
			string(caps), string(slots), m.Media, string(manifestRaw), id, "preinstall", 1, now, now)
		if err != nil { return err }
	}
	return nil
}

// Validate 校验清单，返回具体错误（PLG-04）。sdkMajor 为宿主兼容的主版本（如 "1"）。
func Validate(m *Manifest) error {
	if m.ID == "" || !idRe.MatchString(m.ID) {
		return errors.New("id 非法：只允许小写字母、数字、. _ -")
	}
	if m.Name == "" || strings.TrimSpace(m.Name) == "" {
		return errors.New("name 必填")
	}
	if m.Version == "" {
		return errors.New("version 必填")
	}
	if m.SDK == "" || !sdkCompatible(m.SDK) {
		return fmt.Errorf("sdk 版本不兼容：需要 ^1.x，实际 %q", m.SDK)
	}
	if len(m.Slots) == 0 {
		return errors.New("slots 至少需要一个")
	}
	hasStage := false
	for _, sl := range m.Slots {
		if !allowedSlots[sl] { return fmt.Errorf("非法插槽 %q", sl) }
		if sl == "stage" { hasStage = true }
	}
	if !hasStage { return errors.New("slots 必须包含 stage") }
	for _, c := range m.Capabilities {
		if !allowedCapabilities[c] { return fmt.Errorf("声明了未授权能力 %q", c) }
	}
	if m.Media == "" { m.Media = "both" }
	if !allowedMedia[m.Media] { return fmt.Errorf("media 非法：%q", m.Media) }
	return nil
}

// sdkCompatible 接受 "^1.0.0" / "1.x" / "^1" 等 1.x 约束。
func sdkCompatible(sdk string) bool {
	s := strings.TrimSpace(sdk)
	s = strings.TrimPrefix(s, "^")
	s = strings.TrimPrefix(s, "~")
	s = strings.TrimPrefix(s, "v")
	major := strings.SplitN(s, ".", 2)[0]
	return major == "1"
}

// InstallZip 从 zip 流安装。conflict: "replace" 覆盖升级，"error" 同名拒绝。
func (s *Store) InstallZip(r io.Reader, source string, conflict string) (*Record, error) {
	// 读入内存做大小限制（zip 包通常 < 10MB；先限额读，避免磁盘炸弹）
	buf, err := io.ReadAll(io.LimitReader(r, s.maxZip+1))
	if err != nil { return nil, err }
	if int64(len(buf)) > s.maxZip {
		return nil, fmt.Errorf("插件包超过 %d MB 上限", s.maxZip>>20)
	}
	zr, err := zip.NewReader(strings.NewReader(string(buf)), int64(len(buf)))
	if err != nil { return nil, fmt.Errorf("zip 解析失败：%w", err) }

	var manifestJSON []byte
	files := map[string][]byte{}
	var uncompressed int64
	for _, f := range zr.File {
		name := filepath.Clean(f.Name)
		if strings.HasPrefix(name, "..") || filepath.IsAbs(name) || strings.Contains(name, "\\") {
			return nil, fmt.Errorf("zip 含非法路径：%q", f.Name)
		}
		if f.FileInfo().IsDir() { continue }
		rc, err := f.Open()
		if err != nil { return nil, err }
		data, err := io.ReadAll(io.LimitReader(rc, DefaultMaxUnzip+1))
		rc.Close()
		if err != nil { return nil, err }
		uncompressed += int64(len(data))
		if uncompressed > DefaultMaxUnzip { return nil, errors.New("解压后超过 40 MB 上限") }
		files[name] = data
		if name == "manifest.json" { manifestJSON = data }
	}
	if len(manifestJSON) == 0 { return nil, errors.New("缺少 manifest.json") }
	var m Manifest
	if err := json.Unmarshal(manifestJSON, &m); err != nil {
		return nil, fmt.Errorf("manifest.json 解析失败：%w", err)
	}
	if err := Validate(&m); err != nil { return nil, err }
	if !hasEntry(files) { return nil, errors.New("缺少 entry.js 或 index.html 入口") }

	// 配额与冲突
	existing, _ := s.get(m.ID)
	if existing != nil && conflict != "replace" {
		return nil, InstallConflict{ID: m.ID, OldVersion: existing.Version, NewVersion: m.Version}
	}
	count, err := s.count()
	if err != nil { return nil, err }
	if existing == nil && count >= s.maxCount {
		return nil, fmt.Errorf("已达到 %d 个插件上限，请先卸载", s.maxCount)
	}

	target := filepath.Join(s.dir, m.ID)
	if existing != nil {
		// 升级前备份旧目录（PLG-08 回滚）
		backup := filepath.Join(s.dir, m.ID+".bak")
		_ = os.RemoveAll(backup)
		if err := os.Rename(target, backup); err != nil { return nil, err }
	}
	tmp := filepath.Join(s.dir, "."+m.ID+".tmp")
	_ = os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o755); err != nil { return nil, err }
	for name, data := range files {
		dst := filepath.Join(tmp, name)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil { _ = os.RemoveAll(tmp); return nil, err }
		if err := os.WriteFile(dst, data, 0o644); err != nil { _ = os.RemoveAll(tmp); return nil, err }
	}
	_ = os.RemoveAll(target)
	if err := os.Rename(tmp, target); err != nil { _ = os.RemoveAll(tmp); return nil, err }

	manifestRaw, _ := json.Marshal(m)
	caps, _ := json.Marshal(m.Capabilities)
	slots, _ := json.Marshal(m.Slots)
	now := time.Now().Unix()
	_, err = s.db.Exec(`INSERT INTO plugins
		(id,name,version,author,license,description,icon,sdk,capabilities,slots,media,manifest,path,source,enabled,installed_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name,version=excluded.version,author=excluded.author,
		license=excluded.license,description=excluded.description,icon=excluded.icon,sdk=excluded.sdk,
		capabilities=excluded.capabilities,slots=excluded.slots,media=excluded.media,manifest=excluded.manifest,
		path=excluded.path,source=excluded.source,enabled=1,updated_at=excluded.updated_at`,
		m.ID, m.Name, m.Version, m.Author, m.License, m.Description, m.Icon, m.SDK,
		string(caps), string(slots), m.Media, string(manifestRaw), m.ID, source, 1, now, now)
	if err != nil { return nil, err }
	return s.get(m.ID)
}

func hasEntry(files map[string][]byte) bool {
	for n := range files {
		if n == "entry.js" || n == "index.html" { return true }
	}
	return false
}

// InstallConflict 表示同名插件已存在（PLG-01 不静默覆盖）。
type InstallConflict struct { ID, OldVersion, NewVersion string }
func (e InstallConflict) Error() string {
	return fmt.Sprintf("插件 %s 已安装 v%s，新版本 v%s", e.ID, e.OldVersion, e.NewVersion)
}

// InstallURL 拉取 URL 后安装（PLG-02）。仅允许 http/https，校验白名单 host 与大小。
func (s *Store) InstallURL(rawURL string, conflict string) (*Record, error) {
	u, err := parseURL(rawURL)
	if err != nil { return nil, err }
	if len(s.allowHost) > 0 && !s.allowHost[strings.ToLower(u.Hostname())] {
		return nil, fmt.Errorf("域名 %s 不在拉取白名单内", u.Hostname())
	}
	if !strings.HasSuffix(strings.ToLower(u.Path), ".zip") {
		return nil, errors.New("仅支持 zip 插件包")
	}
	// 官方索引中的 URL 校验 sha256（防供应链篡改）；普通 URL 只做白名单与大小限制。
	entry := EntryByURL(rawURL)
	data, err := verifiedFetch(rawURL, entry)
	if err != nil { return nil, err }
	source := "url"
	if entry != nil { source = "official" }
	return s.InstallZip(bytes.NewReader(data), source, conflict)
}

// List 列出所有已安装插件。
func (s *Store) List() ([]Record, error) {
	rows, err := s.db.Query(`SELECT id,name,version,author,license,description,icon,sdk,capabilities,slots,media,manifest,path,source,enabled,installed_at,updated_at FROM plugins ORDER BY name`)
	if err != nil { return nil, err }
	defer rows.Close()
	var out []Record
	for rows.Next() {
		var r Record
		var caps, slots, manifestStr string
		var enabled int
		if err := rows.Scan(&r.ID, &r.Name, &r.Version, &r.Author, &r.License, &r.Description, &r.Icon, &r.SDK,
			&caps, &slots, &r.Media, &manifestStr, &r.Path, &r.Source, &enabled, &r.InstalledAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(caps), &r.Capabilities)
		_ = json.Unmarshal([]byte(slots), &r.Slots)
		_ = json.Unmarshal([]byte(manifestStr), &r.Manifest)
		r.Enabled = enabled != 0
		_, statErr := os.Stat(filepath.Join(s.dir, r.ID+".bak"))
		r.HasBackup = statErr == nil
		out = append(out, r)
	}
	if out == nil { out = []Record{} }
	return out, nil
}

// Get 返回单个插件及其 manifest。
func (s *Store) Get(id string) (*Record, error) { return s.get(id) }

func (s *Store) get(id string) (*Record, error) {
	var r Record
	var caps, slots, manifestStr string
	var enabled int
	err := s.db.QueryRow(`SELECT id,name,version,author,license,description,icon,sdk,capabilities,slots,media,manifest,path,source,enabled,installed_at,updated_at FROM plugins WHERE id=?`, id).
		Scan(&r.ID, &r.Name, &r.Version, &r.Author, &r.License, &r.Description, &r.Icon, &r.SDK,
			&caps, &slots, &r.Media, &manifestStr, &r.Path, &r.Source, &enabled, &r.InstalledAt, &r.UpdatedAt)
	if err != nil { return nil, err }
	_ = json.Unmarshal([]byte(caps), &r.Capabilities)
	_ = json.Unmarshal([]byte(slots), &r.Slots)
	_ = json.Unmarshal([]byte(manifestStr), &r.Manifest)
	r.Enabled = enabled != 0
	_, statErr := os.Stat(filepath.Join(s.dir, r.ID+".bak"))
	r.HasBackup = statErr == nil
	return &r, nil
}

func (s *Store) count() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM plugins`).Scan(&n)
	return n, err
}

// SetEnabled 启停插件（PLG-05/06）。
func (s *Store) SetEnabled(id string, enabled bool) error {
	r, err := s.get(id)
	if err != nil { return errors.New("插件不存在") }
	if enabled {
		var m Manifest
		if raw, ok := r.Manifest.(map[string]any); ok {
			b, _ := json.Marshal(raw); _ = json.Unmarshal(b, &m)
		}
		if m.ID != "" {
			if err := Validate(&m); err != nil { return fmt.Errorf("插件校验未通过：%w", err) }
		}
	}
	_, err = s.db.Exec(`UPDATE plugins SET enabled=?, updated_at=? WHERE id=?`, boolInt(enabled), time.Now().Unix(), id)
	return err
}

// Uninstall 卸载插件（PLG-08）。
func (s *Store) Uninstall(id string) error {
	if _, err := s.get(id); err != nil { return errors.New("插件不存在") }
	if _, err := s.db.Exec(`DELETE FROM plugins WHERE id=?`, id); err != nil { return err }
	_ = os.RemoveAll(filepath.Join(s.dir, id))
	_ = os.RemoveAll(filepath.Join(s.dir, id+".bak"))
	return nil
}

// Rollback 回滚到升级前备份（PLG-08）。
func (s *Store) Rollback(id string) error {
	backup := filepath.Join(s.dir, id+".bak")
	target := filepath.Join(s.dir, id)
	if _, err := os.Stat(backup); err != nil { return errors.New("没有可回滚的备份") }
	manifestPath := filepath.Join(backup, "manifest.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil { return errors.New("备份不完整") }
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil { return err }
	if err := Validate(&m); err != nil { return err }
	_ = os.RemoveAll(target)
	if err := os.Rename(backup, target); err != nil { return err }
	manifestRaw, _ := json.Marshal(m)
	caps, _ := json.Marshal(m.Capabilities)
	slots, _ := json.Marshal(m.Slots)
	_, err = s.db.Exec(`UPDATE plugins SET name=?,version=?,author=?,license=?,description=?,icon=?,sdk=?,capabilities=?,slots=?,media=?,manifest=?,updated_at=? WHERE id=?`,
		m.Name, m.Version, m.Author, m.License, m.Description, m.Icon, m.SDK, string(caps), string(slots), m.Media, string(manifestRaw), time.Now().Unix(), id)
	return err
}

// File 返回插件包内文件路径（供静态服务使用），校验 id 与相对路径。
func (s *Store) File(id, rel string) (string, bool) {
	if !idRe.MatchString(id) { return "", false }
	clean := filepath.Clean(rel)
	if clean == "." || strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) { return "", false }
	p := filepath.Join(s.dir, id, clean)
	// 防目录穿越到插件目录之外
	root := filepath.Join(s.dir, id) + string(os.PathSeparator)
	if !strings.HasPrefix(p, root) { return "", false }
	if st, err := os.Stat(p); err != nil || st.IsDir() { return "", false }
	return p, true
}

// EnabledIDs 返回启用的插件 id（供前端运行时列表裁剪）。
func (s *Store) EnabledIDs() ([]string, error) {
	rows, err := s.db.Query(`SELECT id FROM plugins WHERE enabled=1 ORDER BY id`)
	if err != nil { return nil, err }
	defer rows.Close()
	var ids []string
	for rows.Next() { var id string; if err := rows.Scan(&id); err == nil { ids = append(ids, id) } }
	if ids == nil { ids = []string{} }
	sort.Strings(ids)
	return ids, err
}

func parseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil { return nil, errors.New("URL 非法") }
	if u.Scheme != "http" && u.Scheme != "https" { return nil, errors.New("仅支持 http/https URL") }
	if u.Hostname() == "" { return nil, errors.New("URL 缺少主机名") }
	return u, nil
}

func boolInt(b bool) int { if b { return 1 }; return 0 }
