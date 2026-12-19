// 插件配置的账号级同步（PLG-11）与管理员锁定（PLG-12）。
package plugins

import (
	"encoding/json"
	"errors"
	"time"
)

// ConfigResponse 返回给前端的完整配置视图。
type ConfigResponse struct {
	Config      map[string]any `json:"config"`      // 合并后的有效配置：锁定值覆盖用户值
	Locked      map[string]any `json:"locked"`      // 被锁定的键 → 值（成员端据此只读）
	SyncEnabled bool           `json:"syncEnabled"` // 部署是否开启账号级同步
}

// GetConfig 读取用户配置并与管理员锁定值合并。
func (s *Store) GetConfig(userID int64, pluginID string, syncEnabled bool) (*ConfigResponse, error) {
	if _, err := s.get(pluginID); err != nil { return nil, errors.New("插件不存在") }
	cfg := map[string]any{}
	if syncEnabled {
		var raw string
		if err := s.db.QueryRow(`SELECT config_json FROM plugin_config WHERE user_id=? AND plugin_id=?`, userID, pluginID).Scan(&raw); err == nil {
			_ = json.Unmarshal([]byte(raw), &cfg)
		}
	}
	locked, err := s.locks(pluginID)
	if err != nil { return nil, err }
	// 锁定值覆盖用户值（PLG-12 冲突以锁定值为准）
	effective := map[string]any{}
	for k, v := range cfg { effective[k] = v }
	for k, v := range locked { effective[k] = v }
	return &ConfigResponse{Config: effective, Locked: locked, SyncEnabled: syncEnabled}, nil
}

// PutConfig 保存用户配置；被锁定的字段忽略（以服务器锁定值为准）。syncEnabled=false 时拒绝写入（前端走 localStorage）。
func (s *Store) PutConfig(userID int64, pluginID string, patch map[string]any, syncEnabled bool) (*ConfigResponse, error) {
	if !syncEnabled { return nil, errors.New("账号级配置同步未启用") }
	if _, err := s.get(pluginID); err != nil { return nil, errors.New("插件不存在") }
	locked, err := s.locks(pluginID)
	if err != nil { return nil, err }
	// 读取现有配置并合并（只写未锁定字段）
	cfg := map[string]any{}
	var raw string
	if err := s.db.QueryRow(`SELECT config_json FROM plugin_config WHERE user_id=? AND plugin_id=?`, userID, pluginID).Scan(&raw); err == nil {
		_ = json.Unmarshal([]byte(raw), &cfg)
	}
	for k, v := range patch {
		if _, isLocked := locked[k]; isLocked { continue }
		cfg[k] = v
	}
	data, _ := json.Marshal(cfg)
	_, err = s.db.Exec(`INSERT INTO plugin_config(user_id,plugin_id,config_json,updated_at) VALUES(?,?,?,?)
		ON CONFLICT(user_id,plugin_id) DO UPDATE SET config_json=excluded.config_json,updated_at=excluded.updated_at`,
		userID, pluginID, string(data), time.Now().Unix())
	if err != nil { return nil, err }
	return s.GetConfig(userID, pluginID, syncEnabled)
}

// ImportConfig 用完整配置替换用户配置（锁定字段仍忽略）。
func (s *Store) ImportConfig(userID int64, pluginID string, full map[string]any, syncEnabled bool) (*ConfigResponse, error) {
	if !syncEnabled { return nil, errors.New("账号级配置同步未启用") }
	// 先清空再写（保留锁定字段跳过逻辑）
	_, _ = s.db.Exec(`DELETE FROM plugin_config WHERE user_id=? AND plugin_id=?`, userID, pluginID)
	return s.PutConfig(userID, pluginID, full, syncEnabled)
}

// locks 返回插件的所有锁定键与值。
func (s *Store) locks(pluginID string) (map[string]any, error) {
	rows, err := s.db.Query(`SELECT key,value_json FROM plugin_config_lock WHERE plugin_id=?`, pluginID)
	if err != nil { return nil, err }
	defer rows.Close()
	out := map[string]any{}
	for rows.Next() {
		var key, raw string
		if err := rows.Scan(&key, &raw); err != nil { return nil, err }
		var v any
		if json.Unmarshal([]byte(raw), &v) == nil { out[key] = v }
	}
	return out, nil
}

// SetLock 管理员锁定某配置项（PLG-12）。
func (s *Store) SetLock(pluginID, key string, value any) error {
	if _, err := s.get(pluginID); err != nil { return errors.New("插件不存在") }
	if key == "" { return errors.New("key 必填") }
	data, _ := json.Marshal(value)
	_, err := s.db.Exec(`INSERT INTO plugin_config_lock(plugin_id,key,value_json,updated_at) VALUES(?,?,?,?)
		ON CONFLICT(plugin_id,key) DO UPDATE SET value_json=excluded.value_json,updated_at=excluded.updated_at`,
		pluginID, key, string(data), time.Now().Unix())
	return err
}

// RemoveLock 解除锁定。
func (s *Store) RemoveLock(pluginID, key string) error {
	_, err := s.db.Exec(`DELETE FROM plugin_config_lock WHERE plugin_id=? AND key=?`, pluginID, key)
	return err
}
