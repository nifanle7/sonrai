package subsonic

// 客户端常见但 M0 未实现的端点：返回规范化的空/最小响应，
// 避免落到 SPA 首页（text/html）导致 Dart/XML 客户端解析失败。

import (
	"database/sql"
	"fmt"
	"net/http"
	"path/filepath"
	"time"
	"strings"

	"sonrai/internal/auth"
	"sonrai/internal/model"
	"sonrai/internal/scanner"
)

// getScanStatus：Subsonic 1.14 起约定；sonrai 扫描为启动期增量，恒为未扫描。
func (h *Handler) scanStatus(w http.ResponseWriter, r *http.Request) {
	_, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	// Subsonic 规范：count = 已索引的曲目数（音流"资料库统计"页直接用它显示歌曲数）。
	// 之前恒为 0，导致统计页显示"歌曲 0"、其他项"未知"。
	var count int
	_ = h.db.QueryRow(`SELECT COUNT(*) FROM media_items WHERE content_type='music'`).Scan(&count)
	var albums, artists, folders int
	_ = h.db.QueryRow(`SELECT COUNT(*) FROM collections WHERE content_type='music'`).Scan(&albums)
	_ = h.db.QueryRow(`SELECT COUNT(*) FROM media_libraries`).Scan(&folders)
	artists = len(musicArtistNames(h.db))
	// Navidrome 风格扩展字段（音流 Musiver 按这些字段显示"专辑/歌手/歌单"统计）。
	lastScan := time.Now().UTC().Format(time.RFC3339)
	h.ok(w, r, map[string]any{"scanStatus": map[string]any{
		"scanning": false, "count": count,
		"folderCount": folders,
		"lastScan":    lastScan,
		"scanType":    "full",
		"albumCount":  albums,
		"artistCount": artists,
	}})
}

// musicArtistNames 返回音乐专辑的歌手名（用于 scanStatus 的 artistCount）。
func musicArtistNames(db *sql.DB) []string {
	rows, err := db.Query(`SELECT DISTINCT album_artist FROM collections
		WHERE content_type='music' AND album_artist<>''`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	seen := map[string]bool{}
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil && isRealArtistName(n) && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

// getPlaylists：返回当前用户的歌单列表。
func (h *Handler) playlists(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	ps, err := model.ListPlaylists(h.db, u.ID)
	if err != nil {
		h.fail(w, r, 0, err.Error())
		return
	}
	var out []map[string]any
	for _, p := range ps {
		e := map[string]any{
			"id": p.ID, "name": p.Name, "songCount": p.NumTracks,
			"duration": int64(p.DurationSec), "owner": u.Username, "public": p.IsPublic,
			"created": time.Unix(p.CreatedAt, 0).UTC().Format(time.RFC3339),
			"changed": time.Unix(p.UpdatedAt, 0).UTC().Format(time.RFC3339),
		}
		// coverArt：优先用户指定封面，否则用首曲所属专辑（ListPlaylists 已算好 CoverArtworkID）。
		if p.CoverArtworkID > 0 {
			e["coverArt"] = encID("al", p.CoverArtworkID)
		}
		out = append(out, e)
	}
	// 列表里的每个歌单也带上 entry（空元素）：部分客户端据此判断歌单结构完整。
	for _, e := range out {
		e["entry"] = []any{}
	}
	h.ok(w, r, map[string]any{"playlists": map[string]any{"playlist": out}})
}

// getArtistInfo2：OpenSubsonic 建议端点；无外部元数据时返回空结构。
func (h *Handler) artistInfo2(w http.ResponseWriter, r *http.Request) {
	if _, code, msg := h.authed(r); code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	h.ok(w, r, map[string]any{"artistInfo2": map[string]any{
		"biography": "", "musicBrainzId": "", "lastFmUrl": "",
		"similarArtist": []any{}, "largeImageUrl": "", "mediumImageUrl": "", "smallImageUrl": "",
	}})
}

// getGenres：返回曲库中出现的流派（按名称聚合）。
func (h *Handler) genres(w http.ResponseWriter, r *http.Request) {
	if _, code, msg := h.authed(r); code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	// 专辑数：含该流派的 collection 数；曲目数：media_items.genres 聚合。
	rows, err := h.db.Query(`SELECT genres FROM collections WHERE genres<>'' AND genres<>'[]'`)
	if err != nil {
		h.fail(w, r, 0, err.Error())
		return
	}
	defer rows.Close()
	albumCounts := map[string]int{}
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) == nil {
			for _, g := range jsonStrings(raw) {
				albumCounts[g]++
			}
		}
	}
	songCounts := map[string]int{}
	srows, err := h.db.Query(`SELECT genres FROM media_items WHERE content_type='music' AND genres<>'' AND genres<>'[]'`)
	if err == nil {
		defer srows.Close()
		for srows.Next() {
			var raw string
			if srows.Scan(&raw) == nil {
				for _, g := range jsonStrings(raw) {
					songCounts[g]++
				}
			}
		}
	}
	var out []map[string]any
	seen := map[string]bool{}
	for name := range albumCounts {
		seen[name] = true
	}
	for name := range songCounts {
		seen[name] = true
	}
	for name := range seen {
		// 部分客户端（音流）从 name 字段读取流派名；规范是 value，
		// 两个字段都给，并用 #text 让 XML 的 <genre> 也带文本内容，最大兼容。
		out = append(out, map[string]any{
			"value": name, "name": name, "#text": name,
			"albumCount": albumCounts[name], "songCount": songCounts[name],
		})
	}
	h.ok(w, r, map[string]any{"genres": map[string]any{"genre": out}})
}

// getCoverArt：封面图。id 两种形式：ia-<artwork_item_id>（song/album 响应中的 coverArt）
// 或 al-<collection_id>（部分客户端直接传专辑 id）。输出图片字节流。
func (h *Handler) coverArt(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	id := r.URL.Query().Get("id")
	kind, n, err := decID(id)
	if err != nil {
		// 无效 id：404 图片而非 XML 错误（客户端把响应当图片解码）
		w.WriteHeader(http.StatusNotFound)
		return
	}
	size := atoiOr(r.URL.Query().Get("size"), 0)

	switch kind {
	case "ia":
		// ia-<media_item_id>：由该条目文件抽帧/取内嵌图
		var path string
		_ = h.db.QueryRow(`SELECT path FROM media_items WHERE id=?`, n).Scan(&path)
		if path != "" {
			if u != nil && !h.canAccessItem(u, n) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			// 条目文件本身有内嵌图则直出；否则回退到所属专辑的封面来源
			// （coverArt 字段的 ia- 值可能指向无内嵌图的条目，而专辑另有目录图）。
			if _, _, err := h.artGet(path, size); err == nil {
				h.writeArtwork(w, r, path, size)
				return
			}
		}
		// 回退：所属 collection 的封面（含目录图/内嵌图/首曲兜底）
		var cid int64
		_ = h.db.QueryRow(`SELECT collection_id FROM media_items WHERE id=?`, n).Scan(&cid)
		if cid == 0 {
			// id 本身可能指向 collection（部分客户端直接传专辑条目 id）
			if h.db.QueryRow(`SELECT id FROM collections WHERE id=?`, n).Scan(&cid) != nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
		}
		h.serveCollectionCover(w, u, cid, size)
		return
	case "al":
		h.serveCollectionCover(w, u, n, size)
		return
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
}

// artGet 供封面源探测（不写响应）。
func (h *Handler) artGet(path string, size int) ([]byte, string, error) {
	if h.art == nil {
		return nil, "", fmt.Errorf("artwork store 未注入")
	}
	return h.art.Get(path, size)
}

// serveCollectionCover 校验权限后输出 collection 封面。
func (h *Handler) serveCollectionCover(w http.ResponseWriter, u *auth.User, cid int64, size int) {
	if u != nil && !h.canAccessCollection(u, cid) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	path := h.coverPathFor(cid)
	if path == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	h.writeArtwork(w, nil, path, size)
}

// coverPathFor 解析 collection 的封面来源路径（与 httpapi.hArtwork 同口径）。
func (h *Handler) coverPathFor(cid int64) string {
	var path string
	_ = h.db.QueryRow(`SELECT artwork_path FROM collections WHERE id=?`, cid).Scan(&path)
	if strings.HasPrefix(path, "embedded:") {
		path = ""
	}
	if path == "" {
		_ = h.db.QueryRow(`SELECT m.path FROM collections c JOIN media_items m ON m.id=c.artwork_item_id
			WHERE c.id=? AND c.artwork_item_id!=0`, cid).Scan(&path)
	}
	if path == "" {
		var p string
		_ = h.db.QueryRow(`SELECT path FROM media_items WHERE collection_id=? ORDER BY position_in_container LIMIT 1`, cid).Scan(&p)
		if p != "" {
			path = scanner.FindArtwork(filepath.Dir(p))
		}
	}
	return path
}

func (h *Handler) writeArtwork(w http.ResponseWriter, _ *http.Request, path string, size int) {
	if h.art == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	data, ctype, err := h.art.Get(path, size)
	if err != nil || len(data) == 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(data)
}

// canAccessItem / canAccessCollection：复用 canAccess 的库级权限判断。
func (h *Handler) canAccessItem(u *auth.User, itemID int64) bool {
	var libID int64
	_ = h.db.QueryRow(`SELECT library_id FROM media_items WHERE id=?`, itemID).Scan(&libID)
	return h.canAccess(u, libID)
}

func (h *Handler) canAccessCollection(u *auth.User, cid int64) bool {
	var libID int64
	_ = h.db.QueryRow(`SELECT library_id FROM collections WHERE id=?`, cid).Scan(&libID)
	return h.canAccess(u, libID)
}

// getSimilarSongs：M0 无相似度数据，按同流派曲目返回（客户端"相似歌曲"电台用）。
func (h *Handler) similarSongs(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	_, sid, err := decID(r.URL.Query().Get("id"))
	if err != nil {
		h.fail(w, r, 10, "id 无效")
		return
	}
	m, _ := model.GetItem(h.db, sid)
	if m == nil {
		h.fail(w, r, 70, "曲目不存在")
		return
	}
	count := atoiOr(r.URL.Query().Get("count"), 20)
	genre := firstOf(m.Genres)
	var songs []songJSON
	if genre != "" {
		rows, err := h.db.Query(`SELECT mi.id FROM media_items mi
			WHERE mi.id != ? AND mi.content_type='music' AND mi.genres LIKE ?
			LIMIT ?`, sid, "%"+genre+"%", count)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var id int64
				if rows.Scan(&id) == nil {
					if x, _ := model.GetItem(h.db, id); x != nil && h.canAccess(u, x.LibraryID) {
						songs = append(songs, h.songJSONWithAlbum(x))
					}
				}
			}
		}
	}
	h.ok(w, r, map[string]any{"similarSongs": map[string]any{"song": songs}})
}

// decorateSongs / decorateAlbums：为响应补齐当前用户的 starred / userRating。
// Subsonic 客户端（音流等）靠这两个属性渲染红心与星级。
func (h *Handler) decorateSongs(u *auth.User, songs []songJSON) {
	if u == nil || len(songs) == 0 {
		return
	}
	favs := map[int64]bool{}
	if ids, err := model.ListFavorites(h.db, u.ID, "media_item"); err == nil {
		for _, id := range ids {
			favs[id] = true
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	ratings := model.RatingMap(h.db, u.ID, "media_item")
	// 播放统计：音流的"资料库统计"页显示每首歌的播放次数与最后播放时间。
	plays, lastPlays := h.songPlayStats(u.ID, songs)
	for i := range songs {
		if favs[songs[i].MediaItemID] {
			songs[i].Starred = now
		}
		if r, ok := ratings[songs[i].MediaItemID]; ok && r > 0 {
			songs[i].UserRating = r
		}
		if n, ok := plays[songs[i].MediaItemID]; ok && n > 0 {
			songs[i].PlayCount = int64(n)
		}
		if ts, ok := lastPlays[songs[i].MediaItemID]; ok && ts > 0 {
			songs[i].Played = time.Unix(ts, 0).UTC().Format(time.RFC3339)
		}
	}
}

// songPlayStats 批量统计给定曲目的播放次数与最后播放时间（避免 N+1 查询）。
func (h *Handler) songPlayStats(userID int64, songs []songJSON) (map[int64]int, map[int64]int64) {
	counts := map[int64]int{}
	last := map[int64]int64{}
	ids := make([]any, 0, len(songs))
	for _, s := range songs {
		if s.MediaItemID > 0 {
			ids = append(ids, s.MediaItemID)
		}
	}
	if len(ids) == 0 {
		return counts, last
	}
	placeholders := make([]string, len(ids))
	for i := range ids {
		placeholders[i] = "?"
	}
	args := append([]any{userID}, ids...)
	q := `SELECT media_item_id, COUNT(*), MAX(played_at) FROM plays
		WHERE user_id=? AND media_item_id IN (` + strings.Join(placeholders, ",") + `)
		GROUP BY media_item_id`
	rows, err := h.db.Query(q, args...)
	if err != nil {
		return counts, last
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var n int
		var ts int64
		if rows.Scan(&id, &n, &ts) == nil {
			counts[id] = n
			last[id] = ts
		}
	}
	return counts, last
}

func (h *Handler) decorateAlbums(u *auth.User, albums []albumJSON) {
	if u == nil || len(albums) == 0 {
		return
	}
	favs := map[int64]bool{}
	if ids, err := model.ListFavorites(h.db, u.ID, "collection"); err == nil {
		for _, id := range ids {
			favs[id] = true
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	ratings := model.RatingMap(h.db, u.ID, "collection")
	for i := range albums {
		// albumJSON.ID 形如 al-<id>
		if len(albums[i].ID) > 3 && albums[i].ID[:3] == "al-" {
			var cid int64
			_, n, err := decID(albums[i].ID)
			if err == nil {
				cid = n
			}
			if favs[cid] {
				albums[i].Starred = now
			}
			if r, ok := ratings[cid]; ok && r > 0 {
				albums[i].UserRating = r
			}
		}
	}
}
