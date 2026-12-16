package subsonic

// getSongsByGenre：按流派取歌曲（音流流派页主用）。
// getTopSongs：某艺术家的热门曲目（音流艺术家页用）。
// 之前未实现 → 落到 SPA 首页（text/html），流派点进去显示异常。

import (
	"net/http"
	"strings"

	"sonrai/internal/model"
)

func (h *Handler) songsByGenre(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	genre := strings.Trim(strings.TrimSpace(r.URL.Query().Get("genre")), `"`)
	count := atoiOr(r.URL.Query().Get("count"), 50)
	if count <= 0 || count > 500 {
		count = 200
	}
	offset := atoiOr(r.URL.Query().Get("offset"), 0)

	var songs []songJSON
	like := "%" + strings.ToLower(genre) + "%"
	if genre == "" {
		like = "%" // 空流派：返回全部（兼容客户端首屏）
	}
	rows, err := h.db.Query(`SELECT id FROM media_items
		WHERE content_type='music' AND lower(genres) LIKE ?
		ORDER BY id LIMIT ? OFFSET ?`, like, count, offset)
	if err == nil {
		defer rows.Close()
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
	}
	h.decorateSongs(u, songs)
	h.ok(w, r, map[string]any{"songsByGenre": map[string]any{"song": songs}})
}

func (h *Handler) topSongs(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	artist := strings.Trim(strings.TrimSpace(r.URL.Query().Get("artist")), `"`)
	count := atoiOr(r.URL.Query().Get("count"), 50)
	if count <= 0 || count > 500 {
		count = 50
	}
	like := "%" + strings.ToLower(artist) + "%"
	var songs []songJSON
	rows, err := h.db.Query(`SELECT id FROM media_items
		WHERE content_type='music' AND (lower(artist_display) LIKE ? OR lower(album_artist) LIKE ? OR lower(artists) LIKE ?)
		ORDER BY id LIMIT ?`, like, like, like, count)
	if err == nil {
		defer rows.Close()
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
	}
	h.decorateSongs(u, songs)
	h.ok(w, r, map[string]any{"topSongs": map[string]any{"song": songs}})
}
