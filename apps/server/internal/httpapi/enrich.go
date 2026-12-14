package httpapi

// 刮削端点（LIB-06/10、ABD-14）：
//   GET  /api/v1/enrich/status          刮削配置与覆盖情况
//   POST /api/v1/enrich/collection/{id} 刮削单个专辑/书
//   POST /api/v1/enrich/batch           批量刮削缺失元数据的条目
//   PATCH /api/v1/enrich/settings       开启/关闭与选择提供方（管理员）

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"sonrai/internal/enrich"
)

func (s *Server) hEnrichStatus(w http.ResponseWriter, r *http.Request) {
	_ = userFrom(r)
	var total, enriched, missingCover int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM collections`).Scan(&total)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM collections WHERE enriched_at > 0`).Scan(&enriched)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM collections WHERE artwork_path = ''`).Scan(&missingCover)
	s.json(w, http.StatusOK, map[string]any{
		"enabled":       s.enrich != nil && s.enrich.Enabled(),
		"musicProvider": s.cfg.EnrichMusicProvider,
		"bookProvider":  s.cfg.EnrichBookProvider,
		"fetchCover":    s.cfg.EnrichFetchCover,
		"total":         total,
		"enriched":      enriched,
		"missingCover":  missingCover,
	})
}

func (s *Server) hEnrichCollection(w http.ResponseWriter, r *http.Request) {
	if !s.enrichOn(w) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	force := r.URL.Query().Get("force") == "1"
	ctx, cancel := contextWithTimeout(r, 45*time.Second)
	defer cancel()
	res := s.enrich.EnrichCollection(ctx, id, force)
	s.json(w, http.StatusOK, res)
}

func (s *Server) hEnrichBatch(w http.ResponseWriter, r *http.Request) {
	if !s.enrichOn(w) {
		return
	}
	var body struct {
		ContentType string `json:"contentType"` // 空=全部
		OnlyMissing bool   `json:"onlyMissing"` // 仅刮削未刮削过的
		Limit       int    `json:"limit"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.Limit <= 0 || body.Limit > 50 {
		body.Limit = 20 // 保守上限，避免一次触发大量外呼
	}

	q := `SELECT id FROM collections WHERE 1=1`
	var args []any
	if body.ContentType != "" {
		q += ` AND content_type=?`
		args = append(args, body.ContentType)
	}
	if body.OnlyMissing {
		q += ` AND enriched_at=0`
	}
	q += ` ORDER BY added_at DESC LIMIT ?`
	args = append(args, body.Limit)

	rows, err := s.db.Query(q, args...)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()

	// 串行执行（提供方限速 1 req/s）
	results := make([]*enrich.Result, 0, len(ids))
	for _, id := range ids {
		ctx, cancel := contextWithTimeout(r, 45*time.Second)
		results = append(results, s.enrich.EnrichCollection(ctx, id, false))
		cancel()
	}
	s.json(w, http.StatusOK, map[string]any{"processed": len(results), "results": results})
}

func (s *Server) hEnrichSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled       *bool   `json:"enabled"`
		MusicProvider *string `json:"musicProvider"`
		BookProvider  *string `json:"bookProvider"`
		FetchCover    *bool   `json:"fetchCover"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.json(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if body.Enabled != nil {
		s.cfg.EnrichEnabled = *body.Enabled
	}
	if body.MusicProvider != nil {
		s.cfg.EnrichMusicProvider = *body.MusicProvider
	}
	if body.BookProvider != nil {
		s.cfg.EnrichBookProvider = *body.BookProvider
	}
	if body.FetchCover != nil {
		s.cfg.EnrichFetchCover = *body.FetchCover
	}
	// 重建引擎使配置即时生效
	s.enrich = enrich.New(s.db, enrich.Config{
		Enabled:       s.cfg.EnrichEnabled,
		MusicProvider: s.cfg.EnrichMusicProvider,
		BookProvider:  s.cfg.EnrichBookProvider,
		FetchCover:    s.cfg.EnrichFetchCover,
	}, s.cfg.DataDir+"/artwork", s.log)
	s.json(w, http.StatusOK, map[string]any{
		"enabled":       s.cfg.EnrichEnabled,
		"musicProvider": s.cfg.EnrichMusicProvider,
		"bookProvider":  s.cfg.EnrichBookProvider,
		"fetchCover":    s.cfg.EnrichFetchCover,
	})
}

// enrichOn 未启用时返回 403 + 明确提示（默认关闭是隐私承诺，不能静默失败）。
func (s *Server) enrichOn(w http.ResponseWriter) bool {
	if s.enrich == nil || !s.enrich.Enabled() {
		s.json(w, http.StatusForbidden, map[string]string{
			"error": "刮削未启用。默认关闭以保证零外部请求（USR-06），请在设置中显式开启。",
		})
		return false
	}
	return true
}

// contextWithTimeout 基于请求上下文派生带超时的 ctx（客户端断开即取消）。
func contextWithTimeout(r *http.Request, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), d)
}

var _ = strings.TrimSpace
var _ sync.Mutex
