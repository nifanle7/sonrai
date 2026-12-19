package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Config 是 Sonrai 的全部运行时配置。
// 优先级：命令行参数 > 环境变量(SONRAI_*) > 配置文件($DATA_DIR/sonrai.toml) > 内置默认（DEP-09）。
type Config struct {
	DataDir      string        `toml:"data_dir"`
	Port         int           `toml:"port"`
	Host         string        `toml:"host"`
	BaseURL      string        `toml:"base_url"` // 子路径部署，如 /sonrai（DEP-13）
	LogLevel     string        `toml:"log_level"`
	ScanOnStart  bool          `toml:"scan_on_start"`
	ScanInterval time.Duration `toml:"scan_interval"`
	PollInterval time.Duration `toml:"scan_poll_interval"` // 无 inotify 时的轮询降级（DEP-14）
	WatchEnabled bool          `toml:"watch_enabled"`      // fsnotify 监听开关（LIB-02）

	// 元数据刮削（LIB-06/10、ABD-14）：默认全关，零外呼（USR-06）
	EnrichEnabled           bool          `toml:"enrich_enabled"`
	EnrichMusicProvider     string        `toml:"enrich_music_provider"` // musicbrainz | off
	EnrichBookProvider      string        `toml:"enrich_book_provider"`  // openlibrary | off
	EnrichFetchCover        bool          `toml:"enrich_fetch_cover"`
	WatchDebounce           time.Duration `toml:"watch_debounce"` // 事件合并静默窗口（DEP-14）
	FFmpegPath              string        `toml:"ffmpeg_path"`
	FFprobePath             string        `toml:"ffprobe_path"`
	TranscodeMaxConcurrency int           `toml:"transcode_max_concurrency"`
	MaxDepth                int           `toml:"max_depth"`       // 扫描最大深度，0=不限（LIB-12）
	FollowSymlinks          bool          `toml:"follow_symlinks"` // 符号链接策略（LIB-12）

	// 首启用向导创建库；这里只用于"已有配置但无向导"的兜底（LIB-01）。
	Libraries []LibraryConfig `toml:"libraries"`

	// AudioLibrary 声明一个顶层目录及其内容类型。
	Auth struct {
		SessionTTL       time.Duration `toml:"session_ttl"`
		LoginMaxAttempts int           `toml:"login_max_attempts"`
		LoginWindow      time.Duration `toml:"login_window"`
		TrustedProxies   []string      `toml:"trusted_proxies"`
	} `toml:"auth"`

	// ProgressWriteBatch 控制进度批量合并写窗口（ABD-16 / §12 进度写入放大风险）。
	Progress struct {
		BatchWindow time.Duration `toml:"batch_window"`
	} `toml:"progress"`

	// 播放样式插件（PLG-01~16）。URL 拉取白名单留空表示不限制。
	Plugins struct {
		MaxCount     int      `toml:"max_count"`
		MaxZipBytes  int64    `toml:"max_zip_bytes"`
		AllowedHosts []string `toml:"allowed_hosts"`
		ConfigSync   bool     `toml:"config_sync"` // PLG-11 账号级配置同步；false 用设备级 localStorage
	} `toml:"plugins"`

	Path string `toml:"-"`
}

// LibraryConfig 对应一个音频库挂载（LIB-01 / DEP-10）。
type LibraryConfig struct {
	Name        string `toml:"name"`
	Path        string `toml:"path"`
	ContentType string `toml:"content_type"` // music | audiobook | podcast(预留)
}

func Default() *Config {
	c := &Config{
		DataDir:                 envOr("SONRAI_DATA_DIR", defaultDataDir()),
		Port:                    envInt("SONRAI_PORT", 4535),
		Host:                    envOr("SONRAI_HOST", "0.0.0.0"),
		BaseURL:                 normalizeBase(envOr("SONRAI_BASE_URL", "")),
		LogLevel:                envOr("SONRAI_LOG_LEVEL", "info"),
		ScanOnStart:             envBool("SONRAI_SCAN_ON_START", true),
		ScanInterval:            envDur("SONRAI_SCAN_INTERVAL", 0),
		PollInterval:            envDur("SONRAI_SCAN_POLL_INTERVAL", 5*time.Minute),
		WatchEnabled:            envBool("SONRAI_WATCH_ENABLED", true),
		EnrichEnabled:           envBool("SONRAI_ENRICH_ENABLED", false),
		EnrichMusicProvider:     envStr("SONRAI_ENRICH_MUSIC_PROVIDER", "musicbrainz"),
		EnrichBookProvider:      envStr("SONRAI_ENRICH_BOOK_PROVIDER", "openlibrary"),
		EnrichFetchCover:        envBool("SONRAI_ENRICH_FETCH_COVER", true),
		WatchDebounce:           envDur("SONRAI_WATCH_DEBOUNCE", 15*time.Second),
		FFmpegPath:              envOr("SONRAI_FFMPEG_PATH", "ffmpeg"),
		FFprobePath:             envOr("SONRAI_FFPROBE_PATH", "ffprobe"),
		TranscodeMaxConcurrency: envInt("SONRAI_TRANSCODE_MAX_CONCURRENCY", 0),
	}
	c.Auth.SessionTTL = envDur("SONRAI_SESSION_TTL", 30*24*time.Hour)
	c.Auth.LoginMaxAttempts = envInt("SONRAI_LOGIN_MAX_ATTEMPTS", 10)
	c.Auth.LoginWindow = envDur("SONRAI_LOGIN_WINDOW", 15*time.Minute)
	c.Progress.BatchWindow = envDur("SONRAI_PROGRESS_BATCH_WINDOW", 2*time.Second)
	c.Plugins.MaxCount = envInt("SONRAI_PLUGINS_MAX_COUNT", 50)
	c.Plugins.MaxZipBytes = int64(envInt("SONRAI_PLUGINS_MAX_ZIP_BYTES", 10<<20))
	c.Plugins.ConfigSync = envBool("SONRAI_PLUGIN_CONFIG_SYNC", false)
	if hosts := os.Getenv("SONRAI_PLUGINS_ALLOWED_HOSTS"); hosts != "" {
		for _, h := range strings.Split(hosts, ",") { if h = strings.TrimSpace(h); h != "" { c.Plugins.AllowedHosts = append(c.Plugins.AllowedHosts, h) } }
	}

	// 库也可用环境变量声明：SONRAI_LIBRARIES=/music:music,/books:audiobook
	if libs := os.Getenv("SONRAI_LIBRARIES"); libs != "" {
		for _, spec := range strings.Split(libs, ",") {
			parts := strings.SplitN(spec, ":", 2)
			if len(parts) != 2 || parts[0] == "" {
				continue
			}
			c.Libraries = append(c.Libraries, LibraryConfig{
				Path: strings.TrimSpace(parts[0]), ContentType: strings.TrimSpace(parts[1]),
			})
		}
	}
	return c
}

func defaultDataDir() string {
	if wd, err := os.Executable(); err == nil {
		return filepath.Join(filepath.Dir(wd), "data")
	}
	return "./data"
}

// Load 按优先级组装配置。
func Load(configFile string) (*Config, error) {
	c := Default()
	path := configFile
	if path == "" {
		path = envOr("SONRAI_CONFIG", filepath.Join(c.DataDir, "sonrai.toml"))
	}
	if b, err := os.ReadFile(path); err == nil {
		if _, err := toml.Decode(string(b), c); err != nil {
			return nil, fmt.Errorf("解析配置文件 %s: %w", path, err)
		}
		c.Path = path
		applyEnv(c) // 环境变量覆盖文件（DEP-09）
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if c.TranscodeMaxConcurrency <= 0 {
		// PLA-11：并发转码槽。默认 2（家庭/NAS 场景够用，且把 FFmpeg 内存控制在 ~200-400MB）。
		// 旧逻辑 cpuCount()/2 在 8 核 NAS 上会开 4 槽，峰值内存 800MB+（极空间 Z4 Pro 实测）。
		// 多用户高并发场景用 SONRAI_TRANSCODE_MAX_CONCURRENCY 显式调高。
		c.TranscodeMaxConcurrency = 2
	}
	return c, nil
}

// applyEnv 在读取配置文件后重新应用 SONRAI_* 覆盖项。
func applyEnv(c *Config) {
	c.DataDir = envOr("SONRAI_DATA_DIR", c.DataDir)
	c.Port = envInt("SONRAI_PORT", c.Port)
	c.Host = envOr("SONRAI_HOST", c.Host)
	c.BaseURL = normalizeBase(envOr("SONRAI_BASE_URL", c.BaseURL))
	c.LogLevel = envOr("SONRAI_LOG_LEVEL", c.LogLevel)
	c.FFmpegPath = envOr("SONRAI_FFMPEG_PATH", c.FFmpegPath)
	c.FFprobePath = envOr("SONRAI_FFPROBE_PATH", c.FFprobePath)
	if v := os.Getenv("SONRAI_SCAN_POLL_INTERVAL"); v != "" {
		c.PollInterval = parseDur(v, c.PollInterval)
	}
	if v := os.Getenv("SONRAI_TRANSCODE_MAX_CONCURRENCY"); v != "" {
		c.TranscodeMaxConcurrency = envInt("SONRAI_TRANSCODE_MAX_CONCURRENCY", c.TranscodeMaxConcurrency)
	}
	// NAS 惯例：PUID/PGID/TZ 由入口处理，配置层仅记录。
}

func normalizeBase(b string) string {
	b = strings.Trim(b, "/")
	if b == "" {
		return ""
	}
	return "/" + b
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func envStr(k, def string) string {
	if v, ok := os.LookupEnv(k); ok && v != "" {
		return v
	}
	return def
}

func envBool(k string, def bool) bool {
	if v := os.Getenv(k); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return def
}

func envDur(k string, def time.Duration) time.Duration {
	if v := os.Getenv(k); v != "" {
		return parseDur(v, def)
	}
	return def
}

func parseDur(v string, def time.Duration) time.Duration {
	d, err := time.ParseDuration(v)
	if err != nil {
		return def
	}
	return d
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func cpuCount() int { return runtime.NumCPU() }
