package subsonic

// Subsonic 歌单管理端点（PLS-01 兼容）：createPlaylist / getPlaylist /
// updatePlaylist / deletePlaylist / getUser。
// 之前未实现 → 落到 SPA 首页（text/html），音流等客户端歌单管理完全不可用。

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"sonrai/internal/model"
)

// getPlaylistByID 直接查表（ListPlaylists 只支持按 user 过滤）。
func (h *Handler) getPlaylistByID(id int64) (*model.Playlist, int64, error) {
	var p model.Playlist
	var rules string
	err := h.db.QueryRow(`SELECT p.id,p.user_id,p.name,p.rules,p.is_public,p.created_at,p.updated_at,
		(SELECT COUNT(*) FROM playlist_tracks t WHERE t.playlist_id=p.id),
		(SELECT COALESCE(SUM(m.duration_sec),0) FROM playlist_tracks t JOIN media_items m ON m.id=t.media_item_id WHERE t.playlist_id=p.id),
		COALESCE(NULLIF(p.cover_artwork_id,0), (
			SELECT m.collection_id FROM playlist_tracks t JOIN media_items m ON m.id=t.media_item_id
			WHERE t.playlist_id=p.id AND m.collection_id!=0 ORDER BY t.position LIMIT 1
		), 0)
		FROM playlists p WHERE p.id=?`, id).
		Scan(&p.ID, &p.UserID, &p.Name, &rules, &p.IsPublic, &p.CreatedAt, &p.UpdatedAt, &p.NumTracks, &p.DurationSec, &p.CoverArtworkID)
	if err != nil {
		return nil, p.UserID, err
	}
	p.Rules = rules
	p.IsSmart = rules != ""
	return &p, p.UserID, nil
}

// playlistEntry 输出歌单条目（含 owner 名称）。
func (h *Handler) playlistEntry(p *model.Playlist) map[string]any {
	owner := ""
	if u, err := h.store.GetUser(p.UserID); err == nil {
		owner = u.Username
	}
	return map[string]any{
		"id": p.ID, "name": p.Name, "songCount": p.NumTracks,
		"duration": int64(p.DurationSec), "owner": owner,
		"public": p.IsPublic, "created": time.Unix(p.CreatedAt, 0).UTC().Format(time.RFC3339),
		"changed": time.Unix(p.UpdatedAt, 0).UTC().Format(time.RFC3339),
	}
}

// createPlaylist：Subsonic 支持两种形态——
//   1) name=xxx [&songId=a&songId=b]      新建歌单（可带初始曲目）
//   2) playlistId=n [&songId=...]          覆写既有歌单内容
func (h *Handler) createPlaylist(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	_ = r.ParseForm()
	songIDs := r.Form["songId"]
	name := strings.TrimSpace(r.FormValue("name"))
	pidStr := strings.TrimSpace(r.FormValue("playlistId"))

	var pid int64
	if pidStr != "" {
		// 覆写模式：清空后按给定 songId 重建
		pid, _ = strconv.ParseInt(pidStr, 10, 64)
		p, _, err := h.getPlaylistByID(pid)
		if err != nil || p == nil {
			h.fail(w, r, 70, "歌单不存在")
			return
		}
		if p.UserID != u.ID && !u.IsAdmin {
			h.fail(w, r, 51, "无权修改他人歌单")
			return
		}
		_, _ = h.db.Exec(`DELETE FROM playlist_tracks WHERE playlist_id=?`, pid)
		if name != "" && name != p.Name {
			_ = model.RenamePlaylist(h.db, p.UserID, pid, name)
		}
	} else {
		if name == "" {
			h.fail(w, r, 10, "name 必填")
			return
		}
		id, err := model.CreatePlaylist(h.db, u.ID, name, "")
		if err != nil {
			h.fail(w, r, 0, err.Error())
			return
		}
		pid = id
	}
	if len(songIDs) > 0 {
		var mids []int64
		for _, s := range songIDs {
			if _, mid, err := decID(s); err == nil {
				mids = append(mids, mid)
			}
		}
		if err := model.AddTracks(h.db, pid, mids); err != nil {
			h.fail(w, r, 0, err.Error())
			return
		}
	}
	p, _, err := h.getPlaylistByID(pid)
	if err != nil {
		h.fail(w, r, 0, err.Error())
		return
	}
	e := h.playlistEntry(p)
	e["entry"] = []any{}
	h.ok(w, r, map[string]any{"playlist": e})
}

// getPlaylist：单个歌单详情（含 song 列表）。
func (h *Handler) getPlaylist(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	pid, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	p, _, err := h.getPlaylistByID(pid)
	if err != nil || p == nil {
		h.fail(w, r, 70, "歌单不存在")
		return
	}
	if p.UserID != u.ID && !p.IsPublic && !u.IsAdmin {
		h.fail(w, r, 51, "无权访问该歌单")
		return
	}
	items, err := model.GetPlaylistItems(h.db, p, u.ID)
	if err != nil {
		h.fail(w, r, 0, err.Error())
		return
	}
	songs := make([]songJSON, 0, len(items))
	for _, m := range items {
		songs = append(songs, h.songJSONWithAlbum(m))
	}
	h.decorateSongs(u, songs)
	entry := h.playlistEntry(p)
	if p.CoverArtworkID > 0 {
		entry["coverArt"] = encID("al", p.CoverArtworkID)
	}
	// Subsonic 规范：歌单曲目数组的元素名是 <entry>（不是 <song>）。
	// 音流等客户端按 entry 解析，用 song 会读不到任何曲目 → 歌单空白。
	entry["entry"] = songs
	h.ok(w, r, map[string]any{"playlist": entry})
}

// updatePlaylist：改名 / 可见性 / 增删曲目。
func (h *Handler) updatePlaylist(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	_ = r.ParseForm()
	pid, _ := strconv.ParseInt(r.FormValue("playlistId"), 10, 64)
	p, _, err := h.getPlaylistByID(pid)
	if err != nil || p == nil {
		h.fail(w, r, 70, "歌单不存在")
		return
	}
	if p.UserID != u.ID && !u.IsAdmin {
		h.fail(w, r, 51, "无权修改他人歌单")
		return
	}
	if name := r.FormValue("name"); name != "" {
		_ = model.RenamePlaylist(h.db, p.UserID, pid, name)
	}
	// 增删曲目（songIdToAdd / songIdToRemove 可多值）
	if adds := r.Form["songIdToAdd"]; len(adds) > 0 {
		var mids []int64
		for _, s := range adds {
			if _, mid, e := decID(s); e == nil {
				mids = append(mids, mid)
			}
		}
		_ = model.AddTracks(h.db, pid, mids)
	}
	if dels := r.Form["songIdToRemove"]; len(dels) > 0 {
		for _, s := range dels {
			if _, mid, e := decID(s); e == nil {
				_ = model.RemoveTrack(h.db, pid, mid)
			}
		}
	}
	h.ok(w, r, nil)
}

// deletePlaylist：删除歌单。
func (h *Handler) deletePlaylist(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	pid, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	p, _, err := h.getPlaylistByID(pid)
	if err != nil || p == nil {
		h.fail(w, r, 70, "歌单不存在")
		return
	}
	if p.UserID != u.ID && !u.IsAdmin {
		h.fail(w, r, 51, "无权删除他人歌单")
		return
	}
	if err := model.DeletePlaylist(h.db, p.UserID, pid); err != nil {
		h.fail(w, r, 0, err.Error())
		return
	}
	h.ok(w, r, nil)
}

// getUser：返回当前用户信息（客户端登录后常用）。
func (h *Handler) getUser(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	// folder：用户可访问的媒体文件夹 id 列表（Subsonic user.folder）。
	// 音流用它判断统计范围，空列表会导致"专辑/歌手/歌单"显示未知。
	folderIDs, err := h.store.UserLibraryIDs(u.ID, u.IsAdmin)
	if err != nil {
		folderIDs = nil
	}
	folderVals := make([]any, 0, len(folderIDs))
	for _, id := range folderIDs {
		folderVals = append(folderVals, id) // 与 getMusicFolders 的数字 id 一致
	}
	h.ok(w, r, map[string]any{"user": map[string]any{
		"username":         u.Username,
		"email":            "",
		"scrobblingEnabled": true,
		"adminRole":        u.IsAdmin,
		"settingsRole":     u.IsAdmin,
		"downloadRole":     true,
		"uploadRole":       u.IsAdmin,
		"playlistRole":     true,
		"coverArtRole":     true,
		"commentRole":      false,
		"podcastRole":      false,
		"streamRole":       true,
		"jukeboxRole":      false,
		"shareRole":        false,
		"videoConversionRole": false,
		"folder":           folderVals,
	}})
}
