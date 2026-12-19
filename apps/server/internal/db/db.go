package db

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // 纯 Go，CGO_ENABLED=0 可交叉编译三架构（DEP-01）
)

// Open 打开（或创建）SQLite 并执行迁移。单数据卷即可运行（DEP-04）。
func Open(dataDir string) (*sql.DB, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建数据目录 %s: %w", dataDir, err)
	}
	dsn := filepath.Join(dataDir, "sonrai.db")

	// DEP-17：迁移前若 DB 已存在且版本落后，先落一份 .pre-migration 备份。
	if err := preMigrationBackup(dsn, dataDir); err != nil {
		return nil, err
	}

	db, err := sql.Open("sqlite", dsn+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)&_pragma=cache_size(-16000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4) // WAL + 单写多读，弱 NAS 友好（§12）
	db.SetConnMaxLifetime(0)
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func migrate(db *sql.DB) error {
	if _, err := db.Exec(migrations[0]); err != nil {
		return fmt.Errorf("迁移失败: %w", err)
	}
	// 幂等补列：老库升级（CREATE TABLE IF NOT EXISTS 不会为已存在表加列）
	for _, stmt := range []string{
		`ALTER TABLE collections ADD COLUMN artwork_path TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE collections ADD COLUMN enriched_at INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE collections ADD COLUMN enriched_from TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE users ADD COLUMN replaygain_mode TEXT NOT NULL DEFAULT 'off'`,
		`ALTER TABLE users ADD COLUMN replaygain_pregain REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE users ADD COLUMN subsonic_secret TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE users ADD COLUMN nav_hidden TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE users ADD COLUMN home_modules TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE playlists ADD COLUMN cover_artwork_id INTEGER NOT NULL DEFAULT 0`,
	} {
		if _, err := db.Exec(stmt); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
			return fmt.Errorf("补列失败: %w", err)
		}
	}
	var v int
	_ = db.QueryRow(`SELECT CAST(value AS INTEGER) FROM meta WHERE key='schema_version'`).Scan(&v)
	if v < SchemaVersion {
		_, err := db.Exec(`INSERT INTO meta(key,value) VALUES('schema_version',?)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value`, fmt.Sprint(SchemaVersion))
		if err != nil {
			return err
		}
	}
	if _, err := db.Exec(`INSERT OR IGNORE INTO meta(key,value) VALUES('created_at',?)`, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	return nil
}

func preMigrationBackup(dsn, dataDir string) error {
	if _, err := os.Stat(dsn); err != nil {
		return nil // 全新库，无需备份
	}
	var v int
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil
	}
	defer db.Close()
	_ = db.QueryRow(`SELECT CAST(value AS INTEGER) FROM meta WHERE key='schema_version'`).Scan(&v)
	if v >= SchemaVersion || v == 0 {
		return nil
	}
	dst := filepath.Join(dataDir, fmt.Sprintf("sonrai.db.pre-migration.v%d-%s", v, time.Now().UTC().Format("20060102T150405")))
	data, err := os.ReadFile(dsn)
	if err != nil {
		return nil // 读不出就不阻断启动，交给后续迁移自身报错
	}
	return os.WriteFile(dst, data, 0o644)
}

// MetaString 读取 meta 表。
func MetaString(db *sql.DB, key string) (string, bool) {
	var s string
	err := db.QueryRow(`SELECT value FROM meta WHERE key=?`, key).Scan(&s)
	return s, err == nil
}

// SetMeta 写入 meta 表。
func SetMeta(db *sql.DB, key, value string) error {
	_, err := db.Exec(`INSERT INTO meta(key,value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

// Slug 生成主题/文件名安全 slug。
func Slug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ' || r == '.':
			b.WriteRune('-')
		}
	}
	out := b.String()
	if out == "" {
		out = "theme"
	}
	return out
}
