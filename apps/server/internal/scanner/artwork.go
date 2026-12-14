package scanner

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// artworkNames 是常见目录封面命名（LIB-06）。顺序即优先级。
// 覆盖标准命名（cover/folder/front）与社区抓轨工具（EAC/OpenCD 的 OpenCD_Folder.jpg、
// Audiobookshelf 的 cover.jpg、Booklet 子目录等）。
var artworkNames = []string{
	"cover.jpg", "cover.jpeg", "cover.png", "cover.webp", "Cover.jpg", "Cover.png",
	"folder.jpg", "folder.jpeg", "folder.png", "Folder.jpg",
	"front.jpg", "front.png", "Front.jpg",
	"OpenCD_Folder.jpg", "opencd_folder.jpg", "OpenCD_Cover.jpg",
	"_folder.jpg", "album.jpg", "AlbumArt.jpg",
}

// FindArtwork 在 dir 及其 Booklet/Scans 子目录里找封面图，返回第一个命中的绝对路径。
// 目录内图优先级低于内嵌图（由调用方决定）。
func FindArtwork(dir string) string {
	if dir == "" {
		return ""
	}
	// 1) 目录根
	for _, n := range artworkNames {
		p := filepath.Join(dir, n)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Size() > 0 {
			return p
		}
	}
	// 2) 常见封面子目录（Booklet/Scans/Artwork）
	for _, sub := range []string{"Booklet", "booklet", "Scans", "scans", "Artwork", "artwork", "Cover"} {
		subDir := filepath.Join(dir, sub)
		if st, err := os.Stat(subDir); err != nil || !st.IsDir() {
			continue
		}
		for _, n := range artworkNames {
			p := filepath.Join(subDir, n)
			if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Size() > 0 {
				return p
			}
		}
	}
	// 3) 兜底：任意 <name>.jpg，取文件名排序最靠前且体积最大的（避免小缩略图）
	var cands []string
	ents, err := os.ReadDir(dir)
	if err == nil {
		for _, e := range ents {
			if e.IsDir() {
				continue
			}
			ext := strings.ToLower(filepath.Ext(e.Name()))
			if ext == ".jpg" || ext == ".jpeg" || ext == ".png" || ext == ".webp" {
				if st, err := e.Info(); err == nil && st.Size() > 20*1024 {
					cands = append(cands, filepath.Join(dir, e.Name()))
				}
			}
		}
	}
	if len(cands) > 0 {
		sort.Slice(cands, func(i, j int) bool { return cands[i] < cands[j] })
		return cands[0]
	}
	return ""
}
