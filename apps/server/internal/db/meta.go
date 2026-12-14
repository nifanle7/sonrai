package db

import (
	"database/sql"
	"time"
)

// SetLibraryLastScan 记录某库最近一次成功扫描时间（LIB-02）。
func SetLibraryLastScan(db *sql.DB, libID int64, at time.Time) error {
	_, err := db.Exec(`UPDATE media_libraries SET last_scan_at=? WHERE id=?`, at.Unix(), libID)
	return err
}

// IsInitialized 判断是否已完成首启向导（DEP-18：无用户 = 未初始化）。
func IsInitialized(db *sql.DB) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	return n > 0, err
}

// GetMetaInt 读取 meta 数值项。
func GetMetaInt(db *sql.DB, key string) (int64, bool) {
	var v string
	err := db.QueryRow(`SELECT value FROM meta WHERE key=?`, key).Scan(&v)
	if err != nil {
		return 0, false
	}
	var n int64
	for _, c := range v {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int64(c-'0')
	}
	return n, true
}
