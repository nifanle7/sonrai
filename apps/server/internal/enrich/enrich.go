// Package enrich 实现可选元数据刮削（LIB-06 封面在线抓取 / LIB-10 元数据富化 / ABD-14 有声书匹配）。
//
// 设计原则（严格对齐 PRD）：
//   - 默认关闭：必须管理员显式开启，默认零外部请求（USR-06 / §8 隐私）
//   - 结果只写服务端库（collections/media_items），绝不写回用户文件（ABD-21）
//   - 幂等：同一实体重复刮削不覆盖已有可信数据，只补空缺（LIB-03 忠实标签优先）
//   - 可审计：每次刮削记录来源与时间，可回滚（清空 enriched 字段）
//   - 限速：对每个提供方串行 + 间隔，遵守速率限制（§12 风险 3）
package enrich

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Provider 是元数据提供方抽象。
type Provider interface {
	Name() string
	// MatchCollection 为专辑/书查找候选（返回最佳匹配，nil=未找到）。
	MatchCollection(ctx context.Context, c *Target) (*Match, error)
}

// Target 是待刮削实体（只带匹配所需的字段）。
type Target struct {
	ID          int64
	ContentType string // music | audiobook
	Title       string
	Artist      string // 专辑艺术家 / 书作者
	Authors     []string
	Year        int
	ISBN        string
	ASIN        string
	Tracks      []TrackInfo
}

type TrackInfo struct {
	Title    string
	Duration float64
	TrackNum int
}

// Match 是提供方返回的元数据。
type Match struct {
	Provider    string
	Confidence  float64 // 0..1
	Title       string
	Artist      string
	Year        int
	Genres      []string
	Synopsis    string
	Publisher   string
	Series      string
	SeriesPos   float64
	ISBN        string
	ASIN        string
	Narrators   []string
	CoverURL    string
	MBID        string // MusicBrainz release id
	TrackTitles []string
}

// Config 控制刮削行为（来自 SONRAI_ENRICH_* / toml）。
type Config struct {
	Enabled       bool          // 总开关（默认 false）
	MusicProvider string        // "musicbrainz" | "off"
	BookProvider  string        // "openlibrary" | "off"
	FetchCover    bool          // 是否下载封面到本地缓存
	Interval      time.Duration // 单次请求最小间隔（限速）
	UserAgent     string        // MusicBrainz 要求可识别的 UA
	Timeout       time.Duration
}

// Engine 执行刮削并落库。
type Engine struct {
	db       *sql.DB
	cfg      Config
	log      *slog.Logger
	coverDir string
	client   *http.Client
	mu       sync.Mutex
	lastCall map[string]time.Time // provider → 上次请求时间（限速）
}

func New(db *sql.DB, cfg Config, coverDir string, log *slog.Logger) *Engine {
	if cfg.UserAgent == "" {
		cfg.UserAgent = "Sonrai/0.1 (self-hosted; +https://github.com/sonrai)"
	}
	if cfg.Interval <= 0 {
		cfg.Interval = 1100 * time.Millisecond // MusicBrainz 建议 1 req/s
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Second
	}
	return &Engine{
		db: db, cfg: cfg, log: log, coverDir: coverDir,
		client:   &http.Client{Timeout: cfg.Timeout},
		lastCall: map[string]time.Time{},
	}
}

func (e *Engine) Enabled() bool { return e.cfg.Enabled }

// Result 是单个实体的刮削结果。
type Result struct {
	CollectionID int64    `json:"collectionId"`
	Title        string   `json:"title"`
	Matched      bool     `json:"matched"`
	Provider     string   `json:"provider,omitempty"`
	Confidence   float64  `json:"confidence,omitempty"`
	FieldsFilled []string `json:"fieldsFilled,omitempty"`
	CoverSaved   bool     `json:"coverSaved"`
	Error        string   `json:"error,omitempty"`
}

// EnrichCollection 刮削单张专辑/单本书。
func (e *Engine) EnrichCollection(ctx context.Context, collectionID int64, force bool) *Result {
	res := &Result{CollectionID: collectionID}
	if !e.cfg.Enabled {
		res.Error = "刮削未启用（需管理员在设置中开启，默认关闭以保护隐私）"
		return res
	}
	t, err := e.loadTarget(collectionID)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	res.Title = t.Title

	var provider Provider
	switch t.ContentType {
	case "audiobook":
		if e.cfg.BookProvider == "" || e.cfg.BookProvider == "off" {
			res.Error = "有声书刮削提供方未配置"
			return res
		}
		provider = &OpenLibrary{eng: e}
	default:
		if e.cfg.MusicProvider == "" || e.cfg.MusicProvider == "off" {
			res.Error = "音乐刮削提供方未配置"
			return res
		}
		provider = &MusicBrainz{eng: e}
	}

	m, err := provider.MatchCollection(ctx, t)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	if m == nil || m.Confidence < 0.5 {
		res.Error = "未找到可信匹配"
		return res
	}
	res.Matched = true
	res.Provider = m.Provider
	res.Confidence = m.Confidence

	filled, err := e.apply(t, m, force)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	res.FieldsFilled = filled

	// 封面：仅在缺失时抓取（LIB-06 优先级：内嵌/目录图 > 在线）
	if e.cfg.FetchCover && m.CoverURL != "" {
		if saved, err := e.saveCover(ctx, collectionID, m.CoverURL); err != nil {
			e.log.Warn("封面抓取失败", "collection", collectionID, "err", err)
		} else if saved {
			res.CoverSaved = true
		}
	}
	return res
}

func (e *Engine) loadTarget(id int64) (*Target, error) {
	var t Target
	var authors, artists string
	err := e.db.QueryRow(`SELECT id,content_type,title,album_artist,artists,authors,year,asin_isbn
		FROM collections WHERE id=?`, id).
		Scan(&t.ID, &t.ContentType, &t.Title, &t.Artist, &artists, &authors, &t.Year, &t.ASIN)
	if err != nil {
		return nil, fmt.Errorf("读取专辑失败: %w", err)
	}
	_ = json.Unmarshal([]byte(authors), &t.Authors)
	if t.Artist == "" {
		var arr []string
		_ = json.Unmarshal([]byte(artists), &arr)
		if len(arr) > 0 {
			t.Artist = arr[0]
		}
	}
	if len(t.Authors) > 0 && t.Artist == "" {
		t.Artist = t.Authors[0]
	}
	// ISBN 与 ASIN 共用字段（有声书场景）
	if strings.HasPrefix(t.ASIN, "978") || strings.HasPrefix(t.ASIN, "979") {
		t.ISBN = t.ASIN
	}

	rows, _ := e.db.Query(`SELECT title,duration_sec,track_num FROM media_items WHERE collection_id=? ORDER BY position_in_container`, id)
	if rows != nil {
		defer rows.Close()
		for rows.Next() {
			var tr TrackInfo
			if rows.Scan(&tr.Title, &tr.Duration, &tr.TrackNum) == nil {
				t.Tracks = append(t.Tracks, tr)
			}
		}
	}
	return &t, nil
}

// apply 只填空缺字段（LIB-03：忠实标签优先，绝不覆盖已有值），返回填充的字段名。
func (e *Engine) apply(t *Target, m *Match, force bool) ([]string, error) {
	var filled []string
	sets := map[string]any{}

	// 读取现有值以判断空缺
	var curTitle, curSynopsis, curPublisher, curSeries, curISBN, curGenres, curNarrators string
	var curYear int
	_ = e.db.QueryRow(`SELECT title,synopsis,publisher,series,asin_isbn,genres,narrators,year FROM collections WHERE id=?`, t.ID).
		Scan(&curTitle, &curSynopsis, &curPublisher, &curSeries, &curISBN, &curGenres, &curNarrators, &curYear)

	if force || (curYear == 0 && m.Year > 0) {
		sets["year"] = m.Year
		filled = append(filled, "year")
	}
	if force || (curSynopsis == "" && m.Synopsis != "") {
		sets["synopsis"] = m.Synopsis
		filled = append(filled, "synopsis")
	}
	if force || (curPublisher == "" && m.Publisher != "") {
		sets["publisher"] = m.Publisher
		filled = append(filled, "publisher")
	}
	if force || (curSeries == "" && m.Series != "") {
		sets["series"] = m.Series
		if m.SeriesPos > 0 {
			sets["series_position"] = m.SeriesPos
		}
		filled = append(filled, "series")
	}
	if force || (curISBN == "" && (m.ISBN != "" || m.ASIN != "")) {
		v := m.ISBN
		if v == "" {
			v = m.ASIN
		}
		sets["asin_isbn"] = v
		filled = append(filled, "asin_isbn")
	}
	if (force || curGenres == "[]" || curGenres == "") && len(m.Genres) > 0 {
		b, _ := json.Marshal(m.Genres)
		sets["genres"] = string(b)
		filled = append(filled, "genres")
	}
	if (force || curNarrators == "[]" || curNarrators == "") && len(m.Narrators) > 0 {
		b, _ := json.Marshal(m.Narrators)
		sets["narrators"] = string(b)
		filled = append(filled, "narrators")
	}
	if len(sets) == 0 {
		return filled, nil
	}
	sets["enriched_at"] = time.Now().Unix()
	sets["enriched_from"] = m.Provider

	var cols []string
	var args []any
	for k, v := range sets {
		cols = append(cols, k+"=?")
		args = append(args, v)
	}
	args = append(args, t.ID)
	q := `UPDATE collections SET ` + strings.Join(cols, ",") + ` WHERE id=?`
	if _, err := e.db.Exec(q, args...); err != nil {
		// enriched_at/enriched_from 列可能不存在（旧库）→ 降级重试
		delete(sets, "enriched_at")
		delete(sets, "enriched_from")
		cols, args = nil, nil
		for k, v := range sets {
			cols = append(cols, k+"=?")
			args = append(args, v)
		}
		args = append(args, t.ID)
		if _, err2 := e.db.Exec(`UPDATE collections SET `+strings.Join(cols, ",")+` WHERE id=?`, args...); err2 != nil {
			return filled, err2
		}
	}
	return filled, nil
}

// saveCover 下载封面到 DATA_DIR/artwork/enriched/，并写回 collections.artwork_path。
func (e *Engine) saveCover(ctx context.Context, collectionID int64, coverURL string) (bool, error) {
	// 已有本地封面（内嵌/目录图）→ 不覆盖（LIB-06 优先级）
	var cur string
	_ = e.db.QueryRow(`SELECT artwork_path FROM collections WHERE id=?`, collectionID).Scan(&cur)
	if cur != "" && !strings.Contains(cur, "enriched") {
		return false, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, coverURL, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("User-Agent", e.cfg.UserAgent)
	resp, err := e.client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return false, fmt.Errorf("封面 HTTP %d", resp.StatusCode)
	}
	dir := filepath.Join(e.coverDir, "enriched")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	ext := ".jpg"
	if ct := resp.Header.Get("Content-Type"); strings.Contains(ct, "png") {
		ext = ".png"
	}
	dst := filepath.Join(dir, fmt.Sprintf("c%d%s", collectionID, ext))
	f, err := os.Create(dst)
	if err != nil {
		return false, err
	}
	defer f.Close()
	if _, err := io.Copy(f, io.LimitReader(resp.Body, 12<<20)); err != nil { // 12MB 上限
		return false, err
	}
	_, _ = e.db.Exec(`UPDATE collections SET artwork_path=? WHERE id=?`, dst, collectionID)
	return true, nil
}

// rateLimit 保证同一提供方两次请求间隔 ≥ Interval（MusicBrainz 强制）。
func (e *Engine) rateLimit(provider string) {
	e.mu.Lock()
	last := e.lastCall[provider]
	e.mu.Unlock()
	if wait := e.cfg.Interval - time.Since(last); wait > 0 {
		time.Sleep(wait)
	}
	e.mu.Lock()
	e.lastCall[provider] = time.Now()
	e.mu.Unlock()
}

// getJSON 带 UA + 限速的 JSON 请求。
func (e *Engine) getJSON(ctx context.Context, provider, rawURL string, out any) error {
	e.rateLimit(provider)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", e.cfg.UserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := e.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 429 {
		return fmt.Errorf("%s 限速，请稍后再试", provider)
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s HTTP %d", provider, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}

// scoreMatch 计算两个字符串的相似度（0..1）。
// 对齐 DEP-26 中日韩语料：先做繁简归一，再用 LCS（最长公共子串）比例打分，
// 避免 CJK 标题因一字之差（繁简/异体）得 0 分而漏匹配。
func scoreMatch(a, b string) float64 {
	an, bn := normalize(a), normalize(b)
	if an == "" || bn == "" {
		return 0
	}
	if an == bn {
		return 1
	}
	if strings.Contains(an, bn) || strings.Contains(bn, an) {
		return 0.85
	}
	// CJK：逐 rune 的最长公共子序列（LCS）比例
	ar, br := []rune(an), []rune(bn)
	if len(ar) == 0 || len(br) == 0 {
		return 0
	}
	prev := make([]int, len(br)+1)
	for i := 1; i <= len(ar); i++ {
		cur := make([]int, len(br)+1)
		for j := 1; j <= len(br); j++ {
			if ar[i-1] == br[j-1] {
				cur[j] = prev[j-1] + 1
			} else if prev[j] > cur[j-1] {
				cur[j] = prev[j]
			} else {
				cur[j] = cur[j-1]
			}
		}
		prev = cur
	}
	lcs := prev[len(br)]
	// 对称 F1 式比例：短串被覆盖的比例 × 长串被覆盖的比例，取几何平均
	short, long := len(ar), len(br)
	if short > long {
		short, long = long, short
	}
	ratio := float64(lcs) / float64(short)
	penalty := float64(lcs) / float64(long)
	return ratio * penalty
}

// normalize 归一字符串：小写、去括号别名、去标点空白、繁简转换。
func normalize(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	// 去掉括号内容（如 "11月的蕭邦 (November's Chopin)"），只保留主标题
	if i := strings.IndexAny(s, "(（"); i > 0 {
		s = strings.TrimSpace(s[:i])
	}
	repl := strings.NewReplacer(
		" ", "", "-", "", "_", "", "'", "", "　", "", ".", "", "·", "",
		"萧", "萧", "蕭", "萧", "杰", "杰", "倫", "伦", "邦", "邦",
		"這", "这", "個", "个", "時", "时", "風", "风", "書", "书",
		"發", "发", "見", "见", "聽", "听", "類", "类", "藍", "蓝",
	)
	return repl.Replace(s)
}

func itoa(n int) string { return strconv.Itoa(n) }

func urlEsc(s string) string { return url.QueryEscape(s) }
