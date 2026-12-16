// Package model 是统一媒体模型与数据访问层（LIB-14 / §9）。
//
// 三层结构：Library(content_type) → Collection(Album | Book) → MediaItem(Track | Chapter-file)。
// 有声书的「章节 → 文件 + 偏移」映射由 chapters 表承载（服务端权威，ABD-02）；
// 进度与书签为独立高写表，按用户隔离（ABD-04 / USR-08）。
package model

import (
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
)

// 内容类型（LIB-14 / 附录 A）
const (
	ContentTypeMusic     = "music"
	ContentTypeAudiobook = "audiobook"
	ContentTypePodcast   = "podcast" // 预留，v1 不实现（§3.2）
)

type Library struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Path        string `json:"path"`
	ContentType string `json:"contentType"`
	LastScanAt  int64  `json:"lastScanAt"`
	CreatedAt   int64  `json:"createdAt"`
}

type Collection struct {
	ID            int64    `json:"id"`
	LibraryID     int64    `json:"libraryId"`
	ContentType   string   `json:"contentType"`
	Title         string   `json:"title"`
	AlbumArtist   string   `json:"albumArtist"`
	Artists       []string `json:"artists"`
	Year          int      `json:"year"`
	Genres        []string `json:"genres"`
	DurationSec   float64  `json:"durationSec"`
	NumItems      int      `json:"numItems"`
	AddedAt       string   `json:"addedAt"`
	ArtworkItemID int64    `json:"artworkItemId"`
	Compilation   bool     `json:"compilation"`

	// 有声书侧（ABD-01）
	Authors        []string `json:"authors,omitempty"`
	Narrators      []string `json:"narrators,omitempty"`
	Series         string   `json:"series,omitempty"`
	SeriesPosition float64  `json:"seriesPosition,omitempty"`
	AsinIsbn       string   `json:"asinIsbn,omitempty"`
	Publisher      string   `json:"publisher,omitempty"`
	PubYear        int      `json:"pubYear,omitempty"`
	Language       string   `json:"language,omitempty"`
	ContentRating  string   `json:"contentRating,omitempty"`
	Synopsis       string   `json:"synopsis,omitempty"`
	ChapterSource  string   `json:"chapterSource,omitempty"` // embedded | synthesized
	DurationTotal  float64  `json:"durationTotal,omitempty"`

	Rating       int      `json:"rating,omitempty"`       // 当前用户评分（请求级填充）
	SampleTracks []string `json:"sampleTracks,omitempty"` // 前 3 首曲目名（列表卡片预览，请求级填充）

	// 请求级填充（不属于 collections 表）
	Items    []*MediaItem `json:"items,omitempty"`
	Chapters []Chapter    `json:"chapters,omitempty"`
	Progress *Progress    `json:"progress,omitempty"` // 当前用户进度
}

type MediaItem struct {
	ID                  int64    `json:"id"`
	CollectionID        int64    `json:"collectionId"`
	LibraryID           int64    `json:"libraryId"`
	ContentType         string   `json:"contentType"`
	Path                string   `json:"path"`
	Title               string   `json:"title"`
	ArtistDisplay       string   `json:"artist"`
	AlbumArtist         string   `json:"albumArtist,omitempty"`
	Artists             []string `json:"artists,omitempty"`
	TrackNumber         int      `json:"trackNumber"`
	DiscNumber          int      `json:"discNumber"`
	PositionInContainer int      `json:"positionInContainer"` // 章节序号（0 基，finalize 后）
	OffsetSec           float64  `json:"offsetSec"`           // 书内全局起点
	DurationSec         float64  `json:"durationSec"`
	BitrateKbps         int      `json:"bitrateKbps"`
	Format              string   `json:"format"`
	Codec               string   `json:"codec"`
	SampleRate          int      `json:"sampleRate"`
	Channels            int      `json:"channels"`
	BitsPerSample       int      `json:"bitsPerSample"`
	Year                int      `json:"year"`
	Genres              []string `json:"genres,omitempty"`
	SizeBytes           int64    `json:"sizeBytes"`
	HasArtwork          bool     `json:"hasArtwork"`
	EmbeddedChapters    bool     `json:"embeddedChapters"`
	Protected           bool     `json:"protected"` // DRM（ABD-13）
	IncompleteMetadata  bool     `json:"incompleteMetadata"`
	ReplayGainTrackGain *float64 `json:"replayGainTrackGain,omitempty"`
	ReplayGainTrackPeak *float64 `json:"replayGainTrackPeak,omitempty"`
	ReplayGainAlbumGain *float64 `json:"replayGainAlbumGain,omitempty"`
	ReplayGainAlbumPeak *float64 `json:"replayGainAlbumPeak,omitempty"`
	ISRC                string   `json:"isrc,omitempty"`
}

// Chapter 是服务端权威的「书 → 文件 + 偏移」映射条目（ABD-02/03）。
type Chapter struct {
	Idx           int     `json:"idx"`
	Title         string  `json:"title"`
	StartSec      float64 `json:"startSec"`
	EndSec        float64 `json:"endSec"`
	MediaItemID   int64   `json:"mediaItemId"`
	FileOffsetSec float64 `json:"fileOffsetSec"` // 章节起点在自身文件内的偏移
	Source        string  `json:"source"`        // embedded | synthesized
}

// Progress 逐用户逐书（或逐曲目）进度（ABD-04）。
type Progress struct {
	UserID       int64   `json:"-"`
	CollectionID int64   `json:"collectionId"`
	MediaItemID  int64   `json:"mediaItemId"`
	ContentType  string  `json:"contentType"`
	PositionSec  float64 `json:"positionSec"`
	ChapterIndex int     `json:"chapterIndex"`
	Completed    bool    `json:"completed"`
	Device       string  `json:"device"`
	UpdatedAt    int64   `json:"updatedAt"`
}

type Bookmark struct {
	ID           int64   `json:"id"`
	User         int64   `json:"-"`
	CollectionID int64   `json:"collectionId"`
	MediaItemID  int64   `json:"mediaItemId"`
	PositionSec  float64 `json:"positionSec"`
	ChapterIndex int     `json:"chapterIndex"`
	Comment      string  `json:"comment"`
	CreatedAt    int64   `json:"createdAt"`
}

// ---------- Library ----------

func ListLibraries(db *sql.DB) ([]Library, error) {
	rows, err := db.Query(`SELECT id,name,path,content_type,last_scan_at,created_at FROM media_libraries ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Library
	for rows.Next() {
		var l Library
		if err := rows.Scan(&l.ID, &l.Name, &l.Path, &l.ContentType, &l.LastScanAt, &l.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func GetLibrary(db *sql.DB, id int64) (*Library, error) {
	var l Library
	err := db.QueryRow(`SELECT id,name,path,content_type,last_scan_at,created_at FROM media_libraries WHERE id=?`, id).
		Scan(&l.ID, &l.Name, &l.Path, &l.ContentType, &l.LastScanAt, &l.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &l, err
}

func CreateLibrary(db *sql.DB, name, p, contentType string) (int64, error) {
	if name == "" {
		name = lastPathElem(p)
	}
	res, err := db.Exec(`INSERT INTO media_libraries(name,path,content_type,created_at) VALUES(?,?,?,?)
		ON CONFLICT(path) DO UPDATE SET name=excluded.name, content_type=excluded.content_type`,
		name, p, contentType, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	if id == 0 {
		_ = db.QueryRow(`SELECT id FROM media_libraries WHERE path=?`, p).Scan(&id)
	}
	return id, nil
}

// ---------- Collection ----------

const collectionCols = `id,library_id,content_type,title,album_artist,artists,year,genres,duration_sec,num_items,
	added_at,artwork_item_id,compilation,authors,narrators,series,series_position,asin_isbn,publisher,pub_year,
	language,content_rating,synopsis,chapter_source,duration_total`

// UpdateLibrary 更新曲库的名称/路径/类型（管理员）。路径变更不自动重扫，需手动触发。
func UpdateLibrary(db *sql.DB, id int64, name, p, contentType string) error {
	if name == "" && p == "" && contentType == "" {
		return nil
	}
	sets, args := []string{}, []any{}
	if name != "" {
		sets = append(sets, "name=?")
		args = append(args, name)
	}
	if p != "" {
		sets = append(sets, "path=?")
		args = append(args, p)
	}
	if contentType != "" {
		sets = append(sets, "content_type=?")
		args = append(args, contentType)
	}
	args = append(args, id)
	_, err := db.Exec(`UPDATE media_libraries SET `+strings.Join(sets, ",")+` WHERE id=?`, args...)
	return err
}

// DeleteLibrary 删除曲库及其全部内容（级联：collections / media_items / 用户授权 / watch 状态）。
func DeleteLibrary(db *sql.DB, id int64) error {
	_, err := db.Exec(`DELETE FROM media_libraries WHERE id=?`, id)
	return err
}

// AttachSampleTracks 为专辑列表填充前 3 首曲目名（卡片预览"能看出是什么歌"）。
func AttachSampleTracks(db *sql.DB, items []*Collection) {
	for _, c := range items {
		if c.ContentType != ContentTypeMusic {
			continue
		}
		rows, err := db.Query(`SELECT title FROM media_items WHERE collection_id=? ORDER BY track_num, position_in_container LIMIT 3`, c.ID)
		if err != nil {
			continue
		}
		for rows.Next() {
			var t string
			if rows.Scan(&t) == nil {
				c.SampleTracks = append(c.SampleTracks, t)
			}
		}
		rows.Close()
	}
}

// ListAllItems 全局歌曲列表（跨专辑，按专辑+碟片+曲号排序），供歌曲视图使用。
// CountAllItems 统计某内容类型的曲目总数（分页/无限滚动用）。
func CountAllItems(db *sql.DB, contentType string) int {
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM media_items WHERE content_type=? AND title!=''`, contentType).Scan(&n)
	return n
}

func ListAllItems(db *sql.DB, contentType string, limit, offset int) ([]*MediaItem, error) {
	// LIB-09：全局列表同样按 content_hash 去重（同一文件多路径入库只显示一次）
	rows, err := db.Query(`SELECT `+itemCols+` FROM media_items WHERE content_type=? AND title!=''
		AND id IN (
			SELECT MIN(id) FROM media_items WHERE content_type=? AND title!='' AND content_hash!='' GROUP BY content_hash
			UNION ALL
			SELECT id FROM media_items WHERE content_type=? AND title!='' AND content_hash=''
		)
		ORDER BY collection_id, position_in_container, track_num LIMIT ? OFFSET ?`, contentType, contentType, contentType, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*MediaItem
	for rows.Next() {
		m, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func scanCollection(scan interface{ Scan(...any) error }) (*Collection, error) {
	var c Collection
	var artists, genres, authors, narrators string
	var comp int
	if err := scan.Scan(&c.ID, &c.LibraryID, &c.ContentType, &c.Title, &c.AlbumArtist, &artists, &c.Year, &genres,
		&c.DurationSec, &c.NumItems, &c.AddedAt, &c.ArtworkItemID, &comp,
		&authors, &narrators, &c.Series, &c.SeriesPosition, &c.AsinIsbn, &c.Publisher, &c.PubYear,
		&c.Language, &c.ContentRating, &c.Synopsis, &c.ChapterSource, &c.DurationTotal); err != nil {
		return nil, err
	}
	c.Artists = fromJSON(artists)
	c.Genres = fromJSON(genres)
	c.Authors = fromJSON(authors)
	c.Narrators = fromJSON(narrators)
	c.Compilation = comp != 0
	return &c, nil
}

func GetCollection(db *sql.DB, id int64) (*Collection, error) {
	row := db.QueryRow(`SELECT `+collectionCols+` FROM collections WHERE id=?`, id)
	c, err := scanCollection(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return c, err
}

// CollectionQuery 浏览/筛选参数（BRS-01..03）。
type CollectionQuery struct {
	UserID      int64 // 用户维度排序（播放次数/上次收听/完成度）
	LibraryID   int64
	AllowedLibs []int64 // USR-01：非管理员仅授权库；nil=不限
	ContentType string  // 空=全部
	Artist      string
	Genre       string
	Series      string
	YearFrom    int
	YearTo      int
	MinYear     int // 兼容
	Favorite    bool
	FavoriteIDs []int64 // 预取的红心集合（避免子查询）
	Incomplete  bool
	MaxRating   string // ABD-15：内容分级上限（空=不限）
	SortBy      string // title|year|addedAt|duration（BRS-02）
	Order       string // asc|desc
	Limit       int
	Offset      int
}

// CollectionGroup 书/专辑的聚合分组（ABD-10：系列/作者/朗读者视图）。
type CollectionGroup struct {
	Name      string  `json:"name"`
	Count     int     `json:"count"`
	ArtworkID int64   `json:"artworkId,omitempty"`
	Position  float64 `json:"position,omitempty"` // 系列首本序号
}

// GroupCollections 按 series/authors/narrators 聚合有声书（JSON 数组字段在 Go 侧展开）。
func GroupCollections(db *sql.DB, contentType, groupBy string, allowedLibs []int64) ([]CollectionGroup, error) {
	q := CollectionQuery{ContentType: contentType, Limit: 5000}
	if contentType == "" {
		q.ContentType = "audiobook"
	}
	if allowedLibs != nil {
		q.AllowedLibs = allowedLibs
	}
	all, _, err := ListCollections(db, q)
	if err != nil {
		return nil, err
	}
	groups := map[string]*CollectionGroup{}
	add := (func(name string, c *Collection) {
		name = strings.TrimSpace(name)
		if name == "" {
			return
		}
		g, ok := groups[name]
		if !ok {
			g = &CollectionGroup{Name: name, Position: c.SeriesPosition}
			groups[name] = g
		}
		g.Count++
		if g.ArtworkID == 0 && c.ArtworkItemID != 0 {
			g.ArtworkID = c.ArtworkItemID
		}
		if c.SeriesPosition > 0 && (g.Position == 0 || c.SeriesPosition < g.Position) {
			g.Position = c.SeriesPosition
		}
	})
	for _, c := range all {
		switch groupBy {
		case "series":
			if c.Series != "" {
				add(c.Series, c)
			}
		case "author":
			for _, a := range c.Authors {
				add(a, c)
			}
		case "narrator":
			for _, n := range c.Narrators {
				add(n, c)
			}
		case "artist": // 音乐：按专辑艺术家聚合，缺失时回退到 artists[0]
			name := c.AlbumArtist
			if name == "" && len(c.Artists) > 0 {
				name = c.Artists[0]
			}
			if name != "" {
				add(name, c)
			}
		case "albumArtist": // 同 artist，保留别名便于前端语义区分
			name := c.AlbumArtist
			if name == "" && len(c.Artists) > 0 {
				name = c.Artists[0]
			}
			if name != "" {
				add(name, c)
			}
		}
	}
	out := make([]CollectionGroup, 0, len(groups))
	for _, g := range groups {
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

func ListCollections(db *sql.DB, q CollectionQuery) ([]*Collection, int, error) {
	where := []string{"1=1"}
	args := []any{}
	add := func(cond string, v ...any) { where = append(where, cond); args = append(args, v...) }

	if q.ContentType != "" {
		add("content_type=?", q.ContentType)
	}
	if q.LibraryID != 0 {
		add("library_id=?", q.LibraryID)
	}
	if q.AllowedLibs != nil {
		if len(q.AllowedLibs) == 0 {
			return nil, 0, nil // 无任何授权库
		}
		add(inClause("library_id", len(q.AllowedLibs)), anySlice(q.AllowedLibs)...)
	}
	if q.Favorite {
		if len(q.FavoriteIDs) == 0 {
			return nil, 0, nil
		}
		add(inClause("id", len(q.FavoriteIDs)), anySlice(q.FavoriteIDs)...)
	}
	if q.Artist != "" {
		add("(lower(album_artist) LIKE ? OR lower(authors) LIKE ? OR lower(narrators) LIKE ? OR lower(artists) LIKE ?)",
			"%"+lower(q.Artist)+"%", "%"+lower(q.Artist)+"%", "%"+lower(q.Artist)+"%", "%"+lower(q.Artist)+"%")
	}
	if q.Genre != "" {
		add("lower(genres) LIKE ?", "%"+lower(q.Genre)+"%")
	}
	if q.Series != "" {
		add("lower(series) LIKE ?", "%"+lower(q.Series)+"%")
	}
	if q.YearFrom > 0 {
		add("year>=?", q.YearFrom)
	}
	if q.YearTo > 0 {
		add("year<=?", q.YearTo)
	}
	if q.Incomplete {
		add(`EXISTS(SELECT 1 FROM media_items mi WHERE mi.collection_id=collections.id AND mi.incomplete_metadata=1)`)
	}
	if q.MaxRating != "" {
		// ABD-15：分级从低到高 G<PG<PG-13<R<NC-17；空分级视为 G。
		rank := map[string]int{"G": 0, "PG": 1, "PG-13": 2, "R": 3, "NC-17": 4}
		if maxRank, ok := rank[strings.ToUpper(q.MaxRating)]; ok {
			allow := make([]string, 0, len(rank))
			for k, v := range rank {
				if v <= maxRank {
					allow = append(allow, "'"+k+"'")
				}
			}
			allow = append(allow, "''") // 空分级（未标注）视为 G，允许
			add(`COALESCE(UPPER(content_rating),'') IN (` + strings.Join(allow, ",") + `)`)
		}
	}

	sortCol := "sort_title"
	switch q.SortBy {
	case "year":
		sortCol = "year"
	case "addedAt":
		sortCol = "added_at"
	case "duration":
		sortCol = "duration_sec"
	case "rating":
		// 评分不是 collections 列 → 用相关子查询排序（用户维度由调用方保证）
		sortCol = "(SELECT COALESCE(MAX(r.stars),0) FROM ratings r WHERE r.item_type='collection' AND r.item_id=collections.id)"
	case "playCount": // BRS-02：按真实播放次数（仅 music）
		sortCol = "(SELECT COUNT(*) FROM plays pe WHERE pe.collection_id=collections.id)"
	case "lastListened": // BRS-02：上次收听时间（书按进度、音乐按播放事件，取较新）
		sortCol = "(SELECT MAX(t) FROM (SELECT COALESCE(MAX(server_updated_at),0) t FROM listen_progress lp WHERE lp.collection_id=collections.id AND lp.user_id=" + strconv.FormatInt(q.UserID, 10) + " UNION ALL SELECT COALESCE(MAX(played_at),0) FROM plays pe WHERE pe.collection_id=collections.id))"
	case "remainingSecs": // BRS-02：剩余时长（书未听完部分，升序=先看快听完的）
		sortCol = "(SELECT CASE WHEN lp.completed=1 THEN 0 ELSE MAX(0, collections.duration_total - lp.position_sec) END FROM listen_progress lp WHERE lp.collection_id=collections.id AND lp.user_id=" + strconv.FormatInt(q.UserID, 10) + ")"
	case "completion": // BRS-02：完成度
		sortCol = "(SELECT CASE WHEN lp.completed=1 THEN 100 ELSE COALESCE(CAST(lp.position_sec*100/NULLIF(collections.duration_total,0) AS INTEGER),0) END FROM listen_progress lp WHERE lp.collection_id=collections.id AND lp.user_id=" + strconv.FormatInt(q.UserID, 10) + ")"
	case "seriesPosition": // BRS-02：系列序号
		sortCol = "series_position"
	}
	dir := "ASC"
	if lower(q.Order) == "desc" {
		dir = "DESC"
	}
	limit := clampInt(q.Limit, 1, 500)
	offset := maxInt(q.Offset, 0)

	clause := "WHERE " + joinAnd(where)
	var total int
	if err := db.QueryRow(`SELECT COUNT(*) FROM collections `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := db.Query(`SELECT `+collectionCols+` FROM collections `+clause+
		` ORDER BY `+sortCol+` `+dir+` LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []*Collection
	for rows.Next() {
		c, err := scanCollection(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, c)
	}
	return out, total, rows.Err()
}

// ---------- MediaItem ----------

const itemCols = `id,collection_id,library_id,content_type,path,title,artist_display,album_artist,artists,
	track_num,disc_num,position_in_container,offset_sec,duration_sec,bitrate_kbps,format,codec,sample_rate,
	channels,bits_per_sample,year,genres,size_bytes,has_embedded_artwork,embedded_chapters,protected,incomplete_metadata,
	replaygain_track_gain,replaygain_track_peak,replaygain_album_gain,replaygain_album_peak,isrc`

func scanItem(scan interface{ Scan(...any) error }) (*MediaItem, error) {
	var m MediaItem
	var artists, genres string
	var art, emb, prot, inc int
	var rgTG, rgTP, rgAG, rgAP sql.NullFloat64
	if err := scan.Scan(&m.ID, &m.CollectionID, &m.LibraryID, &m.ContentType, &m.Path, &m.Title, &m.ArtistDisplay,
		&m.AlbumArtist, &artists, &m.TrackNumber, &m.DiscNumber, &m.PositionInContainer, &m.OffsetSec, &m.DurationSec,
		&m.BitrateKbps, &m.Format, &m.Codec, &m.SampleRate, &m.Channels, &m.BitsPerSample, &m.Year, &genres,
		&m.SizeBytes, &art, &emb, &prot, &inc, &rgTG, &rgTP, &rgAG, &rgAP, &m.ISRC); err != nil {
		return nil, err
	}
	m.Artists = fromJSON(artists)
	m.Genres = fromJSON(genres)
	m.HasArtwork = art != 0
	m.EmbeddedChapters = emb != 0
	m.Protected = prot != 0
	m.IncompleteMetadata = inc != 0
	m.ReplayGainTrackGain = nullFloat(rgTG)
	m.ReplayGainTrackPeak = nullFloat(rgTP)
	m.ReplayGainAlbumGain = nullFloat(rgAG)
	m.ReplayGainAlbumPeak = nullFloat(rgAP)
	return &m, nil
}

func GetItem(db *sql.DB, id int64) (*MediaItem, error) {
	row := db.QueryRow(`SELECT `+itemCols+` FROM media_items WHERE id=?`, id)
	m, err := scanItem(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return m, err
}

// ListItems 列出合集曲目。LIB-09：按 content_hash 去重——同一音频文件即使以多路径入库
// （如根目录与子目录各一份），在曲目列表里也只展示一次，避免用户看到重复曲目。
func ListItems(db *sql.DB, collectionID int64) ([]*MediaItem, error) {
	rows, err := db.Query(`SELECT `+itemCols+` FROM media_items WHERE collection_id=?
		ORDER BY position_in_container, disc_num, track_num, id`, collectionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []*MediaItem
	for rows.Next() {
		m, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		all = append(all, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// 批量取 content_hash，按 hash 去重（保留排序最靠前的那条）
	if len(all) == 0 {
		return all, nil
	}
	hashes, herr := itemHashes(db, all)
	if herr != nil {
		return all, nil // 去重失败则退回原列表，不影响可用性
	}
	seen := map[string]bool{}
	out := make([]*MediaItem, 0, len(all))
	for _, m := range all {
		h := hashes[m.ID]
		if h != "" {
			if seen[h] {
				continue
			}
			seen[h] = true
		}
		out = append(out, m)
	}
	return out, nil
}

// itemHashes 批量查询 item id → content_hash。
func itemHashes(db *sql.DB, items []*MediaItem) (map[int64]string, error) {
	ids := make([]any, 0, len(items))
	for _, m := range items {
		ids = append(ids, m.ID)
	}
	q := `SELECT id,content_hash FROM media_items WHERE id IN (` + placeholders(len(ids)) + `)`
	rows, err := db.Query(q, ids...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var h string
		if rows.Scan(&id, &h) == nil {
			out[id] = h
		}
	}
	return out, rows.Err()
}

func placeholders(n int) string {
	if n <= 0 {
		return "NULL"
	}
	b := make([]byte, 0, n*2-1)
	for i := 0; i < n; i++ {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, '?')
	}
	return string(b)
}

// ---------- 章节（ABD-02/03/16） ----------

func ListChapters(db *sql.DB, collectionID int64) ([]Chapter, error) {
	rows, err := db.Query(`SELECT idx,title,start_sec,end_sec,media_item_id,file_offset_sec,source
		FROM chapters WHERE collection_id=? ORDER BY start_sec`, collectionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Chapter
	for rows.Next() {
		var c Chapter
		if err := rows.Scan(&c.Idx, &c.Title, &c.StartSec, &c.EndSec, &c.MediaItemID, &c.FileOffsetSec, &c.Source); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ResolvePosition 全局秒 → 章节（ABD-16：跨文件定位 p95 < 300 ms，走 idx_chapter_coll）。
func ResolvePosition(db *sql.DB, collectionID int64, positionSec float64) (*Chapter, error) {
	var c Chapter
	err := db.QueryRow(`SELECT idx,title,start_sec,end_sec,media_item_id,file_offset_sec,source
		FROM chapters WHERE collection_id=? AND start_sec<=? ORDER BY start_sec DESC LIMIT 1`,
		collectionID, positionSec).
		Scan(&c.Idx, &c.Title, &c.StartSec, &c.EndSec, &c.MediaItemID, &c.FileOffsetSec, &c.Source)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &c, err
}

// ---------- 进度（ABD-04，服务端权威） ----------

// SaveProgress 幂等 upsert；服务端时间为权威（§12 时钟漂移）。
// 防回退保护：同一 user+collection，新位置若比旧位置倒退 > 60 秒且未显式 reset，忽略。
// Execer 抽象 *sql.DB 与 *sql.Tx，便于批量事务复用同一写路径。
type Execer interface {
	Exec(query string, args ...any) (sql.Result, error)
	QueryRow(query string, args ...any) *sql.Row
}

func SaveProgress(db Execer, p *Progress, reset bool) (bool, error) {
	now := time.Now().Unix()
	var old float64
	_ = db.QueryRow(`SELECT position_sec FROM listen_progress WHERE user_id=? AND collection_id=?`,
		p.UserID, p.CollectionID).Scan(&old)
	if !reset && old > 0 && p.PositionSec < old-60 {
		return false, nil // 误触保护：显著回退需要客户端确认后带 reset=true
	}
	_, err := db.Exec(`INSERT INTO listen_progress(user_id,collection_id,media_item_id,content_type,position_sec,chapter_index,completed,device,updated_at,server_updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(user_id,collection_id) DO UPDATE SET
			media_item_id=excluded.media_item_id,content_type=excluded.content_type,
			position_sec=excluded.position_sec,chapter_index=excluded.chapter_index,
			completed=excluded.completed,device=excluded.device,
			updated_at=excluded.updated_at,server_updated_at=excluded.server_updated_at,
			completed_at=CASE WHEN excluded.completed=1 AND listen_progress.completed=0 THEN excluded.server_updated_at ELSE listen_progress.completed_at END`,
		p.UserID, p.CollectionID, p.MediaItemID, p.ContentType, p.PositionSec, p.ChapterIndex, b2i(p.Completed), p.Device, clientTS(p.UpdatedAt, now), now)
	return true, err
}

func GetProgress(db *sql.DB, userID, collectionID int64) (*Progress, error) {
	var p Progress
	var completed int
	err := db.QueryRow(`SELECT user_id,collection_id,media_item_id,content_type,position_sec,chapter_index,completed,device,updated_at
		FROM listen_progress WHERE user_id=? AND collection_id=?`, userID, collectionID).
		Scan(&p.UserID, &p.CollectionID, &p.MediaItemID, &p.ContentType, &p.PositionSec, &p.ChapterIndex, &completed, &p.Device, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	p.Completed = completed != 0
	return &p, err
}

// ListRecent 首页「继续收听」货架：音乐与书混排，按上次收听时间（BRS-09）。
func ListRecent(db *sql.DB, userID int64, limit int) ([]*Progress, error) {
	rows, err := db.Query(`SELECT user_id,collection_id,media_item_id,content_type,position_sec,chapter_index,completed,device,updated_at
		FROM listen_progress WHERE user_id=? ORDER BY server_updated_at DESC LIMIT ?`, userID, clampInt(limit, 1, 100))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Progress
	for rows.Next() {
		var p Progress
		var completed int
		if err := rows.Scan(&p.UserID, &p.CollectionID, &p.MediaItemID, &p.ContentType, &p.PositionSec, &p.ChapterIndex, &completed, &p.Device, &p.UpdatedAt); err != nil {
			return nil, err
		}
		p.Completed = completed != 0
		out = append(out, &p)
	}
	return out, rows.Err()
}

// ResetProgress 账号级"重置全部听书进度"（ABD-15）。
func ResetProgress(db *sql.DB, userID int64) error {
	_, err := db.Exec(`DELETE FROM listen_progress WHERE user_id=?`, userID)
	return err
}

// ---------- 书签（ABD-09） ----------

func CreateBookmark(db *sql.DB, bm *Bookmark) (int64, error) {
	now := time.Now().Unix()
	res, err := db.Exec(`INSERT INTO bookmarks(user_id,collection_id,media_item_id,position_sec,chapter_index,comment,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?)`,
		bm.User, bm.CollectionID, bm.MediaItemID, bm.PositionSec, bm.ChapterIndex, bm.Comment, now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ListBookmarks 返回用户书签；collectionID=0 表示全部（Subsonic getBookmarks 语义）。
func ListBookmarks(db *sql.DB, userID, collectionID int64) ([]Bookmark, error) {
	where := "user_id=?"
	args := []any{userID}
	if collectionID != 0 {
		where += " AND collection_id=?"
		args = append(args, collectionID)
	}
	rows, err := db.Query(`SELECT id,collection_id,media_item_id,position_sec,chapter_index,comment,created_at
		FROM bookmarks WHERE `+where+` ORDER BY position_sec`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Bookmark
	for rows.Next() {
		var b Bookmark
		if err := rows.Scan(&b.ID, &b.CollectionID, &b.MediaItemID, &b.PositionSec, &b.ChapterIndex, &b.Comment, &b.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func DeleteBookmark(db *sql.DB, userID, id int64) error {
	_, err := db.Exec(`DELETE FROM bookmarks WHERE id=? AND user_id=?`, id, userID)
	return err
}

// ---------- 收藏（BRS-12 红心） ----------

func SetFavorite(db *sql.DB, userID int64, itemType string, itemID int64, fav bool) error {
	if fav {
		_, err := db.Exec(`INSERT OR IGNORE INTO favorites(user_id,item_type,item_id,created_at) VALUES(?,?,?,?)`,
			userID, itemType, itemID, time.Now().Unix())
		return err
	}
	_, err := db.Exec(`DELETE FROM favorites WHERE user_id=? AND item_type=? AND item_id=?`, userID, itemType, itemID)
	return err
}

func IsFavorite(db *sql.DB, userID int64, itemType string, itemID int64) bool {
	var n int
	_ = db.QueryRow(`SELECT 1 FROM favorites WHERE user_id=? AND item_type=? AND item_id=?`, userID, itemType, itemID).Scan(&n)
	return n == 1
}

// ListFavoriteItems 收藏的歌曲（含曲目详情），供"我的收藏"页展示。
func ListFavoriteItems(db *sql.DB, userID int64, limit int) ([]*MediaItem, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := db.Query(`SELECT `+itemCols+` FROM media_items mi
		JOIN favorites f ON f.item_type='media_item' AND f.item_id=mi.id AND f.user_id=?
		ORDER BY f.created_at DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*MediaItem
	for rows.Next() {
		m, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func ListFavorites(db *sql.DB, userID int64, itemType string) ([]int64, error) {
	rows, err := db.Query(`SELECT item_id FROM favorites WHERE user_id=? AND item_type=?`, userID, itemType)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ---------- 统计口径（BRS-14 / ABD-17） ----------

// RecordPlay 播放计数：仅音乐计次（书走进度事件）。
func RecordPlay(db *sql.DB, userID, mediaItemID, collectionID int64) error {
	_, err := db.Exec(`INSERT INTO plays(user_id,media_item_id,collection_id,played_at) VALUES(?,?,?,?)`,
		userID, mediaItemID, collectionID, time.Now().Unix())
	return err
}

func StatsSummary(db *sql.DB) (map[string]int64, error) {
	out := map[string]int64{}
	type q struct {
		key  string
		stmt string
	}
	for _, it := range []q{
		{"tracks", `SELECT COUNT(*) FROM media_items WHERE content_type='music'`},
		{"albums", `SELECT COUNT(*) FROM collections WHERE content_type='music'`},
		{"books", `SELECT COUNT(*) FROM collections WHERE content_type='audiobook'`},
		{"chapters", `SELECT COUNT(*) FROM chapters`},
		{"users", `SELECT COUNT(*) FROM users`},
	} {
		var n int64
		if err := db.QueryRow(it.stmt).Scan(&n); err != nil {
			return nil, err
		}
		out[it.key] = n
	}
	return out, nil
}

// ---------- 小工具 ----------

// inClause 生成 col IN (?,?,...) 占位符（值由调用方按序传入 add）。
func inClause(col string, n int) string {
	ph := make([]string, n)
	for i := range ph {
		ph[i] = "?"
	}
	return col + " IN (" + strings.Join(ph, ",") + ")"
}

func anySlice(ids []int64) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}

func fromJSON(s string) []string {
	var out []string
	if s != "" {
		_ = json.Unmarshal([]byte(s), &out)
	}
	return out
}

func nullFloat(n sql.NullFloat64) *float64 {
	if !n.Valid {
		return nil
	}
	v := n.Float64
	return &v
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func lower(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func clientTS(v, fallback int64) int64 {
	if v > 0 {
		return v
	}
	return fallback
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func joinAnd(conds []string) string {
	out := ""
	for i, c := range conds {
		if i > 0 {
			out += " AND "
		}
		out += c
	}
	return out
}

func lastPathElem(p string) string {
	p = strings.TrimRight(p, "/")
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

// SearchCollectionsLike 按标题/艺术家模糊搜索集合（Subsonic search3 / REST search 共用）。
func SearchCollectionsLike(db *sql.DB, likeLower string, limit int) ([]*Collection, error) {
	rows, err := db.Query(`SELECT `+collectionCols+` FROM collections
		WHERE lower(sort_title) LIKE ? OR lower(album_artist) LIKE ? OR lower(authors) LIKE ? OR lower(narrators) LIKE ?
		ORDER BY content_type, sort_title LIMIT ?`,
		likeLower, likeLower, likeLower, likeLower, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Collection
	for rows.Next() {
		c, err := scanCollection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SearchItemsLike 按标题/艺术家模糊搜索条目。
func SearchItemsLike(db *sql.DB, likeLower string, limit int) ([]*MediaItem, error) {
	rows, err := db.Query(`SELECT `+itemCols+` FROM media_items
		WHERE lower(sort_title) LIKE ? OR lower(artist_display) LIKE ?
		ORDER BY content_type, sort_title LIMIT ?`, likeLower, likeLower, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*MediaItem
	for rows.Next() {
		m, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SearchItemsPage 按关键字分页查询曲目。
// contentType 非空时只返回该类型（如 music，避免有声书混入歌曲列表）；
// offset 用于 Subsonic 的 songOffset 分页（音流按页拉取，忽略 offset 会造成曲目重复）。
func SearchItemsPage(db *sql.DB, likeLower, contentType string, limit, offset int) ([]*MediaItem, error) {
	if limit <= 0 {
		limit = 50
	}
	q := `SELECT ` + itemCols + ` FROM media_items
		WHERE (lower(sort_title) LIKE ? OR lower(artist_display) LIKE ?)`
	args := []any{likeLower, likeLower}
	if contentType != "" {
		q += ` AND content_type = ?`
		args = append(args, contentType)
	}
	q += ` ORDER BY content_type, sort_title, id LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*MediaItem
	for rows.Next() {
		m, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
