package model

// 收听统计（BRS-13 播放历史/统计面板、ABD-17 完读率与听书时长）。
// 隐私边界（USR-08）：所有查询都按 user_id 隔离；管理员仅能看聚合，不能看逐条明细。

import (
	"database/sql"
	"encoding/json"
	"math"
	"time"
)

// UserStats 个人统计。
type UserStats struct {
	MusicPlays      int64        `json:"musicPlays"`       // 音乐播放次数
	MusicSeconds    float64      `json:"musicSeconds"`     // 音乐累计时长（按播放次数 × 曲目时长估算）
	BooksStarted    int          `json:"booksStarted"`     // 在听的书
	BooksFinished   int          `json:"booksFinished"`    // 听完的书
	BooksTotal      int          `json:"booksTotal"`       // 可听书总数
	ListenedSeconds float64      `json:"listenedSeconds"`  // 听书累计秒（进度总和）
	RemainingSecs   float64      `json:"remainingSeconds"` // 未听完剩余
	CompletionRate  float64      `json:"completionRate"`   // 完读率 %
	TopAuthors      []Facet      `json:"topAuthors"`
	TopSeries       []Facet      `json:"topSeries"`
	Daily           []DailyPoint `json:"daily"` // 最近 30 天听书时长
	ThisYear        YearReport   `json:"thisYear"`
	// BRS-15：我的进度
	InProgress      []InProgressBook `json:"inProgress"`      // 在听的书（含剩余与完成度）
	DailyAvgSeconds float64          `json:"dailyAvgSeconds"` // 近 7 天日均听书秒数
	EtaDays         int              `json:"etaDays"`         // 按日均估算听完剩余所需天数
	// 音乐板块统计（首页/统计页音乐区）
	TopArtists []Facet         `json:"topArtists"` // 常听歌手（按播放次数）
	TopAlbums  []Facet         `json:"topAlbums"`  // 常听专辑
	TopTracks  []Facet         `json:"topTracks"`  // 常听曲目
	MusicDaily []DailyPoint    `json:"musicDaily"` // 最近 N 天音乐时长
	MusicYear  MusicYearReport `json:"musicYear"`  // 年度音乐回顾
}

// MusicYearReport 年度音乐回顾（对标 Wrapped Lite）。
type MusicYearReport struct {
	Year       int     `json:"year"`
	Plays      int     `json:"plays"`   // 今年播放次数
	Artists    int     `json:"artists"` // 不同歌手数
	Albums     int     `json:"albums"`  // 不同专辑数
	Tracks     int     `json:"tracks"`  // 不同曲目数
	TotalHours float64 `json:"totalHours"`
}

// InProgressBook 进行中的书（BRS-15 我的进度视图）。
type InProgressBook struct {
	ID            int64    `json:"id"`
	Title         string   `json:"title"`
	Authors       []string `json:"authors,omitempty"`
	Narrators     []string `json:"narrators,omitempty"`
	Series        string   `json:"series,omitempty"`
	ArtworkItemID int64    `json:"artworkItemId,omitempty"`
	DurationTotal float64  `json:"durationTotal"`
	PositionSec   float64  `json:"positionSec"`
	RemainingSec  float64  `json:"remainingSec"`
	Percent       float64  `json:"percent"`
	UpdatedAt     int64    `json:"updatedAt"`
}

type Facet struct {
	Name  string  `json:"name"`
	Count int     `json:"count"`
	Secs  float64 `json:"seconds"`
}

type DailyPoint struct {
	Day  string  `json:"day"` // YYYY-MM-DD
	Secs float64 `json:"seconds"`
}

// YearReport 年度听书报告（P2 卡片）。
type YearReport struct {
	Year       int     `json:"year"`
	BooksDone  int     `json:"booksFinished"`
	TotalHours float64 `json:"totalHours"`
}

// StatsFor 计算某用户统计。days 控制 daily 窗口（默认 30）。
func StatsFor(db *sql.DB, userID int64, days int) (*UserStats, error) {
	if days <= 0 {
		days = 30
	}
	st := &UserStats{}

	// 音乐播放次数
	_ = db.QueryRow(`SELECT COUNT(*) FROM plays WHERE user_id=?`, userID).Scan(&st.MusicPlays)
	// 音乐时长估算：每次播放按曲目时长（封顶 5 分钟，避免误计）
	_ = db.QueryRow(`SELECT COALESCE(SUM(MIN(mi.duration_sec, 300)),0) FROM plays p
		JOIN media_items mi ON mi.id=p.media_item_id WHERE p.user_id=?`, userID).Scan(&st.MusicSeconds)

	// 听书
	_ = db.QueryRow(`SELECT COUNT(*) FROM collections WHERE content_type='audiobook'`).Scan(&st.BooksTotal)
	_ = db.QueryRow(`SELECT COUNT(*) FROM listen_progress WHERE user_id=? AND content_type='audiobook' AND completed=0`, userID).Scan(&st.BooksStarted)
	_ = db.QueryRow(`SELECT COUNT(*) FROM listen_progress WHERE user_id=? AND content_type='audiobook' AND completed=1`, userID).Scan(&st.BooksFinished)
	_ = db.QueryRow(`SELECT COALESCE(SUM(lp.position_sec),0) FROM listen_progress lp WHERE lp.user_id=? AND lp.content_type='audiobook'`, userID).Scan(&st.ListenedSeconds)
	// 剩余 = 未听完的书 总时长 - 已听
	_ = db.QueryRow(`SELECT COALESCE(SUM(c.duration_total - lp.position_sec),0)
		FROM listen_progress lp JOIN collections c ON c.id=lp.collection_id
		WHERE lp.user_id=? AND lp.content_type='audiobook' AND lp.completed=0 AND c.duration_total > 0`, userID).Scan(&st.RemainingSecs)

	if st.BooksStarted+st.BooksFinished > 0 {
		st.CompletionRate = float64(st.BooksFinished) / float64(st.BooksStarted+st.BooksFinished) * 100
	}

	// BRS-15：进行中的书（含剩余时长与完成度）
	if rows, err := db.Query(`SELECT c.id,c.title,c.authors,c.narrators,c.series,c.artwork_item_id,
			c.duration_total,lp.position_sec,COALESCE(lp.updated_at,0)
		FROM listen_progress lp JOIN collections c ON c.id=lp.collection_id
		WHERE lp.user_id=? AND lp.content_type='audiobook' AND lp.completed=0
		ORDER BY lp.updated_at DESC LIMIT 50`, userID); err == nil {
		for rows.Next() {
			var b InProgressBook
			var authors, narrators string
			if rows.Scan(&b.ID, &b.Title, &authors, &narrators, &b.Series, &b.ArtworkItemID,
				&b.DurationTotal, &b.PositionSec, &b.UpdatedAt) != nil {
				continue
			}
			b.Authors = decodeStrings(authors)
			b.Narrators = decodeStrings(narrators)
			b.RemainingSec = b.DurationTotal - b.PositionSec
			if b.RemainingSec < 0 {
				b.RemainingSec = 0
			}
			if b.DurationTotal > 0 {
				b.Percent = b.PositionSec / b.DurationTotal * 100
			}
			st.InProgress = append(st.InProgress, b)
		}
		rows.Close()
	}

	// 近 7 天日均听书时长 → 预计完成天数
	var weekSecs float64
	_ = db.QueryRow(`SELECT COALESCE(SUM(position_sec),0) FROM listen_progress
		WHERE user_id=? AND content_type='audiobook' AND updated_at >= ?`,
		userID, time.Now().AddDate(0, 0, -7).Unix()).Scan(&weekSecs)
	st.DailyAvgSeconds = weekSecs / 7
	if st.DailyAvgSeconds > 0 && st.RemainingSecs > 0 {
		st.EtaDays = int(math.Ceil(st.RemainingSecs / st.DailyAvgSeconds))
	}

	// Top 作者 / 系列（按已听时长）
	st.TopAuthors = facets(db, `SELECT a.value, COUNT(DISTINCT c.id), COALESCE(SUM(lp.position_sec),0)
		FROM listen_progress lp JOIN collections c ON c.id=lp.collection_id, json_each(c.authors) a
		WHERE lp.user_id=? AND lp.content_type='audiobook'
		GROUP BY a.value ORDER BY 3 DESC LIMIT 5`, userID)
	st.TopSeries = facets(db, `SELECT c.series, COUNT(DISTINCT c.id), COALESCE(SUM(lp.position_sec),0)
		FROM listen_progress lp JOIN collections c ON c.id=lp.collection_id
		WHERE lp.user_id=? AND lp.content_type='audiobook' AND c.series!=''
		GROUP BY c.series ORDER BY 3 DESC LIMIT 5`, userID)

	// 最近 N 天：按进度表的 server_updated_at 归日（近似"当天听书时长增量"）
	st.Daily = dailySeries(db, userID, days)

	// 年度报告
	year := time.Now().Year()
	st.ThisYear = YearReport{Year: year}
	_ = db.QueryRow(`SELECT COUNT(*) FROM listen_progress WHERE user_id=? AND content_type='audiobook' AND completed=1
		AND strftime('%Y', datetime(server_updated_at,'unixepoch'))=?`, userID, year).Scan(&st.ThisYear.BooksDone)
	_ = db.QueryRow(`SELECT COALESCE(SUM(lp.position_sec),0) FROM listen_progress lp
		WHERE lp.user_id=? AND lp.content_type='audiobook'
		AND strftime('%Y', datetime(lp.server_updated_at,'unixepoch'))=?`, userID, year).Scan(&st.ListenedSeconds)
	st.ThisYear.TotalHours = float64(int(st.ListenedSeconds/3600*10)) / 10

	// ===== 音乐板块统计（首页/统计页音乐区）=====
	st.TopArtists = facets(db, `SELECT mi.artist_display, COUNT(*), COALESCE(SUM(mi.duration_sec),0)
		FROM plays p JOIN media_items mi ON mi.id=p.media_item_id
		WHERE p.user_id=? AND mi.content_type='music' AND mi.artist_display!=''
		GROUP BY mi.artist_display ORDER BY 2 DESC LIMIT 8`, userID)
	st.TopAlbums = facets(db, `SELECT c.title, COUNT(*), COALESCE(SUM(mi.duration_sec),0)
		FROM plays p JOIN media_items mi ON mi.id=p.media_item_id JOIN collections c ON c.id=mi.collection_id
		WHERE p.user_id=? AND mi.content_type='music'
		GROUP BY c.id ORDER BY 2 DESC LIMIT 8`, userID)
	st.TopTracks = facets(db, `SELECT mi.title, COUNT(*), COALESCE(SUM(mi.duration_sec),0)
		FROM plays p JOIN media_items mi ON mi.id=p.media_item_id
		WHERE p.user_id=? AND mi.content_type='music'
		GROUP BY mi.id ORDER BY 2 DESC LIMIT 8`, userID)

	// 最近 N 天音乐时长（按 plays.played_at 归日）
	st.MusicDaily = musicDailySeries(db, userID, days)

	// 年度音乐回顾
	myr := MusicYearReport{Year: year}
	_ = db.QueryRow(`SELECT COUNT(*), COUNT(DISTINCT mi.artist_display), COUNT(DISTINCT mi.collection_id), COUNT(DISTINCT mi.id),
		COALESCE(SUM(mi.duration_sec),0)
		FROM plays p JOIN media_items mi ON mi.id=p.media_item_id
		WHERE p.user_id=? AND mi.content_type='music'
		AND strftime('%Y', datetime(p.played_at,'unixepoch'))=?`, userID, year).Scan(
		&myr.Plays, &myr.Artists, &myr.Albums, &myr.Tracks, &myr.TotalHours)
	myr.TotalHours = float64(int(myr.TotalHours/3600*10)) / 10
	st.MusicYear = myr

	return st, nil
}

// musicDailySeries 按天聚合音乐播放时长（plays.played_at）。
func musicDailySeries(db *sql.DB, userID int64, days int) []DailyPoint {
	out := []DailyPoint{}
	rows, err := db.Query(`SELECT strftime('%Y-%m-%d', datetime(p.played_at,'unixepoch')) day,
		COALESCE(SUM(mi.duration_sec),0) secs
		FROM plays p JOIN media_items mi ON mi.id=p.media_item_id
		WHERE p.user_id=? AND mi.content_type='music' AND p.played_at >= ?
		GROUP BY day ORDER BY day`, userID, time.Now().AddDate(0, 0, -days).Unix())
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var d DailyPoint
		if rows.Scan(&d.Day, &d.Secs) == nil {
			out = append(out, d)
		}
	}
	return out
}

func facets(db *sql.DB, q string, userID int64) []Facet {
	rows, err := db.Query(q, userID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Facet
	for rows.Next() {
		var f Facet
		if rows.Scan(&f.Name, &f.Count, &f.Secs) == nil {
			out = append(out, f)
		}
	}
	return out
}

func dailySeries(db *sql.DB, userID int64, days int) []DailyPoint {
	rows, err := db.Query(`SELECT date(datetime(server_updated_at,'unixepoch')) d, COUNT(*)
		FROM listen_progress WHERE user_id=? AND content_type='audiobook'
		AND server_updated_at >= strftime('%s','now',?) GROUP BY d ORDER BY d`,
		userID, "-"+itoa(days)+" days")
	if err != nil {
		return nil
	}
	defer rows.Close()
	byDay := map[string]float64{}
	for rows.Next() {
		var d string
		var n int
		if rows.Scan(&d, &n) == nil {
			byDay[d] = float64(n) * 60 // 每次进度更新≈1 分钟收听（保守估计）
		}
	}
	// 补零：连续 days 天
	var out []DailyPoint
	now := time.Now()
	for i := days - 1; i >= 0; i-- {
		d := now.AddDate(0, 0, -i).Format("2006-01-02")
		out = append(out, DailyPoint{Day: d, Secs: byDay[d]})
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}

// HistoryItem 播放历史条目（BRS-13 个人面板）。
type HistoryItem struct {
	MediaItemID  int64  `json:"mediaItemId"`
	Title        string `json:"title"`
	Artist       string `json:"artist"`
	CollectionID int64  `json:"collectionId"`
	ContentType  string `json:"contentType"`
	PlayedAt     int64  `json:"playedAt"`
	HasArtwork   bool   `json:"hasArtwork"` // 所属专辑是否有封面（前端据此决定是否请求图片）
}

// History 最近播放（仅本人）。
func History(db *sql.DB, userID int64, limit int) ([]HistoryItem, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := db.Query(`SELECT p.media_item_id, mi.title, mi.artist_display, p.collection_id, mi.content_type, p.played_at,
		COALESCE(c.artwork_item_id,0)!=0 OR COALESCE(c.artwork_path,'')!=''
		FROM plays p LEFT JOIN media_items mi ON mi.id=p.media_item_id
		LEFT JOIN collections c ON c.id=p.collection_id
		WHERE p.user_id=? ORDER BY p.played_at DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HistoryItem
	for rows.Next() {
		var h HistoryItem
		var title, artist sql.NullString
		var hasArt int
		if rows.Scan(&h.MediaItemID, &title, &artist, &h.CollectionID, &h.ContentType, &h.PlayedAt, &hasArt) == nil {
			h.HasArtwork = hasArt != 0
			h.Title = title.String
			h.Artist = artist.String
			out = append(out, h)
		}
	}
	return out, rows.Err()
}

// decodeStrings 解析 JSON 数组字段（authors/narrators 存为 JSON）。
func decodeStrings(raw string) []string {
	if raw == "" || raw == "null" {
		return nil
	}
	var out []string
	if json.Unmarshal([]byte(raw), &out) != nil {
		return nil
	}
	return out
}
