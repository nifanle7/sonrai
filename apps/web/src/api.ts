// Sonrai REST API 客户端（API-01）。同源部署，session cookie 自动携带。
export type ContentType = 'music' | 'audiobook'

export interface Library { id: number; name: string; path: string; contentType: ContentType; lastScanAt: number }
export interface Chapter { idx: number; title: string; startSec: number; endSec: number; mediaItemId: number; fileOffsetSec: number; source: string }
export interface Progress { collectionId: number; mediaItemId: number; contentType: ContentType; positionSec: number; chapterIndex: number; completed: boolean; device: string; updatedAt: number }
export interface MediaItem {
  id: number; collectionId: number; libraryId: number; contentType: ContentType; path: string
  title: string; artist: string; trackNumber: number; positionInContainer: number; offsetSec: number
  durationSec: number; bitrateKbps: number; format: string; codec: string; sampleRate: number; channels: number
  sizeBytes: number; hasArtwork: boolean; protected?: boolean; year: number; genres?: string[]
  // PLA-07 ReplayGain（dB；峰值用于防削波）
  replayGainTrackGain?: number; replayGainTrackPeak?: number
  replayGainAlbumGain?: number; replayGainAlbumPeak?: number
}
export interface Collection {
  id: number; libraryId: number; contentType: ContentType; title: string; albumArtist: string
  artists: string[]; year: number; genres: string[]; durationSec: number; numItems: number; addedAt: string
  sampleTracks?: string[]
  rating?: number
  artworkItemId: number; compilation: boolean
  authors?: string[]; narrators?: string[]; series?: string; seriesPosition?: number
  synopsis?: string; chapterSource?: string; durationTotal?: number
  items?: MediaItem[]; chapters?: Chapter[]; progress?: Progress | null
}
export interface User {
  id: number; username: string; name: string; isAdmin: boolean; theme: string; lang: string
  maxBitrate: number; bookDefaultRate: number; bookSkipFwd: number; bookSkipBack: number
  contentRatingMax?: string; cleanNameFilter?: boolean; sleepDefaultMin?: number
  silenceSkipDb?: number; silenceSkipSec?: number
  replayGainMode?: string; replayGainPreGain?: number
  libraryIds?: number[]; lastLoginAt?: number; createdAt?: number
  navHidden?: string; homeModules?: string
}
export interface ScanState { libraryId: number; name: string; status: string; mode: string; total: number; done: number; errors: number; pct: number; reports?: { level: string; kind: string; path: string; message: string }[] }

// 播放样式插件（PLG-01~16）
export interface PluginIndexEntry {
  id: string; name: string; version: string; author: string; license: string; description: string
  media: ContentType | 'both'; repo: string; url: string; sha256: string; builtin: boolean; sourceDir?: string
}
export interface PluginIndex { version: number; description: string; plugins: PluginIndexEntry[] }
export interface PluginConfigState {
  config: Record<string, unknown>
  locked: Record<string, unknown>
  syncEnabled: boolean
}
export interface PluginRecord {
  id: string; name: string; version: string; author: string; license: string; description: string
  icon: string; sdk: string; capabilities: string[]; slots: string[]; media: ContentType | 'both'
  builtin?: boolean; enabled: boolean; source: 'upload' | 'url' | 'preinstall'; path: string
  installedAt: number; updatedAt: number; hasBackup: boolean; manifest?: Record<string, unknown>
}

// multipart 上传时不能设 application/json；用标记让 req 省略默认 Content-Type。
const NO_JSON = Symbol('no-json-content-type')
type TaggedBody = BodyInit & { [NO_JSON]?: true }
function bodyInit(fd: FormData): TaggedBody { return Object.assign(fd, { [NO_JSON]: true }) as TaggedBody }

async function req<T>(path: string, opts: RequestInit = {}): Promise<T> {
  const isForm = !!(opts.body as { [NO_JSON]?: true } | undefined)?.[NO_JSON]
  const headers: Record<string, string> = { ...(opts.headers as Record<string, string> || {}) }
  if (!isForm) headers['Content-Type'] = 'application/json'
  const res = await fetch(path, { credentials: 'same-origin', ...opts, headers })
  if (res.status === 401) throw Object.assign(new Error('unauthorized'), { status: 401 })
  if (!res.ok) {
    let msg = res.statusText
    try { msg = (await res.json()).error || msg } catch { /* ignore */ }
    throw Object.assign(new Error(msg), { status: res.status })
  }
  if (res.status === 204) return undefined as T
  return res.json() as Promise<T>
}

export const api = {
  setupStatus: () => req<{ initialized: boolean; libraries: Library[] | null }>('/api/v1/setup/status', { cache: 'no-store' }),
  setup: (body: unknown) => req<{ user: User; libraries: Library[] }>('/api/v1/setup', { method: 'POST', body: JSON.stringify(body) }),
  login: (username: string, password: string, device: string) => req<User>('/api/v1/auth/login', { method: 'POST', body: JSON.stringify({ username, password, device }) }),
  logout: () => req('/api/v1/auth/logout', { method: 'POST' }),
  me: () => req<User>('/api/v1/me'),
  patchMe: (body: Record<string, unknown>) => req<User>('/api/v1/me', { method: 'PATCH', body: JSON.stringify(body) }),
  apiKeys: () => req<{ id: number; name: string; prefix: string; createdAt: number; lastUsedAt: number | null }[]>('/api/v1/me/api-keys'),
  changePassword: (oldPassword: string, newPassword: string) =>
    req<{ status: string }>('/api/v1/me/password', { method: 'POST', body: JSON.stringify({ oldPassword, newPassword }) }),
  refreshSubsonicCredentials: (password: string) =>
    req<{ status: string }>('/api/v1/me/subsonic-credentials', { method: 'POST', body: JSON.stringify({ password }) }),
  createApiKey: (name: string) => req<{ key: string; name: string }>('/api/v1/me/api-keys', { method: 'POST', body: JSON.stringify({ name }) }),
  revokeApiKey: (id: number) => req(`/api/v1/me/api-keys/${id}`, { method: 'DELETE' }),

  collections: (params: Record<string, string | number | undefined>) => {
    const q = new URLSearchParams()
    Object.entries(params).forEach(([k, v]) => { if (v !== undefined && v !== '') q.set(k, String(v)) })
    return req<{ items: Collection[] | null; total: number }>(`/api/v1/collections?${q}`)
  },
  collection: (id: number) => req<Collection>(`/api/v1/collections/${id}`),
  collectionGroups: (groupBy: 'series' | 'author' | 'narrator' | 'artist', contentType: 'music' | 'audiobook' = 'audiobook') =>
    req<{ name: string; count: number; artworkId?: number; position?: number }[]>(`/api/v1/collections/groups?groupBy=${groupBy}&contentType=${contentType}`),
  recent: (limit = 20) => req<{ collection: Collection; positionSec: number; chapterIndex: number; completed: boolean; updatedAt: number; contentType: ContentType }[]>(`/api/v1/recent?limit=${limit}`),
  allItems: (limit = 500, offset = 0) => req<{ items: MediaItem[]; total: number }>(`/api/v1/media-items?contentType=music&limit=${limit}&offset=${offset}`),
  search: (q: string) => req<{ collections: Collection[] | null; books: Collection[] | null; mediaItems: MediaItem[] | null }>(`/api/v1/search?q=${encodeURIComponent(q)}`),
  scanStatus: () => req<ScanState[]>('/api/v1/scan/status'),
  scanLibrary: (id: number, mode = 'incremental') => req(`/api/v1/libraries/${id}/scan?mode=${mode}`, { method: 'POST' }),
  libraries: () => req<Library[]>('/api/v1/libraries'),
  addLibrary: (body: { name: string; path: string; contentType: string }) => req<Library>('/api/v1/libraries', { method: 'POST', body: JSON.stringify(body) }),
  patchLibrary: (id: number, body: { name?: string; path?: string; contentType?: string }) => req<Library>(`/api/v1/libraries/${id}`, { method: 'PATCH', body: JSON.stringify(body) }),
  deleteLibrary: (id: number) => req<{ ok: boolean }>(`/api/v1/libraries/${id}`, { method: 'DELETE' }),

  progress: (cid: number) => req<Progress | null>(`/api/v1/me/progress/${cid}`),
  putProgress: (cid: number, body: unknown) => req<{ ok: boolean }>(`/api/v1/me/progress/${cid}`, { method: 'PUT', body: JSON.stringify(body) }),
  beaconProgress: (cid: number, body: unknown, token: string) => {
    const blob = new Blob([JSON.stringify(body)], { type: 'application/json' })
    navigator.sendBeacon(`/api/v1/me/progress/beacon?collectionId=${cid}&u=${encodeURIComponent(token.split(':')[0])}&t=${encodeURIComponent(token.split(':')[1] || '')}`, blob)
  },
  recordPlay: (body: { mediaItemId: number; collectionId: number; contentType: ContentType }) =>
    req('/api/v1/me/play', { method: 'POST', body: JSON.stringify(body) }),
  bookmarks: (cid: number) => req<{ id: number; positionSec: number; comment: string; createdAt: number }[]>(`/api/v1/me/bookmarks?collectionId=${cid}`),
  createBookmark: (body: unknown) => req<{ id: number }>('/api/v1/me/bookmarks', { method: 'POST', body: JSON.stringify(body) }),
  deleteBookmark: (id: number) => req(`/api/v1/me/bookmarks/${id}`, { method: 'DELETE' }),
  myFavoriteItems: (limit = 200) => req<MediaItem[]>(`/api/v1/me/favorites?limit=${limit}`),
  isFavorite: (type: 'collection' | 'media_item', id: number) => req<{ favorite: boolean }>(`/api/v1/me/favorite/${type}/${id}`),
  favorite: (type: 'collection' | 'media_item', id: number, favorite: boolean) =>
    req(`/api/v1/me/favorite/${type}/${id}`, { method: 'PUT', body: JSON.stringify({ favorite }) }),
  savePlayback: (body: unknown) => req('/api/v1/me/playback', { method: 'PUT', body: JSON.stringify(body) }),
  loadPlayback: () => req<PlaybackState | null>('/api/v1/me/playback'),
  nowPlaying: () => req('/api/v1/me/nowplaying', { method: 'PUT', body: JSON.stringify({}) }),

  streamURL: (itemId: number, params: Record<string, string | number> = {}) => {
    const q = new URLSearchParams()
    Object.entries(params).forEach(([k, v]) => q.set(k, String(v)))
    return `/api/v1/stream/${itemId}?${q}`
  },
  bookStreamURL: (cid: number, params: Record<string, string | number> = {}) => {
    const q = new URLSearchParams()
    Object.entries(params).forEach(([k, v]) => q.set(k, String(v)))
    return `/api/v1/stream/book/${cid}?${q}`
  },
  artworkURL: (cid: number, size = 'medium') => `/api/v1/artwork/${cid}?size=${size}`,

  // 歌单（PLS-01/02）
  playlists: () => req<Playlist[]>('/api/v1/playlists'),
  createPlaylist: (name: string, rules?: SmartRules) => req<{ id: number }>('/api/v1/playlists', { method: 'POST', body: JSON.stringify({ name, rules }) }),
  getPlaylist: (id: number) => req<{ playlist: Playlist; items: MediaItem[] }>(`/api/v1/playlists/${id}`),
  patchPlaylist: (id: number, body: Record<string, unknown>) => req(`/api/v1/playlists/${id}`, { method: 'PATCH', body: JSON.stringify(body) }),
  deletePlaylist: (id: number) => req(`/api/v1/playlists/${id}`, { method: 'DELETE' }),
  addPlaylistTracks: (id: number, mediaItemIds: number[]) =>
    req(`/api/v1/playlists/${id}/tracks`, { method: 'POST', body: JSON.stringify({ mediaItemIds }) }),
  importPlaylistM3U: (id: number, text: string) =>
    req<{ added: number }>(`/api/v1/playlists/${id}/import.m3u`, { method: 'POST', body: text, headers: { 'Content-Type': 'audio/x-mpegurl' } }),
  removePlaylistTrack: (id: number, itemId: number) => req(`/api/v1/playlists/${id}/tracks/${itemId}`, { method: 'DELETE' }),
  reorderPlaylist: (id: number, mediaItemIds: number[]) => req(`/api/v1/playlists/${id}/order`, { method: 'PUT', body: JSON.stringify({ mediaItemIds }) }),

  // 分享链接（USR-05）
  createShare: (body: { kind: 'playlist' | 'collection'; itemId: number; password?: string; ttlSeconds?: number; previewSecs?: number }) =>
    req<{ token: string; url: string }>('/api/v1/me/shares', { method: 'POST', body: JSON.stringify(body) }),
  myShares: () => req<ShareLink[]>('/api/v1/me/shares'),
  revokeShare: (token: string) => req(`/api/v1/me/shares/${token}`, { method: 'DELETE' }),
  shareMeta: (token: string, password?: string) =>
    req<ShareMeta>(`/api/v1/s/${token}/meta${password ? `?p=${encodeURIComponent(password)}` : ''}`),
  shareStreamURL: (token: string, itemId: number, password?: string) =>
    `/api/v1/s/${token}/stream/${itemId}${password ? `?p=${encodeURIComponent(password)}` : ''}`,
  shareArtworkURL: (token: string, cid: number, password?: string) =>
    `/api/v1/s/${token}/artwork/${cid}${password ? `?p=${encodeURIComponent(password)}` : ''}`,

  // 电台/混搭（BRS-08）
  radio: (seed: RadioSeed, nonce?: string, limit?: number) =>
    req<{ items: MediaItem[]; nonce: string }>('/api/v1/radio', { method: 'POST', body: JSON.stringify({ seed, nonce, limit }) }),

  // 用户管理（USR-01/03/08）
  users: () => req<User[]>('/api/v1/users'),
  createUser: (body: { username: string; password: string; name?: string; isAdmin?: boolean; libraryIds?: number[] }) =>
    req<User>('/api/v1/users', { method: 'POST', body: JSON.stringify(body) }),
  patchUser: (id: number, body: Record<string, unknown>) => req<User>(`/api/v1/users/${id}`, { method: 'PATCH', body: JSON.stringify(body) }),
  deleteUser: (id: number) => req(`/api/v1/users/${id}`, { method: 'DELETE' }),
  resetUserProgress: (id: number) => req(`/api/v1/users/${id}/reset-progress`, { method: 'POST' }),

  // 评分（BRS-02/03）
  setRating: (type: 'collection' | 'media_item', id: number, stars: number) =>
    req(`/api/v1/me/rating/${type}/${id}`, { method: 'PUT', body: JSON.stringify({ stars }) }),

  // 统计（BRS-13 / ABD-17）
  stats: (days = 30) => req<UserStats>(`/api/v1/me/stats?days=${days}`),
  history: (limit = 50) => req<HistoryItem[]>(`/api/v1/me/history?limit=${limit}`),

  // 刮削（LIB-06/10、ABD-14）
  enrichStatus: () => req<{ enabled: boolean; musicProvider: string; bookProvider: string; fetchCover: boolean; total: number; enriched: number; missingCover: number }>('/api/v1/enrich/status'),
  enrichCollection: (id: number, force = false) => req<EnrichResult>(`/api/v1/enrich/collection/${id}?force=${force ? 1 : 0}`, { method: 'POST' }),
  enrichBatch: (body: { contentType?: string; onlyMissing?: boolean; limit?: number }) =>
    req<{ processed: number; results: EnrichResult[] }>('/api/v1/enrich/batch', { method: 'POST', body: JSON.stringify(body) }),
  setEnrichSettings: (body: { enabled?: boolean; musicProvider?: string; bookProvider?: string; fetchCover?: boolean }) =>
    req<{ enabled: boolean; musicProvider: string; bookProvider: string; fetchCover: boolean }>('/api/v1/enrich/settings', { method: 'PATCH', body: JSON.stringify(body) }),

  // 下载（PLA-10）
  downloadCollectionURL: (id: number) => `/api/v1/download/collection/${id}`,
  downloadPlaylistURL: (id: number) => `/api/v1/download/playlist/${id}`,

  // 歌词（LYR-01/02）
  // 播放样式插件管理（PLG-01~16）
  plugins: () => req<PluginRecord[]>('/api/v1/player-plugins'),
  pluginIndex: () => req<PluginIndex>('/api/v1/player-plugin-index'),
  installPlugin: (file: File, conflict: 'error' | 'replace' = 'error') => {
    const fd = new FormData(); fd.append('file', file)
    return req<PluginRecord>(`/api/v1/player-plugins/install?conflict=${conflict}`, { method: 'POST', body: bodyInit(fd) })
  },
  installPluginURL: (url: string, conflict: 'error' | 'replace' = 'error') =>
    req<PluginRecord>('/api/v1/player-plugins/install', { method: 'POST', body: JSON.stringify({ url, conflict }) }),
  uninstallPlugin: (id: string) => req<{ ok: boolean }>(`/api/v1/player-plugins/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  setPluginEnabled: (id: string, enabled: boolean) =>
    req<{ ok: boolean }>(`/api/v1/player-plugins/${encodeURIComponent(id)}/${enabled ? 'enable' : 'disable'}`, { method: 'POST' }),
  rollbackPlugin: (id: string) =>
    req<PluginRecord>(`/api/v1/player-plugins/${encodeURIComponent(id)}/rollback`, { method: 'POST' }),
  // 配置同步与锁定（PLG-11 / PLG-12）
  pluginConfigStatus: () => req<{ syncEnabled: boolean }>('/api/v1/player-plugin-config/status'),
  getPluginConfig: (id: string) => req<PluginConfigState>(`/api/v1/player-plugins/${encodeURIComponent(id)}/config`),
  putPluginConfig: (id: string, patch: Record<string, unknown>) =>
    req<PluginConfigState>(`/api/v1/player-plugins/${encodeURIComponent(id)}/config`, { method: 'PUT', body: JSON.stringify(patch) }),
  importPluginConfig: (id: string, full: Record<string, unknown>) =>
    req<PluginConfigState>(`/api/v1/player-plugins/${encodeURIComponent(id)}/config/import`, { method: 'POST', body: JSON.stringify(full) }),
  lockPluginConfig: (id: string, key: string, value: unknown) =>
    req<{ ok: boolean }>(`/api/v1/player-plugins/${encodeURIComponent(id)}/lock/${encodeURIComponent(key)}`, { method: 'PUT', body: JSON.stringify({ value }) }),
  unlockPluginConfig: (id: string, key: string) =>
    req<{ ok: boolean }>(`/api/v1/player-plugins/${encodeURIComponent(id)}/lock/${encodeURIComponent(key)}`, { method: 'DELETE' }),

  lyrics: (itemId: number) => req<Lyrics>(`/api/v1/me/lyrics/${itemId}`).catch((e) => (e.status === 404 ? null : Promise.reject(e))),
  lyricsOffset: (itemId: number, deltaMs: number) =>
    req(`/api/v1/me/lyrics/${itemId}/offset`, { method: 'PUT', body: JSON.stringify({ deltaMs }) }),
}

export interface Facet { name: string; count: number; seconds: number }
export interface DailyPoint { day: string; seconds: number }
export interface UserStats {
  musicPlays: number; musicSeconds: number; booksStarted: number; booksFinished: number; booksTotal: number
  listenedSeconds: number; remainingSeconds: number; completionRate: number
  topAuthors: Facet[] | null; topSeries: Facet[] | null; daily: DailyPoint[] | null
  thisYear: { year: number; booksFinished: number; totalHours: number }
  inProgress: { id: number; title: string; authors?: string[]; narrators?: string[]; series?: string
    artworkItemId?: number; durationTotal: number; positionSec: number; remainingSec: number
    percent: number; updatedAt: number }[] | null
  dailyAvgSeconds: number; etaDays: number
  // 音乐板块统计
  topArtists: Facet[] | null; topAlbums: Facet[] | null; topTracks: Facet[] | null
  musicDaily: DailyPoint[] | null
  musicYear: { year: number; plays: number; artists: number; albums: number; tracks: number; totalHours: number }
}
export interface EnrichResult {
  collectionId: number; title: string; matched: boolean; provider?: string
  confidence?: number; fieldsFilled?: string[]; coverSaved: boolean; error?: string
}
export interface HistoryItem { mediaItemId: number; title: string; artist: string; collectionId: number; contentType: ContentType; playedAt: number; hasArtwork?: boolean }
export interface ShareLink { token: string; kind: string; itemId: number; url: string; hasPassword: boolean; expiresAt: number; previewSecs: number; enabled: boolean; accesses: number; lastAccessAt: number; createdAt: number }
export interface ShareMeta {
  kind: 'playlist' | 'collection'; title: string; artist?: string; contentType?: ContentType; synopsis?: string
  previewSecs: number; listenOnly: boolean; items?: { id: number; title: string; artist?: string; durationSec: number; contentType?: ContentType }[]
  chapters?: Chapter[]; note?: string
}
export interface RadioSeed { artist?: string; genre?: string; albumId?: number; favorite?: boolean; recent?: boolean }
export interface Playlist {
  id: number; userId: number; name: string; isSmart: boolean; rules?: string; isPublic: boolean
  numTracks: number; durationSec: number; createdAt: number; updatedAt: number
  coverArtworkId?: number
}
export type SmartFields = 'genre' | 'artist' | 'albumArtist' | 'title' | 'year' | 'format' | 'codec' | 'bitrate' | 'sampleRate' | 'favorite' | 'played' | 'playCount' | 'addedInDays' | 'contentType'
export interface SmartRule { field: string; op: string; value: string }
export interface SmartRules { op?: string; matchAll?: SmartRule[]; matchAny?: SmartRule[] }
export interface LyricsLine { startMs: number; text: string; words?: { startMs: number; text: string }[] }
export interface Lyrics { title?: string; artist?: string; offsetMs: number; lines: LyricsLine[]; plain?: string; synced: boolean }

export interface PlaybackState {
  source: 'queue' | 'book'
  queue: { mediaItemId: number; collectionId: number; contentType: ContentType; title: string; artist: string; durationSec?: number }[]
  currentIndex: number
  shuffle: boolean; repeat: 'off' | 'all' | 'one'
  bookCollectionId: number; bookChapterIndex: number
  positionSec: number; playing: boolean; rate: number; updatedAt: number
}

// 时长本地化（VIS-05：40 小时 12 分 / 40:12:00）
export function fmtDuration(sec: number, long = false): string {
  if (!Number.isFinite(sec) || sec < 0) return long ? '未知时长' : '--:--'
  sec = Math.round(sec)
  const h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), s = sec % 60
  const pad = (n: number) => String(n).padStart(2, '0')
  if (long) {
    if (h > 0) return `${h} 小时 ${m} 分`
    if (m > 0) return `${m} 分 ${s} 秒`
    return `${s} 秒`
  }
  return h > 0 ? `${h}:${pad(m)}:${pad(s)}` : `${m}:${pad(s)}`
}
