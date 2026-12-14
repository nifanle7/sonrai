package httpapi

// 下载（PLA-10）：专辑 / 歌单 / 整本书 → ZIP。
// 书：按章节序列打包（含章节清单 chapters.json，供离线客户端续听）；
// 分享链接强制 listenOnly，不允许走这里。

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"sonrai/internal/model"
)

// GET /api/v1/download/collection/{id}  整张专辑或整本书
func (s *Server) hDownloadCollection(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	cid, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	c, err := model.GetCollection(s.db, cid)
	if err != nil || c == nil {
		s.json(w, http.StatusNotFound, map[string]string{"error": "内容不存在"})
		return
	}
	if !s.userCanAccessLibrary(u, c.LibraryID) {
		s.json(w, http.StatusForbidden, map[string]string{"error": "无权访问该曲库"})
		return
	}
	items, err := model.ListItems(s.db, cid)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	files := make([]downloadFile, 0, len(items))
	for _, m := range items {
		if m.Protected {
			continue // DRM 不打包（ABD-13）
		}
		name := fmt.Sprintf("%02d - %s%s", m.PositionInContainer, safeName(m.Title), filepath.Ext(m.Path))
		if c.ContentType == model.ContentTypeMusic {
			name = fmt.Sprintf("%02d - %s%s", m.TrackNumber, safeName(m.Title), filepath.Ext(m.Path))
		}
		files = append(files, downloadFile{Path: m.Path, Name: name})
	}
	extra := map[string][]byte{}
	if c.ContentType == model.ContentTypeAudiobook {
		// 章节清单：离线客户端据此续听（ABD-18）
		if chs, err := model.ListChapters(s.db, cid); err == nil {
			extra["chapters.json"] = mustJSON(map[string]any{
				"title": c.Title, "authors": c.Authors, "narrators": c.Narrators,
				"series": c.Series, "durationTotal": c.DurationTotal, "chapters": chs,
			})
		}
	}
	s.streamZip(w, c.Title, files, extra)
}

// GET /api/v1/download/playlist/{id}
func (s *Server) hDownloadPlaylist(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	pid, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var p model.Playlist
	var rules string
	var pub int
	if err := s.db.QueryRow(`SELECT id,user_id,name,rules,is_public,created_at,updated_at FROM playlists WHERE id=?`, pid).
		Scan(&p.ID, &p.UserID, &p.Name, &rules, &pub, &p.CreatedAt, &p.UpdatedAt); err != nil {
		s.json(w, http.StatusNotFound, map[string]string{"error": "歌单不存在"})
		return
	}
	if p.UserID != u.ID && pub == 0 {
		s.json(w, http.StatusForbidden, map[string]string{"error": "无权访问该歌单"})
		return
	}
	p.Rules = rules
	p.IsSmart = rules != ""
	items, err := model.GetPlaylistItems(s.db, &p, p.UserID)
	if err != nil {
		s.serverErr(w, err)
		return
	}
	var files []downloadFile
	seen := map[int64]bool{}
	for i, m := range items {
		if m.Protected || seen[m.ID] {
			continue
		}
		seen[m.ID] = true
		files = append(files, downloadFile{
			Path: m.Path,
			Name: fmt.Sprintf("%02d - %s - %s%s", i+1, safeName(m.ArtistDisplay), safeName(m.Title), filepath.Ext(m.Path)),
		})
	}
	extra := map[string][]byte{"playlist.m3u": []byte(mustM3U(p.Name, items))}
	s.streamZip(w, p.Name, files, extra)
}

type downloadFile struct {
	Path string
	Name string
}

// streamZip 流式打包（不落临时文件；大书也不爆内存）。
func (s *Server) streamZip(w http.ResponseWriter, title string, files []downloadFile, extra map[string][]byte) {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.zip"`, safeName(title)))
	zw := zip.NewWriter(w)
	defer zw.Close()

	// 清单文件先写（客户端可先读）
	for name, data := range extra {
		fw, err := zw.Create(name)
		if err != nil {
			continue
		}
		_, _ = fw.Write(data)
	}
	for _, f := range files {
		src, err := os.Open(f.Path)
		if err != nil {
			continue // 文件缺失：跳过而非整包失败
		}
		st, err := src.Stat()
		if err != nil {
			src.Close()
			continue
		}
		hdr, err := zip.FileInfoHeader(st)
		if err != nil {
			src.Close()
			continue
		}
		hdr.Name = f.Name
		// UTF-8 文件名标志（bit 11）：避免中文名在 Windows/旧解压器乱码
		hdr.NonUTF8 = false
		hdr.Method = zip.Store // 音频已压缩，Store 更快
		fw, err := zw.CreateHeader(hdr)
		if err != nil {
			src.Close()
			continue
		}
		_, _ = io.Copy(fw, src)
		src.Close()
	}
}

func safeName(s string) string {
	s = strings.TrimSpace(s)
	repl := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_", "\x00", "")
	s = repl.Replace(s)
	if s == "" {
		return "untitled"
	}
	if len([]rune(s)) > 80 {
		s = string([]rune(s)[:80])
	}
	return s
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func mustM3U(name string, items []*model.MediaItem) string {
	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	for _, m := range items {
		fmt.Fprintf(&b, "#EXTINF:%d,%s - %s\n%s\n", int(m.DurationSec), m.ArtistDisplay, m.Title, m.Path)
	}
	return b.String()
}
