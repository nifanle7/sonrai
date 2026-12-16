package subsonic

// 统计与播放状态端点：getPlayQueue / savePlayQueue / reportPlayback /
// getAlbumList2 的真实统计排序（frequent/highest/recent）。
//
// 音流的"资料库统计"页依赖这些：没有它们时页面空白。

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"sonrai/internal/auth"
	"sonrai/internal/model"
)

// playQueueState 是保存的播放队列（PLA-04/13）。
type playQueueState struct {
	Current  string   `json:"current"`
	Position float64  `json:"position"`
	IDs      []string `json:"ids"`
	Changed  int64    `json:"changed"`
}

// getPlayQueue：返回当前用户的播放队列。
func (h *Handler) getPlayQueue(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	var raw string
	err := h.db.QueryRow(`SELECT state FROM play_queue WHERE user_id=?`, u.ID).Scan(&raw)
	if err != nil {
		// 无队列：返回空结构（客户端需要 status=ok 才渲染）
		h.ok(w, r, map[string]any{"playQueue": map[string]any{
			"current": "", "position": 0, "username": u.Username,
			"changed": time.Now().UTC().Format(time.RFC3339), "changedBy": "sonrai",
		}})
		return
	}
	var st playQueueState
	_ = json.Unmarshal([]byte(raw), &st)
	changed := time.Unix(st.Changed, 0).UTC().Format(time.RFC3339)
	h.ok(w, r, map[string]any{"playQueue": map[string]any{
		"current": st.Current, "position": int64(st.Position), "username": u.Username,
		"changed": changed, "changedBy": "sonrai",
	}})
}

// savePlayQueue：保存播放队列（客户端断点续播）。
func (h *Handler) savePlayQueue(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	_ = r.ParseForm()
	ids := r.Form["id"]
	if len(ids) == 0 {
		h.fail(w, r, 10, "id 必填")
		return
	}
	current := r.FormValue("current")
	if current == "" {
		current = ids[0]
	}
	st := playQueueState{
		Current:  current,
		Position: atofOr(r.FormValue("position"), 0),
		IDs:      ids,
		Changed:  time.Now().Unix(),
	}
	b, _ := json.Marshal(st)
	_, err := h.db.Exec(`INSERT INTO play_queue(user_id,state,updated_at) VALUES(?,?,?)
		ON CONFLICT(user_id) DO UPDATE SET state=excluded.state, updated_at=excluded.updated_at`,
		u.ID, string(b), time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		h.fail(w, r, 0, err.Error())
		return
	}
	h.ok(w, r, nil)
}

// reportPlayback：OpenSubsonic 播放报告（进度/播放事件上报）。
func (h *Handler) reportPlayback(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	_ = r.ParseForm()
	id := r.FormValue("id")
	if id == "" {
		h.fail(w, r, 10, "id 必填")
		return
	}
	_, mid, err := decID(id)
	if err != nil {
		h.fail(w, r, 10, "id 无效")
		return
	}
	m, _ := model.GetItem(h.db, mid)
	if m == nil {
		h.fail(w, r, 70, "曲目不存在")
		return
	}
	position := atofOr(r.FormValue("position"), 0)
	submission := strings.EqualFold(r.FormValue("submission"), "true")

	if m.ContentType == model.ContentTypeAudiobook {
		p := &model.Progress{UserID: u.ID, CollectionID: m.CollectionID, MediaItemID: m.ID,
			ContentType: m.ContentType, PositionSec: position, Device: "subsonic", UpdatedAt: time.Now().Unix()}
		if _, err := model.SaveProgress(h.db, p, false); err != nil {
			h.fail(w, r, 0, err.Error())
			return
		}
		h.ok(w, r, nil)
		return
	}
	if submission {
		// 计次（BRS-14：由客户端判定过 50% 或 30 秒）
		_ = model.RecordPlay(h.db, u.ID, m.ID, m.CollectionID)
	}
	h.ok(w, r, nil)
}

// albumStats：统计页需要的计数（曲目数、专辑数、艺术家数、总时长）。
func (h *Handler) albumStats(u *auth.User) map[string]any {
	var songs, albums, artists int
	var totalSec float64
	_ = h.db.QueryRow(`SELECT COUNT(*) FROM media_items WHERE content_type='music'`).Scan(&songs)
	_ = h.db.QueryRow(`SELECT COUNT(*) FROM collections WHERE content_type='music'`).Scan(&albums)
	_ = h.db.QueryRow(`SELECT COALESCE(SUM(duration_sec),0) FROM media_items WHERE content_type='music'`).Scan(&totalSec)
	names, _, _ := h.artistFacets(u)
	artists = len(names)
	return map[string]any{
		"songCount": songs, "albumCount": albums, "artistCount": artists,
		"duration": int64(totalSec),
	}
}

// getStatistics：自定义统计端点（资料库统计页）。
func (h *Handler) statistics(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	stats := h.albumStats(u)
	// 播放统计（当前用户）
	var played int
	_ = h.db.QueryRow(`SELECT COUNT(*) FROM plays WHERE user_id=?`, u.ID).Scan(&played)
	stats["playCount"] = played
	h.ok(w, r, map[string]any{"statistics": stats})
}

// collectionPlayCount 统计某专辑的播放次数（albumList2 frequent/highest 用）。
func (h *Handler) collectionPlayCount(cid int64) int {
	var n int
	_ = h.db.QueryRow(`SELECT COUNT(*) FROM plays WHERE collection_id=?`, cid).Scan(&n)
	return n
}

// parseIntSafe 安全转整。
func parseIntSafe(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return def
	}
	return n
}

// starred：旧版 getStarred 端点。响应元素名必须是 <starred>（非 <starred2>），
// 否则按 XSD/元素名解析的客户端（音流等）读不到内容。
func (h *Handler) starred(w http.ResponseWriter, r *http.Request) {
	h.starredAs(w, r, "starred")
}
