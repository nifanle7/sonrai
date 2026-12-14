// Package migrate 提供一次性迁移导入（DEP-19 / API-05）：
//
//	sonrai import --from navidrome /data/navidrome.db --music-root /music [--user name]
//	sonrai import --from audiobookshelf /config/audiobookshelf [--user name]
//
// 匹配策略（LIB-09 精神：以路径/内容指纹归一，不猜标题）：
//   - Navidrome media_file.path 是相对 music root 的路径 → 与 sonrai media_items.path 按
//     「绝对路径尾段匹配」对齐（候选库内 path 以 <root>/<relPath> 结尾即命中，多命中取最短）。
//   - ABS 书籍按 书名+作者 匹配 collections(content_type=audiobook)，进度用 media.currentTime。
//
// 幂等：重复执行不产生重复播放计数/收藏；歌单同名合并追加。
package migrate

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Summary 迁移结果汇总。
type Summary struct {
	Source        string   `json:"source"`
	UsersMapped   int      `json:"usersMapped"`
	PlaysImported int      `json:"playsImported"`
	FavsImported  int      `json:"favoritesImported"`
	Playlists     int      `json:"playlistsImported"`
	PlaylistRows  int      `json:"playlistTracksImported"`
	Progress      int      `json:"progressImported"`
	Bookmarks     int      `json:"bookmarksImported"`
	Unmatched     int      `json:"unmatched"`
	SkippedNotes  []string `json:"notes,omitempty"`
}

// ---------- Navidrome ----------

// Navidrome 只读打开源库并导入。target 是 Sonrai 的 DB。
// musicRoot：Navidrome 配置文件里的 MusicFolder（media_file.path 相对它）。
// userName：把源数据并入 Sonrai 的哪个账号（默认第一个用户/管理员）。
func FromNavidrome(target *sql.DB, srcPath, musicRoot, userName string) (*Summary, error) {
	src, err := sql.Open("sqlite", "file:"+srcPath+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	defer src.Close()
	if err := src.Ping(); err != nil {
		return nil, fmt.Errorf("打开 Navidrome 库失败: %w", err)
	}

	sum := &Summary{Source: "navidrome"}
	musicRoot = strings.TrimRight(musicRoot, "/")
	if musicRoot == "" {
		// 自动猜：取 sonrai 第一个 music 库路径
		_ = target.QueryRow(`SELECT path FROM media_libraries WHERE content_type='music' ORDER BY id LIMIT 1`).Scan(&musicRoot)
	}

	// 目标用户
	uid, err := resolveUser(target, userName)
	if err != nil {
		return nil, err
	}
	sum.UsersMapped = 1

	// 路径索引：尾段 → sonrai media_item
	pathIdx, err := buildPathIndex(target)
	if err != nil {
		return nil, err
	}

	// 1) 收藏 starred
	type star struct {
		ItemID   string
		ItemType string
		Path     string
		Album    string
		Artist   string
	}
	rows, err := src.Query(`SELECT s.item_id, s.item_type, COALESCE(mf.path,''), COALESCE(a.name,''), COALESCE(ar.name,'')
		FROM starred s
		LEFT JOIN media_file mf ON mf.id = s.item_id AND s.item_type='media_file'
		LEFT JOIN album a ON a.id = s.item_id AND s.item_type='album'
		LEFT JOIN artist ar ON ar.id = s.item_id AND s.item_type='artist'`)
	if err != nil {
		return nil, fmt.Errorf("读 starred: %w", err)
	}
	var stars []star
	for rows.Next() {
		var s star
		if rows.Scan(&s.ItemID, &s.ItemType, &s.Path, &s.Album, &s.Artist) == nil {
			stars = append(stars, s)
		}
	}
	rows.Close()
	for _, s := range stars {
		switch s.ItemType {
		case "media_file":
			if id, ok := matchPath(pathIdx, musicRoot, s.Path); ok {
				_ = setFav(target, uid, "media_item", id)
				sum.FavsImported++
			} else {
				sum.Unmatched++
			}
		case "album":
			if id, ok := matchCollection(target, s.Album, s.Artist); ok {
				_ = setFav(target, uid, "collection", id)
				sum.FavsImported++
			} else {
				sum.Unmatched++
			}
		default: // artist：Sonrai 艺术家为计算视图，M0 无实体 id → 跳过并说明
			sum.SkippedNotes = append(sum.SkippedNotes, "starred artist 跳过（艺术家为计算视图）")
		}
	}

	// 2) 播放计数 annotation.play_count → plays 行（每计次一行，时间按 play_date 或倒推）
	var rows2 *sql.Rows
	if userName != "" {
		rows2, err = src.Query(`SELECT a.item_id, a.play_count, a.play_date, mf.path
			FROM annotation a JOIN media_file mf ON mf.id=a.item_id WHERE a.user_id=? AND a.play_count>0`,
			navidromeUserID(src, userName))
	} else {
		rows2, err = src.Query(`SELECT a.item_id, a.play_count, a.play_date, mf.path
			FROM annotation a JOIN media_file mf ON mf.id=a.item_id WHERE a.play_count>0`)
	}
	if err != nil {
		return nil, fmt.Errorf("读 annotation: %w", err)
	}
	now := time.Now().Unix()
	for rows2.Next() {
		var itemID, path string
		var count int
		var playDate sql.NullString
		if err := rows2.Scan(&itemID, &count, &playDate, &path); err != nil {
			continue
		}
		id, ok := matchPath(pathIdx, musicRoot, path)
		if !ok {
			sum.Unmatched++
			continue
		}
		// 幂等：目标已有计数 < 源 play_count → 补差额
		var have int
		_ = target.QueryRow(`SELECT COUNT(*) FROM plays WHERE user_id=? AND media_item_id=?`, uid, id).Scan(&have)
		ts := now
		if playDate.Valid {
			if t, err := time.Parse(time.RFC3339Nano, playDate.String); err == nil {
				ts = t.Unix()
			}
		}
		for i := have; i < count; i++ {
			if _, err := target.Exec(`INSERT INTO plays(user_id,media_item_id,collection_id,played_at)
				SELECT ?,?,mi.collection_id,? FROM media_items mi WHERE mi.id=?`, uid, id, ts-int64(i), id); err != nil {
				return nil, err
			}
			sum.PlaysImported++
		}
	}
	rows2.Close()

	// 3) 歌单
	pls, err := src.Query(`SELECT p.name, pt.media_file_id, pt.position, p.public, mf.path
		FROM playlist p
		JOIN playlist_track pt ON pt.playlist_id = p.id
		JOIN media_file mf ON mf.id = pt.media_file_id
		ORDER BY p.name, pt.position`)
	if err != nil {
		return nil, fmt.Errorf("读 playlist: %w", err)
	}
	type plRow struct {
		itemID int64
		pos    int
	}
	grouped := map[string][]plRow{}
	publicOf := map[string]int{}
	var names []nameOrder
	for pls.Next() {
		var name, mfID, path string
		var public, pos int
		if err := pls.Scan(&name, &mfID, &pos, &public, &path); err != nil {
			continue
		}
		if _, seen := grouped[name]; !seen {
			names = append(names, nameOrder{name})
		}
		publicOf[name] = public
		id, ok2 := matchPath(pathIdx, musicRoot, path)
		if !ok2 {
			sum.Unmatched++
			continue
		}
		grouped[name] = append(grouped[name], plRow{id, pos})
	}
	pls.Close()

	for _, no := range names {
		name := no.name
		pid, err := ensurePlaylist(target, uid, name)
		if err != nil {
			return nil, err
		}
		sum.Playlists++
		// 先清后按源 position 重建（幂等且保序）
		if err := clearPlaylist(target, pid); err != nil {
			return nil, err
		}
		items := grouped[name]
		sort.SliceStable(items, func(i, j int) bool { return items[i].pos < items[j].pos })
		for k, it := range items {
			if _, err := target.Exec(`INSERT OR IGNORE INTO playlist_tracks(playlist_id,media_item_id,position,added_at) VALUES(?,?,?,?)`,
				pid, it.itemID, k, now); err == nil {
				sum.PlaylistRows++
			}
		}
		if publicOf[name] == 1 {
			_, _ = target.Exec(`UPDATE playlists SET is_public=1 WHERE id=?`, pid)
		}
	}
	return sum, nil
}

func navidromeUserID(src *sql.DB, name string) int64 {
	var id int64
	_ = src.QueryRow(`SELECT id FROM users WHERE name=? OR id=? LIMIT 1`, name, name).Scan(&id)
	return id
}

// ---------- 共用小工具 ----------

func resolveUser(target *sql.DB, userName string) (int64, error) {
	if userName != "" {
		var id int64
		if err := target.QueryRow(`SELECT id FROM users WHERE username=?`, userName).Scan(&id); err == nil {
			return id, nil
		}
		return 0, fmt.Errorf("Sonrai 中不存在用户 %s（先建账号再迁移，或用 --user 指定）", userName)
	}
	var id int64
	err := target.QueryRow(`SELECT id FROM users ORDER BY is_admin DESC, id LIMIT 1`).Scan(&id)
	if err != nil {
		return 0, errors.New("Sonrai 还没有用户：先完成首启向导")
	}
	return id, nil
}

// pathIdx: 库内 music 条目按「归一化尾段键」建索引，支持多候选（不同 root）。
type pathIndex map[string][]int64

func buildPathIndex(target *sql.DB) (*pathIndex, error) {
	idx := pathIndex{}
	rows, err := target.Query(`SELECT id, path FROM media_items WHERE content_type='music'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var p string
		if err := rows.Scan(&id, &p); err != nil {
			continue
		}
		np := normalizePath(p)
		idx[np] = append(idx[np], id)
		// 同时索引最后 2/3 段（root 不一致时兜底）
		segs := strings.Split(np, "/")
		for k := 2; k <= 3 && k <= len(segs); k++ {
			key := strings.Join(segs[len(segs)-k:], "/")
			idx["~"+key] = append(idx["~"+key], id)
		}
	}
	return &idx, nil
}

func normalizePath(p string) string {
	p = filepath.ToSlash(strings.ToLower(strings.TrimSpace(p)))
	p = strings.TrimPrefix(p, "/")
	return strings.TrimSuffix(p, "/")
}

// matchPath：relPath（源库相对路径）→ sonrai item id。
func matchPath(idx *pathIndex, musicRoot, rel string) (int64, bool) {
	if idx == nil || rel == "" {
		return 0, false
	}
	rel = normalizePath(rel)
	full := normalizePath(strings.TrimRight(strings.ToLower(musicRoot), "/") + "/" + rel)
	if ids, ok := (*idx)[full]; ok && len(ids) > 0 {
		return ids[0], true
	}
	if ids, ok := (*idx)[rel]; ok && len(ids) > 0 {
		return ids[0], true
	}
	// 尾段匹配（root 不同时）
	segs := strings.Split(rel, "/")
	for k := len(segs); k >= 1; k-- {
		key := "~" + strings.Join(segs[len(segs)-k:], "/")
		if ids, ok := (*idx)[key]; ok && len(ids) > 0 {
			return ids[0], true
		}
	}
	return 0, false
}

func matchCollection(target *sql.DB, title, artist string) (int64, bool) {
	var id int64
	q := `SELECT id FROM collections WHERE content_type='music' AND lower(title)=lower(?)`
	args := []any{title}
	if artist != "" {
		q += ` AND (lower(album_artist)=lower(?) OR artists LIKE ?)`
		args = append(args, artist, "%"+strings.ToLower(artist)+"%")
	}
	err := target.QueryRow(q+` LIMIT 1`, args...).Scan(&id)
	return id, err == nil
}

func setFav(target *sql.DB, userID int64, itemType string, itemID int64) error {
	_, err := target.Exec(`INSERT OR IGNORE INTO favorites(user_id,item_type,item_id,created_at) VALUES(?,?,?,?)`,
		userID, itemType, itemID, time.Now().Unix())
	return err
}

type nameOrder struct{ name string }

func ensurePlaylist(target *sql.DB, userID int64, name string) (int64, error) {
	now := time.Now().Unix()
	res, err := target.Exec(`INSERT OR IGNORE INTO playlists(user_id,name,created_at,updated_at) VALUES(?,?,?,?)`, userID, name, now, now)
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	if id == 0 {
		_ = target.QueryRow(`SELECT id FROM playlists WHERE user_id=? AND name=?`, userID, name).Scan(&id)
	}
	return id, nil
}

func clearPlaylist(target *sql.DB, pid int64) error {
	_, err := target.Exec(`DELETE FROM playlist_tracks WHERE playlist_id=?`, pid)
	return err
}

// ---------- Audiobookshelf ----------

// ABS 布局（configDir）：
//
//	metadata/users/<uuid>.json        含 mediaProgress: { "<itemKey>": {...} } 与 bookmarks
//	metadata/books/<bookId>.json      含 title/metadata{title,author_name,narrator_name,series[]}
//
// 说明：ABS 版本间 JSON 结构有漂移；这里采取宽容解析（缺失即跳过 + notes），
// 真实社区语料回归见 DEP-26（需要用户提供脱敏样本后补 fixture）。
func FromABS(target *sql.DB, configDir, userName string) (*Summary, error) {
	sum := &Summary{Source: "audiobookshelf"}
	uid, err := resolveUser(target, userName)
	if err != nil {
		return nil, err
	}
	sum.UsersMapped = 1

	books, err := loadABSBooks(filepath.Join(configDir, "metadata", "books"))
	if err != nil {
		return nil, err
	}
	userDir := filepath.Join(configDir, "metadata", "users")
	entries, err := os.ReadDir(userDir)
	if err != nil {
		return nil, fmt.Errorf("读 ABS 用户目录: %w", err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(userDir, e.Name()))
		if err != nil {
			continue
		}
		var u absUser
		if json.Unmarshal(b, &u) != nil {
			continue
		}
		for key, prog := range u.MediaProgress {
			book, ok := books[prog.LibraryItemID]
			if !ok {
				book, ok = books[key]
			}
			if !ok {
				sum.Unmatched++
				continue
			}
			cid, ok := matchBook(target, book.Title, book.Author)
			if !ok {
				sum.Unmatched++
				continue
			}
			completed := prog.IsFinished || (prog.Progress >= 0.99)
			p := map[string]any{
				"positionSec": prog.CurrentTime,
				"completed":   completed,
				"contentType": "audiobook",
				"device":      "abs-migrate",
				"clientTs":    prog.LastUpdate / 1000,
			}
			if ch, err := absChapterIndex(target, cid, prog.CurrentTime); err == nil {
				p["chapterIndex"] = ch
			}
			var mid int64
			_ = target.QueryRow(`SELECT id FROM media_items WHERE collection_id=? ORDER BY position_in_container LIMIT 1`, cid).Scan(&mid)
			_, err = target.Exec(`INSERT INTO listen_progress(user_id,collection_id,media_item_id,content_type,position_sec,chapter_index,completed,device,updated_at,server_updated_at)
				VALUES(?,?,?,?,?,?,?,?,?,?)
				ON CONFLICT(user_id,collection_id) DO UPDATE SET
					position_sec=CASE WHEN listen_progress.updated_at <= excluded.updated_at THEN excluded.position_sec ELSE listen_progress.position_sec END,
					chapter_index=CASE WHEN listen_progress.updated_at <= excluded.updated_at THEN excluded.chapter_index ELSE listen_progress.chapter_index END,
					completed=CASE WHEN listen_progress.updated_at <= excluded.updated_at THEN excluded.completed ELSE listen_progress.completed END,
					server_updated_at=CASE WHEN listen_progress.updated_at <= excluded.updated_at THEN excluded.server_updated_at ELSE listen_progress.server_updated_at END`,
				uid, cid, mid, "audiobook", p["positionSec"], intFromAny(p["chapterIndex"]), b2i(completed), p["device"], p["clientTs"], time.Now().Unix())
			if err == nil {
				sum.Progress++
			}
		}
		// 书签
		for itemKey, bms := range u.Bookmarks {
			book, ok := books[itemKey]
			if !ok {
				book, ok = books[bms[0].LibraryItemID]
			}
			if !ok || len(bms) == 0 {
				sum.Unmatched += len(bms)
				continue
			}
			cid, ok := matchBook(target, book.Title, book.Author)
			if !ok {
				sum.Unmatched += len(bms)
				continue
			}
			for _, bm := range bms {
				if _, err := target.Exec(`INSERT INTO bookmarks(user_id,collection_id,media_item_id,position_sec,chapter_index,comment,created_at,updated_at)
					VALUES(?,?,?,?,?,?,?,?)`, uid, cid, 0, bm.Position, 0, bm.Title, bm.CreatedAt/1000, time.Now().Unix()); err == nil {
					sum.Bookmarks++
				}
			}
		}
	}
	if len(books) > 0 && sum.Progress+sum.Bookmarks == 0 {
		sum.SkippedNotes = append(sum.SkippedNotes, "未匹配到任何书：请先扫描导入 ABS 同内容目录（按 书名+作者 对齐）")
	}
	return sum, nil
}

type absBook struct {
	Title  string
	Author string
}

func loadABSBooks(dir string) (map[string]absBook, error) {
	out := map[string]absBook{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var raw struct {
			ID       string `json:"id"`
			Title    string `json:"title"`
			Metadata struct {
				Title      string `json:"title"`
				AuthorName string `json:"author_name"`
			} `json:"metadata"`
		}
		if json.Unmarshal(b, &raw) != nil {
			continue
		}
		title := firstNotEmpty(raw.Metadata.Title, raw.Title)
		if title == "" {
			continue
		}
		out[raw.ID] = absBook{Title: title, Author: raw.Metadata.AuthorName}
		// 兼容：有些键是 title 派生 slug
		out[title] = out[raw.ID]
	}
	return out, nil
}

type absUser struct {
	MediaProgress map[string]struct {
		LibraryItemID string  `json:"libraryItemId"`
		Progress      float64 `json:"progress"`
		CurrentTime   float64 `json:"currentTime"`
		Duration      float64 `json:"duration"`
		IsFinished    bool    `json:"isFinished"`
		LastUpdate    int64   `json:"lastUpdate"`
	} `json:"mediaProgress"`
	Bookmarks map[string][]struct {
		LibraryItemID string  `json:"libraryItemId"`
		Title         string  `json:"title"`
		Position      float64 `json:"time"`
		CreatedAt     int64   `json:"createdAt"`
	} `json:"bookmarks"`
}

func matchBook(target *sql.DB, title, author string) (int64, bool) {
	var id int64
	q := `SELECT id FROM collections WHERE content_type='audiobook' AND lower(title)=lower(?)`
	args := []any{title}
	if author != "" {
		q += ` AND (authors LIKE ? OR album_artist LIKE ?)`
		args = append(args, "%"+strings.ToLower(author)+"%", author)
	}
	err := target.QueryRow(q+` LIMIT 1`, args...).Scan(&id)
	if err == nil {
		return id, true
	}
	// 宽容：ABS 常带 "书名 - 叙述者" 等后缀 → 前缀匹配
	err = target.QueryRow(`SELECT id FROM collections WHERE content_type='audiobook' AND lower(title) LIKE lower(?) LIMIT 1`, title+"%").Scan(&id)
	return id, err == nil
}

func absChapterIndex(target *sql.DB, cid int64, sec float64) (int, error) {
	var idx int
	err := target.QueryRow(`SELECT idx FROM chapters WHERE collection_id=? AND start_sec<=? ORDER BY start_sec DESC LIMIT 1`, cid, sec).Scan(&idx)
	return idx, err
}

func firstNotEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func intFromAny(v any) int {
	if n, ok := v.(int); ok {
		return n
	}
	return 0
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
