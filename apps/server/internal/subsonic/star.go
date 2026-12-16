package subsonic

// star / unstar / setRating：收藏（红心）与星级评分端点。
// 之前未实现 → 落到 SPA 首页（text/html），音流无法加星/评分。

import (
	"net/http"
	"strconv"

	"sonrai/internal/model"
)

// resolveTarget 把请求里的 id/albumId/artistId 参数解析为 (itemType, itemID)。
// Subsonic 语义：id=歌曲或目录条目；albumId=专辑；artistId=艺术家。
func (h *Handler) resolveTargets(r *http.Request) []struct {
	typ string
	id  int64
} {
	_ = r.ParseForm()
	var out []struct {
		typ string
		id  int64
	}
	for _, s := range r.Form["id"] {
		if _, mid, err := decID(s); err == nil {
			out = append(out, struct {
				typ string
				id  int64
			}{"media_item", mid})
		}
	}
	for _, s := range r.Form["albumId"] {
		if _, cid, err := decID(s); err == nil {
			out = append(out, struct {
				typ string
				id  int64
			}{"collection", cid})
		}
	}
	// artistId 是计算哈希，无持久实体：忽略（收藏艺术家暂不支持）。
	return out
}

func (h *Handler) star(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	for _, t := range h.resolveTargets(r) {
		if err := model.SetFavorite(h.db, u.ID, t.typ, t.id, true); err != nil {
			h.fail(w, r, 0, err.Error())
			return
		}
	}
	h.ok(w, r, nil)
}

func (h *Handler) unstar(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	for _, t := range h.resolveTargets(r) {
		if err := model.SetFavorite(h.db, u.ID, t.typ, t.id, false); err != nil {
			h.fail(w, r, 0, err.Error())
			return
		}
	}
	h.ok(w, r, nil)
}

func (h *Handler) setRating(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	idStr := r.URL.Query().Get("id")
	stars, err := strconv.Atoi(r.URL.Query().Get("rating"))
	if idStr == "" || err != nil || stars < 0 || stars > 5 {
		h.fail(w, r, 10, "id 与 rating(0-5) 必填")
		return
	}
	_, _, derr := decID(idStr)
	if derr != nil {
		h.fail(w, r, 10, "id 无效")
		return
	}
	kind, n, _ := decID(idStr)
	typ := "media_item"
	if kind == "al" {
		typ = "collection"
	}
	if err := model.SetRating(h.db, u.ID, typ, n, stars); err != nil {
		h.fail(w, r, 0, err.Error())
		return
	}
	h.ok(w, r, nil)
}
