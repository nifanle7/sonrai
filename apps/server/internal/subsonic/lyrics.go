package subsonic

// getLyricsBySongId：OpenSubsonic songLyrics 扩展端点，返回规范化的
// lyricsList > structuredLyrics > line 结构。
// 注意：与旧版 songLyrics.view（<lyrics> 扁平结构）不同，音流等新客户端
// 使用本端点，并要求歌词文本作为 <line> 元素内容而非 value 属性。

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"sonrai/internal/lyrics"
	"sonrai/internal/model"
)

func (h *Handler) lyricsBySongID(w http.ResponseWriter, r *http.Request) {
	u, code, msg := h.authed(r)
	if code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	_, id, err := decID(r.URL.Query().Get("id"))
	if err != nil {
		h.fail(w, r, 10, "id 无效")
		return
	}
	m, err := model.GetItem(h.db, id)
	if err != nil || m == nil {
		h.fail(w, r, 70, "曲目不存在")
		return
	}
	if !h.canAccess(u, m.LibraryID) {
		h.fail(w, r, 51, "无权访问")
		return
	}
	if m.ContentType == model.ContentTypeAudiobook {
		h.fail(w, r, 70, "有声书无歌词")
		return
	}

	// 同名 .lrc/.txt 歌词文件（LIB-11），与 Web /me/lyrics 同源。
	dir := filepath.Dir(m.Path)
	base := strings.TrimSuffix(filepath.Base(m.Path), filepath.Ext(m.Path))
	text := ""
	for _, cand := range []string{base + ".lrc", base + ".txt", "lyrics.lrc", "lyrics.txt"} {
		if b, e := os.ReadFile(filepath.Join(dir, cand)); e == nil {
			text = string(b)
			break
		}
	}
	if text == "" {
		h.fail(w, r, 70, "无歌词")
		return
	}

	l := lyrics.Parse(text)
	lines := make([]map[string]any, 0, len(l.Lines))
	if l.Synced {
		for _, ln := range l.Lines {
			lines = append(lines, map[string]any{"start": ln.StartMs, "#text": ln.Text})
		}
	} else {
		// 非同步歌词：每行 start=0，整段文本一行
		lines = append(lines, map[string]any{"#text": l.Plain})
	}
	structured := map[string]any{
		"displayArtist": m.ArtistDisplay,
		"displayTitle":  m.Title,
		"lang":          "xxx", // 未指定语言（规范建议值）
		"offset":        l.Offset,
		"synced":        l.Synced,
		"line":          lines,
	}
	h.ok(w, r, map[string]any{"lyricsList": map[string]any{
		"structuredLyrics": []map[string]any{structured},
	}})
}

// getLyrics：Subsonic 经典端点（1.2.0），按 artist/title 搜索歌词。
// 音流等客户端在某些版本/设置下用它而非 getLyricsBySongId；
// 未实现时会落到 SPA 首页（text/html），歌词无法显示。
func (h *Handler) getLyrics(w http.ResponseWriter, r *http.Request) {
	if _, code, msg := h.authed(r); code != 0 {
		h.fail(w, r, code, msg)
		return
	}
	artist := strings.TrimSpace(r.URL.Query().Get("artist"))
	title := strings.TrimSpace(r.URL.Query().Get("title"))
	if title == "" {
		h.fail(w, r, 10, "title 必填")
		return
	}

	// 在曲库中按 title（忽略大小写、含扩展名）查找匹配条目，读取其同名歌词文件。
	like := "%" + strings.ToLower(title) + "%"
	rows, err := h.db.Query(`SELECT path,title,artist_display FROM media_items
		WHERE content_type='music' AND lower(title) LIKE ? LIMIT 30`, like)
	if err != nil {
		h.fail(w, r, 0, err.Error())
		return
	}
	defer rows.Close()
	for rows.Next() {
		var path, mTitle, mArtist string
		if rows.Scan(&path, &mTitle, &mArtist) != nil {
			continue
		}
		// artist 仅作偏好，不作为硬过滤：繁简差异（周杰伦/周杰倫）、
		// 客户端传 "Various Artists" 等情况都不应阻断歌词匹配。
		_ = artist
		dir := filepath.Dir(path)
		base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		text := ""
		for _, cand := range []string{base + ".lrc", base + ".txt", "lyrics.lrc", "lyrics.txt"} {
			if b, e := os.ReadFile(filepath.Join(dir, cand)); e == nil {
				text = string(b)
				break
			}
		}
		if text == "" {
			continue
		}
		l := lyrics.Parse(text)
		out := map[string]any{"artist": mArtist, "title": mTitle}
		lines := make([]map[string]any, 0, len(l.Lines))
		if l.Synced {
			for _, ln := range l.Lines {
				lines = append(lines, map[string]any{"start": ln.StartMs, "#text": ln.Text})
			}
		} else {
			lines = append(lines, map[string]any{"#text": l.Plain})
		}
		out["line"] = lines
		h.ok(w, r, map[string]any{"lyrics": out})
		return
	}
	h.fail(w, r, 70, "无歌词")
}
