// Package share 实现公开分享链接（USR-05 P1）。
//
// 语义：
//   - 对象：歌单 / 专辑 / 书；
//   - 可选密码（Argon2id）与过期时间；
//   - 服务端强制「只听不下载」：share 流端点只发转码流，不提供原始下载与 artwork 之外的资源；
//   - 书默认仅试听第一章（preview_secs 可配 0=整本，PRD 默认仅试听第一章）；
//   - 访问计数 + 最近访问时间（统计）。
package share

import (
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

type Link struct {
	Token        string  `json:"token"`
	UserID       int64   `json:"-"`
	Kind         string  `json:"kind"` // playlist | collection
	ItemID       int64   `json:"itemId"`
	ExpiresAt    int64   `json:"expiresAt"` // 0 = 不过期
	PreviewSecs  float64 `json:"previewSecs"`
	Enabled      bool    `json:"enabled"`
	HasPassword  bool    `json:"hasPassword"`
	Accesses     int64   `json:"accesses"`
	LastAccessAt int64   `json:"lastAccessAt"`
	CreatedAt    int64   `json:"createdAt"`

	passwordHash string
}

var ErrNotFound = errors.New("分享链接不存在或已撤销")
var ErrExpired = errors.New("分享链接已过期")

func newToken() string {
	b := make([]byte, 18)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func hashSharePassword(pw string) string {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	h := argon2.IDKey([]byte(pw), salt, 2, 64*1024, 2, 32)
	return fmt.Sprintf("$argon2id$%s$%s", base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(h))
}

func checkSharePassword(encoded, pw string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[1] != "argon2id" {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[2])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[3])
	if err1 != nil || err2 != nil {
		return false
	}
	got := argon2.IDKey([]byte(pw), salt, 2, 64*1024, 2, uint32(len(want)))
	return len(got) == len(want) && constantTimeEq(got, want)
}

func constantTimeEq(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := range a {
		v |= a[i] ^ b[i]
	}
	return v == 0
}

// Create 建分享链接。ttlSeconds=0 永不过期；previewSecs<0 → 默认取首章时长（由 httpapi 传入解析值）。
func Create(db *sql.DB, userID int64, kind string, itemID int64, password string, ttlSeconds int64, previewSecs float64) (*Link, error) {
	if kind != "playlist" && kind != "collection" {
		return nil, errors.New("kind 必须是 playlist / collection")
	}
	tok := newToken()
	pwHash := ""
	if strings.TrimSpace(password) != "" {
		pwHash = hashSharePassword(password)
	}
	var exp int64
	if ttlSeconds > 0 {
		exp = time.Now().Unix() + ttlSeconds
	}
	_, err := db.Exec(`INSERT INTO shares(token,user_id,kind,item_id,password_hash,expires_at,preview_secs,listen_only,enabled,created_at)
		VALUES(?,?,?,?,?,?,?,1,1,?)`,
		tok, userID, kind, itemID, pwHash, exp, previewSecs, time.Now().Unix())
	if err != nil {
		return nil, err
	}
	return Get(db, tok)
}

func Get(db *sql.DB, token string) (*Link, error) {
	var l Link
	var pwHash string
	var enabled, listenOnly int
	err := db.QueryRow(`SELECT token,user_id,kind,item_id,password_hash,expires_at,preview_secs,enabled,listen_only,accesses,last_access_at,created_at
		FROM shares WHERE token=?`, token).
		Scan(&l.Token, &l.UserID, &l.Kind, &l.ItemID, &pwHash, &l.ExpiresAt, &l.PreviewSecs, &enabled, &listenOnly, &l.Accesses, &l.LastAccessAt, &l.CreatedAt)
	if err != nil {
		return nil, ErrNotFound
	}
	l.HasPassword = pwHash != ""
	l.Enabled = enabled != 0
	l.passwordHash = pwHash
	return &l, nil
}

// ListByUser 我的分享（管理页）。
func ListByUser(db *sql.DB, userID int64) ([]Link, error) {
	rows, err := db.Query(`SELECT token,kind,item_id,password_hash!='',expires_at,preview_secs,enabled,accesses,last_access_at,created_at
		FROM shares WHERE user_id=? ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Link
	for rows.Next() {
		var l Link
		var hasPw, enabled int
		if err := rows.Scan(&l.Token, &l.Kind, &l.ItemID, &hasPw, &l.ExpiresAt, &l.PreviewSecs, &enabled, &l.Accesses, &l.LastAccessAt, &l.CreatedAt); err != nil {
			return nil, err
		}
		l.HasPassword = hasPw != 0
		l.Enabled = enabled != 0
		out = append(out, l)
	}
	return out, rows.Err()
}

func Revoke(db *sql.DB, userID int64, token string) error {
	_, err := db.Exec(`UPDATE shares SET enabled=0 WHERE token=? AND user_id=?`, token, userID)
	return err
}

func Delete(db *sql.DB, userID int64, token string) error {
	_, err := db.Exec(`DELETE FROM shares WHERE token=? AND user_id=?`, token, userID)
	return err
}

// Authorize 校验访问：开关/过期/密码。返回 nil = 放行。
func (l *Link) Authorize(password string) error {
	if !l.Enabled {
		return ErrNotFound
	}
	if l.ExpiresAt > 0 && time.Now().Unix() > l.ExpiresAt {
		return ErrExpired
	}
	if l.passwordHash != "" && !checkSharePassword(l.passwordHash, password) {
		return errors.New("需要密码")
	}
	return nil
}

// Touch 计一次访问。
func Touch(db *sql.DB, token string) {
	_, _ = db.Exec(`UPDATE shares SET accesses=accesses+1, last_access_at=? WHERE token=?`, time.Now().Unix(), token)
}
