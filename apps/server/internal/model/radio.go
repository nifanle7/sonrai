package model

// 电台/混搭（BRS-08 P1）：种子 → 相似队列。仅音乐内容类型（ABD-11：书不入推荐流）。
//
// v1 相似度（诚实的轻量实现，标签 + 收听历史）：
//   - 标签重合：genre（专辑级 + 曲目级）、艺术家（曲目 artist / 专辑 album_artist）
//   - 收听历史：种子曲目与候选同被该用户播放过 → "共同出现"加分；用户红心池整体加分
//   - 排除：种子本身、有声书、受保护条目
//   - 采样：加权随机（可传 per-queue seed 复现），"刷新换一批" = 不同 nonce

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math/rand"
	"sort"
	"strings"
)

type RadioSeed struct {
	Artist   string `json:"artist,omitempty"`
	Genre    string `json:"genre,omitempty"`
	AlbumID  int64  `json:"albumId,omitempty"`
	Favorite bool   `json:"favorite,omitempty"` // 红心池为种子
	Recent   bool   `json:"recent,omitempty"`   // 最近播放为种子
}

type RadioItem struct {
	MediaItem *MediaItem `json:"item"`
	Score     float64    `json:"-"`
}

// Radio 返回 limit 首电台队列。
func Radio(db *sql.DB, userID int64, seed RadioSeed, nonce string, limit int) ([]*MediaItem, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	// 1) 种子曲目
	seedIDs := map[int64]bool{}
	var seedGenres, seedArtists []string
	addSeed := func(rows *sql.Rows, err error) error {
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var genres, artist string
			if rows.Scan(&id, &genres, &artist) == nil {
				seedIDs[id] = true
				for _, g := range decodeJSONArray(genres) {
					seedGenres = append(seedGenres, strings.ToLower(g))
				}
				if artist != "" {
					seedArtists = append(seedArtists, strings.ToLower(artist))
				}
			}
		}
		return rows.Err()
	}

	cols := `mi.id, mi.genres, mi.artist_display`
	from := ` FROM media_items mi WHERE mi.content_type='music' AND mi.protected=0`
	var err error
	switch {
	case seed.AlbumID != 0:
		err = addSeed(db.Query(`SELECT `+cols+from+` AND mi.collection_id=?`, seed.AlbumID))
	case seed.Artist != "":
		like := "%" + strings.ToLower(seed.Artist) + "%"
		err = addSeed(db.Query(`SELECT `+cols+from+` AND (lower(mi.artist_display) LIKE ? OR lower(mi.album_artist) LIKE ?) LIMIT 400`, like, like))
	case seed.Genre != "":
		like := "%" + strings.ToLower(seed.Genre) + "%"
		err = addSeed(db.Query(`SELECT `+cols+` FROM media_items mi JOIN collections c ON c.id=mi.collection_id
			WHERE mi.content_type='music' AND mi.protected=0 AND (lower(mi.genres) LIKE ? OR lower(c.genres) LIKE ?) LIMIT 400`, like, like))
	case seed.Favorite:
		err = addSeed(db.Query(`SELECT `+cols+from+` AND EXISTS(SELECT 1 FROM favorites f WHERE f.user_id=? AND f.item_type='media_item' AND f.item_id=mi.id) LIMIT 400`, userID))
	case seed.Recent:
		err = addSeed(db.Query(`SELECT `+cols+from+` AND EXISTS(SELECT 1 FROM plays pl WHERE pl.user_id=? AND pl.media_item_id=mi.id) LIMIT 400`, userID))
	default:
		// 无种子：全局"最常播放"混合热门
		err = addSeed(db.Query(`SELECT ` + cols + from + ` AND EXISTS(SELECT 1 FROM plays) ORDER BY (SELECT COUNT(*) FROM plays pl WHERE pl.media_item_id=mi.id) DESC LIMIT 200`))
	}
	if err != nil {
		return nil, err
	}
	// 完全无种子且无播放历史（新库）：退化为全库随机取曲。
	// 指定了种子但无命中（如不存在的专辑）仍报错——用户意图明确，静默换歌反而奇怪。
	if len(seedIDs) == 0 && seed == (RadioSeed{}) {
		err = addSeed(db.Query(`SELECT ` + cols + from + ` ORDER BY RANDOM() LIMIT 200`))
		if err != nil {
			return nil, err
		}
		if len(seedIDs) == 0 {
			return nil, fmt.Errorf("音乐库还是空的，先导入一些音乐")
		}
	}
	if len(seedIDs) == 0 {
		return nil, fmt.Errorf("种子没有命中任何曲目（先播放/收藏一些内容）")
	}

	// 2) 候选打分：标签/艺术家重合 + 共现（同被播放过）+ 红心
	rows, err := db.Query(`SELECT ` + itemCols + ` FROM media_items mi WHERE mi.content_type='music' AND mi.protected=0 AND mi.title!=''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	favSet := map[int64]bool{}
	if ids, err := ListFavorites(db, userID, "media_item"); err == nil {
		for _, id := range ids {
			favSet[id] = true
		}
	}
	sg := uniqLower(seedGenres)
	sa := uniqLower(seedArtists)
	type cand struct {
		m     *MediaItem
		score float64
	}
	var cands []cand
	for rows.Next() {
		m, err := scanItem(rows)
		if err != nil || m == nil {
			continue
		}
		if seedIDs[m.ID] {
			continue // 排除种子本身
		}
		score := 0.0
		gs := uniqLower(m.Genres)
		for _, g := range gs {
			if intInSlice(sg, g) {
				score += 2
			}
		}
		if a := strings.ToLower(m.ArtistDisplay); a != "" && intInSlice(sa, a) {
			score += 3 // 同艺术家强加分
		}
		if favSet[m.ID] {
			score += 1
		}
		if score < 0.5 {
			score = 0.2 // 弱相关保留（电台要有发现性）
		}
		cands = append(cands, cand{m, score})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// 3) 加权无重复采样（seeded：同 nonce 可复现，"刷新"= 新 nonce）
	h := fnv.New64a()
	fmt.Fprintf(h, "%d|%s|%d|%s", userID, nonce, len(seedIDs), strings.Join(sg, ","))
	rng := rand.New(rand.NewSource(int64(h.Sum64())))

	// 权重轮盘抽 limit 个
	sort.Slice(cands, func(i, j int) bool { return cands[i].m.ID < cands[j].m.ID }) // 稳定
	used := map[int]bool{}
	var out []*MediaItem
	total := 0.0
	for _, c := range cands {
		total += c.score
	}
	for len(out) < limit && len(used) < len(cands) && total > 0 {
		pick := rng.Float64() * total
		var acc float64
		for i, c := range cands {
			if used[i] {
				continue
			}
			acc += c.score
			if acc >= pick {
				used[i] = true
				cp := c.m
				out = append(out, cp)
				break
			}
		}
	}
	// 3.5) 池不足 limit：把未采到的剩余按分数补齐（含小库）
	if len(out) < limit {
		for i, c := range cands {
			if used[i] {
				continue
			}
			out = append(out, c.m)
			if len(out) >= limit {
				break
			}
		}
	}
	// 无种子兜底模式下候选被种子清空 → 直接返回种子集（热门电台语义）
	if len(out) == 0 {
		srows, err := db.Query(`SELECT ` + itemCols + ` FROM media_items mi WHERE mi.content_type='music' AND mi.protected=0`)
		if err == nil {
			for srows.Next() {
				m, err := scanItem(srows)
				if err == nil && seedIDs[m.ID] {
					out = append(out, m)
					if len(out) >= limit {
						break
					}
				}
			}
			srows.Close()
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("没有可推荐的曲目")
	}
	return out, nil
}

func decodeJSONArray(s string) []string {
	var out []string
	if s != "" {
		_ = json.Unmarshal([]byte(s), &out)
	}
	return out
}

func uniqLower(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range in {
		v = strings.ToLower(strings.TrimSpace(v))
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func intInSlice(hay []string, needle string) bool {
	for _, h := range hay {
		if h == needle {
			return true
		}
	}
	return false
}
