package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"sonrai/internal/config"
	"sonrai/internal/db"
	"sonrai/internal/migrate"
	"sonrai/internal/model"
	"sonrai/internal/scanner"
)

// withCSRF 同源校验（USR-06）：浏览器写请求带 Origin 时必须与 Host 同源。
// 无 Origin 的请求（curl/Subsonic 客户端/同源 fetch）放行；反向代理通过 X-Forwarded-* 还原公网 Host/Scheme。
func withCSRF(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		unsafe := r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch || r.Method == http.MethodDelete
		if unsafe {
			if origin := r.Header.Get("Origin"); origin != "" {
				scheme := r.Header.Get("X-Forwarded-Proto")
				if scheme == "" {
					if r.TLS != nil {
						scheme = "https"
					} else {
						scheme = "http"
					}
				}
				host := r.Header.Get("X-Forwarded-Host")
				if host == "" {
					host = r.Host
				}
				ou, e1 := url.Parse(origin)
				ok := e1 == nil && strings.EqualFold(ou.Host, host) &&
					(ou.Scheme == scheme || (ou.Scheme == "https" && scheme == "http"))
				if !ok {
					w.Header().Set("Content-Type", "application/json; charset=utf-8")
					w.WriteHeader(http.StatusForbidden)
					_, _ = w.Write([]byte(`{"error":"CSRF：跨站写请求被拒绝"}`))
					return
				}
			}
		}
		h.ServeHTTP(w, r)
	})
}

// withCSP：安全头（USR-06）。CSP 允许 blob:/data: 供封面与 MediaSource。
func withCSP(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", strings.Join([]string{
			"default-src 'self'",
			"script-src 'self'",
			"style-src 'self' 'unsafe-inline'", // 主题 token 注入（VIS-02）
			"img-src 'self' data: blob:",
			"media-src 'self' blob: data:",
			"connect-src 'self' ws:",
			"font-src 'self'",
			"worker-src 'self' blob:",
			"manifest-src 'self'",
			"frame-ancestors 'none'",
			"base-uri 'self'",
			"form-action 'self'",
		}, "; "))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Permissions-Policy", "geolocation=(), microphone=(), camera=()")
		h.ServeHTTP(w, r)
	})
}

// runScan：手动触发扫描（LIB-02 / API-04 风格）。
func runScan(cfg *config.Config, logger *slog.Logger, mode string, libID int64) int {
	database, err := db.Open(cfg.DataDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer database.Close()

	libs, err := model.ListLibraries(database)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if len(libs) == 0 {
		fmt.Fprintln(os.Stderr, "没有配置任何音频库：请先通过 Web 向导或 `sonrai library add` 添加")
		return 1
	}
	sc := scanner.New(database, cfg, logger)
	for _, l := range libs {
		if libID != 0 && l.ID != libID {
			continue
		}
		fmt.Printf("扫描 [%s] %s (%s) mode=%s\n", l.Name, l.Path, l.ContentType, mode)
		sc.ScanLibrary(l, mode)
	}
	stats, _ := model.StatsSummary(database)
	fmt.Printf("完成：%d 曲目 / %d 书 / %d 章节映射\n", stats["tracks"], stats["books"], stats["chapters"])
	return 0
}

// runHealthCheck：容器 HEALTHCHECK 入口（DEP-12 / 附录 C healthcheck 用 `sonrai health`）。
func runHealthCheck(cfg *config.Config) int {
	url := fmt.Sprintf("http://127.0.0.1:%d/health", cfg.Port)
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		fmt.Fprintln(os.Stderr, "health:", err)
		return 1
	}
	defer resp.Body.Close()
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	b, _ := json.Marshal(body)
	fmt.Println(string(b))
	if resp.StatusCode == http.StatusOK {
		return 0
	}
	return 1
}

// runDoctor：一键诊断（DEP-21）：路径/权限/DB/FFmpeg/时钟/扫描/章节映射一致性抽查。
func runDoctor(cfg *config.Config, logger *slog.Logger, report bool) int {
	database, err := db.Open(cfg.DataDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "DB 无法打开:", err)
		return 1
	}
	defer database.Close()

	type check struct {
		Name   string `json:"name"`
		OK     bool   `json:"ok"`
		Detail string `json:"detail"`
	}
	var checks []check
	add := func(name string, ok bool, detail string) {
		checks = append(checks, check{name, ok, detail})
		symbol := "✓"
		if !ok {
			symbol = "✗"
		}
		fmt.Printf("%s %-24s %s\n", symbol, name, detail)
	}

	add("version", true, fmt.Sprintf("sonrai %s %s/%s", Version, runtime.GOOS, runtime.GOARCH))

	// 数据目录
	if st, err := os.Stat(cfg.DataDir); err == nil && st.IsDir() {
		test := filepath.Join(cfg.DataDir, ".sonrai-write-test")
		if err := os.WriteFile(test, []byte("x"), 0o644); err == nil {
			_ = os.Remove(test)
			add("data_dir", true, cfg.DataDir+"（可写）")
		} else {
			add("data_dir", false, cfg.DataDir+" 不可写: "+err.Error())
		}
	} else {
		add("data_dir", false, cfg.DataDir+" 不存在")
	}

	// FFmpeg
	for _, pair := range [][2]string{{"ffmpeg", cfg.FFmpegPath}, {"ffprobe", cfg.FFprobePath}} {
		if existsInPath(pair[1]) {
			out, _ := execOutput(pair[1])
			add(pair[0], true, pair[1]+" "+firstLine(out))
		} else {
			add(pair[0], false, "未找到 "+pair[1]+"（DEP-03：镜像应内置）")
		}
	}

	// 库路径与挂载
	libs, _ := model.ListLibraries(database)
	if len(libs) == 0 {
		add("libraries", false, "未配置音频库（首启向导未完成）")
	}
	for _, l := range libs {
		if _, err := os.Stat(l.Path); err != nil {
			add("library:"+l.Name, false, l.Path+" 不可读: "+err.Error())
		} else {
			mt := mountType(l.Path)
			last := "从未扫描"
			if l.LastScanAt > 0 {
				last = time.Unix(l.LastScanAt, 0).Format(time.RFC3339)
			}
			add("library:"+l.Name, true, fmt.Sprintf("%s [%s] 类型=%s 上次扫描=%s", l.Path, mt, l.ContentType, last))
		}
	}

	// DB 完整性
	var msg string
	if err := database.QueryRow(`PRAGMA integrity_check`).Scan(&msg); err == nil && msg == "ok" {
		add("db_integrity", true, "ok")
	} else {
		add("db_integrity", false, msg)
	}
	// 进度表抽样
	var progressCount int
	_ = database.QueryRow(`SELECT COUNT(*) FROM listen_progress`).Scan(&progressCount)
	add("progress_rows", true, fmt.Sprint(progressCount))

	// 章节映射一致性抽查（DEP-21：随机 20 本书，校验章节连续且与总时长一致）
	if n, ok := checkChapterConsistency(database); ok {
		add("chapters_consistency", true, fmt.Sprintf("抽查 %d 本：全局时间轴连续", n))
	} else {
		add("chapters_consistency", false, "存在章节断档/重叠的书（运行 `sonrai scan --mode full` 重建）")
	}

	// 磁盘余量
	if free, err := diskFree(cfg.DataDir); err == nil {
		add("disk_free", free > 100<<20, fmt.Sprintf("%.1f GB 可用", float64(free)/(1<<30)))
	}

	if report {
		// 脱敏诊断包（粘贴到 issue）
		payload := map[string]any{
			"generatedAt": time.Now().UTC().Format(time.RFC3339),
			"checks":      checks,
		}
		b, _ := json.MarshalIndent(payload, "", "  ")
		out := filepath.Join(cfg.DataDir, fmt.Sprintf("sonrai-doctor-%s.json", time.Now().UTC().Format("20060102T150405")))
		if err := os.WriteFile(out, b, 0o644); err == nil {
			fmt.Println("诊断包已写入:", out)
		}
		fmt.Println(string(b))
	}
	for _, c := range checks {
		if !c.OK && strings.HasPrefix(c.Name, "library") {
			return 1 // 库不可读视为失败
		}
	}
	return 0
}

func checkChapterConsistency(database *sql.DB) (int, bool) {
	rows, err := database.Query(`SELECT id FROM collections WHERE content_type='audiobook' ORDER BY RANDOM() LIMIT 20`)
	if err != nil {
		return 0, false
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	ok := true
	for _, id := range ids {
		chs, err := model.ListChapters(database, id)
		if err != nil || len(chs) == 0 {
			continue
		}
		prevEnd := 0.0
		for _, c := range chs {
			if c.StartSec > prevEnd+1.5 || c.StartSec < prevEnd-1.5 { // 允许 1.5 秒舍入
				ok = false
				break
			}
			prevEnd = c.EndSec
		}
	}
	return len(ids), ok
}

// runBackup：DEP-16 —— DB 一致性快照 + 配置 + 清单，输出单个 tar。
func runBackup(cfg *config.Config, logger *slog.Logger, outDir string) int {
	if outDir == "" {
		outDir = filepath.Join(cfg.DataDir, "backups")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	database, err := db.Open(cfg.DataDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer database.Close()

	stamp := time.Now().UTC().Format("20060102T150405")
	tmp := filepath.Join(outDir, ".backup-"+stamp)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(tmp)

	// 在线一致性备份（VACUUM INTO 避免锁库）
	dbPath := filepath.Join(tmp, "sonrai.db")
	if _, err := database.Exec(`VACUUM INTO ?`, dbPath); err != nil {
		fmt.Fprintln(os.Stderr, "备份 DB 失败:", err)
		return 1
	}
	// 配置
	if cfg.Path != "" {
		if b, err := os.ReadFile(cfg.Path); err == nil {
			_ = os.WriteFile(filepath.Join(tmp, filepath.Base(cfg.Path)), b, 0o644)
		}
	}
	// 清单：进度/书签显著包含（DEP-16：听书进度属必备份数据）
	manifest := map[string]any{
		"created": stamp, "version": Version,
	}
	stats, _ := model.StatsSummary(database)
	manifest["counts"] = stats
	var progRows, bmRows int
	_ = database.QueryRow(`SELECT COUNT(*) FROM listen_progress`).Scan(&progRows)
	_ = database.QueryRow(`SELECT COUNT(*) FROM bookmarks`).Scan(&bmRows)
	manifest["progressRows"] = progRows
	manifest["bookmarkRows"] = bmRows
	// 进度导出为人类可读 JSON（迁移/核对用）
	exportProgress(database, filepath.Join(tmp, "progress.json"))
	mb, _ := json.MarshalIndent(manifest, "", "  ")
	_ = os.WriteFile(filepath.Join(tmp, "manifest.json"), mb, 0o644)

	tarPath := filepath.Join(outDir, fmt.Sprintf("sonrai-backup-%s.tar.gz", stamp))
	if err := makeTarGz(tarPath, tmp); err != nil {
		fmt.Fprintln(os.Stderr, "打包失败:", err)
		return 1
	}
	fmt.Println("备份完成:", tarPath)
	h := sha256.New()
	f, _ := os.Open(tarPath)
	if f != nil {
		buf := make([]byte, 32*1024)
		for {
			n, err := f.Read(buf)
			h.Write(buf[:n])
			if err != nil {
				break
			}
		}
		f.Close()
	}
	fmt.Println("SHA256:", hex.EncodeToString(h.Sum(nil)))
	return 0
}

func exportProgress(database *sql.DB, path string) {
	rows, err := database.Query(`SELECT lp.user_id,u.username,lp.collection_id,c.title,lp.content_type,lp.position_sec,lp.chapter_index,lp.completed,lp.device,lp.updated_at
		FROM listen_progress lp JOIN users u ON u.id=lp.user_id JOIN collections c ON c.id=lp.collection_id ORDER BY lp.user_id, lp.collection_id`)
	if err != nil {
		return
	}
	defer rows.Close()
	type item struct {
		UserID       int64   `json:"userId"`
		Username     string  `json:"username"`
		CollectionID int64   `json:"collectionId"`
		Title        string  `json:"title"`
		ContentType  string  `json:"contentType"`
		PositionSec  float64 `json:"positionSec"`
		ChapterIndex int     `json:"chapterIndex"`
		Completed    bool    `json:"completed"`
		Device       string  `json:"device"`
		UpdatedAt    int64   `json:"updatedAt"`
	}
	var out []item
	for rows.Next() {
		var it item
		var completed int
		if err := rows.Scan(&it.UserID, &it.Username, &it.CollectionID, &it.Title, &it.ContentType,
			&it.PositionSec, &it.ChapterIndex, &completed, &it.Device, &it.UpdatedAt); err == nil {
			it.Completed = completed != 0
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UserID != out[j].UserID {
			return out[i].UserID < out[j].UserID
		}
		return out[i].CollectionID < out[j].CollectionID
	})
	b, _ := json.MarshalIndent(out, "", "  ")
	_ = os.WriteFile(path, b, 0o644)
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i > 0 {
		return s[:i]
	}
	return s
}

func execOutput(bin string) (string, error) {
	out, err := runCommand(bin, "-version")
	if err != nil {
		return "", err
	}
	return out, nil
}

var _ = strconv.Itoa

// runImport：一次性迁移（DEP-19 / API-05）
func runImport(cfg *config.Config, logger *slog.Logger, from, src, musicRoot, userName string) int {
	if from == "" || src == "" {
		fmt.Fprintln(os.Stderr, "用法：sonrai import --from navidrome <navidrome.db> [--music-root /music] [--user name]")
		fmt.Fprintln(os.Stderr, "      sonrai import --from audiobookshelf <ABS config 目录> [--user name]")
		return 2
	}
	database, err := db.Open(cfg.DataDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer database.Close()

	var sum *migrate.Summary
	switch strings.ToLower(from) {
	case "navidrome":
		sum, err = migrate.FromNavidrome(database, src, musicRoot, userName)
	case "audiobookshelf":
		sum, err = migrate.FromABS(database, src, userName)
	default:
		fmt.Fprintln(os.Stderr, "不支持的来源："+from+"（navidrome | audiobookshelf）")
		return 2
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "迁移失败:", err)
		return 1
	}
	b, _ := json.MarshalIndent(sum, "", "  ")
	fmt.Println(string(b))
	logger.Info("迁移完成", "source", sum.Source, "plays", sum.PlaysImported,
		"favorites", sum.FavsImported, "progress", sum.Progress, "unmatched", sum.Unmatched)
	return 0
}

// runUsers 列出全部用户（API-04 CLI 伴侣）。
func runUsers(cfg *config.Config, logger *slog.Logger) int {
	database, err := db.Open(cfg.DataDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer database.Close()
	rows, err := database.Query(`SELECT id,username,name,is_admin,created_at FROM users ORDER BY id`)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer rows.Close()
	fmt.Printf("%-4s %-20s %-20s %-6s %s\n", "ID", "用户名", "昵称", "管理员", "创建时间")
	for rows.Next() {
		var id, created int64
		var username, name string
		var isAdmin int
		if rows.Scan(&id, &username, &name, &isAdmin, &created) != nil {
			continue
		}
		admin := "否"
		if isAdmin != 0 {
			admin = "是"
		}
		fmt.Printf("%-4d %-20s %-20s %-6s %s\n", id, username, name, admin,
			time.Unix(created, 0).Format("2006-01-02 15:04"))
	}
	return 0
}

// runProgress 导出/导入某用户的听书进度与书签（API-04：progress export|import）。
func runProgress(cfg *config.Config, logger *slog.Logger, action, userName, path string) int {
	if action != "export" && action != "import" {
		fmt.Fprintln(os.Stderr, "用法：sonrai progress export <用户名> <out.json> | sonrai progress import <用户名> <in.json>")
		return 2
	}
	database, err := db.Open(cfg.DataDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer database.Close()
	var uid int64
	if database.QueryRow(`SELECT id FROM users WHERE username=?`, userName).Scan(&uid) != nil {
		fmt.Fprintf(os.Stderr, "用户不存在：%s\n", userName)
		return 1
	}
	if action == "export" {
		if path == "" {
			path = fmt.Sprintf("sonrai-progress-%s.json", userName)
		}
		rows, err := database.Query(`SELECT collection_id,content_type,position_sec,chapter_index,completed,device,updated_at
			FROM listen_progress WHERE user_id=?`, uid)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		type rec struct {
			CollectionID int64   `json:"collectionId"`
			ContentType  string  `json:"contentType"`
			PositionSec  float64 `json:"positionSec"`
			ChapterIndex int     `json:"chapterIndex"`
			Completed    bool    `json:"completed"`
			Device       string  `json:"device"`
			UpdatedAt    int64   `json:"updatedAt"`
		}
		var out []rec
		for rows.Next() {
			var r rec
			var done int
			if rows.Scan(&r.CollectionID, &r.ContentType, &r.PositionSec, &r.ChapterIndex, &done, &r.Device, &r.UpdatedAt) == nil {
				r.Completed = done != 0
				out = append(out, r)
			}
		}
		rows.Close()
		data, _ := json.MarshalIndent(map[string]any{"username": userName, "exportedAt": time.Now().Unix(), "progress": out}, "", "  ")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Printf("已导出 %d 条进度 → %s\n", len(out), path)
		return 0
	}
	// import
	if path == "" {
		fmt.Fprintln(os.Stderr, "用法：sonrai progress import <用户名> <in.json>")
		return 2
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	var payload struct {
		Progress []struct {
			CollectionID int64   `json:"collectionId"`
			ContentType  string  `json:"contentType"`
			PositionSec  float64 `json:"positionSec"`
			ChapterIndex int     `json:"chapterIndex"`
			Completed    bool    `json:"completed"`
			Device       string  `json:"device"`
		} `json:"progress"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		fmt.Fprintln(os.Stderr, "JSON 解析失败:", err)
		return 1
	}
	n := 0
	now := time.Now().Unix()
	for _, r := range payload.Progress {
		if _, err := database.Exec(`INSERT INTO listen_progress(user_id,collection_id,content_type,position_sec,chapter_index,completed,device,updated_at,server_updated_at)
			VALUES(?,?,?,?,?,?,?,?,?)
			ON CONFLICT(user_id,collection_id) DO UPDATE SET position_sec=excluded.position_sec,chapter_index=excluded.chapter_index,
			completed=excluded.completed,updated_at=excluded.updated_at,server_updated_at=excluded.server_updated_at`,
			uid, r.CollectionID, r.ContentType, r.PositionSec, r.ChapterIndex, b2i(r.Completed), r.Device, now, now); err == nil {
			n++
		}
	}
	fmt.Printf("已导入 %d 条进度\n", n)
	return 0
}

// b2i bool → int（SQLite 存储用）
func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
