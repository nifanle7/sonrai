package scanner

import (
	"database/sql"
	"os"

	"sonrai/internal/model"
)

// pruneMissingFiles 清理"文件已不在磁盘上"的陈旧 media_items（文件移动/删除后的残留）。
// 背景：文件被移动后，新路径入库为新 item，旧路径 item 残留且 src 指向不存在的文件，
// 用户切到该曲目时播放失败——这是"切着切着播不出来"的根因。
//
// 策略（保守）：
//   - 仅在本库完整扫描（mode=full）后执行，避免增量扫描误删暂时不可访问的挂载。
//   - 对每个"文件不存在"的旧 item：
//     a) 若存在相同 content_hash 的存活 item（移动后的新条目），把进度/书签/收藏/评分/播放记录迁移过去，再删旧 item；
//     b) 否则（文件被删除且无替代），删除该 item 及其引用，避免继续展示无法播放的幽灵曲目。
//   - 删除前同步更新所属 collection 的聚合统计。
func (s *Scanner) pruneMissingFiles(lib model.Library, seenPaths map[string]bool) (removed int) {
	rows, err := s.db.Query(`SELECT id,path,content_hash,collection_id FROM media_items WHERE library_id=?`, lib.ID)
	if err != nil {
		return 0
	}
	type row struct {
		id, collectionID int64
		path, hash       string
	}
	var stale []row
	affected := map[int64]bool{}
	for rows.Next() {
		var r row
		if rows.Scan(&r.id, &r.path, &r.hash, &r.collectionID) == nil {
			// 本次扫描实际看到的路径保留；没看到且文件确实不存在的才清理
			if !seenPaths[r.path] {
				if _, e := os.Stat(r.path); os.IsNotExist(e) {
					stale = append(stale, r)
					affected[r.collectionID] = true
				}
			}
		}
	}
	rows.Close()

	for _, old := range stale {
		// 找同内容的新条目（移动后的新路径）作为迁移目标
		var targetID int64
		if old.hash != "" {
			_ = s.db.QueryRow(`SELECT id FROM media_items WHERE content_hash=? AND id<>? AND library_id=?
				ORDER BY id LIMIT 1`, old.hash, old.id, lib.ID).Scan(&targetID)
		}
		if targetID > 0 {
			migrateRefs(s.db, old.id, targetID)
		} else {
			dropRefs(s.db, old.id)
		}
		if _, err := s.db.Exec(`DELETE FROM media_items WHERE id=?`, old.id); err == nil {
			removed++
		}
	}
	// 无论是否有删除，都按实际曲目重算受影响集合的聚合（时长/条目数）。
	// 以 collection_id 精确更新，避免 library 关联不一致导致统计陈旧（详情页下半空白的根因）。
	for cid := range affected {
		_, _ = s.db.Exec(`UPDATE collections SET
			duration_sec = COALESCE((SELECT SUM(duration_sec) FROM media_items WHERE collection_id=collections.id), 0),
			num_items = (SELECT COUNT(*) FROM media_items WHERE collection_id=collections.id)
			WHERE id=?`, cid)
	}
	return removed
}

// migrateRefs 把旧 item 的用户数据迁移到新 item（移动后保留进度/统计）。
func migrateRefs(db *sql.DB, oldID, newID int64) {
	stmts := []string{
		`UPDATE OR IGNORE listen_progress SET media_item_id=? WHERE media_item_id=?`,
		`UPDATE OR IGNORE bookmarks SET media_item_id=? WHERE media_item_id=?`,
		`UPDATE OR IGNORE favorites SET item_id=? WHERE item_type='media_item' AND item_id=?`,
		`UPDATE OR IGNORE ratings SET item_id=? WHERE item_type='media_item' AND item_id=?`,
		`UPDATE OR IGNORE plays SET media_item_id=? WHERE media_item_id=?`,
		`UPDATE OR IGNORE lyrics_corrections SET media_item_id=? WHERE media_item_id=?`,
	}
	for _, q := range stmts {
		_, _ = db.Exec(q, newID, oldID)
	}
}

// dropRefs 删除无可迁移目标 item 的引用（文件被彻底删除）。
func dropRefs(db *sql.DB, id int64) {
	for _, q := range []string{
		`DELETE FROM listen_progress WHERE media_item_id=?`,
		`DELETE FROM bookmarks WHERE media_item_id=?`,
		`DELETE FROM favorites WHERE item_type='media_item' AND item_id=?`,
		`DELETE FROM ratings WHERE item_type='media_item' AND item_id=?`,
		`DELETE FROM plays WHERE media_item_id=?`,
		`DELETE FROM lyrics_corrections WHERE media_item_id=?`,
		`DELETE FROM playlist_tracks WHERE media_item_id=?`,
	} {
		_, _ = db.Exec(q, id)
	}
}
