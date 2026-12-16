package auth

// Subsonic token+salt（md5(password+salt)）校验所需的凭据存储。
//
// 背景：Subsonic 标准要求客户端发送 t=md5(password+salt)、s=salt。服务端
// 只有拿到原始口令才能复算这个 md5。sonrai 的主口令以 argon2id 单向散列保存，
// 无法反推明文，因此需要单独保存一份"可还原"的副本，专门用于 token+salt 校验。
//
// 安全设计：这份副本以 AES-GCM 加密后存入 users.subsonic_secret 列，密钥来自
// SONRAI_SUBSONIC_SECRET 环境变量；未设置时用数据目录派生的本机密钥兜底。
// 数据库中不出现明文口令，且该副本仅用于 Subsonic token 校验，不参与 Web 登录。

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5" //nolint:gosec // Subsonic 协议规定使用 md5(password+salt)
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	hexenc "encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const subsonicSecretEnv = "SONRAI_SUBSONIC_SECRET"

// tokenKey 为 AES-GCM 密钥（32 字节）。
type tokenKey [32]byte

// resolveTokenKey 解析加密密钥：优先环境变量，其次数据目录派生的本机密钥。
func resolveTokenKey(dataDir string) tokenKey {
	if s := os.Getenv(subsonicSecretEnv); s != "" {
		return deriveKey(s)
	}
	// 兜底：基于数据目录绝对路径派生，单实例同目录重启后保持不变。
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		abs = dataDir
	}
	return deriveKey("sonrai-local-subsonic-secret:" + abs)
}

func deriveKey(s string) tokenKey {
	return sha256.Sum256([]byte(s))
}

// encryptPassword / decryptPassword 用 AES-GCM 加解密 Subsonic token 口令副本。
func encryptPassword(key tokenKey, password string) (string, error) {
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ciphertext := gcm.Seal(nonce, nonce, []byte(password), nil)
	return hexenc.EncodeToString(ciphertext), nil
}

// mustEncrypt 加密失败时返回空串，由调用方记录告警；不阻断主流程。
func mustEncrypt(key tokenKey, password string) string {
	enc, err := encryptPassword(key, password)
	if err != nil {
		return ""
	}
	return enc
}

func decryptPassword(key tokenKey, encoded string) (string, error) {
	if encoded == "" {
		return "", errors.New("空的 subsonic 凭据")
	}
	raw, err := hexenc.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("subsonic 凭据格式错误")
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// subsonicToken 计算 Subsonic 标准 token：md5(password + salt) 的十六进制。
func subsonicToken(password, salt string) string {
	h := md5.Sum([]byte(password + salt)) //nolint:gosec // 协议规定
	return hexenc.EncodeToString(h[:])
}

// checkSubsonicToken 用用户保存的加密口令副本校验客户端 token。
func (st *Store) checkSubsonicToken(user *User, token, salt string) bool {
	var enc string
	if err := st.db.QueryRow(`SELECT subsonic_secret FROM users WHERE id=?`, user.ID).Scan(&enc); err != nil {
		return false
	}
	password, err := decryptPassword(st.tokenKey, enc)
	if err != nil {
		return false
	}
	return subtleCompare(subsonicToken(password, salt), token)
}

// CheckSubsonicToken 按用户名校验 Subsonic token+salt（供 subsonic handler 调用）。
func (st *Store) CheckSubsonicToken(username, token, salt string) bool {
	u, err := st.GetUserByUsername(username)
	if err != nil {
		return false
	}
	return st.checkSubsonicToken(u, token, salt)
}

// setSubsonicSecret 在用户创建/改密时写入加密口令副本。
func (st *Store) setSubsonicSecret(tx *sql.Tx, userID int64, password string) error {
	enc, err := encryptPassword(st.tokenKey, password)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE users SET subsonic_secret=? WHERE id=?`, enc, userID)
	return err
}

// subtleCompare 定长字符串比较（避免时序侧信道）。
func subtleCompare(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := 0; i < len(a); i++ {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}

// BackfillSubsonicSecret 为已有用户补写加密口令副本。
// 用于升级老库：管理员通过 SONRAI_SUBSONIC_PASSWORD 提供某个用户的明文口令，
// 启动时用主argon2校验通过后才写入，避免把错误口令写进凭据库。
func (st *Store) BackfillSubsonicSecret(username, password string) error {
	u, err := st.GetUserByUsername(username)
	if err != nil {
		return fmt.Errorf("用户 %s 不存在", username)
	}
	ok, err := VerifyPassword(password, st.passwordHash(u.ID))
	if err != nil || !ok {
		return errors.New("SONRAI_SUBSONIC_PASSWORD 与用户口令不匹配")
	}
	tx, err := st.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := st.setSubsonicSecret(tx, u.ID, password); err != nil {
		return err
	}
	return tx.Commit()
}

// HasSubsonicSecret 判断用户是否已有 token+salt 凭据副本。
func (st *Store) HasSubsonicSecret(userID int64) bool {
	var enc string
	return st.db.QueryRow(`SELECT subsonic_secret FROM users WHERE id=?`, userID).Scan(&enc) == nil &&
		strings.TrimSpace(enc) != ""
}
