// 官方插件索引与供应链校验（PLG-02 防篡改）。
package plugins

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

//go:embed official_index.json
var indexFS embed.FS

// IndexEntry 官方索引条目。
type IndexEntry struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Version  string `json:"version"`
	Author   string `json:"author"`
	License  string `json:"license"`
	Description string `json:"description"`
	Media    string `json:"media"`
	Repo     string `json:"repo"`
	URL      string `json:"url"`
	SHA256   string `json:"sha256"`
	Builtin  bool   `json:"builtin"`
	SourceDir string `json:"sourceDir"`
}

// Index 官方索引根。
type Index struct {
	Version     int          `json:"version"`
	Description string       `json:"description"`
	Plugins     []IndexEntry `json:"plugins"`

	byURL map[string]IndexEntry
	byID  map[string]IndexEntry
}

func loadIndex() (*Index, error) {
	raw, err := indexFS.ReadFile("official_index.json")
	if err != nil { return nil, err }
	var idx Index
	if err := json.Unmarshal(raw, &idx); err != nil { return nil, err }
	idx.byURL = map[string]IndexEntry{}
	idx.byID = map[string]IndexEntry{}
	for _, e := range idx.Plugins {
		idx.byURL[e.URL] = e
		idx.byID[e.ID] = e
	}
	return &idx, nil
}

var cachedIndex *Index

// GetIndex 返回内嵌官方索引（供前端展示 / 服务端校验）。
func GetIndex() *Index {
	if cachedIndex == nil {
		idx, err := loadIndex()
		if err == nil { cachedIndex = idx }
	}
	return cachedIndex
}

// EntryByURL 按 URL 查索引条目；不在索引中返回 nil（普通 URL 安装仍允许，仅不校验 sha）。
func EntryByURL(rawURL string) *IndexEntry {
	idx := GetIndex()
	if idx == nil { return nil }
	if e, ok := idx.byURL[rawURL]; ok { return &e }
	return nil
}

// verifiedFetch 下载并校验 sha256（索引条目存在且 sha 值有效时）。
func verifiedFetch(rawURL string, entry *IndexEntry) ([]byte, error) {
	resp, err := http.DefaultClient.Get(rawURL)
	if err != nil { return nil, fmt.Errorf("拉取失败（网络不可用？）：%w", err) }
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK { return nil, fmt.Errorf("拉取失败：HTTP %d", resp.StatusCode) }
	data, err := io.ReadAll(io.LimitReader(resp.Body, DefaultFetchSize+1))
	if err != nil { return nil, err }
	if len(data) > DefaultFetchSize { return nil, errors.New("插件包超过下载上限") }
	if entry != nil && len(entry.SHA256) == 64 {
		sum := sha256.Sum256(data)
		got := hex.EncodeToString(sum[:])
		if !strings.EqualFold(got, entry.SHA256) {
			return nil, fmt.Errorf("SHA256 校验失败：期望 %s，实际 %s", entry.SHA256, got)
		}
	}
	return data, nil
}
