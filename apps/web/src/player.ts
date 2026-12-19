// 播放器状态机：音乐皮肤 / 有声书皮肤共享同一状态（PLA-14）。
// 服务端权威进度（ABD-04）：每 10 秒 PUT；切后台/关页 sendBeacon。
import { create } from 'zustand'
import { api, type Chapter, type Collection, type ContentType, type Lyrics, type LyricsLine, type MediaItem, type PlaybackState, type Progress, type RadioSeed } from './api'
import { probeFormat, isCarEnvironment } from './mediaEnv'

let audio: HTMLAudioElement | null = null
let loadToken = 0        // 音频加载版本号：切歌时递增，旧加载的异步回调一律作废（防竞态）
let expectedSrc = ''     // 当前应播流的 URL：error 事件据此丢弃旧流 abort（防误伤新曲）
let bookDefaultRate = 1  // ABD-05：用户级默认听书倍速（登录/设置变更后由 App 同步）
// PLA-08 交叉淡入淡出（仅音乐、手动切歌时启用；0=关闭）
let crossfadeSec = 0
// ABD-05：浏览器是否支持 preservesPitch（不支持时走服务端 atempo 转码后备）
let preservesPitchSupported = true
let serverTempo = 0 // 服务端 atempo 倍速（0=不用）
let xfadeToken = 0
// PLA-13：多设备队列接力——服务端 playback 的 updatedAt 时间戳（秒）
let lastRemoteUpdatedAt = 0
let relayTimer: number | null = null
let lastLocalWriteAt = 0     // 本地刚写入的时间，避免把"自己的写入"当作远程变更
let carLyrics: Lyrics | null = null      // 车机歌词缓存（天际屏逐行显示）
// ABD-08 跳过空白：Web Audio 分析链（仅在书态启用）
let audioCtx: AudioContext | null = null
let analyser: AnalyserNode | null = null
let gainNode: GainNode | null = null         // PLA-07 ReplayGain 应用
let rgMode: 'off' | 'track' | 'album' = 'off'
let rgPreGainDb = 0
let silenceBuf: Uint8Array<ArrayBuffer> | null = null
let silenceTimer: number | null = null
let silenceSince = 0                     // 连续静音起始时间戳（ms）
let skipEnabled = false                  // 用户开关（来自 /me.silenceSkipSec>0）
let skipThresholdDb = -50
let skipMinSec = 3
let carLyricsItemId = 0                  // 歌词对应的曲目 id
let carLyricTitle = ''                   // 当前推送到 mediaSession.title 的歌词行
let carLyricStartAt = 0                  // 车机歌词推送起始时间（前 5 秒显示歌名）
// 心动模式：红心原曲 + 相似曲交替的无限队列（红心池在开启时拉取一次，续池时轮转）
let heartbeatFavs: MediaItem[] = []
let heartbeatCursor = 0
let heartbeatStarting = false // playQueue 由心动模式内部调用时，勿清除心跳标记

// 由 App 在加载用户/设置变更后同步默认倍速（不触发持久化，仅影响后续打开的书）。
export function syncUserPrefs(prefs: { bookDefaultRate?: number }): void {
  if (prefs.bookDefaultRate && prefs.bookDefaultRate >= 0.5 && prefs.bookDefaultRate <= 3.5) {
    bookDefaultRate = prefs.bookDefaultRate
  }
}
let progressTimer: number | null = null
let objectSeq = 0
const now = () => Math.floor(Date.now() / 1000)

export interface PlayerState {
  ready: boolean
  contentType: ContentType
  book: Collection | null
  chapters: Chapter[]
  items: MediaItem[]
  queue: PlaybackState['queue']
  queueIndex: number
  currentItem: MediaItem | null
  // 当前专辑/集合标题：MediaSession 的 album 字段用（系统 UI 如车机天际屏会展示）
  collectionTitle: string
  playing: boolean
  positionSec: number   // 书：全局秒；音乐：曲目内秒
  durationSec: number
  bufferedSec: number
  rate: number
  volume: number
  muted: boolean
  sleepAt: number | null      // 绝对秒（书：内容位置）
  sleepEndOfChapter: boolean
  expanded: boolean           // FLS 全屏播放页
  theater: boolean            // 影院态
  error: string | null
  shuffle: boolean
  shuffleOrder: number[]   // 打乱后的队列索引顺序（shuffle 开启时有效）
  repeat: 'off' | 'all' | 'one'
  radioNonce?: string
  heartbeatActive: boolean   // 心动模式：红心原曲与相似曲交替播放

  init: () => Promise<void>
  playCollection: (c: Collection, fromId?: number, playBook?: boolean) => Promise<void>
  playQueue: (items: MediaItem[], index: number) => void
  playRandom: (scope: 'global' | 'collection' | 'playlist', scopeId?: number) => Promise<void>
  refillQueue: () => Promise<boolean>
  startRadio: (seed: RadioSeed, refresh?: boolean) => Promise<void>
  radioSeed: RadioSeed | null
  startHeartbeat: () => Promise<void>
  stopHeartbeat: () => void
  toggle: () => Promise<void>
  nextTrack: () => Promise<void>
  prevTrack: () => Promise<void>
  nextChapter: () => Promise<void>
  prevChapter: () => Promise<void>
  seek: (sec: number) => Promise<void>
  skipBy: (sec: number) => Promise<void>
  setRate: (r: number) => Promise<void>
  setVolume: (v: number) => void
  toggleShuffle: () => void
  cycleRepeat: () => void
  cyclePlayMode: () => void
  setPlayMode: (mode: 'off' | 'all' | 'one' | 'shuffle') => void
  setSleep: (atSec: number | null, endOfChapter?: boolean) => void
  openFLS: (v: boolean) => void
  toggleTheater: () => void
  queueAddNext: (items: MediaItem[]) => void
  jumpTo: (index: number) => Promise<void>
  queueRemove: (index: number) => void
  queueClear: () => void
  queueReorder: (from: number, to: number) => void
  stop: () => void
}

// ABD-08：静音跳过的 Web Audio 分析链。仅在书态且开关打开时建立。
function ensureSilenceAnalyser(a: HTMLAudioElement): AnalyserNode | null {
  try {
    if (!audioCtx) {
      const Ctx = window.AudioContext || (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext
      if (!Ctx) return null
      audioCtx = new Ctx()
      const src = audioCtx.createMediaElementSource(a)
      analyser = audioCtx.createAnalyser()
      analyser.fftSize = 2048
      analyser.smoothingTimeConstant = 0.4
      gainNode = audioCtx.createGain() // PLA-07：ReplayGain + 前置增益
      gainNode.gain.value = 1
      src.connect(gainNode)
      gainNode.connect(analyser)
      analyser.connect(audioCtx.destination) // 仍需连到输出，否则无声
      silenceBuf = new Uint8Array(new ArrayBuffer(analyser.fftSize))
    }
    return analyser
  } catch { return null } // 跨域/CSP 等失败则静默降级
}

// 当前音量（dBFS 近似）：用时域 RMS 估算
function currentDb(an: AnalyserNode): number {
  if (!silenceBuf) return 0
  an.getByteTimeDomainData(silenceBuf)
  let sum = 0
  for (let i = 0; i < silenceBuf.length; i++) {
    const v = (silenceBuf[i] - 128) / 128
    sum += v * v
  }
  const rms = Math.sqrt(sum / silenceBuf.length)
  if (rms <= 1e-7) return -100
  return 20 * Math.log10(rms)
}

// 启动/停止静音检测循环（每 200ms 采样一次）
function startSilenceWatch(get: () => PlayerState, set: (p: Partial<PlayerState>) => void) {
  stopSilenceWatch()
  if (!skipEnabled || skipMinSec <= 0) return
  const a = ensureAudio()
  const an = ensureSilenceAnalyser(a)
  if (!an) return
  silenceSince = 0
  silenceTimer = window.setInterval(() => {
    const st = get()
    if (!st.playing || st.contentType !== 'audiobook' || !a.duration || !Number.isFinite(a.duration)) { silenceSince = 0; return }
    const db = currentDb(an)
    if (db < skipThresholdDb) {
      if (silenceSince === 0) silenceSince = Date.now()
      else if (Date.now() - silenceSince >= skipMinSec * 1000) {
        // 连续静音达标 → 前跳一小段（0.8s），持续跳过直到有声
        const next = Math.min(a.duration - 0.5, a.currentTime + 0.8)
        if (next > a.currentTime) {
          a.currentTime = next
          set({ positionSec: bookAnchor + next })
        }
        silenceSince = Date.now() // 重置计时，继续检测
      }
    } else {
      silenceSince = 0
    }
  }, 200)
}

function stopSilenceWatch() {
  if (silenceTimer !== null) { clearInterval(silenceTimer); silenceTimer = null }
  silenceSince = 0
}

// PLA-07：ReplayGain 应用（track/album 模式 + 前置增益）。
// gain = 10^(dB/20)，并按 peak 限制，防止削波。
export function applyReplayGain(mode: 'off' | 'track' | 'album', preGainDb: number): void {
  rgMode = mode
  rgPreGainDb = preGainDb
  if (gainNode) gainNode.gain.value = 1
  void applyReplayGainForCurrent()
}

// 根据当前曲目的 ReplayGain 值计算并设置增益（PLA-07）。
async function applyReplayGainForCurrent(): Promise<void> {
  if (rgMode === 'off' || !gainNode) return
  const st = usePlayer.getState()
  const item = st.currentItem
  if (!item) return
  // 从曲目详情取 ReplayGain（列表接口不含）
  let gainDb: number | undefined
  let peak: number | undefined
  try {
    const c = await api.collection(item.collectionId).catch(() => null)
    const it = c?.items?.find((i) => i.id === item.id)
    if (it) {
      if (rgMode === 'track') { gainDb = it.replayGainTrackGain; peak = it.replayGainTrackPeak }
      else { gainDb = it.replayGainAlbumGain; peak = it.replayGainAlbumPeak }
    }
  } catch { return }
  if (gainDb === undefined) { gainNode.gain.value = 1; return }
  let g = Math.pow(10, (gainDb + rgPreGainDb) / 20)
  if (peak !== undefined && peak > 0) g = Math.min(g, 0.98 / peak) // 防削波
  gainNode.gain.value = Math.max(0, Math.min(4, g))
}

// PLA-08：交叉淡入淡出秒数（0=关闭，1–12 秒）。设备级偏好存 localStorage。
export function syncCrossfade(sec: number): void {
  crossfadeSec = Math.max(0, Math.min(12, sec || 0))
}

// 由 App 在加载用户设置后同步（silenceSkipSec<=0 表示关闭）
export function syncSilencePrefs(prefs: { silenceSkipDb?: number; silenceSkipSec?: number }): void {
  const sec = Number(prefs.silenceSkipSec ?? 0)
  skipEnabled = sec > 0
  skipMinSec = sec
  if (typeof prefs.silenceSkipDb === 'number') skipThresholdDb = prefs.silenceSkipDb
  if (!skipEnabled) stopSilenceWatch()
}

function ensureAudio(): HTMLAudioElement {
  if (!audio) {
    audio = new Audio()
    audio.preload = 'auto'
    // ABD-05：探测 preservesPitch 支持（老 Android WebView / 车机常不支持）
    preservesPitchSupported = 'preservesPitch' in audio || 'mozPreservesPitch' in audio || 'webkitPreservesPitch' in audio

    audio.addEventListener('timeupdate', onTick)
    audio.addEventListener('ended', onEnded)
    audio.addEventListener('error', () => {
      // B：切歌时旧流 abort 的 error 会异步迟到，必须按 src 判定是否"当前应播流"。
      // 只有 error 来自当前 src 才重置状态，避免误把新曲打成暂停/错误。
      const a = audio
      if (!a || (expectedSrc && a.src !== expectedSrc)) return
      if (usePlayer.getState().error === null) usePlayer.setState({ error: '播放出错：流可能已断开', playing: false })
    })
    audio.addEventListener('waiting', () => usePlayer.setState({ error: null }))
  }
  return audio
}

// Fisher-Yates 打乱，当前曲固定在首位（保证"随机播放"从当前曲开始连续随机）
function shuffledIndices(len: number, current: number): number[] {
  if (len <= 0) return [] // 空队列：生成空顺序，避免 nextTrack 取 undefined 卡死
  const arr = Array.from({ length: len }, (_, i) => i)
  for (let i = arr.length - 1; i > 1; i--) {
    const j = Math.floor(Math.random() * (i + 1))
    ;[arr[i], arr[j]] = [arr[j], arr[i]]
  }
  // 把当前曲挪到首位
  const ci = arr.indexOf(current)
  if (ci > 0) { arr.splice(ci, 1); arr.unshift(current) }
  return arr
}

// 心动模式：把「红心原曲」和「相似曲」交替排成一段队列，强调发现性。
// 每首红心曲轮转作锚点，配一种发现策略（轮换）：
//   pass 0 同艺术家（熟悉）、pass 1 同流派跨艺术家（发现）、pass 2 全局惊喜（探索）；
// 这样既保留"自己加过心的歌"，又能持续推荐没听过的相似/跨界曲目。
// nonce 留空让服务端每次换一批，续池时不会重复上一批。
async function buildHeartbeatBatch(favs: MediaItem[], count: number, exclude: Set<number>): Promise<MediaItem[]> {
  if (!favs.length) return []
  const out: MediaItem[] = []
  const seen = new Set(exclude)
  const maxPass = 3
  for (let n = 0; n < count && heartbeatCursor < favs.length * maxPass; n++) {
    const anchorIdx = heartbeatCursor % favs.length
    const pass = Math.floor(heartbeatCursor / favs.length) % maxPass
    const fav = favs[anchorIdx]
    heartbeatCursor++
    // 红心原曲（排除已在队列里的）
    if (!seen.has(fav.id)) { out.push(fav); seen.add(fav.id); if (out.length >= count) break }
    // 按当前策略取相似曲（服务端已排除种子本身）
    let seed: RadioSeed | null = null
    if (pass === 0 && fav.artist) seed = { artist: fav.artist }
    else if (pass === 1 && fav.genres?.length) seed = { genre: fav.genres[0] }
    else if (pass === 2) seed = {} // 全局热门 + 随机，发现性最强
    if (!seed) continue
    const r = await api.radio(seed, undefined, 8).catch(() => null)
    const sim = (r?.items || []).filter((i) => !seen.has(i.id)) as MediaItem[]
    for (const s of sim) {
      if (out.length >= count) break
      out.push(s); seen.add(s.id)
    }
  }
  return out
}

export const usePlayer = create<PlayerState>((set, get) => ({
  ready: false,
  contentType: 'music',
  book: null, chapters: [], items: [],
  queue: [], queueIndex: -1, currentItem: null, collectionTitle: '',
  playing: false, positionSec: 0, durationSec: 0, bufferedSec: 0,
  rate: 1, volume: 1, muted: false,
  sleepAt: null, sleepEndOfChapter: false,
  expanded: false, theater: false, error: null,
  shuffle: false, shuffleOrder: [], repeat: 'off',
  radioSeed: null,
  heartbeatActive: false,

  // 电台：种子 → 无限队列（PLA-04 队列语义；仅音乐 ABD-11；队列尾部自动续池 BRS-08）
  startRadio: async (seed, refresh) => {
    heartbeatFavs = []; heartbeatCursor = 0
    set({ heartbeatActive: false })
    set({ radioSeed: seed, book: null, contentType: 'music' })
    const res = await api.radio(seed, refresh ? undefined : get().radioNonce || undefined, 80)
    const items = res.items || []
    if (!items.length) { set({ error: '电台暂时没有内容' }); return }
    set({ radioNonce: res.nonce })
    get().playQueue(items, 0)
  },

  // 心动模式：拉红心池，红心原曲 + 同艺术家相似曲交替播放，队列尾部自动续池。
  startHeartbeat: async () => {
    if (get().heartbeatActive) { get().stopHeartbeat(); return }
    const favs = (await api.myFavoriteItems(200).catch(() => [])) as MediaItem[]
    const music = favs.filter((i) => !i.protected)
    if (!music.length) { set({ error: '还没有红心歌曲，先点几颗心吧' }); return }
    heartbeatFavs = music; heartbeatCursor = 0
    const batch = await buildHeartbeatBatch(music, 20, new Set())
    if (!batch.length) { set({ error: '心动模式暂时没有可播放的歌曲' }); return }
    set({ radioSeed: null, heartbeatActive: true, shuffle: false, repeat: 'off' })
    heartbeatStarting = true
    get().playQueue(batch, 0)
    heartbeatStarting = false
  },
  stopHeartbeat: () => {
    heartbeatFavs = []; heartbeatCursor = 0
    set({ heartbeatActive: false })
  },

  init: async () => {
    // FLS-05：音量持久化（设备级偏好）
    try {
      // 注意：Number(null)===0，无存储值时必须保持默认 1（100%），否则误设为 0%
      const raw = localStorage.getItem('sonrai:volume')
      if (raw !== null) {
        const v = Number(raw)
        if (v >= 0 && v <= 1) { ensureAudio().volume = v; set({ volume: v, muted: v === 0 }) }
      }
    } catch { /* ignore */ }
    const st = await api.loadPlayback().catch(() => null)
    if (st) {
      if (st.source === 'book' && st.bookCollectionId) {
        const c = await api.collection(st.bookCollectionId).catch(() => null)
        if (c) await get().playCollection(c, undefined, true)
        ensureAudio().pause()
        set({ playing: false, positionSec: st.positionSec || 0, rate: st.rate || 1 })
      } else if (st.queue?.length) {
        set({ queue: st.queue, queueIndex: st.currentIndex || 0, shuffle: st.shuffle, repeat: st.repeat as 'off' | 'all' | 'one' })
        const q = st.queue[st.currentIndex || 0]
        if (q) {
          const items = (await api.collection(q.collectionId).catch(() => null))?.items || []
          const it = items.find((i) => i.id === q.mediaItemId)
          if (it) {
            set({ currentItem: it, contentType: it.contentType, items, positionSec: st.positionSec || 0 })
            // 关键：恢复会话后必须重新绑定 audio.src，否则 UI 显示"正在播放"但 src 为空，
            // 点播放无声（车机首屏默认即播放页，此问题在车机必现）。只加载源，不自动播放。
            await loadQueueItem(set, get, false)
            persist(get())
          }
        }
      }
    }
    // PLA-13：记录当前服务端时间戳并启动接力轮询（避免把首启状态当作远程变更）
    const cur = await api.loadPlayback().catch(() => null)
    lastRemoteUpdatedAt = cur?.updatedAt || 0
    startRelayWatch()
    // 页面隐藏时释放后台轮询，回到前台再恢复（P1-8）
    document.addEventListener('visibilitychange', () => {
      if (document.hidden) stopBackgroundTimers()
      else if (usePlayer.getState().queue.length || usePlayer.getState().book) {
        startProgressLoop(usePlayer.setState, usePlayer.getState)
        startRelayWatch()
      }
    })
    set({ ready: true })
  },

  playCollection: async (c, fromId, playBook) => {
    heartbeatFavs = []; heartbeatCursor = 0
    if (get().heartbeatActive) set({ heartbeatActive: false })
    const full = await api.collection(c.id)
    const isBook = full.contentType === 'audiobook' && playBook !== false
    set({ book: isBook ? full : null, chapters: full.chapters || [], items: full.items || [],
      contentType: full.contentType, error: null, collectionTitle: full.title || c.title || '' })
    if (isBook) {
      const prog = full.progress
      const pos = prog && !prog.completed ? prog.positionSec : 0
      await loadBookAudio(full, pos, set, get)
      // ABD-05：按书记忆速度——用用户默认倍速（setRate 切档时会写回服务端，下次同步生效）
      const rate = bookDefaultRate
      ensureAudio().playbackRate = rate
      set({ rate })
      await ensureAudio().play().catch(() => set({ error: '浏览器阻止自动播放，请再次点击播放' }))
      set({ playing: true })
      mediaSessionBook(full, get().positionSec, get())
      persist(get())
      startProgressLoop(set, get)
      startSilenceWatch(get, set) // ABD-08：书态静音跳过
    } else {
      const items = full.items || []
      if (!items.length) return
      const idx = Math.max(0, items.findIndex((i) => i.id === fromId))
      set({ items, queue: items.map((i) => ({ mediaItemId: i.id, collectionId: c.id, contentType: c.contentType, title: i.title, artist: i.artist, durationSec: i.durationSec })), queueIndex: idx, book: null })
      void loadQueueItem(set, get)
      startProgressLoop(set, get)
    }
  },

  playQueue: (items, index) => {
    if (!heartbeatStarting && get().heartbeatActive) { heartbeatFavs = []; heartbeatCursor = 0; set({ heartbeatActive: false }) }
    const q = items.map((i) => ({ mediaItemId: i.id, collectionId: i.collectionId, contentType: i.contentType, title: i.title, artist: i.artist, durationSec: i.durationSec }))
    set({ queue: q, queueIndex: index, book: null, contentType: 'music' })
    stopSilenceWatch() // 音乐不做静音跳过（ABD-08 仅听书）
    void loadQueueItem(set, get)
    startProgressLoop(set, get)
  },

  // 随机播放（范围：全局 / 专辑 / 歌单）：建立完整队列并打乱，从随机曲开始连续随机播放。
  // 全局范围走服务端 radio 端点（单请求，车机弱网友好；旧实现 1+N 个请求在车机上超时失败）。
  playRandom: async (scope, scopeId) => {
    let items: MediaItem[] = []
    if (scope === 'global') {
      const r = await api.radio({}, undefined, 200).catch(() => null)
      items = (r?.items || []) as MediaItem[]
      set({ radioSeed: {}, radioNonce: r?.nonce }) // 标记电台队列：尾部自动续池
    } else if (scope === 'collection' && scopeId) {
      const c = await api.collection(scopeId).catch(() => null)
      items = c?.items || []
    } else if (scope === 'playlist' && scopeId) {
      const pl = await api.getPlaylist(scopeId).catch(() => null)
      items = pl?.items || []
    }
    if (!items.length) { set({ error: '该范围没有可播放的音乐' }); return }
    const idx = Math.floor(Math.random() * items.length)
    set({ shuffle: true, repeat: 'off' })
    get().playQueue(items, idx)
    set({ shuffleOrder: shuffledIndices(items.length, idx) })
  },

  // 队列尾部自动续池：拉一批随机音乐追加到队尾（任何队列场景通用，
  // 解决"单曲专辑播完就停"和"随机音乐听不完"）。返回是否成功补充。
  refillQueue: async () => {
    const st = get()
    if (st.contentType === 'audiobook') return false
    // 排除队列里已有的曲目，避免连续重复
    const exclude = new Set(st.queue.map((q) => q.mediaItemId))
    // 心动模式：续相似曲批次，保持「红心 + 相似」交替
    if (st.heartbeatActive && heartbeatFavs.length) {
      const more = await buildHeartbeatBatch(heartbeatFavs, 20, exclude)
      if (!more.length) return false
      const q = [...st.queue, ...more.map((i) => ({ mediaItemId: i.id, collectionId: i.collectionId, contentType: i.contentType, title: i.title, artist: i.artist, durationSec: i.durationSec }))]
      set({ queue: q })
      return true
    }
    const r = await api.radio({}, undefined, 50).catch(() => null)
    const more = ((r?.items || []) as MediaItem[]).filter((i) => !exclude.has(i.id))
    if (!more.length) return false
    const q = [...st.queue, ...more.map((i) => ({ mediaItemId: i.id, collectionId: i.collectionId, contentType: i.contentType, title: i.title, artist: i.artist, durationSec: i.durationSec }))]
    set({ queue: q, radioNonce: r?.nonce })
    if (st.shuffle) set({ shuffleOrder: shuffledIndices(q.length, st.queueIndex) })
    return true
  },

  toggle: async () => {
    const a = ensureAudio()
    if (get().contentType === 'audiobook') {
      if (a.paused) startSilenceWatch(get, set); else stopSilenceWatch()
    }
    if (get().playing) { a.pause(); loadToken++; set({ playing: false }); syncProgress(set, get) }
    else {
      const token = loadToken
      try { await a.play() } catch { if (token === loadToken) set({ error: '播放失败，请重试' }); return }
      if (token !== loadToken) return // 期间发生切歌，放弃旧状态提交
      set({ playing: true })
    }
    // 同步媒体会话状态（CAR-08：车机据此认定活跃会话并路由方向盘按键）
    const s = get()
    if (s.contentType === 'audiobook' && s.book) mediaSessionBook(s.book, s.positionSec, s)
    else if (s.currentItem) mediaSessionMusic(s)
    persist(get())
  },

  nextTrack: async () => {
    const st = get()
    if (st.contentType === 'audiobook') return st.nextChapter()
    if (!st.queue.length) return
    // 队列尾：先尝试自动续池；续池失败（无更多曲目/弱网）时回卷到队列开头，
    // 绝不 set playing:false 后 return —— 那会让用户"切不动、播不出"（用户报告）。
    if (st.queueIndex >= st.queue.length - 1 && !st.shuffle && st.repeat !== 'all') {
      const ok = await get().refillQueue()
      if (ok && get().queue.length > st.queue.length) {
        set({ queueIndex: st.queue.length }) // 续池后跳到新追加的第一首
        await loadQueueItem(set, get)
        return
      }
      // 续池失败 → 回卷开头继续播放（队列仍可循环推进）
      set({ queueIndex: 0 })
      await loadQueueItem(set, get)
      return
    }
    // 单曲队列（无论何种模式）下一曲前先续池，避免"切了还是同一首"让用户以为卡住
    if (st.queue.length <= 1) {
      const ok = await get().refillQueue()
      if (ok && get().queue.length > 1) {
        set({ queueIndex: 1 })
        await loadQueueItem(set, get)
        return
      }
    }
    let idx: number
    if (st.shuffle && st.shuffleOrder.length === st.queue.length && st.queue.length > 1) {
      // 随机模式：按打乱顺序推进，一轮播完重新打乱（不重复当前曲）
      const pos = st.shuffleOrder.indexOf(st.queueIndex)
      if (pos < 0 || pos >= st.shuffleOrder.length - 1) {
        const order = shuffledIndices(st.queue.length, st.queueIndex)
        set({ shuffleOrder: order })
        idx = order[1] ?? order[0] ?? st.queueIndex
      } else {
        idx = st.shuffleOrder[pos + 1]
      }
    } else {
      idx = (st.queueIndex + 1) % st.queue.length
    }
    if (!Number.isInteger(idx) || idx < 0 || idx >= st.queue.length) idx = (st.queueIndex + 1) % st.queue.length
    set({ queueIndex: idx })
    // PLA-08：手动切歌时尝试交叉淡入淡出（仅音乐 + 已开启 + 正在播放）
    const nq = get().queue[idx]
    if (nq) {
      const params: Record<string, string | number> = {}
      if (audio && transcodeWanted(audio)) params.format = transcodeWanted(audio)!
      const ok = await crossfadeTo(nq.mediaItemId, nq.collectionId, params, get().positionSec)
      if (ok) {
        // 交叉已完成：更新 UI 曲目信息 / MediaSession / 统计，不再走 loadQueueItem
        const item = get().items.find((i) => i.id === nq.mediaItemId)
        const dur = item?.durationSec || (nq as { durationSec?: number }).durationSec || 0
        set({ currentItem: { ...(item || {} as MediaItem), id: nq.mediaItemId, collectionId: nq.collectionId,
          contentType: nq.contentType, title: nq.title, artist: nq.artist, durationSec: dur },
          positionSec: get().positionSec + crossfadeSec, durationSec: dur, error: null,
          playing: true, contentType: nq.contentType })
        mediaSessionMusic(get())
        persist(get())
        void applyReplayGainForCurrent()
        void loadCarLyrics(nq.mediaItemId, loadToken)
        return
      }
    }
    await loadQueueItem(set, get)
  },
  prevTrack: async () => {
    const st = get()
    if (st.contentType === 'audiobook') return st.prevChapter()
    if (!st.queue.length) return
    let idx: number
    if (st.shuffle && st.shuffleOrder.length) {
      const pos = st.shuffleOrder.indexOf(st.queueIndex)
      idx = pos > 0 ? st.shuffleOrder[pos - 1] : st.shuffleOrder[st.shuffleOrder.length - 1]
    } else {
      idx = (st.queueIndex - 1 + st.queue.length) % st.queue.length
    }
    if (!Number.isInteger(idx) || idx < 0 || idx >= st.queue.length) idx = st.queueIndex
    set({ queueIndex: idx })
    await loadQueueItem(set, get)
  },
  toggleShuffle: () => {
    const st = get()
    if (st.shuffle || st.queue.length === 0) set({ shuffle: st.queue.length > 0 ? !st.shuffle : false, shuffleOrder: st.queue.length > 0 ? shuffledIndices(st.queue.length, st.queueIndex) : [] })
    else set({ shuffle: true, shuffleOrder: shuffledIndices(st.queue.length, st.queueIndex) })
  },
  cycleRepeat: () => {
    const order = { off: 'all', all: 'one', one: 'off' } as const
    set({ repeat: order[get().repeat] })
  },
  // 单一播放模式按钮：顺序 → 列表循环 → 单曲循环 → 随机 → 顺序
  cyclePlayMode: () => {
    const st = get()
    if (st.shuffle) { set({ shuffle: false, shuffleOrder: [], repeat: 'off' }); return }
    if (st.repeat === 'off') set({ repeat: 'all' })
    else if (st.repeat === 'all') set({ repeat: 'one' })
    else set({ shuffle: true, shuffleOrder: shuffledIndices(st.queue.length, st.queueIndex), repeat: 'off' })
  },
  setPlayMode: (mode) => {
    if (mode === 'shuffle') set({ shuffle: true, shuffleOrder: shuffledIndices(get().queue.length, get().queueIndex), repeat: 'off' })
    else set({ shuffle: false, shuffleOrder: [], repeat: mode })
  },

  nextChapter: async () => {
    const st = get()
    const chs = st.chapters
    if (!st.book || !chs.length) return
    const cur = chapterAt(chs, st.positionSec)
    const nx = chs[Math.min(cur + 1, chs.length - 1)]
    if (nx.idx === cur) return
    await seekBookTo(nx.startSec + 0.05, set, get, st)
  },
  prevChapter: async () => {
    const st = get()
    const chs = st.chapters
    if (!st.book || !chs.length) return
    const cur = chapterAt(chs, st.positionSec)
    // 章节开头 3 秒内再按 → 上一章节（ABD-07 手势）
    const ch = chs[cur]
    if (st.positionSec - ch.startSec > 3) return seekBookTo(ch.startSec, set, get, st)
    const pv = chs[Math.max(cur - 1, 0)]
    await seekBookTo(pv.startSec, set, get, st)
  },

  seek: async (sec) => {
    const st = get()
    if (st.contentType === 'audiobook' && st.book) {
      await seekBookTo(sec, set, get, st)
      return
    }
    const a = ensureAudio()
    // 转码流（ffmpeg pipe）不支持 HTTP Range，a.currentTime 赋值无效（duration=Infinity）；
    // 必须重建带 offsetSec 的流 URL 让服务端 ffmpeg -ss 精确跳转（与有声书同一路径）。
    const direct = a.duration && Number.isFinite(a.duration) && a.duration > 0
    if (direct && st.currentItem) {
      // 可 Range 的直出流：直接改 currentTime 即可（无需重建，保留缓冲）
      try { a.currentTime = Math.max(0, Math.min(sec, a.duration - 0.5)) } catch { /* noop */ }
      set({ positionSec: sec })
      return
    }
    const q = st.queue[st.queueIndex]
    if (!q) { set({ positionSec: sec }); return }
    const token = ++loadToken // 作废在途的旧加载回调
    streamAnchor = Math.max(0, sec) // 新流从 0 播放，但全局位置从这里起算
    const params: Record<string, string | number> = { offsetSec: Math.max(0, sec), ...(serverTempo > 0 ? { tempo: serverTempo } : {}) }
    const wanted = transcodeWanted(a); if (wanted) params.format = wanted
    a.pause()
    expectedSrc = api.streamURL(q.mediaItemId, params)
    a.src = expectedSrc
    a.load()
    a.playbackRate = st.rate
    try { (a as unknown as { preservesPitch: boolean }).preservesPitch = true } catch { /* noop */ }
    set({ positionSec: sec })
    void a.play().then(() => { if (token === loadToken) set({ playing: true }) })
      .catch((e) => { if (token === loadToken && (e as DOMException)?.name !== 'AbortError') set({ error: '跳转失败，请重试' }) })
  },
  skipBy: async (sec) => {
    const st = get()
    if (st.contentType === 'audiobook' && st.book) {
      await seekBookTo(Math.max(0, st.positionSec + sec), set, get, st)
    } else {
      await get().seek(Math.max(0, st.positionSec + sec))
    }
  },

  setRate: async (r) => {
    const a = ensureAudio()
    set({ rate: r })
    mediaRate(r)
    if (preservesPitchSupported) {
      // 主流浏览器：客户端 playbackRate + preservesPitch，音高不变
      serverTempo = 0
      a.playbackRate = r
      try { (a as HTMLAudioElement & { preservesPitch: boolean }).preservesPitch = true } catch { /* noop */ }
    } else {
      // ABD-05 后备：浏览器不支持 preservesPitch → 服务端 FFmpeg atempo，客户端保持 1×
      serverTempo = r
      a.playbackRate = 1
      const st = get()
      const token = ++loadToken
      if (st.book) {
        a.src = api.bookStreamURL(st.book.id, { positionSec: st.positionSec, format: transcodeWanted(a) || 'opus', tempo: r })
      } else {
        const q = st.queue[st.queueIndex]
        if (q) {
          const params: Record<string, string | number> = { tempo: r }
          if (st.positionSec > 0) params.offsetSec = st.positionSec
          const wanted = transcodeWanted(a); if (wanted) params.format = wanted
          a.src = api.streamURL(q.mediaItemId, params)
        }
      }
      expectedSrc = a.src
      a.load()
      void a.play().catch(() => { if (token === loadToken) set({ error: '倍速切换失败，请重试' }) })
    }
    if (get().contentType === 'audiobook') {
      try { await api.patchMe({ book_default_rate: r }) } catch { /* ignore */ }
    }
    persist(get())
  },

  setVolume: (v) => {
    const vol = Math.min(1, Math.max(0, v))
    ensureAudio().volume = vol
    set({ volume: vol, muted: vol === 0 })
    try { localStorage.setItem('sonrai:volume', String(vol)) } catch { /* 隐私模式忽略 */ }
  },

  setSleep: (atSec, endOfChapter) => {
    const st = get()
    if (atSec === null) { set({ sleepAt: null, sleepEndOfChapter: false }); return }
    const target = endOfChapter && st.book
      ? (chapterAt(st.chapters, st.positionSec) ? st.chapters[chapterAt(st.chapters, st.positionSec)].endSec : null)
      : st.positionSec + atSec
    if (target === null) return
    set({ sleepAt: target, sleepEndOfChapter: !!endOfChapter })
  },

  openFLS: (v) => set({ expanded: v }),
  toggleTheater: () => {
    const st = get()
    if (!st.theater && document.documentElement.requestFullscreen) {
      document.documentElement.requestFullscreen().catch(() => {}) // 车机 webview 失败 → 视觉全屏等效（FLS-03）
    } else if (st.theater && document.fullscreenElement && document.exitFullscreen) {
      document.exitFullscreen().catch(() => {})
    }
    set({ theater: !st.theater })
  },
  queueAddNext: (items) => {
    const st = get()
    const q = [...st.queue]
    q.splice(st.queueIndex + 1, 0, ...items.map((i) => ({ mediaItemId: i.id, collectionId: i.collectionId, contentType: i.contentType, title: i.title, artist: i.artist })))
    set({ queue: q })
    persist(get())
  },
  jumpTo: async (index) => {
    const st = get()
    if (index < 0 || index >= st.queue.length) return
    set({ queueIndex: index })
    await loadQueueItem(set, get)
  },
  queueRemove: (index) => {
    const st = get()
    if (index < 0 || index >= st.queue.length) return
    const q = st.queue.filter((_, i) => i !== index)
    const qi = index < st.queueIndex ? st.queueIndex - 1 : Math.min(index, q.length - 1)
    set({ queue: q, queueIndex: qi })
    persist(get())
  },
  queueClear: () => {
    const a = ensureAudio()
    a.pause()
    stopBackgroundTimers()
    heartbeatFavs = []; heartbeatCursor = 0
    set({ queue: [], queueIndex: -1, currentItem: null, playing: false, positionSec: 0, heartbeatActive: false })
    persist(get())
  },
  queueReorder: (from, to) => {
    const st = get()
    if (from < 0 || to < 0 || from >= st.queue.length || to >= st.queue.length || from === to) return
    const q = [...st.queue]
    const [moved] = q.splice(from, 1)
    q.splice(to, 0, moved)
    // 维持"当前播放曲目"指向不变：调整 queueIndex
    let qi = st.queueIndex
    if (from === qi) qi = to
    else if (from < qi && to >= qi) qi--
    else if (from > qi && to <= qi) qi++
    set({ queue: q, queueIndex: qi })
    persist(get())
  },
  stop: () => { ensureAudio().pause(); expectedSrc = ''; ensureAudio().src = ''; heartbeatFavs = []; heartbeatCursor = 0; set({ playing: false, currentItem: null, book: null, positionSec: 0, heartbeatActive: false }) },
}))

// ---------- 内部：音频加载与定位 ----------

async function seekBookTo(globalSec: number, set: (p: Partial<PlayerState>) => void, get: () => PlayerState, st: PlayerState) {
  if (!st.book) return
  const a = ensureAudio()
  const wasPlaying = get().playing
  const dur = st.book.durationTotal || st.chapters.at(-1)?.endSec || a.duration || 0
  const url = api.bookStreamURL(st.book.id, { positionSec: Math.max(0, globalSec), format: transcodeWanted(a) || 'opus', ...(serverTempo > 0 ? { tempo: serverTempo } : {}) })
  bookAnchor = Math.max(0, globalSec)
  set({ positionSec: globalSec, durationSec: dur })
  expectedSrc = url
  a.src = expectedSrc
  a.playbackRate = st.rate
  try { (a as unknown as { preservesPitch: boolean }).preservesPitch = true } catch { /* noop */ }
  if (wasPlaying) await a.play().catch(() => set({ error: '自动播放被拦截，请点击继续' }))
  persist(get())
}

async function loadBookAudio(c: Collection, pos: number, set: (p: Partial<PlayerState>) => void, get: () => PlayerState) {
  const a = ensureAudio()
  const dur = c.durationTotal || c.chapters?.at(-1)?.endSec || 0
  expectedSrc = api.bookStreamURL(c.id, { positionSec: pos, format: transcodeWanted(a) || 'opus', ...(serverTempo > 0 ? { tempo: serverTempo } : {}) })
  a.src = expectedSrc
  bookAnchor = pos
  set({ currentItem: null, book: c, chapters: c.chapters || [], positionSec: pos, durationSec: dur, playing: false })
  mediaSessionBook(c, pos, get())
}

// PLA-08：交叉淡入淡出。用临时 audio 播放下一曲，两条音频同时出声并线性交叉音量；
// 完成后主 audio 接管新曲（把 src 换成新曲并定位到交叉已播放的秒数），临时 audio 释放。
// 仅音乐 + 用户开启 + 当前正在播放时启用；失败自动降级为普通切歌。
async function crossfadeTo(nextItemId: number, collectionId: number, formatParams: Record<string, string | number>, startAt: number): Promise<boolean> {
  if (crossfadeSec <= 0) return false
  const st = usePlayer.getState()
  if (st.contentType === 'audiobook' || !st.playing || !audio || audio.paused) return false
  const main = audio
  const myToken = ++xfadeToken
  const baseLoadToken = loadToken // C：快照，crossfade 期间任何 loadQueueItem 都会改变它
  let tookOver = false // 是否已完成 src 接管（接管后由调用方负责状态）
  let next: HTMLAudioElement | null = null
  const restore = () => { // A：无论何处中断都恢复音量，杜绝"有声但静音"
    if (!tookOver && main) main.volume = usePlayer.getState().volume
    if (next) { try { next.pause(); next.removeAttribute('src'); next.load() } catch { /* noop */ } }
  }
  const stale = () => myToken !== xfadeToken || baseLoadToken !== loadToken // C：双 token 校验
  try {
    next = new Audio()
    next.preload = 'auto'
    next.src = api.streamURL(nextItemId, formatParams)
    next.volume = 0
    next.playbackRate = st.rate
    try { (next as HTMLAudioElement & { preservesPitch: boolean }).preservesPitch = true } catch { /* noop */ }
    await new Promise<void>((resolve, reject) => {
      const ok = () => { cleanup(); resolve() }
      const bad = () => { cleanup(); reject(new Error('preload failed')) }
      const cleanup = () => { if (next) { next.removeEventListener('canplay', ok); next.removeEventListener('error', bad) } }
      next!.addEventListener('canplay', ok, { once: true })
      next!.addEventListener('error', bad, { once: true })
      next!.load()
      setTimeout(bad, 5000)
    })
    if (stale()) { restore(); return false }
    const fadeMs = Math.max(200, crossfadeSec * 1000)
    const steps = 20
    const stepMs = fadeMs / steps
    await next.play()
    for (let i = 1; i <= steps; i++) {
      if (stale()) { restore(); return false }
      const ratio = i / steps
      next.volume = st.volume * ratio
      main.volume = st.volume * (1 - ratio)
      await new Promise((r) => setTimeout(r, stepMs))
    }
    // 接管前最后校验：被新切歌抢走则放弃
    if (stale()) { restore(); return false }
    const played = startAt + crossfadeSec
    main.pause()
    expectedSrc = api.streamURL(nextItemId, { ...formatParams, offsetSec: played })
    main.src = expectedSrc
    main.currentTime = 0
    main.volume = st.volume
    next.pause()
    next.removeAttribute('src')
    next.load()
    next = null
    tookOver = true // 之后不再恢复音量（新 src 已正常接管）
    await new Promise<void>((resolve) => {
      const go = () => { main.removeEventListener('canplay', go); resolve() }
      main.addEventListener('canplay', go, { once: true })
      main.load()
      setTimeout(resolve, 4000)
    })
    await main.play().catch(() => {})
    return true
  } catch {
    restore()
    return false
  }
}

async function loadQueueItem(set: (p: Partial<PlayerState>) => void, get: () => PlayerState, autoplay = true) {
  const st = get()
  const q = st.queue[st.queueIndex]
  if (!q) return
  const a = ensureAudio()
  const token = ++loadToken // 新加载使旧加载的所有异步回调作废
  streamAnchor = 0 // 新曲从头：锚点归零
  // 车机天际屏：歌词走 Media Session title 通道（标准 API 无歌词字段，原生 App 用厂商私有协议）
  void loadCarLyrics(q.mediaItemId, token)
  const params: Record<string, string | number> = {}
  if (transcodeWanted(a)) params.format = transcodeWanted(a)!
  if (serverTempo > 0) params.tempo = serverTempo
  // 显式 load() 取消正在进行的旧流请求（避免旧流数据 race 污染新曲）
  a.pause()
  expectedSrc = api.streamURL(q.mediaItemId, params)
  a.src = expectedSrc
  a.load()
  const item = st.items.find((i) => i.id === q.mediaItemId)
  // 时长来源：items 优先；radio/收藏队列的曲目不在 items 里 → 用队列项自带的 durationSec
  // （durationSec 为 0 时进度条恒 0%，用户报告"进度条不走"的根因）
  const dur = item?.durationSec || (q as { durationSec?: number }).durationSec || 0
  set({ currentItem: { ...(item || {} as MediaItem), id: q.mediaItemId, collectionId: q.collectionId, contentType: q.contentType, title: q.title, artist: q.artist, durationSec: dur },
    positionSec: 0, durationSec: dur, error: null })
  a.playbackRate = st.rate
  try { (a as unknown as { preservesPitch: boolean }).preservesPitch = true } catch { /* noop */ }
  if (autoplay) {
    let played = false
    for (let attempt = 0; attempt < 2 && !played; attempt++) {
      try {
        await a.play()
        played = true
      } catch (e) {
        const name = (e as DOMException)?.name
        // AbortError：被连续 load() 打断（快速连点/交叉淡入降级），延迟重试一次
        if (name === 'AbortError' && attempt === 0 && token === loadToken) {
          await new Promise((r) => setTimeout(r, 150))
          continue
        }
        if (token !== loadToken) return // 被新切歌取代 → 静默忽略
        set({ error: '播放失败，请重试', playing: false })
        return
      }
    }
    if (!played || token !== loadToken) return // 旧加载：不提交任何状态
    set({ playing: true, contentType: q.contentType })
  } else {
    a.pause() // 仅绑定源，等待用户/方向盘按键播放（车机会话恢复）
  }
  mediaSessionMusic(get())
  persist(get())
  void applyReplayGainForCurrent() // PLA-07：切歌后应用 ReplayGain
  api.recordPlay({ mediaItemId: q.mediaItemId, collectionId: q.collectionId, contentType: q.contentType }).catch(() => {})
}
// 直出优先 + 车机兼容（PLA-01/02、CAR-06）：
// 车机 webview 的 canPlayType 常返回 "maybe" 但实际解不了 Opus，导致服务端默认转 Opus 后无法播放。
// 车机一律请求 MP3（最广泛兼容）；普通浏览器沿用直出优先。
function transcodeWanted(a: HTMLAudioElement): string | undefined {
  const { mp3, m4a, opus, car } = probeFormat(a)
  if (car) return 'mp3' // 车机强制 MP3：绕过 canPlayType 保守/误报
  if (mp3 && m4a && opus) return undefined // 全都能放：让服务端自行决定（raw 优先）
  if (!mp3 || !m4a) return opus ? 'opus' : 'mp3'
  return undefined
}

// ---------- 进度回路（ABD-04） ----------

let bookAnchor = 0 // 书：本次流起点（全局秒），audio.currentTime 从 0 起算
let streamAnchor = 0 // 音乐：转码流 offsetSec 起点（拖动跳转后 audio.currentTime 从 0 起算）

function onTick() {
  if (!audio) return
  const st = usePlayer.getState()
  let pos: number
  let d = st.durationSec
  if (st.contentType === 'audiobook' && st.book) {
    pos = Math.min(bookAnchor + audio.currentTime, st.durationSec || Infinity)
  } else {
    // 转码流常无 Duration 头 → audio.duration = Infinity，不能覆盖已知时长
    d = Number.isFinite(audio.duration) && audio.duration > 0 ? audio.duration : st.durationSec
    pos = streamAnchor + audio.currentTime
  }
  // P0-2：位置量化到 0.25s，减少 timeupdate(≈4Hz) 引发的 store 广播与全树重渲染。
  // 睡眠定时用实时 pos 判定，不受量化影响。
  if (Math.abs(pos - st.positionSec) >= 0.25 || Math.abs(d - st.durationSec) >= 0.25) {
    usePlayer.setState({ positionSec: pos, durationSec: d })
  }
  const target = st.sleepAt
  if (target !== null && pos >= target) {
    fadeOutPause(usePlayer.setState, usePlayer.getState, st)
  }
  // 车机天际屏歌词：随播放推进把当前歌词行写入 metadata.title
  // 车机天际屏：切歌前 5 秒显示歌名，之后逐行显示歌词（用户偏好）
  if (carLyrics && carLyricsItemId === st.currentItem?.id) {
    if (!carLyricStartAt) carLyricStartAt = Date.now()
    const showLyric = Date.now() - carLyricStartAt >= 5000
    const line = showLyric ? currentCarLyricLine(carLyrics, usePlayer.getState().positionSec) : ''
    const targetTitle = line || st.currentItem?.title || ''
    if (targetTitle && targetTitle !== carLyricTitle) {
      carLyricTitle = targetTitle
      const ms = baseMS()
      if (ms && typeof MediaMetadata !== 'undefined' && ms.metadata) {
        // 歌词逐行更新时保留 album 与 artwork：否则每行歌词都会把专辑信息重置为空，
        // 系统 UI（车机天际屏）就只剩歌名歌手、没有封面。
        ms.metadata = new MediaMetadata({
          title: targetTitle,
          artist: st.currentItem?.artist || '',
          album: st.collectionTitle || '',
          artwork: poster(st.currentItem?.collectionId ?? 0, st.currentItem?.hasArtwork ?? true),
        })
      }
    }
  }
}

function onEnded() {
  const st = usePlayer.getState()
  if (st.repeat === 'one' && st.currentItem) { ensureAudio().currentTime = 0; void ensureAudio().play(); return }
  if (st.contentType === 'audiobook') { void st.nextChapter(); return }
  if (st.shuffle || st.repeat === 'all' || st.queueIndex < st.queue.length - 1) void st.nextTrack()
  else usePlayer.setState({ playing: false })
}

let progressPending: number | null = null
function startProgressLoop(set: (p: Partial<PlayerState>) => void, get: () => PlayerState) {
  if (progressTimer !== null) return
  progressTimer = window.setInterval(() => { syncProgress(set, get) }, 10000) // ABD-04：每 10 秒
}

function syncProgress(set: (p: Partial<PlayerState>) => void, get: () => PlayerState) {
  const st = get()
  if (st.contentType === 'audiobook' && st.book) {
    const cid = st.book.id
    const body = {
      mediaItemId: st.chapters[chapterAt(st.chapters, st.positionSec)]?.mediaItemId ?? 0, contentType: 'audiobook' as ContentType,
      positionSec: Math.floor(st.positionSec), chapterIndex: st.book ? chapterAt(st.chapters, st.positionSec) : 0,
      completed: st.durationSec > 0 && st.positionSec >= st.durationSec - 2,
      device: deviceKind(),
    }
    if (progressPending) window.clearTimeout(progressPending)
    progressPending = window.setTimeout(() => {
      api.putProgress(cid, body).catch(() => {})
      mediaPosition(st.positionSec, st.playing, st.durationSec)
    }, 150)
  } else if (st.currentItem) {
    mediaPosition(st.positionSec, st.playing, st.durationSec)
  }
}

function deviceKind(): string {
  const w = window.innerWidth
  const coarse = window.matchMedia?.('(pointer: coarse)').matches
  if (w >= 800 && w < 1400 && coarse) return 'car'
  if (w < 1024) return 'mobile'
  return 'desktop'
}

// PLA-13：轮询服务端 playback，其他设备切歌/跳章时 2 秒内同步到本机。
// 只同步"队列结构 + 位置"，不自动播放（避免通话/驾驶中突然出声）。
// P1-8：定时器生命周期治理——播放停止/队列清空时释放后台轮询。
function stopBackgroundTimers() {
  if (progressTimer !== null) { clearInterval(progressTimer); progressTimer = null }
  if (relayTimer !== null) { clearInterval(relayTimer); relayTimer = null }
  stopSilenceWatch()
}

function startRelayWatch() {
  if (relayTimer !== null) return
  relayTimer = window.setInterval(async () => {
    const st = usePlayer.getState()
    if (!st.ready || st.playing) return // 本机正在播放时不打断（接力仅在空闲/暂停时生效）
    try {
      const remote = await api.loadPlayback()
      if (!remote || !remote.updatedAt) return
      if (remote.updatedAt <= lastRemoteUpdatedAt) return
      // 忽略自己刚刚写入的状态（时间戳极接近）
      if (Math.abs(remote.updatedAt - lastLocalWriteAt) <= 1) {
        lastRemoteUpdatedAt = remote.updatedAt
        return
      }
      lastRemoteUpdatedAt = remote.updatedAt
      if (remote.source === 'book' && remote.bookCollectionId) {
        if (st.book?.id !== remote.bookCollectionId) {
          const c = await api.collection(remote.bookCollectionId).catch(() => null)
          if (c) {
            usePlayer.setState({ book: c, chapters: c.chapters || [], contentType: 'audiobook', queue: [] })
            ensureAudio().pause()
            setPosition(remote.positionSec)
          }
        }
      } else if (remote.queue?.length) {
        const sameQueue = st.queue.length === remote.queue.length &&
          st.queue[st.queueIndex]?.mediaItemId === remote.queue[remote.currentIndex]?.mediaItemId
        if (!sameQueue) {
          usePlayer.setState({ queue: remote.queue, queueIndex: remote.currentIndex || 0,
            shuffle: remote.shuffle, repeat: remote.repeat as 'off' | 'all' | 'one',
            book: null, contentType: 'music' })
          setPosition(remote.positionSec)
        }
      }
    } catch { /* 弱网忽略，下次轮询继续 */ }
  }, 2000)
}

function setPosition(sec: number) {
  usePlayer.setState({ positionSec: sec })
  const a = ensureAudio()
  if (a.src && Number.isFinite(a.duration)) {
    try { a.currentTime = sec } catch { /* noop */ }
  }
}

function persist(st: PlayerState) {
  const state: PlaybackState = {
    source: st.contentType === 'audiobook' ? 'book' : 'queue',
    queue: st.queue, currentIndex: st.queueIndex, shuffle: st.shuffle, repeat: st.repeat,
    bookCollectionId: st.book?.id ?? 0, bookChapterIndex: st.book ? chapterAt(st.chapters, st.positionSec) : 0,
    positionSec: Math.floor(st.positionSec), playing: false, rate: st.rate, updatedAt: now(),
  }
  lastLocalWriteAt = state.updatedAt
  api.savePlayback(state).catch(() => {})
  // 正在播放面板（PLA-06）
  fetch('/api/v1/me/nowplaying', { method: 'PUT', credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      title: st.book ? `${st.book.title} · ${st.chapters[chapterAt(st.chapters, st.positionSec)]?.title ?? ''}` : st.queue[st.queueIndex]?.title ?? '',
      artist: st.book ? st.book.authors?.join(', ') : st.queue[st.queueIndex]?.artist ?? '',
      collectionId: st.book?.id ?? st.queue[st.queueIndex]?.collectionId ?? 0,
      mediaItemId: st.currentItem?.id ?? 0,
      contentType: st.contentType, chapterIndex: st.book ? chapterAt(st.chapters, st.positionSec) : 0,
      positionSec: st.positionSec, durationSec: st.durationSec, rate: st.rate,
      device: navigator.userAgent.includes('Automotive') ? 'car' : deviceKind(),
    }) }).catch(() => {})
}

function fadeOutPause(set: (p: Partial<PlayerState>) => void, get: () => PlayerState, st: PlayerState) {
  const a = ensureAudio()
  let v = a.volume
  const iv = window.setInterval(() => { // AUD-UI-05：淡出 3 秒再暂停
    v -= 0.06
    if (v <= 0) {
      clearInterval(iv)
      a.volume = 1
      a.pause()
      set({ playing: false, sleepAt: null, sleepEndOfChapter: false })
      syncProgress(set, get)
    } else a.volume = Math.max(0, v)
  }, 60)
}

// ---------- Media Session（PLA-06 / CAR-08 方向盘实体键） ----------

function baseMS() {
  if (!('mediaSession' in navigator)) return null
  return navigator.mediaSession
}
// 播放样式插件（SDK v1）只读音频分析：复用现有 Web Audio 分析链（ABD-08），
// 不新建 MediaElementSource（一个 <audio> 只能建一次，否则会导致无声）。
// 未起播 / 跨域 / CSP 不支持时返回 0，插件据此优雅降级。
export interface AudioAnalysis {
  amplitude(): number
  frequencies(): Uint8Array
}

export function audioAnalysis(): AudioAnalysis {
  const empty = new Uint8Array(0)
  // 按需建分析链：仅插件请求分析且正在播放时建立，避免普通播放多一路 Web Audio 图。
  const ensure = () => {
    if (!audio) return
    if (!analyser && !audioCtx) {
      try {
        const Ctx = window.AudioContext || (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext
        if (!Ctx) return
        audioCtx = new Ctx()
        const src = audioCtx.createMediaElementSource(audio)
        analyser = audioCtx.createAnalyser()
        analyser.fftSize = 1024
        analyser.smoothingTimeConstant = 0.75
        src.connect(analyser)
        analyser.connect(audioCtx.destination) // 必须接到输出，否则无声
      } catch { analyser = null }
    }
    if (audioCtx?.state === 'suspended') void audioCtx.resume().catch(() => {})
  }
  return {
    amplitude() {
      ensure()
      const an = analyser
      if (!an || !audio || audio.paused || audio.ended) return 0
      try {
        if (!silenceBuf) silenceBuf = new Uint8Array(new ArrayBuffer(an.fftSize))
        an.getByteTimeDomainData(silenceBuf)
        let sum = 0
        for (let i = 0; i < silenceBuf.length; i++) {
          const v = (silenceBuf[i] - 128) / 128
          sum += v * v
        }
        const rms = Math.sqrt(sum / silenceBuf.length)
        return Math.min(1, rms * 3.2) // 语音 RMS 通常 0.05~0.3 → 0.16~1
      } catch { return 0 }
    },
    frequencies() {
      ensure()
      const an = analyser
      if (!an || !audio || audio.paused || audio.ended) return empty
      try {
        if (!silenceBuf || silenceBuf.length !== an.frequencyBinCount) {
          silenceBuf = new Uint8Array(new ArrayBuffer(an.frequencyBinCount))
        }
        an.getByteFrequencyData(silenceBuf)
        return silenceBuf
      } catch { return empty }
    },
  }
}

export function chapterAt(chs: Chapter[], sec: number): number {
  for (let i = chs.length - 1; i >= 0; i--) if (sec >= chs[i].startSec) return i
  return 0
}
// 车机天际屏歌词：把当前歌词行写入 mediaSession.title（天际屏读取标准 metadata 字段）。
// 仅车机环境启用，普通浏览器保留真实歌名。原生 App 的滚动歌词依赖厂商私有协议，网页无法直接调用。
async function loadCarLyrics(itemId: number, token: number) {
  carLyrics = null; carLyricsItemId = 0; carLyricTitle = ''; carLyricStartAt = 0
  if (!isCarEnvironment() || !itemId) return
  const ly = await api.lyrics(itemId).catch(() => null)
  if (token !== loadToken) return // 切歌作废
  carLyrics = ly && ly.synced ? ly : null
  carLyricsItemId = itemId
}

function currentCarLyricLine(ly: Lyrics, posSec: number): string {
  const lines = ly.lines
  if (!lines?.length) return ''
  const ms = posSec * 1000 - (ly.offsetMs || 0)
  let i = 0
  for (let k = 0; k < lines.length; k++) { if (lines[k].startMs <= ms) i = k; else break }
  return lines[i]?.text || ''
}

// Media Session artwork 由系统 UI（车机 webview / 锁屏）加载，必须用绝对 URL：
// 相对 URL 在系统进程中无明确 base，常导致封面不显示（如 NIO ES8 天际屏只显示歌名歌手）。
//
// sizes 必须与后端实际输出的像素一致：系统 UI 按 sizes 选源并校验尺寸，
// 声明 800x800 实际只有 400px 时会放大模糊，部分车机直接拒绝渲染封面。
// 后端 artwork-public 的档位为 160 / 400 / 800（size=small|medium|large）。
function poster(cid: number, hasArtwork = true) {
  if (!cid || !hasArtwork) return []
  const abs = (size: string, px: string) => ({ src: new URL(`/api/v1/artwork-public/${cid}?size=${size}`, location.href).href, sizes: px, type: 'image/jpeg' })
  return [abs('large', '800x800'), abs('medium', '400x400'), abs('small', '160x160')]
}

// 连按节流窗口（CAR-08④）：方向盘连按 5 次不拆成 5 次跳章/切歌，也不产生缓冲风暴。
const ACTION_THROTTLE_MS = 250
const lastActionAt = new Map<string, number>()
function throttled(key: string, fn: () => void) {
  const now = Date.now()
  if (now - (lastActionAt.get(key) ?? 0) < ACTION_THROTTLE_MS) return
  lastActionAt.set(key, now)
  fn()
}

// 内容类型感知映射（CAR-08③）：
//   音乐态：previoustrack/nexttrack → 上一曲/下一曲
//   书态：  previoustrack/nexttrack → 上一章/下一章；seekbackward/forward → −30/+30 秒
function handlePrevTrack() {
  throttled('prev', () => {
    const st = usePlayer.getState()
    if (st.contentType === 'audiobook' && st.book) void st.prevChapter()
    else void st.prevTrack()
  })
}
function handleNextTrack() {
  throttled('next', () => {
    const st = usePlayer.getState()
    if (st.contentType === 'audiobook' && st.book) void st.nextChapter()
    else void st.nextTrack()
  })
}
function handleSeekBack(d: MediaSessionActionDetails) {
  throttled('seekback', () => {
    const st = usePlayer.getState()
    const base = st.contentType === 'audiobook' && st.book ? 30 : 15
    void st.skipBy(-(d.seekOffset || base))
  })
}
function handleSeekFwd(d: MediaSessionActionDetails) {
  throttled('seekfwd', () => {
    const st = usePlayer.getState()
    const base = st.contentType === 'audiobook' && st.book ? 30 : 15
    void st.skipBy(d.seekOffset || base)
  })
}

// macOS/车机媒体中心切歌修复：
// 1) 每次播放都重新注册 handler —— 部分浏览器（macOS Safari/Chrome）在页面首次加载时
//    注册会被忽略或之后被系统重置，只在模块加载时注册一次会导致媒体中心按钮"点了没反应"。
// 2) 切歌是用户明确单次操作，不套 250ms 节流（节流只用于 seek 长按/连按）。
function bindActions(ms: MediaSession) {
  const safe = (action: MediaSessionAction, fn: MediaSessionActionHandler | null) => {
    try { ms.setActionHandler(action, fn) } catch { /* 浏览器不支持该 action */ }
  }
  safe('play', () => void usePlayer.getState().toggle())
  safe('pause', () => void usePlayer.getState().toggle())
  safe('previoustrack', () => { const st = usePlayer.getState(); if (st.contentType === 'audiobook' && st.book) void st.prevChapter(); else void st.prevTrack() })
  safe('nexttrack', () => { const st = usePlayer.getState(); if (st.contentType === 'audiobook' && st.book) void st.nextChapter(); else void st.nextTrack() })
  safe('seekbackward', handleSeekBack)
  safe('seekforward', handleSeekFwd)
  safe('seekto', (d) => { if (d.seekTime != null) void usePlayer.getState().seek(d.seekTime) })
  safe('stop', () => void usePlayer.getState().toggle())
}
function ensureActions(force = false) {
  const ms = baseMS(); if (!ms) return
  if (force) bindActions(ms) // 播放时强制重注册，确保媒体中心按钮始终有效
}
ensureActions(true)

function mediaSessionMusic(st: PlayerState) {
  ensureActions(true)
  const ms = baseMS(); if (!ms) return
  const q = st.queue[st.queueIndex]
  // 封面 id 优先取 currentItem.collectionId（权威），回退到队列项
  const cid = st.currentItem?.collectionId ?? q?.collectionId ?? 0
  if (typeof MediaMetadata !== 'undefined') {
    // 车机天际屏：有同步歌词时用当前歌词行作 title（标准 API 无歌词字段的折中方案）
    const line = carLyrics && carLyricsItemId === st.currentItem?.id && carLyricStartAt && Date.now() - carLyricStartAt >= 5000
      ? currentCarLyricLine(carLyrics, st.positionSec) : ''
    if (line) carLyricTitle = line
    ms.metadata = new MediaMetadata({
      title: line || q?.title || '',
      artist: q?.artist || '',
      album: st.collectionTitle || '',
      artwork: poster(cid, st.currentItem?.hasArtwork ?? true),
    })
    // album 缺失时异步补齐（playQueue 等路径拿不到专辑名），补到后重写 metadata
    if (!st.collectionTitle && cid) void fillCollectionTitle(cid, st)
  }
  ms.playbackState = st.playing ? 'playing' : 'paused'
}

// 车机天际屏的 album 字段：缺失时按 collectionId 拉一次标题并回写 metadata。
// 只做一次（按 id 缓存），避免每次切歌重复请求。
const filledAlbumTitles = new Map<number, string>()
async function fillCollectionTitle(cid: number, st: PlayerState) {
  if (filledAlbumTitles.has(cid)) {
    const t = filledAlbumTitles.get(cid) || ''
    if (t && !st.collectionTitle) {
      usePlayer.setState({ collectionTitle: t })
      mediaSessionMusic(usePlayer.getState())
    }
    return
  }
  const c = await api.collection(cid).catch(() => null)
  if (!c?.title) return
  filledAlbumTitles.set(cid, c.title)
  const cur = usePlayer.getState()
  // 期间已切歌则不覆盖
  const curCid = cur.currentItem?.collectionId ?? cur.queue[cur.queueIndex]?.collectionId ?? 0
  if (curCid !== cid) return
  usePlayer.setState({ collectionTitle: c.title })
  mediaSessionMusic(cur)
}
function mediaSessionBook(c: Collection, pos: number, st: PlayerState) {
  ensureActions(true)
  const ms = baseMS(); if (!ms) return
  const idx = c.chapters ? chapterAt(c.chapters, pos) : 0
  if (typeof MediaMetadata !== 'undefined') {
    ms.metadata = new MediaMetadata({
      title: c.chapters?.[idx]?.title ?? c.title,
      artist: c.narrators?.join(', ') || c.authors?.join(', ') || '',
      album: c.title, artwork: poster(c.id, !!c.artworkItemId),
    })
  }
  ms.playbackState = st.playing ? 'playing' : 'paused'
}
function mediaRate(r: number) {
  const ms = baseMS()
  if (ms && 'playbackRate' in ms) (ms as unknown as { playbackRate: number }).playbackRate = r
}
function mediaPosition(pos: number, playing: boolean, duration: number) {
  const ms = baseMS()
  if (!ms) return
  try { ms.playbackState = playing ? 'playing' : 'paused' } catch { /* noop */ }
  if ('setPositionState' in ms && duration > 0) {
    try { ms.setPositionState({ duration, position: pos, playbackRate: usePlayer.getState().rate }) } catch { /* noop */ }
  }
}

// 页面关闭/切后台：beacon 保进度（ABD-04）
document.addEventListener('visibilitychange', () => {
  if (document.visibilityState === 'hidden') syncProgress(usePlayer.setState, usePlayer.getState)
})
window.addEventListener('pagehide', () => {
  const st = usePlayer.getState()
  if (st.contentType === 'audiobook' && st.book) {
    const body = { mediaItemId: 0, contentType: 'audiobook', positionSec: Math.floor(st.positionSec),
      chapterIndex: chapterAt(st.chapters, st.positionSec), completed: false, device: deviceKind() }
    const blob = new Blob([JSON.stringify(body)], { type: 'application/json' })
    navigator.sendBeacon(`/api/v1/me/progress/${st.book.id}`, blob)
  }
})
