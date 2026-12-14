package model

// 评分（BRS-02/03）：逐用户 5 星，聚合值用于排序/筛选。

import (
	"database/sql"
	"time"
)

// SetRating 写入评分；stars=0 表示清除。
func SetRating(db *sql.DB, userID int64, itemType string, itemID int64, stars int) error {
	if stars <= 0 {
		_, err := db.Exec(`DELETE FROM ratings WHERE user_id=? AND item_type=? AND item_id=?`, userID, itemType, itemID)
		return err
	}
	if stars > 5 {
		stars = 5
	}
	_, err := db.Exec(`INSERT INTO ratings(user_id,item_type,item_id,stars,updated_at) VALUES(?,?,?,?,?)
		ON CONFLICT(user_id,item_type,item_id) DO UPDATE SET stars=excluded.stars, updated_at=excluded.updated_at`,
		userID, itemType, itemID, stars, time.Now().Unix())
	return err
}

// GetRating 读取某用户对某条目的评分（0=未评）。
func GetRating(db *sql.DB, userID int64, itemType string, itemID int64) int {
	var stars int
	_ = db.QueryRow(`SELECT stars FROM ratings WHERE user_id=? AND item_type=? AND item_id=?`, userID, itemType, itemID).Scan(&stars)
	return stars
}

// RatingMap 批量读取（列表页用，避免 N+1）。
func RatingMap(db *sql.DB, userID int64, itemType string) map[int64]int {
	out := map[int64]int{}
	rows, err := db.Query(`SELECT item_id, stars FROM ratings WHERE user_id=? AND item_type=?`, userID, itemType)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var s int
		if rows.Scan(&id, &s) == nil {
			out[id] = s
		}
	}
	return out
}
