package scanner

import (
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"sonrai/internal/model"
)

// ---------- 文件收集（LIB-01/02/12） ----------

// collect 遍历库目录 → 候选音频文件（自然排序）；返回被排除/异常项。
func (s *Scanner) collect(lib model.Library) ([]FileInfo, []skippedFile, error) {
	var files []FileInfo
	var skipped []skippedFile
	root := lib.Path
	maxDepth := s.cfg.MaxDepth
	followSymlinks := s.cfg.FollowSymlinks

	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			skipped = append(skipped, skippedFile{path: p, kind: "walk_error", msg: err.Error()})
			return nil // 单点错误不阻断整库（DEP-26）
		}
		name := d.Name()

		// 符号链接策略（LIB-12）
		if d.Type()&os.ModeSymlink != 0 {
			if !followSymlinks {
				return nil
			}
			if target, e := filepath.EvalSymlinks(p); e == nil {
				if fi, e := os.Stat(target); e == nil && fi.IsDir() {
					return nil // M0：不递归跟随目录符号链接，避免环
				}
			}
		}

		if d.IsDir() {
			if p != root && (strings.HasPrefix(name, ".") || name == "@eaDir" || name == "#recycle" || name == "lost+found") {
				return fs.SkipDir // 隐藏目录与 NAS 系统目录（LIB-12）
			}
			if fileExists(filepath.Join(p, ".nomedia")) {
				return fs.SkipDir
			}
			if maxDepth > 0 && depthOf(root, p) > maxDepth {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") {
			return nil
		}

		ext := strings.ToLower(filepath.Ext(name))
		switch {
		case IsDRM(ext): // ABD-13：记录但不入库，不解析
			skipped = append(skipped, skippedFile{path: p, kind: "protected",
				msg: "受保护（DRM）格式：不解析、不转码、不播放；请在购买平台合法导出为 MP3/M4B 后放入库中（ABD-13）"})
			return nil
		case IsLyricOrPlaylistExt(ext): // 歌词/歌单/字幕文件：由专项导入处理（LIB-11）
			return nil
		case IsIgnorableExt(ext):
			return nil // 图片/日志/cue/文本等随附文件：静默跳过（非错误）
		case !IsPlayable(ext):
			skipped = append(skipped, skippedFile{path: p, kind: "unsupported", msg: "不支持的音频容器，未入库（LIB-01 扩展名白名单）"})
			return nil
		}

		fi, err := d.Info()
		if err != nil {
			skipped = append(skipped, skippedFile{path: p, kind: "stat_error", msg: err.Error()})
			return nil
		}
		relPath, e := filepath.Rel(root, p)
		if e != nil {
			relPath = p
		}
		files = append(files, FileInfo{
			Path: p, RelPath: filepath.ToSlash(relPath), Size: fi.Size(),
			Mtime: fi.ModTime().Unix(), Ext: ext,
		})
		return nil
	})
	if err != nil {
		return nil, skipped, err
	}
	sortNaturalFiles(files)
	return files, skipped, nil
}

func depthOf(root, p string) int {
	r, err := filepath.Rel(root, p)
	if err != nil || r == "." {
		return 0
	}
	return strings.Count(filepath.ToSlash(r), "/") + 1
}

// ---------- 章节合成（ABD-02 / 16，服务端权威映射表） ----------

// finalizeBooksOfLibrary 对库内所有书重建「章节 → 文件 + 偏移」映射。
// 规则：
//  1. 单文件且含内嵌章节：chapters 取内嵌（source=embedded），章节起点在文件内（file_offset_sec）；
//     多文件中若某文件含内嵌章节，以该文件内嵌章节为准（子章节），文件边界决定全局偏移。
//  2. 否则按自然排序的多文件合成章节：全局偏移 = 前序文件时长累加（source=synthesized）。
func (s *Scanner) finalizeBooksOfLibrary(libID int64) error {
	ids, err := s.bookIDs(libID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.finalizeBook(id); err != nil {
			return err
		}
	}
	return nil
}

// FinalizeAllBooks 供 doctor 与迁移后重建。
func (s *Scanner) FinalizeAllBooks() error {
	rows, err := s.db.Query(`SELECT library_id, id FROM collections WHERE content_type='audiobook' ORDER BY library_id, id`)
	if err != nil {
		return err
	}
	type pair struct {
		lib, id int64
	}
	var pairs []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.lib, &p.id); err != nil {
			rows.Close()
			return err
		}
		pairs = append(pairs, p)
	}
	rows.Close()
	for _, p := range pairs {
		if err := s.finalizeBook(p.id); err != nil {
			s.log.Warn("章节重建失败", "book", p.id, "err", err)
		}
	}
	return nil
}

func (s *Scanner) bookIDs(libID int64) ([]int64, error) {
	rows, err := s.db.Query(`SELECT id FROM collections WHERE library_id=? AND content_type='audiobook'`, libID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// finalizeBook 单本书的章节映射重建（单事务，2000 章也只需一次提交）。
func (s *Scanner) finalizeBook(bookID int64) error {
	type itemRow struct {
		id       int64
		title    string
		duration float64
		embJSON  string
		position int
	}
	rows, err := s.db.Query(`SELECT id,title,duration_sec,embedded_chapters_json,position_in_container
		FROM media_items WHERE collection_id=? ORDER BY position_in_container, id`, bookID)
	if err != nil {
		return err
	}
	var items []itemRow
	for rows.Next() {
		var it itemRow
		if err := rows.Scan(&it.id, &it.title, &it.duration, &it.embJSON, &it.position); err != nil {
			rows.Close()
			return err
		}
		items = append(items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}

	type chapterRow struct {
		idx        int
		title      string
		start      float64 // 书全局秒
		end        float64
		itemID     int64
		fileOffset float64
		source     string
	}
	var chapters []chapterRow
	source := "synthesized"

	var cum float64
	nextIdx := 0
	for _, it := range items {
		var emb []EmbeddedChapter
		if it.embJSON != "" {
			if err := unmarshalChapters(it.embJSON, &emb); err != nil {
				s.log.Warn("内嵌章节解析失败，降级合成", "item", it.id, "err", err)
				emb = nil
			}
		}
		fileGlobalStart := round2(cum)

		if len(emb) >= 2 || (len(emb) == 1 && it.duration-emb[0].EndSec > 1) {
			// 内嵌章节有效：偏移 = 文件全局起点 + 章节在文件内偏移
			source = "embedded"
			for _, c := range emb {
				if c.EndSec <= c.StartSec {
					continue
				}
				chapters = append(chapters, chapterRow{
					idx: nextIdx, title: c.Title,
					start: round2(fileGlobalStart + c.StartSec), end: round2(fileGlobalStart + c.EndSec),
					itemID: it.id, fileOffset: round2(c.StartSec), source: "embedded",
				})
				nextIdx++
			}
		} else {
			// 合成本文件为一章（多文件书）或取内嵌首章名
			title := it.title
			if len(emb) == 1 && strings.TrimSpace(emb[0].Title) != "" {
				title = emb[0].Title
			}
			end := cum + it.duration
			if end <= cum {
				end = cum + 1
			}
			chapters = append(chapters, chapterRow{
				idx: nextIdx, title: title,
				start: fileGlobalStart, end: round2(end),
				itemID: it.id, fileOffset: 0, source: "synthesized",
			})
			nextIdx++
		}
		cum += it.duration
	}

	// 全局偏移回填到 media_items（跨文件 seek 解析用）
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM chapters WHERE collection_id=?`, bookID); err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO chapters(collection_id,idx,title,start_sec,end_sec,media_item_id,file_offset_sec,source)
		VALUES(?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	var offset float64
	for _, c := range chapters {
		if _, err := stmt.Exec(bookID, c.idx, c.title, c.start, c.end, c.itemID, c.fileOffset, c.source); err != nil {
			return err
		}
		_ = offset
	}
	for _, it := range items {
		var st float64
		if err := tx.QueryRow(`SELECT MIN(start_sec) FROM chapters WHERE collection_id=? AND media_item_id=?`, bookID, it.id).Scan(&st); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			return err
		}
		if _, err := tx.Exec(`UPDATE media_items SET offset_sec=? WHERE id=?`, round2(st), it.id); err != nil {
			return err
		}
	}
	if len(chapters) > 0 {
		if _, err := tx.Exec(`UPDATE collections SET chapter_source=?, duration_total=?, num_items=?, updated_at=? WHERE id=?`,
			source, round2(cum), len(items), time.Now().UTC().Format(time.RFC3339), bookID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ---------- 自然排序（ABD-02 章节顺序 = 文件名数字顺序） ----------

func sortNaturalFiles(files []FileInfo) {
	sort.SliceStable(files, func(i, j int) bool {
		a, b := files[i], files[j]
		if an, bn := leadingNum(path.Base(a.RelPath)), leadingNum(path.Base(b.RelPath)); an > 0 && bn > 0 && an != bn {
			return an < bn
		}
		return naturalLess(strings.ToLower(a.RelPath), strings.ToLower(b.RelPath))
	})
}

func leadingNum(name string) int {
	m := regexp.MustCompile(`^(\d{1,4})`).FindStringSubmatch(name)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// naturalLess：数字段按数值比较（1 < 2 < 10）。
func naturalLess(a, b string) bool {
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		ca, cb := a[i], b[j]
		if isDigit(ca) && isDigit(cb) {
			na := readNumber(a, &i)
			nb := readNumber(b, &j)
			if na != nb {
				return na < nb
			}
			continue
		}
		if ca != cb {
			return ca < cb
		}
		i++
		j++
	}
	if i < len(a) && j >= len(b) {
		return false
	}
	return len(a) < len(b)
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func readNumber(s string, i *int) int {
	j := *i
	for j < len(s) && isDigit(s[j]) {
		j++
	}
	n, _ := strconv.Atoi(s[*i:j])
	*i = j
	return n
}

// ---------- 支持格式与 DRM（LIB-01 / LIB-12 / ABD-13 / PLA-02） ----------

var playableExts = map[string]struct{}{
	".mp3": {}, ".m4a": {}, ".m4b": {}, ".aac": {},
	".ogg": {}, ".oga": {}, ".opus": {}, ".flac": {},
	".wav": {}, ".wv": {}, ".ape": {}, ".aif": {}, ".aiff": {},
	".dsf": {}, ".dff": {}, ".mka": {}, ".mkv": {},
	".wma": {}, ".mpc": {}, ".tak": {},
}

// DRM 容器：不解析、不转码、不播放（§3.2 硬边界）
var drmExts = map[string]struct{}{".aax": {}, ".aaxc": {}, ".aa": {}}

// 歌词/歌单/字幕：不是可串流条目
var lyricExts = map[string]struct{}{
	".lrc": {}, ".txt": {}, ".cdg": {}, ".cue": {},
	".m3u": {}, ".m3u8": {}, ".pls": {}, ".srt": {}, ".ass": {},
}

func IsPlayable(ext string) bool           { _, ok := playableExts[ext]; return ok }
func IsDRM(ext string) bool                { _, ok := drmExts[ext]; return ok }
func IsLyricOrPlaylistExt(ext string) bool { _, ok := lyricExts[ext]; return ok }

// ignorableExts：随附文件（封面图/抓轨日志/校验文件/CUE/文本），扫描时静默跳过，
// 不计入扫描错误——否则用户会误以为曲库有问题。
var ignorableExts = map[string]struct{}{
	".jpg": {}, ".jpeg": {}, ".png": {}, ".webp": {}, ".gif": {}, ".bmp": {}, ".tif": {}, ".tiff": {},
	".log": {}, ".txt": {}, ".nfo": {}, ".md": {}, ".pdf": {}, ".cue": {}, ".accurip": {},
	".m3u": {}, ".m3u8": {}, ".pls": {}, ".xspf": {},
	".srt": {}, ".ass": {}, ".lrc": {},
	".db": {}, ".ini": {}, ".cfg": {}, ".json": {},
}

// IsIgnorableExt 报告是否为可静默跳过的随附文件。
func IsIgnorableExt(ext string) bool { _, ok := ignorableExts[ext]; return ok }

func startOffsetOf(chs []EmbeddedChapter) float64 {
	if len(chs) == 0 {
		return 0
	}
	return round2(chs[0].StartSec)
}

func audioInfo(pr *ProbeResult, ext string) (codec string, sampleRate, channels, bits int) {
	codec = pr.Format.FormatName
	if a := pr.AudioStream(); a != nil {
		codec = a.CodecName
		sampleRate = atoiDefault(a.SampleRate.String(), 0)
		channels = a.Channels
		bits = a.BitsPerSample
	}
	return
}

// codecOf 归一后的主编码名（media_items.codec）。
func codecOf(pr *ProbeResult, ext string) string {
	if a := pr.AudioStream(); a != nil {
		return a.CodecName
	}
	return ""
}

// ---------- 类型 ----------

// FileInfo 是收集阶段的一个候选音频文件。
type FileInfo struct {
	Path    string
	RelPath string // 相对库根，用于标题/序号启发
	Size    int64
	Mtime   int64
	Ext     string
}

// ScanState 是一次扫描的实时进度（DEP-23 扫描带实时进度）。
type ScanState struct {
	LibraryID  int64      `json:"libraryId"`
	Name       string     `json:"name"`
	Status     string     `json:"status"` // running | done | done_with_errors | failed
	Mode       string     `json:"mode"`
	Total      int        `json:"total"`
	Done       int        `json:"done"`
	Errors     int        `json:"errors"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

func (st *ScanState) ProgressPct() int {
	if st.Total == 0 {
		return 100
	}
	return int(float64(st.Done) / float64(st.Total) * 100)
}

type skippedFile struct {
	path string
	kind string // protected | unsupported | walk_error | stat_error
	msg  string
}
