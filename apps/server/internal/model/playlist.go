package model

// 歌单与智能歌单（PLS-01/02、BRS-07）。
// 普通歌单：playlist_tracks 有序表；智能歌单：rules JSON 查询时动态求值。

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type Playlist struct {
	ID             int64   `json:"id"`
	UserID         int64   `json:"userId"`
	Name           string  `json:"name"`
	IsSmart        bool    `json:"isSmart"`
	Rules          string  `json:"rules,omitempty"` // SmartRules JSON
	IsPublic       bool    `json:"isPublic"`
	NumTracks      int     `json:"numTracks"`
	DurationSec    float64 `json:"durationSec"`
	CreatedAt      int64   `json:"createdAt"`
	UpdatedAt      int64   `json:"updatedAt"`
	CoverArtworkID int64   `json:"coverArtworkId,omitempty"` // PLS-01：封面（0=自动取首曲）
}

// SmartRules 嵌套 AND/OR 规则组（BRS-07）。
type SmartRules struct {
	Op       string      `json:"op"` // all | any
	MatchAll []SmartRule `json:"matchAll"`
	MatchAny []SmartRule `json:"matchAny"`
}

// SmartRule 单条规则：field op value。
// field：genre|artist|albumArtist|year|format|bitrate|favorite|played|playCount|lastPlayed|addedInDays|contentType|title|rating
// op：is|isNot|contains|gt|lt|before|after|true|false
type SmartRule struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value string `json:"value"`
}

var smartFields = map[string]bool{
	"genre": true, "artist": true, "albumArtist": true, "title": true, "year": true,
	"format": true, "bitrate": true, "favorite": true, "played": true, "playCount": true,
	"addedInDays": true, "contentType": true, "rating": true, "codec": true, "sampleRate": true,
}

func (r SmartRules) validate() error {
	all := append(append([]SmartRule{}, r.MatchAll...), r.MatchAny...)
	if len(all) == 0 {
		return errors.New("智能歌单至少需要一条规则")
	}
	for _, one := range all {
		if !smartFields[one.Field] {
			return fmt.Errorf("不支持的规则字段：%s", one.Field)
		}
	}
	return nil
}

// ListPlaylists 用户歌单列表（含曲目数）。
func ListPlaylists(db *sql.DB, userID int64) ([]Playlist, error) {
	rows, err := db.Query(`SELECT p.id,p.user_id,p.name,p.rules,p.is_public,p.created_at,p.updated_at,
		(SELECT COUNT(*) FROM playlist_tracks t WHERE t.playlist_id=p.id),
		(SELECT COALESCE(SUM(m.duration_sec),0) FROM playlist_tracks t JOIN media_items m ON m.id=t.media_item_id WHERE t.playlist_id=p.id),
		COALESCE(NULLIF(p.cover_artwork_id,0), (
			SELECT m.collection_id FROM playlist_tracks t JOIN media_items m ON m.id=t.media_item_id
			WHERE t.playlist_id=p.id AND m.collection_id!=0 ORDER BY t.position LIMIT 1
		), 0)
		FROM playlists p WHERE p.user_id=? ORDER BY p.name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Playlist
	for rows.Next() {
		var p Playlist
		var rules string
		if err := rows.Scan(&p.ID, &p.UserID, &p.Name, &rules, &p.IsPublic, &p.CreatedAt, &p.UpdatedAt, &p.NumTracks, &p.DurationSec, &p.CoverArtworkID); err != nil {
			return nil, err
		}
		p.Rules = rules
		p.IsSmart = rules != ""
		out = append(out, p)
	}
	return out, rows.Err()
}

func CreatePlaylist(db *sql.DB, userID int64, name, rules string) (int64, error) {
	if rules != "" {
		var sr SmartRules
		if err := json.Unmarshal([]byte(rules), &sr); err != nil {
			return 0, fmt.Errorf("规则 JSON 无效: %w", err)
		}
		if err := sr.validate(); err != nil {
			return 0, err
		}
	}
	now := time.Now().Unix()
	res, err := db.Exec(`INSERT INTO playlists(user_id,name,rules,created_at,updated_at) VALUES(?,?,?,?,?)`,
		userID, name, rules, now, now)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return 0, fmt.Errorf("歌单 %s 已存在", name)
		}
		return 0, err
	}
	return res.LastInsertId()
}

func RenamePlaylist(db *sql.DB, userID, id int64, name string) error {
	_, err := db.Exec(`UPDATE playlists SET name=?,updated_at=? WHERE id=? AND user_id=?`, name, time.Now().Unix(), id, userID)
	return err
}

func DeletePlaylist(db *sql.DB, userID, id int64) error {
	_, err := db.Exec(`DELETE FROM playlists WHERE id=? AND user_id=?`, id, userID)
	return err
}

// AddTracks 追加曲目（保持已有顺序，新曲接尾部）。
func AddTracks(db *sql.DB, playlistID int64, mediaItemIDs []int64) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var maxPos int
	_ = tx.QueryRow(`SELECT COALESCE(MAX(position),-1) FROM playlist_tracks WHERE playlist_id=?`, playlistID).Scan(&maxPos)
	now := time.Now().Unix()
	for _, mid := range mediaItemIDs {
		maxPos++
		if _, err := tx.Exec(`INSERT OR IGNORE INTO playlist_tracks(playlist_id,media_item_id,position,added_at) VALUES(?,?,?,?)`,
			playlistID, mid, maxPos, now); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE playlists SET updated_at=? WHERE id=?`, now, playlistID); err != nil {
		return err
	}
	return tx.Commit()
}

func RemoveTrack(db *sql.DB, playlistID, mediaItemID int64) error {
	_, err := db.Exec(`DELETE FROM playlist_tracks WHERE playlist_id=? AND media_item_id=?`, playlistID, mediaItemID)
	return err
}

// ReorderTracks 重排（拖拽排序，PLS-01）。
func ReorderTracks(db *sql.DB, playlistID int64, orderedItemIDs []int64) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, mid := range orderedItemIDs {
		if _, err := tx.Exec(`UPDATE playlist_tracks SET position=? WHERE playlist_id=? AND media_item_id=?`, i, playlistID, mid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GetPlaylistItems 普通歌单曲目 / 智能歌单动态求值（BRS-07）。
func GetPlaylistItems(db *sql.DB, p *Playlist, userID int64) ([]*MediaItem, error) {
	if p.IsSmart {
		return EvaluateSmart(db, p.Rules, userID, 2000)
	}
	rows, err := db.Query(`SELECT `+itemCols+` FROM media_items WHERE id IN (
		SELECT media_item_id FROM playlist_tracks WHERE playlist_id=?)
		ORDER BY (SELECT t.position FROM playlist_tracks t WHERE t.playlist_id=? AND t.media_item_id=media_items.id)`, p.ID, p.ID)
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

// EvaluateSmart 规则 → SQL。默认排除有声书（BRS-07：智能歌单默认规则集排除有声书）。
func EvaluateSmart(db *sql.DB, rulesJSON string, userID int64, limit int) ([]*MediaItem, error) {
	var sr SmartRules
	if err := json.Unmarshal([]byte(rulesJSON), &sr); err != nil {
		return nil, err
	}
	where, args, err := sr.where(userID)
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT `+itemCols+` FROM media_items mi WHERE `+where+
		` ORDER BY RANDOM() LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*MediaItem
	for rows.Next() {
		m, err := scanItem(rows)
		if err != nil {
			continue
		}
		out = append(out, m)
	}
	return out, nil
}

func (r SmartRules) where(userID int64) (string, []any, error) {
	var parts []string
	var args []any
	// 内容类型默认音乐（ABD-11）
	parts = append(parts, `mi.content_type != 'audiobook'`)
	add := func(group []SmartRule, joiner string) {
		var gs []string
		for _, one := range group {
			clause, cargs := ruleSQL(one, userID)
			if clause == "" {
				continue
			}
			gs = append(gs, clause)
			args = append(args, cargs...)
		}
		if len(gs) > 0 {
			parts = append(parts, "("+strings.Join(gs, joiner)+")")
		}
	}
	add(r.MatchAll, " AND ")
	add(r.MatchAny, " OR ")
	if len(parts) == 1 { // 只有默认排除
		return "", nil, errors.New("规则为空")
	}
	return strings.Join(parts, " AND "), args, nil
}

func ruleSQL(one SmartRule, userID int64) (string, []any) {
	v := strings.TrimSpace(one.Value)
	switch one.Field {
	case "genre":
		return `mi.genres LIKE ?`, []any{"%" + strings.ToLower(v) + "%"}
	case "artist":
		return `(mi.artist_display LIKE ? OR EXISTS(SELECT 1 FROM collections c WHERE c.id=mi.collection_id AND (c.artists LIKE ? OR c.album_artist LIKE ?)))`,
			[]any{"%" + v + "%", "%" + v + "%", "%" + v + "%"}
	case "albumArtist":
		return `EXISTS(SELECT 1 FROM collections c WHERE c.id=mi.collection_id AND c.album_artist LIKE ?)`, []any{"%" + v + "%"}
	case "title":
		return `mi.sort_title LIKE ?`, []any{"%" + strings.ToLower(v) + "%"}
	case "year":
		switch one.Op {
		case "gt", "after":
			return `mi.year > ?`, []any{atoiDefault(v, 0)}
		case "lt", "before":
			return `mi.year < ?`, []any{atoiDefault(v, 0)}
		}
		return `mi.year = ?`, []any{atoiDefault(v, 0)}
	case "format":
		return `mi.format LIKE ?`, []any{strings.ToLower(v)}
	case "codec":
		return `mi.codec LIKE ?`, []any{strings.ToLower(v)}
	case "bitrate":
		return `mi.bitrate_kbps >= ?`, []any{atoiDefault(v, 0)}
	case "sampleRate":
		return `mi.sample_rate >= ?`, []any{atoiDefault(v, 0)}
	case "contentType":
		return `mi.content_type = ?`, []any{v}
	case "favorite":
		if v == "false" || one.Op == "isNot" {
			return `NOT EXISTS(SELECT 1 FROM favorites f WHERE f.user_id=? AND f.item_type='media_item' AND f.item_id=mi.id)`, []any{userID}
		}
		return `EXISTS(SELECT 1 FROM favorites f WHERE f.user_id=? AND f.item_type='media_item' AND f.item_id=mi.id)`, []any{userID}
	case "played":
		if v == "false" || one.Op == "isNot" {
			return `NOT EXISTS(SELECT 1 FROM plays pl WHERE pl.user_id=? AND pl.media_item_id=mi.id)`, []any{userID}
		}
		return `EXISTS(SELECT 1 FROM plays pl WHERE pl.user_id=? AND pl.media_item_id=mi.id)`, []any{userID}
	case "playCount":
		op := ">="
		switch one.Op {
		case "lt":
			op = "<="
		case "is":
			op = "="
		}
		return `(SELECT COUNT(*) FROM plays pl WHERE pl.user_id=? AND pl.media_item_id=mi.id) ` + op + ` ?`,
			[]any{userID, atoiDefault(v, 0)}
	case "addedInDays":
		cut := time.Now().AddDate(0, 0, -atoiDefault(v, 30)).Format(time.RFC3339)
		return `mi.added_at >= ?`, []any{cut}
	case "rating":
		return `1=1`, nil // M0 未实现评分，规则降级为无过滤
	}
	return "", nil
}

func atoiDefault(s string, def int) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return def
	}
	return n
}

// M3U 导出/导入（PLS-01）
func ExportM3U(db *sql.DB, p *Playlist) (string, error) {
	items, err := GetPlaylistItems(db, p, p.UserID)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	for _, m := range items {
		fmt.Fprintf(&b, "#EXTINF:%d,%s - %s\n%s\n", int(m.DurationSec), m.ArtistDisplay, m.Title, m.Path)
	}
	return b.String(), nil
}
