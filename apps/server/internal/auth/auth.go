// Package auth 实现用户、凭据与会话（USR-01..04、08）。
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

type User struct {
	ID              int64   `json:"id"`
	Username        string  `json:"username"`
	Name            string  `json:"name"`
	IsAdmin         bool    `json:"isAdmin"`
	Theme           string  `json:"theme"`
	Lang            string  `json:"lang"`
	MaxBitrate      int     `json:"maxBitrate"`
	BookDefaultRate float64 `json:"bookDefaultRate"`
	BookSkipFwd     int     `json:"bookSkipFwd"`
	BookSkipBack    int     `json:"bookSkipBack"`
	// USR-03 用户级设置
	ContentRatingMax  string  `json:"contentRatingMax"` // 内容分级上限（空=不限，ABD-15）
	CleanNameFilter   bool    `json:"cleanNameFilter"`
	SleepDefaultMin   int     `json:"sleepDefaultMin"`
	ReplayGainMode    string  `json:"replayGainMode"`    // off | track | album（PLA-07）
	ReplayGainPreGain float64 `json:"replayGainPreGain"` // 前置增益 dB
	SilenceSkipDB     float64 `json:"silenceSkipDb"`
	SilenceSkipSec    float64 `json:"silenceSkipSec"`
	LibraryIDs        []int64 `json:"libraryIds,omitempty"`  // 可访问库（USR-01）
	NavHidden         string  `json:"navHidden,omitempty"`   // 侧栏菜单隐藏项（JSON 数组）
	HomeModules       string  `json:"homeModules,omitempty"` // 首页模块配置（JSON 数组）
	LastLoginAt       int64   `json:"lastLoginAt"`
	CreatedAt         int64   `json:"createdAt"`
}

var (
	ErrBadCredentials = errors.New("用户名或密码错误")
	ErrLocked         = errors.New("尝试过多，请稍后再试")
	ErrWeakPassword   = errors.New("密码强度不足（至少 8 位，USR-04）")
)

// Store 管理用户与凭据。
type Store struct {
	db     *sql.DB
	log    *slog.Logger
	tries  int           // 登录失败上限（USR-04）
	window time.Duration // 退避窗口

	tokenKey tokenKey // Subsonic token+salt 口令副本的加密密钥

	ipMu    sync.Mutex
	ipFails map[string][]int64 // IP → 时间窗内失败时间戳（USR-04 IP 维度限流）
}

// NewStoreWithDataDir 使用数据目录派生默认 token 加密密钥构造 Store。
func NewStoreWithDataDir(db *sql.DB, log *slog.Logger, maxTries int, window time.Duration, dataDir string) *Store {
	return &Store{db: db, log: log, tries: maxTries, window: window,
		tokenKey: resolveTokenKey(db, dataDir), ipFails: map[string][]int64{}}
}

func NewStore(db *sql.DB, log *slog.Logger, maxTries int, window time.Duration) *Store {
	return NewStoreWithDataDir(db, log, maxTries, window, ".")
}

// argon2id 参数（OWASP 建议基线；容器内存紧张时仍安全）
const (
	argonTime    = 2
	argonMemory  = 64 * 1024 // KiB
	argonThreads = 2
	argonKeyLen  = 32
)

func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash)), nil
}

func VerifyPassword(password, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("非法的哈希格式")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil {
		return false, err
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false, err
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, err
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, err
	}
	got := argon2.IDKey([]byte(password), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// CreateUser 创建用户；首用户应为管理员（DEP-18 首启向导）。
func (st *Store) CreateUser(username, password string, isAdmin bool) (*User, error) {
	if len(password) < 8 {
		return nil, ErrWeakPassword
	}
	username = strings.TrimSpace(username)
	if username == "" {
		return nil, errors.New("用户名不能为空")
	}
	hash, err := HashPassword(password)
	if err != nil {
		return nil, err
	}
	res, err := st.db.Exec(`INSERT INTO users(username,name,password_hash,is_admin,created_at) VALUES(?,?,?,?,?)`,
		username, username, hash, b2i(isAdmin), time.Now().Unix())
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, fmt.Errorf("用户名 %s 已存在", username)
		}
		return nil, err
	}
	id, _ := res.LastInsertId()
	// 保存一份加密口令副本供 Subsonic token+salt 校验；失败不阻断建号，仅记录。
	if _, err := st.db.Exec(`UPDATE users SET subsonic_secret=? WHERE id=?`, mustEncrypt(st.tokenKey, password), id); err != nil {
		st.log.Warn("保存 Subsonic token 凭据失败", "user", username, "err", err)
	}
	return st.GetUser(id)
}

func (st *Store) GetUser(id int64) (*User, error) {
	var u User
	var isAdmin, cleanFilter int
	var lastLogin sql.NullInt64
	err := st.db.QueryRow(`SELECT id,username,name,is_admin,theme,lang,max_bitrate,book_default_rate,book_skip_fwd,book_skip_back,
		content_rating_max,clean_name_filter,sleep_default_min,silence_skip_db,silence_skip_sec,replaygain_mode,replaygain_pregain,nav_hidden,home_modules,last_login_at,created_at
		FROM users WHERE id=?`, id).Scan(&u.ID, &u.Username, &u.Name, &isAdmin, &u.Theme, &u.Lang, &u.MaxBitrate,
		&u.BookDefaultRate, &u.BookSkipFwd, &u.BookSkipBack, &u.ContentRatingMax, &cleanFilter,
		&u.SleepDefaultMin, &u.SilenceSkipDB, &u.SilenceSkipSec, &u.ReplayGainMode, &u.ReplayGainPreGain,
		&u.NavHidden, &u.HomeModules, &lastLogin, &u.CreatedAt)
	u.CleanNameFilter = cleanFilter != 0
	u.LastLoginAt = lastLogin.Int64
	if err != nil {
		return nil, err
	}
	u.IsAdmin = isAdmin != 0
	return &u, nil
}

func (st *Store) GetUserByUsername(username string) (*User, error) {
	var id int64
	err := st.db.QueryRow(`SELECT id FROM users WHERE username=?`, strings.TrimSpace(username)).Scan(&id)
	if err != nil {
		return nil, err
	}
	return st.GetUser(id)
}

func (st *Store) ListUsers() ([]*User, error) {
	rows, err := st.db.Query(`SELECT id FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	var out []*User
	for _, id := range ids {
		u, err := st.GetUser(id)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, nil
}

// ipLocked / ipFail 实现 IP 维度滑动窗口退避（USR-04）。
func (st *Store) ipLocked(ip string) bool {
	if ip == "" {
		return false
	}
	st.ipMu.Lock()
	defer st.ipMu.Unlock()
	cut := time.Now().Add(-st.window).Unix()
	ts := st.ipFails[ip]
	n := 0
	for _, t := range ts {
		if t > cut {
			n++
		}
	}
	return n >= st.tries
}

func (st *Store) ipFail(ip string) {
	if ip == "" {
		return
	}
	st.ipMu.Lock()
	defer st.ipMu.Unlock()
	now := time.Now().Unix()
	cut := now - int64(st.window.Seconds())
	ts := st.ipFails[ip][:0]
	for _, t := range st.ipFails[ip] {
		if t > cut {
			ts = append(ts, t)
		}
	}
	st.ipFails[ip] = append(ts, now)
}

// CheckLogin 验证凭据并处理限流（USR-04：IP/账号双维度退避）。
func (st *Store) CheckLogin(username, password, ip string) (*User, error) {
	if st.ipLocked(ip) {
		return nil, ErrLocked
	}
	u, err := st.GetUserByUsername(username)
	if err != nil {
		st.audit(username, "login_fail", ip)
		return nil, ErrBadCredentials // 不泄露用户是否存在
	}
	var failed int
	var lockedUntil int64
	_ = st.db.QueryRow(`SELECT failed_attempts,locked_until FROM users WHERE id=?`, u.ID).Scan(&failed, &lockedUntil)
	if lockedUntil > time.Now().Unix() {
		return nil, ErrLocked
	}
	ok, err := VerifyPassword(password, st.passwordHash(u.ID))
	if err != nil || !ok {
		st.audit(username, "login_fail", ip)
		st.ipFail(ip)
		newFailed := failed + 1
		until := int64(0)
		if newFailed >= st.tries {
			until = time.Now().Add(st.window).Unix()
			newFailed = 0
		}
		_, _ = st.db.Exec(`UPDATE users SET failed_attempts=?,locked_until=? WHERE id=?`, newFailed, until, u.ID)
		return nil, ErrBadCredentials
	}
	_, _ = st.db.Exec(`UPDATE users SET failed_attempts=0,locked_until=0,last_login_at=? WHERE id=?`, time.Now().Unix(), u.ID)
	st.audit(username, "login_ok", ip)
	return u, nil
}

func (st *Store) passwordHash(id int64) string {
	var h string
	_ = st.db.QueryRow(`SELECT password_hash FROM users WHERE id=?`, id).Scan(&h)
	return h
}

func (st *Store) audit(username, kind, ip string) {
	_, _ = st.db.Exec(`INSERT INTO auth_events(username,kind,ip,at) VALUES(?,?,?,?)`,
		username, kind, ip, time.Now().Unix())
}

// ---------- 会话（USR-02） ----------

func (st *Store) CreateSession(userID int64, device string, ttl time.Duration) (string, error) {
	token := randomToken()
	now := time.Now()
	_, err := st.db.Exec(`INSERT INTO sessions(token,user_id,device,created_at,expires_at) VALUES(?,?,?,?,?)`,
		hex(token), // 会话以令牌散列入库
		userID, device, now.Unix(), now.Add(ttl).Unix())
	if err != nil {
		return "", err
	}
	// 过期清理尽力而为
	_, _ = st.db.Exec(`DELETE FROM sessions WHERE expires_at < ?`, now.Unix())
	return token, nil
}

func (st *Store) SessionUser(token string) (*User, error) {
	if token == "" {
		return nil, sql.ErrNoRows
	}
	var uid int64
	err := st.db.QueryRow(`SELECT user_id FROM sessions WHERE token=? AND expires_at>?`,
		sha256hex(token), time.Now().Unix()).Scan(&uid)
	if err != nil {
		return nil, err
	}
	return st.GetUser(uid)
}

func (st *Store) DestroySession(token string) error {
	_, err := st.db.Exec(`DELETE FROM sessions WHERE token=?`, sha256hex(token))
	return err
}

// ---------- 个人访问令牌（USR-02 / API-01） ----------

func (st *Store) CreateAPIKey(userID int64, name string) (string, error) {
	key := "srk_" + randomToken()
	_, err := st.db.Exec(`INSERT INTO api_keys(user_id,name,key_hash,created_at) VALUES(?,?,?,?)`,
		userID, name, sha256hex(key), time.Now().Unix())
	if err != nil {
		return "", err
	}
	return key, nil
}

func (st *Store) APIKeyUser(key string) (*User, error) {
	var uid int64
	err := st.db.QueryRow(`SELECT user_id FROM api_keys WHERE key_hash=? AND revoked=0`, sha256hex(key)).Scan(&uid)
	if err != nil {
		return nil, err
	}
	_, _ = st.db.Exec(`UPDATE api_keys SET last_used_at=? WHERE key_hash=?`, time.Now().Unix(), sha256hex(key))
	return st.GetUser(uid)
}

// APIKeyInfo 前端展示用（不含完整 key，仅前缀）。
type APIKeyInfo struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Prefix     string `json:"prefix"`
	CreatedAt  int64  `json:"createdAt"`
	LastUsedAt *int64 `json:"lastUsedAt"`
}

func (st *Store) ListAPIKeys(userID int64) ([]APIKeyInfo, error) {
	rows, err := st.db.Query(`SELECT id,name,key_hash,created_at,last_used_at FROM api_keys
		WHERE user_id=? AND revoked=0 ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []APIKeyInfo
	for rows.Next() {
		var k APIKeyInfo
		var hash string
		var last sql.NullInt64
		if err := rows.Scan(&k.ID, &k.Name, &hash, &k.CreatedAt, &last); err != nil {
			return nil, err
		}
		k.Prefix = "srk_…" + hash[len(hash)-4:]
		if last.Valid {
			k.LastUsedAt = &last.Int64
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (st *Store) RevokeAPIKey(id, userID int64) error {
	_, err := st.db.Exec(`UPDATE api_keys SET revoked=1 WHERE id=? AND user_id=?`, id, userID)
	return err
}

// ---------- 库授权（ABD-15 / USR-03） ----------

func (st *Store) SetUserLibraries(userID int64, libraryIDs []int64) error {
	tx, err := st.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM user_libraries WHERE user_id=?`, userID); err != nil {
		return err
	}
	for _, lid := range libraryIDs {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO user_libraries(user_id,library_id) VALUES(?,?)`, userID, lid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (st *Store) UserLibraryIDs(userID int64, isAdmin bool) ([]int64, error) {
	if isAdmin {
		return allLibraryIDs(st.db)
	}
	return queryIDs(st.db, `SELECT library_id FROM user_libraries WHERE user_id=?`, userID)
}

func allLibraryIDs(db *sql.DB) ([]int64, error) {
	return queryIDs(db, `SELECT id FROM media_libraries`)
}

func queryIDs(db *sql.DB, q string, args ...any) ([]int64, error) {
	rows, err := db.Query(q, args...)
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

// ---------- 工具 ----------

func randomToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func sha256hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	const hexDigits = "0123456789abcdef"
	out := make([]byte, 64)
	for i, b := range sum {
		out[i*2] = hexDigits[b>>4]
		out[i*2+1] = hexDigits[b&0xf]
	}
	return string(out)
}

func hex(s string) string { return sha256hex(s) } // sessions 表统一存散列

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ---------- 用户管理（USR-01 / ABD-15） ----------

// CreateManagedUser 管理员创建成员账号。
// EnsureSSOUser 反代 SSO：按远端用户名查找，不存在则以随机密码即时创建（USR-02）。
// 仅应在已校验可信代理后调用；随机密码使得密码登录实际不可用，账户只经 SSO 进入。
func (st *Store) EnsureSSOUser(username string) (*User, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return nil, errors.New("SSO 用户名为空")
	}
	if u, err := st.GetUserByUsername(username); err == nil {
		return u, nil
	}
	return st.CreateUser(username, randomToken()+randomToken(), false)
}

func (st *Store) CreateManagedUser(username, password, name string, isAdmin bool, libraryIDs []int64) (*User, error) {
	u, err := st.CreateUser(username, password, isAdmin)
	if err != nil {
		return nil, err
	}
	if name != "" {
		_, _ = st.db.Exec(`UPDATE users SET name=? WHERE id=?`, name, u.ID)
	}
	if len(libraryIDs) > 0 {
		if err := st.SetUserLibraries(u.ID, libraryIDs); err != nil {
			return nil, err
		}
	}
	return st.GetUser(u.ID)
}

// UpdateUser 更新成员设置（白名单字段）。password 非空时重置密码。
func (st *Store) UpdateUser(id int64, fields map[string]any, password string) (*User, error) {
	allowed := map[string]bool{
		"name": true, "is_admin": true, "theme": true, "lang": true, "max_bitrate": true,
		"book_default_rate": true, "book_skip_fwd": true, "book_skip_back": true,
		"content_rating_max": true, "clean_name_filter": true, "sleep_default_min": true,
		"silence_skip_db": true, "silence_skip_sec": true,
		"replaygain_mode": true, "replaygain_pregain": true,
	}
	var cols []string
	var args []any
	for k, v := range fields {
		if !allowed[k] {
			continue
		}
		cols = append(cols, k+"=?")
		args = append(args, v)
	}
	if password != "" {
		if len(password) < 8 {
			return nil, ErrWeakPassword
		}
		h, err := HashPassword(password)
		if err != nil {
			return nil, err
		}
		cols = append(cols, "password_hash=?")
		args = append(args, h)
		// 改密后强制重新登录
		_, _ = st.db.Exec(`DELETE FROM sessions WHERE user_id=?`, id)
		// 同步刷新 Subsonic token+salt 凭据副本。
		if _, err := st.db.Exec(`UPDATE users SET subsonic_secret=? WHERE id=?`, mustEncrypt(st.tokenKey, password), id); err != nil {
			st.log.Warn("刷新 Subsonic token 凭据失败", "user", id, "err", err)
		}
	}
	if len(cols) > 0 {
		args = append(args, id)
		if _, err := st.db.Exec(`UPDATE users SET `+strings.Join(cols, ",")+` WHERE id=?`, args...); err != nil {
			return nil, err
		}
	}
	return st.GetUser(id)
}

// DeleteUser 删除成员（级联清理其收藏/进度/歌单/会话）。
func (st *Store) DeleteUser(id int64) error {
	var isAdmin int
	if err := st.db.QueryRow(`SELECT is_admin FROM users WHERE id=?`, id).Scan(&isAdmin); err != nil {
		return err
	}
	var admins int
	_ = st.db.QueryRow(`SELECT COUNT(*) FROM users WHERE is_admin=1`).Scan(&admins)
	if isAdmin != 0 && admins <= 1 {
		return errors.New("不能删除最后一个管理员（USR-01）")
	}
	_, err := st.db.Exec(`DELETE FROM users WHERE id=?`, id)
	return err
}

// ResetUserProgress 重置某用户全部听书进度与书签（ABD-15）。
func (st *Store) ResetUserProgress(id int64) error {
	if _, err := st.db.Exec(`DELETE FROM listen_progress WHERE user_id=?`, id); err != nil {
		return err
	}
	_, err := st.db.Exec(`DELETE FROM bookmarks WHERE user_id=?`, id)
	return err
}

// CountUsers 用户数（USR-08：管理员可见聚合，不可见明细）。
func (st *Store) CountUsers() int {
	var n int
	_ = st.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	return n
}
