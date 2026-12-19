package db

// Schema 版本与迁移。升级前自动落 .pre-migration 备份（DEP-17）。
const SchemaVersion = 1

// migrations 按版本顺序执行；禁止破坏性变更（DEP-17）。
var migrations = []string{
	`
CREATE TABLE IF NOT EXISTS meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS users (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  username      TEXT NOT NULL UNIQUE,
  name          TEXT NOT NULL DEFAULT '',
  password_hash TEXT NOT NULL,
  subsonic_secret TEXT NOT NULL DEFAULT '', -- AES-GCM 加密的口令副本，仅供 Subsonic token+salt 校验
  nav_hidden TEXT NOT NULL DEFAULT '',    -- 侧栏菜单隐藏项（JSON 数组，空=全显示）
  home_modules TEXT NOT NULL DEFAULT '',  -- 首页模块配置（JSON 数组，空=默认）
  failed_attempts INTEGER NOT NULL DEFAULT 0,
  locked_until INTEGER NOT NULL DEFAULT 0,
  is_admin      INTEGER NOT NULL DEFAULT 0,
  theme         TEXT NOT NULL DEFAULT 'netease',
  lang          TEXT NOT NULL DEFAULT 'zh-CN',
  max_bitrate   INTEGER NOT NULL DEFAULT 0,
  replaygain_mode TEXT NOT NULL DEFAULT 'off',   -- off | track | album（PLA-07）
  replaygain_pregain REAL NOT NULL DEFAULT 0,   -- 前置增益 dB
  clean_name_filter INTEGER NOT NULL DEFAULT 0,
  content_rating_max TEXT NOT NULL DEFAULT '',
  book_default_rate   REAL NOT NULL DEFAULT 1.0,
  book_skip_fwd   INTEGER NOT NULL DEFAULT 30,
  book_skip_back  INTEGER NOT NULL DEFAULT 30,
  sleep_default_min INTEGER NOT NULL DEFAULT 0,
  silence_skip_db   REAL NOT NULL DEFAULT -50,
  silence_skip_sec  REAL NOT NULL DEFAULT 3,
  last_login_at INTEGER,
  created_at    INTEGER NOT NULL
);

-- 音频库：顶层目录 + 内容类型（LIB-01 / LIB-14）
CREATE TABLE IF NOT EXISTS media_libraries (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  name         TEXT NOT NULL,
  path         TEXT NOT NULL,
  content_type TEXT NOT NULL CHECK (content_type IN ('music','audiobook','podcast')),
  root_auth       INTEGER NOT NULL DEFAULT 1, -- 是否需按用户授权
  last_scan_at    INTEGER NOT NULL DEFAULT 0,
  created_at      INTEGER NOT NULL,
  UNIQUE (path)
);

CREATE TABLE IF NOT EXISTS user_libraries (
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  library_id INTEGER NOT NULL REFERENCES media_libraries(id) ON DELETE CASCADE,
  PRIMARY KEY (user_id, library_id)
);

-- Collection = 专辑 | 书（§9 统一模型）
CREATE TABLE IF NOT EXISTS collections (
  id               INTEGER PRIMARY KEY AUTOINCREMENT,
  library_id       INTEGER NOT NULL REFERENCES media_libraries(id) ON DELETE CASCADE,
  content_type     TEXT NOT NULL,
  title            TEXT NOT NULL,
  sort_title       TEXT NOT NULL DEFAULT '',
  album_artist     TEXT NOT NULL DEFAULT '',
  artists          TEXT NOT NULL DEFAULT '[]',   -- JSON 数组
  release_date     TEXT NOT NULL DEFAULT '',
  year             INTEGER NOT NULL DEFAULT 0,
  original_year    INTEGER NOT NULL DEFAULT 0,
  genres           TEXT NOT NULL DEFAULT '[]',
  duration_sec     REAL NOT NULL DEFAULT 0,
  num_items        INTEGER NOT NULL DEFAULT 0,
  added_at         TEXT NOT NULL,
  updated_at       TEXT NOT NULL,
  artwork_item_id  INTEGER NOT NULL DEFAULT 0,
  artwork_path     TEXT NOT NULL DEFAULT '',   -- 真实封面文件路径（目录图/内嵌抽帧，LIB-06）
  -- 音乐侧
  compilation      INTEGER NOT NULL DEFAULT 0,
  disc_subtitles   TEXT NOT NULL DEFAULT '[]',
  musicbrainz_album_id TEXT NOT NULL DEFAULT '',
  -- 有声书侧（ABD-01）
  authors          TEXT NOT NULL DEFAULT '[]',
  narrators        TEXT NOT NULL DEFAULT '[]',
  series           TEXT NOT NULL DEFAULT '',
  series_position  REAL NOT NULL DEFAULT 0,
  asin_isbn        TEXT NOT NULL DEFAULT '',
  publisher        TEXT NOT NULL DEFAULT '',
  pub_year         INTEGER NOT NULL DEFAULT 0,
  language         TEXT NOT NULL DEFAULT '',
  content_rating   TEXT NOT NULL DEFAULT '',
  synopsis         TEXT NOT NULL DEFAULT '',
  enriched_at      INTEGER NOT NULL DEFAULT 0,   -- 刮削时间（LIB-10，0=未刮削）
  enriched_from    TEXT NOT NULL DEFAULT '',      -- 刮削来源提供方
  duration_total   REAL NOT NULL DEFAULT 0,
  chapter_source   TEXT NOT NULL DEFAULT '', -- embedded | synthesized
  UNIQUE (library_id, content_type, title, album_artist)  -- LIB-04 聚合键
);
CREATE INDEX IF NOT EXISTS idx_coll_lib ON collections(library_id, content_type);
CREATE INDEX IF NOT EXISTS idx_coll_title ON collections(sort_title);
CREATE INDEX IF NOT EXISTS idx_coll_artist ON collections(album_artist);
CREATE INDEX IF NOT EXISTS idx_coll_series ON collections(series, series_position);

-- MediaItem = 曲目 | 章节文件（一条 = 一个可串流单元）
CREATE TABLE IF NOT EXISTS media_items (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  collection_id INTEGER NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
  library_id    INTEGER NOT NULL REFERENCES media_libraries(id) ON DELETE CASCADE,
  content_type  TEXT NOT NULL,
  path          TEXT NOT NULL,
  title         TEXT NOT NULL,
  artist_display TEXT NOT NULL DEFAULT '',  -- 显示用（专辑艺术家或第一个艺术家）
  artists       TEXT NOT NULL DEFAULT '[]',
  album_artist  TEXT NOT NULL DEFAULT '',
  sort_title    TEXT NOT NULL DEFAULT '',
  track_num     INTEGER NOT NULL DEFAULT 0,   -- 曲目号
  disc_num      INTEGER NOT NULL DEFAULT 0,
  position_in_container INTEGER NOT NULL DEFAULT 0, -- 章节序号（书）
  offset_sec    REAL NOT NULL DEFAULT 0,      -- 书内全局偏移（章节合成累加）
  duration_sec  REAL NOT NULL DEFAULT 0,
  bitrate_kbps  INTEGER NOT NULL DEFAULT 0,
  format        TEXT NOT NULL DEFAULT '',
  codec         TEXT NOT NULL DEFAULT '',
  sample_rate   INTEGER NOT NULL DEFAULT 0,
  channels      INTEGER NOT NULL DEFAULT 0,
  bits_per_sample INTEGER NOT NULL DEFAULT 0,
  year          INTEGER NOT NULL DEFAULT 0,
  genres        TEXT NOT NULL DEFAULT '[]',
  size_bytes    INTEGER NOT NULL DEFAULT 0,
  mtime_unix    INTEGER NOT NULL DEFAULT 0,
  content_hash  TEXT NOT NULL DEFAULT '',     -- LIB-09 去重与移动保留进度
  has_embedded_artwork INTEGER NOT NULL DEFAULT 0,
  embedded_chapters    INTEGER NOT NULL DEFAULT 0,
  embedded_chapters_json TEXT NOT NULL DEFAULT '', -- 内嵌章节原始数据（finalize 复用）
  start_offset_sec     REAL NOT NULL DEFAULT 0, -- 内嵌章节时该文件的全局起点
  protected     INTEGER NOT NULL DEFAULT 0,   -- DRM，不可播（ABD-13）
  incomplete_metadata  INTEGER NOT NULL DEFAULT 0,
  replaygain_track_gain REAL,
  replaygain_track_peak REAL,
  replaygain_album_gain REAL,
  replaygain_album_peak REAL,
  isrc          TEXT NOT NULL DEFAULT '',
  musicbrainz_recording_id TEXT NOT NULL DEFAULT '',
  added_at      TEXT NOT NULL,
  updated_at    TEXT NOT NULL,
  UNIQUE (path)
);
CREATE INDEX IF NOT EXISTS idx_item_coll ON media_items(collection_id, position_in_container);
CREATE INDEX IF NOT EXISTS idx_item_lib ON media_items(library_id, content_type);
CREATE INDEX IF NOT EXISTS idx_item_hash ON media_items(content_hash);
CREATE INDEX IF NOT EXISTS idx_item_sort ON media_items(sort_title);

-- 章节映射表：书 → 全局时间轴（ABD-02，服务端权威）
CREATE TABLE IF NOT EXISTS chapters (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  collection_id INTEGER NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
  idx           INTEGER NOT NULL,
  title         TEXT NOT NULL,
  start_sec     REAL NOT NULL,
  end_sec       REAL NOT NULL,
  media_item_id INTEGER NOT NULL DEFAULT 0,
  file_offset_sec REAL NOT NULL DEFAULT 0,
  source        TEXT NOT NULL CHECK (source IN ('embedded','synthesized'))
);
CREATE INDEX IF NOT EXISTS idx_chapter_coll ON chapters(collection_id, start_sec);

-- 进度：独立高写表（ABD-04），批量合并写
CREATE TABLE IF NOT EXISTS listen_progress (
  user_id        INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  collection_id  INTEGER NOT NULL,
  media_item_id  INTEGER NOT NULL DEFAULT 0,
  content_type   TEXT NOT NULL DEFAULT 'music',
  position_sec   REAL NOT NULL DEFAULT 0,
  chapter_index  INTEGER NOT NULL DEFAULT 0,
  completed      INTEGER NOT NULL DEFAULT 0,
  device         TEXT NOT NULL DEFAULT '',
  updated_at     INTEGER NOT NULL,
  server_updated_at INTEGER NOT NULL,
  completed_at   INTEGER,
  PRIMARY KEY (user_id, collection_id)
);
CREATE INDEX IF NOT EXISTS idx_progress_user_time ON listen_progress(user_id, updated_at);

CREATE TABLE IF NOT EXISTS bookmarks (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  collection_id INTEGER NOT NULL,
  media_item_id INTEGER NOT NULL DEFAULT 0,
  position_sec REAL NOT NULL DEFAULT 0,
  chapter_index INTEGER NOT NULL DEFAULT 0,
  comment      TEXT NOT NULL DEFAULT '',
  created_at   INTEGER NOT NULL,
  updated_at   INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_bm_user_coll ON bookmarks(user_id, collection_id);

-- 收藏（红心，BRS-12）
CREATE TABLE IF NOT EXISTS favorites (
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  item_type TEXT NOT NULL CHECK (item_type IN ('media_item','collection','artist')),
  item_id   INTEGER NOT NULL,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, item_type, item_id)
);

-- 歌单（PLS-01，M0 基础；智能歌单 BRS-07 为 P1）
CREATE TABLE IF NOT EXISTS playlists (
  id     INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name   TEXT NOT NULL,
  is_public INTEGER NOT NULL DEFAULT 0,
  rules  TEXT NOT NULL DEFAULT '',   -- 智能歌单规则 JSON（空=普通歌单）
  path   TEXT NOT NULL DEFAULT '',   -- M3U 导入来源
  cover_artwork_id INTEGER NOT NULL DEFAULT 0, -- 自定义封面（0=自动取首曲）
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  UNIQUE (user_id, name)
);
CREATE TABLE IF NOT EXISTS playlist_tracks (
  playlist_id INTEGER NOT NULL REFERENCES playlists(id) ON DELETE CASCADE,
  media_item_id INTEGER NOT NULL REFERENCES media_items(id) ON DELETE CASCADE,
  position INTEGER NOT NULL DEFAULT 0,
  added_at INTEGER NOT NULL,
  PRIMARY KEY (playlist_id, media_item_id)
);

-- 播放统计（BRS-14；有声书不重复计次）
CREATE TABLE IF NOT EXISTS plays (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  media_item_id INTEGER NOT NULL,
  collection_id INTEGER NOT NULL,
  played_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_plays_item ON plays(media_item_id);

CREATE TABLE IF NOT EXISTS play_queue (
  user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  state   TEXT NOT NULL,          -- JSON：队列 + 当前游标（PLA-04/13）
  updated_at TEXT NOT NULL
);

-- 扫描状态与报告（LIB-12 / DEP-23）
CREATE TABLE IF NOT EXISTS scans (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  library_id INTEGER NOT NULL,
  status TEXT NOT NULL,          -- running | done | failed
  mode   TEXT NOT NULL,          -- full | incremental | watch | poll
  files_total INTEGER NOT NULL DEFAULT 0,
  files_done  INTEGER NOT NULL DEFAULT 0,
  errors      INTEGER NOT NULL DEFAULT 0,
  started_at TEXT NOT NULL,
  finished_at INTEGER
);

CREATE TABLE IF NOT EXISTS scan_reports (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  scan_id INTEGER NOT NULL,
  library_id INTEGER NOT NULL,
  level TEXT NOT NULL,           -- info | warn | error
  kind  TEXT NOT NULL,           -- protected | metadata_incomplete | decode_error | ...
  path  TEXT NOT NULL,
  message TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_report_scan ON scan_reports(scan_id);

-- 认证：会话 + API Key（USR-02）
CREATE TABLE IF NOT EXISTS sessions (
  token TEXT PRIMARY KEY,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  device TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS api_keys (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  key_hash TEXT NOT NULL UNIQUE,
  created_at INTEGER NOT NULL,
  last_used_at INTEGER,
  revoked INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS auth_events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  username TEXT NOT NULL,
  kind TEXT NOT NULL,             -- login_ok | login_fail | logout
  ip TEXT NOT NULL DEFAULT '',
  at INTEGER NOT NULL
);

-- 评分（BRS-02/03：5 星，逐用户）
CREATE TABLE IF NOT EXISTS ratings (
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  item_type TEXT NOT NULL CHECK (item_type IN ('media_item','collection')),
  item_id INTEGER NOT NULL,
  stars INTEGER NOT NULL CHECK (stars BETWEEN 1 AND 5),
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, item_type, item_id)
);

-- 歌词影子校正表（LYR-02：绝不写回用户文件）
CREATE TABLE IF NOT EXISTS lyrics_corrections (
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  media_item_id INTEGER NOT NULL,
  shift_ms INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, media_item_id)
);

-- 公开分享链接（USR-05）：歌单/专辑/书；可密码、可过期；服务端强制只听不下载
CREATE TABLE IF NOT EXISTS shares (
  token         TEXT PRIMARY KEY,
  user_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  kind          TEXT NOT NULL CHECK (kind IN ('playlist','collection')),
  item_id       INTEGER NOT NULL,
  password_hash TEXT NOT NULL DEFAULT '',
  expires_at    INTEGER NOT NULL DEFAULT 0,      -- 0 = 不过期
  preview_secs  REAL NOT NULL DEFAULT 0,         -- 书试听限制（0=整本）；默认首章由创建时写入
  listen_only   INTEGER NOT NULL DEFAULT 1,
  enabled       INTEGER NOT NULL DEFAULT 1,
  accesses      INTEGER NOT NULL DEFAULT 0,
  last_access_at INTEGER NOT NULL DEFAULT 0,
  created_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_shares_user ON shares(user_id);

-- 事件流消费游标无需持久；webhook 目标（API-03 P1 服务端推送）
CREATE TABLE IF NOT EXISTS webhooks (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  url TEXT NOT NULL,
  events TEXT NOT NULL DEFAULT '["*"]',
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS themes (
  id TEXT PRIMARY KEY,            -- 文件名 slug
  name TEXT NOT NULL,
  path TEXT NOT NULL,
  mode TEXT NOT NULL DEFAULT 'dark',
  satisfies_aa INTEGER NOT NULL DEFAULT 0,
  installed_at TEXT NOT NULL
);

-- 播放样式插件（PLG-01~16）：落盘 DATA_DIR/plugins/<id>，此表登记清单与状态。
CREATE TABLE IF NOT EXISTS plugins (
  id            TEXT PRIMARY KEY,            -- 命名空间 slug: [a-z0-9._-]+
  name          TEXT NOT NULL,
  version       TEXT NOT NULL DEFAULT '',
  author        TEXT NOT NULL DEFAULT '',
  license       TEXT NOT NULL DEFAULT '',
  description   TEXT NOT NULL DEFAULT '',
  icon          TEXT NOT NULL DEFAULT '',
  sdk           TEXT NOT NULL DEFAULT '',
  capabilities  TEXT NOT NULL DEFAULT '[]',  -- JSON 数组
  slots         TEXT NOT NULL DEFAULT '[]',  -- JSON 数组
  media         TEXT NOT NULL DEFAULT 'both',-- music | audiobook | both
  manifest      TEXT NOT NULL DEFAULT '{}',  -- 完整 manifest JSON（含 configSchema）
  path          TEXT NOT NULL,               -- 相对 DATA_DIR 的目录名
  source        TEXT NOT NULL DEFAULT 'upload', -- upload | url
  enabled       INTEGER NOT NULL DEFAULT 1,
  installed_at  INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL
);

-- PLG-11：插件配置账号级服务端同步（受部署开关控制）。
CREATE TABLE IF NOT EXISTS plugin_config (
  user_id    INTEGER NOT NULL,
  plugin_id  TEXT NOT NULL,
  config_json TEXT NOT NULL DEFAULT '{}',
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, plugin_id)
);

-- PLG-12：管理员锁定的插件配置项（全服务器生效，成员端只读）。
CREATE TABLE IF NOT EXISTS plugin_config_lock (
  plugin_id  TEXT NOT NULL,
  key        TEXT NOT NULL,
  value_json TEXT NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (plugin_id, key)
);
`,
}
