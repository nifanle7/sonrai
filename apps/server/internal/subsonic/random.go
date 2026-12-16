package subsonic

// getRandomSongs：随机曲目（Subsonic 1.2.0）。音流首页/统计页会请求它，
// 之前未实现 → 落到 SPA 首页（text/html），客户端渲染异常。

import (
	"net/http"
	"strings"

	"sonrai/internal/model"
)

func (h *Handler) randomSongs(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	q := r.URL.Query()
	size := atoiOr(q.Get("size"), 10)
	if size <= 0 || size > 500 {
		size = 10
	}
	genre := strings.TrimSpace(q.Get("genre"))
	fromYear := atoiOr(q.Get("fromYear"), 0)
	toYear := atoiOr(q.Get("toYear"), 0)

	where := `content_type='music'`
	args := []any{}
	if genre != "" {
		where += ` AND lower(genres) LIKE ?`
		args = append(args, "%"+strings.ToLower(genre)+"%")
	}
	if fromYear > 0 {
		where += ` AND year >= ?`
		args = append(args, fromYear)
	}
	if toYear > 0 {
		where += ` AND year <= ?`
		args = append(args, toYear)
	}
	args = append(args, size)
	rows, err := h.db.Query(`SELECT id FROM media_items WHERE `+where+` ORDER BY RANDOM() LIMIT ?`, args...)
	if err != nil {
		h.fail(w, r, 0, err.Error())
		return
	}
	defer rows.Close()
	var songs []songJSON
	for rows.Next() {
		var id int64
		if rows.Scan(&id) != nil {
			continue
		}
		m, _ := model.GetItem(h.db, id)
		if m != nil && h.canAccess(u, m.LibraryID) {
			songs = append(songs, h.songJSONWithAlbum(m))
		}
	}
	h.decorateSongs(u, songs)
	h.ok(w, r, map[string]any{"randomSongs": map[string]any{"song": songs}})
}
