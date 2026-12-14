package scanner

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"sonrai/internal/config"
	"sonrai/internal/db"
	"sonrai/internal/model"
	"sonrai/internal/norm"
)

// Scanner 执行曲库导入（LIB-01..14）。
// 并发策略：每库一个扫描协程；库内顺序处理文件，ffprobe 并发由转码池外另设小并行度（DEP-15）。
type Scanner struct {
	db    *sql.DB
	cfg   *config.Config
	log   *slog.Logger
	probe prober

	// PublishEvent 可选：扫描完成事件（API-03 事件流 / Webhook）。
	PublishEvent func(typ string, data map[string]any)

	mu     sync.Mutex
	states map[int64]*ScanState
}

func (s *Scanner) publish(typ string, data map[string]any) {
	if s.PublishEvent != nil {
		s.PublishEvent(typ, data)
	}
}

func New(database *sql.DB, cfg *config.Config, log *slog.Logger) *Scanner {
	s := &Scanner{
		db: database, cfg: cfg, log: log,
		probe:  &execProber{ffprobe: cfg.FFprobePath},
		states: map[int64]*ScanState{},
	}
	return s
}

// ScanLibrary 扫描一个库。mode: full | incremental（LIB-02）。
// 并发保护：同库正在扫描时直接返回（事件合并/周期/手动三者不会叠加）。
func (s *Scanner) ScanLibrary(lib model.Library, mode string) {
	s.mu.Lock()
	if cur, ok := s.states[lib.ID]; ok && cur.Status == "running" {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	st := &ScanState{LibraryID: lib.ID, Name: lib.Name, Status: "running", Mode: mode, StartedAt: time.Now().UTC()}
	s.set(st)

	s.log.Info("扫描开始", "library", lib.Name, "path", lib.Path, "content_type", lib.ContentType, "mode", mode)

	files, skipped, err := s.collect(lib)
	if err != nil {
		s.log.Error("遍历失败", "library", lib.Name, "err", err)
		st.Status = "failed"
		st.Errors = len(skipped) + 1
		s.finish(st)
		return
	}
	for _, sk := range skipped {
		st.Errors++
		s.report(st, lib.ID, "warn", sk.kind, sk.path, sk.msg)
	}
	st.Total = len(files)
	s.ensureScanRow(st, lib.ID)

	seenPaths := make(map[string]bool, len(files))
	for i := range files {
		st.Done = i + 1
		seenPaths[files[i].Path] = true
		if err := s.processFile(lib, mode, &files[i]); err != nil {
			st.Errors++
			s.report(st, lib.ID, "error", "decode", files[i].Path, err.Error())
		}
		if i%200 == 0 && i > 0 {
			s.set(st) // 进度定期可见（首启向导实时进度）
			s.updateScanRow(st, lib.ID)
		}
	}

	// LIB-09：全量扫描后清理"文件已移动/删除"的陈旧条目，避免切到幽灵曲目时播不出来。
	// 仅 full 扫描执行：增量扫描看到的路径不完整，不能据此判断文件消失。
	if mode == "full" {
		if removed := s.pruneMissingFiles(lib, seenPaths); removed > 0 {
			s.log.Info("清理陈旧媒体项", "library", lib.Name, "removed", removed)
			s.report(st, lib.ID, "info", "pruned", lib.Path,
				fmt.Sprintf("清理了 %d 个文件已不存在的媒体项（进度已迁移到新路径）", removed))
		}
	}

	// 章节合成/修复（ABD-02）：扫描后对本库全部书重算映射
	if err := s.finalizeBooksOfLibrary(lib.ID); err != nil {
		s.log.Warn("章节合成失败", "library", lib.Name, "err", err)
		st.Errors++
		s.report(st, lib.ID, "error", "chapter_finalize", lib.Path, err.Error())
	}

	if st.Errors > 0 {
		st.Status = "done_with_errors"
	} else {
		st.Status = "done"
	}
	s.finish(st)
	s.log.Info("扫描完成", "library", lib.Name, "files", st.Done, "errors", st.Errors,
		"seconds", int(time.Since(st.StartedAt).Seconds()))
	s.publish("scan_completed", map[string]any{
		"libraryId": lib.ID, "name": lib.Name, "mode": mode,
		"files": st.Done, "errors": st.Errors,
		"seconds": int(time.Since(st.StartedAt).Seconds()),
	})
}

func (s *Scanner) finish(st *ScanState) {
	now := time.Now().UTC()
	st.FinishedAt = &now
	s.set(st)
	s.updateScanRow(st, st.LibraryID)
	if err := db.SetLibraryLastScan(s.db, st.LibraryID, now); err != nil {
		s.log.Warn("记录扫描时间失败", "err", err)
	}
}

// contentHash 计算内容指纹（LIB-09）：抽样文件头/中/尾各 64KB，兼顾速度与区分度。
// 用于文件移动后识别同一内容，保留播放统计与听书进度。
func contentHash(path string, size int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	const chunk = 64 * 1024
	buf := make([]byte, chunk)
	// 头
	if n, e := f.Read(buf); e == nil || errors.Is(e, io.EOF) {
		_, _ = h.Write(buf[:n])
	}
	// 中
	if size > chunk*2 {
		_, _ = f.Seek(size/2, io.SeekStart)
		if n, e := f.Read(buf); e == nil || errors.Is(e, io.EOF) {
			_, _ = h.Write(buf[:n])
		}
	}
	// 尾
	if size > chunk {
		_, _ = f.Seek(size-chunk, io.SeekEnd)
		if n, e := f.Read(buf); e == nil || errors.Is(e, io.EOF) {
			_, _ = h.Write(buf[:n])
		}
	}
	_, _ = io.WriteString(h, strconv.FormatInt(size, 10))
	return fmt.Sprintf("%x", h.Sum(nil))
}

// migrateByHash 文件移动识别（LIB-09）：新路径入库后，若发现相同内容哈希的旧条目，
// 把进度/书签/收藏/评分/播放统计迁移到新 item id，再删除旧条目。
func (s *Scanner) migrateByHash(newID, collectionID int64, hash string) {
	if hash == "" {
		return
	}
	rows, err := s.db.Query(`SELECT id FROM media_items WHERE content_hash=? AND id<>? AND path<>(SELECT path FROM media_items WHERE id=?)`, hash, newID, newID)
	if err != nil {
		return
	}
	var oldIDs []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			oldIDs = append(oldIDs, id)
		}
	}
	_ = rows.Close()
	for _, old := range oldIDs {
		// 逐表迁移，冲突则忽略（保留新数据）
		_, _ = s.db.Exec(`UPDATE OR IGNORE listen_progress SET media_item_id=? WHERE media_item_id=?`, newID, old)
		_, _ = s.db.Exec(`UPDATE OR IGNORE bookmarks SET media_item_id=? WHERE media_item_id=?`, newID, old)
		_, _ = s.db.Exec(`UPDATE OR IGNORE favorites SET item_id=? WHERE item_type='media_item' AND item_id=?`, newID, old)
		_, _ = s.db.Exec(`UPDATE OR IGNORE ratings SET item_id=? WHERE item_type='media_item' AND item_id=?`, newID, old)
		_, _ = s.db.Exec(`UPDATE OR IGNORE plays SET media_item_id=? WHERE media_item_id=?`, newID, old)
		_, _ = s.db.Exec(`UPDATE OR IGNORE lyrics_corrections SET media_item_id=? WHERE media_item_id=?`, newID, old)
		// 不删除旧条目：同内容文件可能分属不同专辑/书，删除会破坏引用；旧行由显式清理处理。
	}
}

// ---------- 单文件处理（LIB-03/07、ABD-01/13） ----------

func (s *Scanner) processFile(lib model.Library, mode string, f *FileInfo) error {
	// 增量：path 相同且 mtime+size 未变 → 跳过（LIB-02：增量重扫 < 1 分钟）
	var exID int64
	var exMtime, exSize int64
	err := s.db.QueryRow(`SELECT id,mtime_unix,size_bytes FROM media_items WHERE path=?`, f.Path).
		Scan(&exID, &exMtime, &exSize)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if exID != 0 && mode == "incremental" && exMtime == f.Mtime && exSize == f.Size {
		return nil
	}

	pr, err := s.probe.Probe(f.Path)
	if err != nil {
		return fmt.Errorf("探测: %w", err)
	}
	tags := pr.MergedTags()
	hash := contentHash(f.Path, f.Size) // LIB-09：内容指纹
	embChapters := pr.EmbeddedChapters()
	chaptersJSON := ""
	if len(embChapters) > 0 {
		if b, e := json.Marshal(embChapters); e == nil {
			chaptersJSON = string(b)
		}
	}

	// —— 字段归一（LIB-03/04/07）——
	title := firstNonEmpty(tags["title"], titleFromPath(f.RelPath))
	album := firstNonEmpty(tags["album"], dirBase(f.RelPath))
	artist := firstNonEmpty(tags["artist"])
	albumArtist := firstNonEmpty(tags["albumartist"], tags["album artist"], artist)
	trackNum := atoiDefault(firstNum(tags["track"]), TrackNumFromFile(f.RelPath))
	discNum := atoiDefault(firstNum(tags["disc"]), 0)
	year := firstYear(tags["date"], tags["originaldate"], tags["year"], tags["original year"])

	// —— 有声书归属（ABD-01）：库类型优先，其次容器/标签启发 ——
	isBook := lib.ContentType == model.ContentTypeAudiobook || f.Ext == ".m4b" ||
		strings.Contains(strings.ToLower(tags["genre"]+" "+album+" "+tags["albumartist"]), "audiobook") ||
		(strings.TrimSpace(tags["narrator"]) != "" && strings.TrimSpace(tags["album"]) != "")
	contentType := model.ContentTypeMusic
	if isBook {
		contentType = model.ContentTypeAudiobook
	}

	authors := splitMulti(firstNonEmpty(tags["author"], tags["book author"]))
	narrators := splitMulti(tags["narrator"])
	if isBook && len(narrators) == 0 {
		narrators = splitMulti(artist)
	}
	series, seriesPos := parseSeries(tags["series"], tags["grouping"], tags["part"], album)
	synopsis := firstNonEmpty(tags["synopsis"], tags["description"], tags["comment"])

	incomplete := !isBook && (strings.TrimSpace(tags["album"]) == "" || (albumArtist == "" && artist == ""))

	embeddedArt := pr.HasCoverArt()
	coverPath := FindArtwork(filepath.Dir(f.Path)) // 目录内封面（含 OpenCD_Folder.jpg / Booklet/ 等）
	artwork := embeddedArt || coverPath != ""
	_, sampleRate, channels, bits := audioInfo(pr, f.Ext)
	bitrate := pr.Format.BitrateKbps()
	duration := pr.Format.DurationSec()
	if duration == 0 {
		if a := pr.AudioStream(); a != nil {
			duration = fnum(a.Duration.String())
		}
	}

	// —— collection UPSERT：保留原值，仅填空缺（LIB-03 忠实标签）——
	compilation := isCompilation(tags, albumArtist)
	// 先查后插：SQLite 的 ON CONFLICT DO UPDATE 不会刷新 last_insert_rowid()
	var collID int64
	err = s.db.QueryRow(`SELECT id FROM collections WHERE library_id=? AND content_type=? AND title=? AND album_artist=?`,
		lib.ID, contentType, album, albumArtist).Scan(&collID)
	if err == sql.ErrNoRows {
		res, ierr := s.db.Exec(`INSERT INTO collections(library_id,content_type,title,sort_title,album_artist,
			year,original_year,compilation,release_date,genres,
			authors,narrators,series,series_position,asin_isbn,publisher,pub_year,language,content_rating,synopsis,
			added_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			lib.ID, contentType, album, strings.ToLower(album), albumArtist,
			year, year, b2i(compilation), min4(firstNonEmpty(tags["date"])), jsonStrings(splitList(tags["genre"])),
			jsonStrings(authors), jsonStrings(narrators), series, seriesPos,
			firstNonEmpty(tags["asin"], tags["isbn"]), firstNonEmpty(tags["publisher"], tags["label"]),
			atoiDefault(tags["published_year"], 0), languageOf(tags), firstNonEmpty(tags["content rating"]), synopsis,
			nowSQL(), nowSQL())
		if ierr != nil {
			return fmt.Errorf("collection insert: %w", ierr)
		}
		collID, _ = res.LastInsertId()
	} else if err != nil {
		return err
	}

	// —— media_item UPSERT（LIB-14 / ABD-01/02：章节字段）——
	_, err = s.db.Exec(`INSERT INTO media_items(collection_id,library_id,content_type,path,title,sort_title,artist_display,album_artist,
		artists,track_num,disc_num,position_in_container,duration_sec,bitrate_kbps,format,codec,sample_rate,channels,bits_per_sample,
		year,genres,size_bytes,mtime_unix,content_hash,has_embedded_artwork,embedded_chapters,embedded_chapters_json,
		start_offset_sec,protected,incomplete_metadata,
		replaygain_track_gain,replaygain_track_peak,replaygain_album_gain,replaygain_album_peak,
		isrc,musicbrainz_recording_id,added_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(path) DO UPDATE SET
			collection_id=excluded.collection_id,content_type=excluded.content_type,title=excluded.title,
			sort_title=excluded.sort_title,artist_display=excluded.artist_display,album_artist=excluded.album_artist,
			artists=excluded.artists,track_num=excluded.track_num,disc_num=excluded.disc_num,
			position_in_container=excluded.position_in_container,duration_sec=excluded.duration_sec,
			bitrate_kbps=excluded.bitrate_kbps,format=excluded.format,codec=excluded.codec,
			sample_rate=excluded.sample_rate,channels=excluded.channels,bits_per_sample=excluded.bits_per_sample,
			content_hash=excluded.content_hash,year=excluded.year,genres=excluded.genres,size_bytes=excluded.size_bytes,mtime_unix=excluded.mtime_unix,
			has_embedded_artwork=excluded.has_embedded_artwork,embedded_chapters=excluded.embedded_chapters,
			embedded_chapters_json=excluded.embedded_chapters_json,start_offset_sec=excluded.start_offset_sec,
			protected=excluded.protected,incomplete_metadata=excluded.incomplete_metadata,
			replaygain_track_gain=excluded.replaygain_track_gain,replaygain_track_peak=excluded.replaygain_track_peak,
			replaygain_album_gain=excluded.replaygain_album_gain,replaygain_album_peak=excluded.replaygain_album_peak,
			isrc=excluded.isrc,musicbrainz_recording_id=excluded.musicbrainz_recording_id,updated_at=excluded.updated_at`,
		collID, lib.ID, contentType, f.Path, title, norm.Key(title), displayArtist(artist, albumArtist), albumArtist,
		jsonStrings(uniq(splitMulti(artist))), trackNum, discNum, trackNum, duration, bitrate,
		pr.Format.FormatName, codecOf(pr, f.Ext), sampleRate, channels, bits,
		year, jsonStrings(splitList(tags["genre"])), f.Size, f.Mtime, hash,
		b2i(artwork), b2i(len(embChapters) > 0), chaptersJSON, startOffsetOf(embChapters),
		b2i(IsDRM(f.Ext)), b2i(incomplete),
		optFloat(tags["replaygain track gain"]), optFloat(tags["replaygain track peak"]),
		optFloat(tags["replaygain album gain"]), optFloat(tags["replaygain album peak"]),
		tags["isrc"], tags["musicbrainz recording id"],
		func() string {
			// media_items 无 added_at 默认；首次插入用当前时间（ON CONFLICT 不更新它）
			return nowSQL()
		}(), nowSQL())
	if err != nil {
		return fmt.Errorf("media_item upsert: %w", err)
	}
	// LIB-09：文件移动识别——取新条目 id，按内容哈希迁移进度/书签/收藏等。
	var newID int64
	if s.db.QueryRow(`SELECT id FROM media_items WHERE path=?`, f.Path).Scan(&newID) == nil {
		s.migrateByHash(newID, collID, hash)
	}

	// 封面归属（第一个带图条目作为 collection 封面源，LIB-06）
	// 聚合统计（BRS-02 排序 / BRS-09 货架依赖）
	if _, err := s.db.Exec(`UPDATE collections SET
		duration_sec=(SELECT COALESCE(SUM(duration_sec),0) FROM media_items WHERE collection_id=?1),
		num_items=(SELECT COUNT(*) FROM media_items WHERE collection_id=?1),
		updated_at=?2 WHERE id=?1`, collID, nowSQL()); err != nil {
		return err
	}

	if artwork {
		var itemID int64
		_ = s.db.QueryRow(`SELECT id FROM media_items WHERE path=?`, f.Path).Scan(&itemID)
		if itemID != 0 {
			// 内嵌封面 → 记录 artwork_item_id（供抽帧）；目录图 → 直接记 artwork_path（LIB-06）
			store := "embedded:" + strconv.FormatInt(itemID, 10)
			if !embeddedArt && coverPath != "" {
				store = coverPath
			}
			_, _ = s.db.Exec(`UPDATE collections SET artwork_item_id=CASE WHEN artwork_item_id=0 THEN ? ELSE artwork_item_id END,
				artwork_path=CASE WHEN artwork_path='' THEN ? ELSE artwork_path END WHERE id=?`,
				itemID, store, collID)
		}
	}
	return nil
}

// ---------- 工具 ----------

func (s *Scanner) ensureScanRow(st *ScanState, libID int64) {
	_, _ = s.db.Exec(`INSERT INTO scans(library_id,status,mode,files_total,files_done,errors,started_at)
		VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(library_id) DO UPDATE SET mode=excluded.mode,status=excluded.status,
			files_total=excluded.files_total,files_done=0,errors=0,started_at=excluded.started_at,finished_at=NULL`,
		libID, "running", st.Mode, st.Total, 0, 0, st.StartedAt.UTC().Format(time.RFC3339))
}

func (s *Scanner) updateScanRow(st *ScanState, libID int64) {
	_, _ = s.db.Exec(`UPDATE scans SET status=?,files_total=?,files_done=?,errors=?,finished_at=? WHERE library_id=?`,
		st.Status, st.Total, st.Done, st.Errors,
		func() any {
			if st.FinishedAt != nil {
				return st.FinishedAt.UTC().Format(time.RFC3339)
			}
			return nil
		}(), libID)
}

func (s *Scanner) report(st *ScanState, libID int64, level, kind, p, msg string) {
	var sid int64
	if st != nil {
		_ = s.db.QueryRow(`SELECT id FROM scans WHERE library_id=?`, libID).Scan(&sid)
	}
	if _, err := s.db.Exec(`INSERT INTO scan_reports(scan_id,library_id,level,kind,path,message,created_at) VALUES(?,?,?,?,?,?,?)`,
		sid, libID, level, kind, p, msg, nowSQL()); err != nil {
		s.log.Warn("扫描报告写入失败", "err", err)
	}
}

func (s *Scanner) set(st *ScanState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *st
	s.states[st.LibraryID] = &cp
}

// IsScanning 报告该库是否正在扫描（防双开，LIB-02）。
func (s *Scanner) IsScanning(libID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, ok := s.states[libID]; ok && st.Status == "running" {
		return true
	}
	return false
}

// CurrentState 返回某库最近一次扫描状态（内存优先，DB 兜底）。
func (s *Scanner) CurrentState(libID int64) *ScanState {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, ok := s.states[libID]; ok {
		cp := *st
		return &cp
	}
	return nil
}

// SnapshotAll 返回所有库的扫描状态。
func (s *Scanner) SnapshotAll() []ScanState {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ScanState, 0, len(s.states))
	for _, st := range s.states {
		out = append(out, *st)
	}
	return out
}

// ---------- 标签/命名辅助 ----------

var seriesRe = regexp.MustCompile(`^\s*(.+?)\s*\((\d+(?:\.\d+)?)\)\s*-\s*(.+?)\s*$`)

// SeriesHint 解析 `Series (03) - Title` 社区约定（ABD-01 / AUD-UI-07）。
func SeriesHint(dirName string) (series string, pos float64, title string, ok bool) {
	if m := seriesRe.FindStringSubmatch(dirName); m != nil {
		p, _ := strconv.ParseFloat(m[2], 64)
		return strings.TrimSpace(m[1]), p, strings.TrimSpace(m[3]), true
	}
	return "", 0, "", false
}

func parseSeries(seriesTag, grouping, part, album string) (string, float64) {
	for _, cand := range []string{seriesTag, grouping} {
		if s := strings.TrimSpace(cand); s != "" {
			return s, atoiFloat(firstNum(part))
		}
	}
	if s, pos, _, ok := SeriesHint(album); ok {
		return s, pos
	}
	return "", 0
}

func titleFromPath(relPath string) string {
	base := path.Base(relPath)
	name := strings.TrimSuffix(base, path.Ext(base))
	name = regexp.MustCompile(`^\d+\s*[-._) ]*\s*`).ReplaceAllString(name, "")
	if name == "" {
		name = strings.TrimSuffix(path.Base(path.Dir(relPath)), path.Ext(base))
	}
	return name
}

func TrackNumFromFile(relPath string) int {
	base := path.Base(relPath)
	m := regexp.MustCompile(`^(\d{1,4})\s*[-._) ]`).FindStringSubmatch(base)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

func dirBase(relPath string) string {
	d := path.Dir(relPath)
	if d == "." || d == "/" || d == "" {
		return ""
	}
	return path.Base(d)
}

func languageOf(tags map[string]string) string {
	return firstNonEmpty(tags["language"], tags["lang"])
}

func isCompilation(tags map[string]string, albumArtist string) bool {
	if strings.EqualFold(strings.TrimSpace(tags["compilation"]), "1") {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(albumArtist), "various artists")
}

func splitMulti(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return uniq(splitList(s))
}

func splitList(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == ';' || r == '/' || r == ',' })
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func uniq(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func displayArtist(itemArtist, albumArtist string) string {
	if strings.TrimSpace(itemArtist) != "" {
		return itemArtist
	}
	return albumArtist
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func firstYear(vals ...string) int {
	re := regexp.MustCompile(`(1[89]|20)\d{2}`)
	for _, v := range vals {
		if m := re.FindString(v); m != "" {
			return atoiDefault(m, 0)
		}
	}
	return 0
}

var numRe = regexp.MustCompile(`\d+`)

func firstNum(s string) string { return numRe.FindString(s) }

func atoiDefault(s string, def int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
		return n
	}
	return def
}

func atoiFloat(s string) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return f
}

func optFloat(s string) *float64 {
	if f, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
		return &f
	}
	return nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func jsonStrings(v []string) string {
	if len(v) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func nowSQL() string { return time.Now().UTC().Format(time.RFC3339) }

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func dirHasCover(dir string) bool {
	for _, n := range []string{"cover.jpg", "Cover.jpg", "folder.jpg", "Folder.jpg", "front.png", "cover.png"} {
		if fileExists(filepath.Join(dir, n)) {
			return true
		}
	}
	return false
}

func round2(v float64) float64 { return float64(int(v*100+0.5)) / 100 }

// min4 安全取年份前缀（tags["date"] 可能为空/短串）。
func min4(s string) string {
	if len(s) < 4 {
		return s
	}
	return s[:4]
}
