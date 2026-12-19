// 插件运行时：注册表 + React 适配层。
// 设计原则见 docs/DESIGN-PLAYER-PLUGIN.md：插件工厂 + 控制器，宿主只给 Context。
import { createElement, useEffect, useRef, useState, type HTMLAttributes } from 'react'

let hostView: 'play' | 'lyrics' = 'play'
const viewWaiters = new Set<() => void>()
export function setHostView(view: 'play' | 'lyrics'): void {
  if (hostView === view) return
  hostView = view
  viewWaiters.forEach((w) => w())
}
import { api } from '../api'
import { audioAnalysis, usePlayer, type PlayerState } from '../player'
import { isCarEnvironment } from '../mediaEnv'
import { showOSD } from '../components/feedback'
import { SDK_VERSION, type MotionMode, type PluginCapability, type PluginContext, type PluginController, type PluginEventType, type PluginFactory, type PluginLyrics, type PluginManifest, type PluginState } from './types'

export interface RegisteredPlugin {
  manifest: PluginManifest
  factory?: PluginFactory    // 内置插件在源码注册；外部插件由 loader 动态注入
  style?: string             // 插件 CSS 文本（内置 ?inline 导入；外部由 loader fetch）
  failed?: boolean           // 连续失败自动禁用
}

// 插件样式注入：按 id 去重，注入到 <head>，与外部插件共用同一机制。
const injectedStyles = new Map<string, HTMLStyleElement>()
export function injectPluginStyle(id: string, css: string): void {
  if (!css || injectedStyles.has(id)) return
  const el = document.createElement('style')
  el.dataset.sonraiPlugin = id
  el.textContent = css
  document.head.appendChild(el)
  injectedStyles.set(id, el)
}

// ---------- 注册表 ----------
// 内置样式用同一套插件接口注册（吃自己的狗粮）；此处先登记松鼠插件，
// classic/immersive/minimal/split/vinyl 仍由宿主原生渲染，后续逐个迁入。
const registry = new Map<string, RegisteredPlugin>()

export function registerPlugin(entry: RegisteredPlugin): void {
  if (registry.has(entry.manifest.id)) return
  if (entry.style) injectPluginStyle(entry.manifest.id, entry.style)
  registry.set(entry.manifest.id, entry)
}

export function getPlugin(id: string): RegisteredPlugin | undefined {
  const p = registry.get(id)
  return p && !p.failed ? p : undefined
}

export function allPlugins(): RegisteredPlugin[] {
  return [...registry.values()]
}

export function isPluginStyle(id: string): boolean {
  return !!getPlugin(id)?.factory
}

// 外部插件清单校验（加载器用）：版本 + 能力白名单 + 必需字段。
const ALLOWED: PluginCapability[] = ['assets', 'raf', 'audio-analysis', 'storage', 'lyrics']
export function validateManifest(raw: unknown): PluginManifest | null {
  if (!raw || typeof raw !== 'object') return null
  const m = raw as Partial<PluginManifest>
  if (!m.id || !/^[a-z0-9._-]+$/.test(m.id)) return null
  if (!m.name || !m.version || !m.sdk || !m.slots?.includes('stage')) return null
  const sdk = (m.sdk || '').replace(/^[\^~v]/, '')
  if (sdk !== SDK_VERSION.replace(/^[\^~v]/, '') && !sdk.startsWith('1.')) return null
  if ((m.capabilities || []).some((c) => !ALLOWED.includes(c))) return null
  return m as PluginManifest
}

// ---------- 外部插件加载器（PLG-01~16） ----------
// 从服务端拉取已安装且启用的插件，动态 import /plugins/<id>/entry.js 注册到运行时。
// 内置插件已在源码注册，重复 id 跳过（内置优先）。
let loadStarted = false
const registryWaiters = new Set<() => void>()
const externalIDs = new Set<string>()

export function loadInstalledPlugins(): void {
  if (loadStarted) return
  loadStarted = true
  void api.plugins().then(async (records) => {
    await Promise.all(records.filter((r) => r.enabled).map(async (r) => {
      if (registry.has(r.id)) return // 内置优先
      const manifest = validateManifest(r.manifest)
      if (!manifest) { console.warn('[sonrai-plugin] 清单不合法，跳过', r.id); return }
      try {
        const base = `/plugins/${encodeURIComponent(r.id)}/`
        // 自动注入插件包内 style.css（manifest.style 或默认 style.css）；失败不影响 JS 加载。
        const stylePath = manifest.style || 'style.css'
        let css = ''
        try {
          const cssRes = await fetch(base + stylePath)
          if (cssRes.ok) css = await cssRes.text()
        } catch { /* 无样式文件：忽略 */ }
        const mod = await import(/* @vite-ignore */ base + (manifest.entry || 'entry.js'))
        const factory = (mod.create || mod.default) as PluginFactory | undefined
        if (typeof factory !== 'function') throw new Error('入口未导出 create 工厂')
        registerPlugin({ manifest, factory, style: css })
        externalIDs.add(r.id)
        registryWaiters.forEach((w) => w())
      } catch (err) {
        console.error('[sonrai-plugin] 外部插件加载失败', r.id, err)
      }
    }))
    registryWaiters.forEach((w) => w())
  }).catch(() => { /* 离线/未登录：忽略，内置样式仍可用 */ })
  // 管理员在别处启停插件时，本会话在 30s 内同步（PLG-05 即时生效；不刷新页面）。
  window.setInterval(() => {
    if (document.visibilityState !== 'visible') return
    void api.plugins().then((records) => {
      const enabled = new Set(records.filter((r) => r.enabled).map((r) => r.id))
      let changed = false
      for (const id of externalIDs) {
        const p = registry.get(id)
        if (!p) continue
        if (!enabled.has(id) && !p.failed) { p.failed = true; changed = true }
        else if (enabled.has(id) && p.failed) { p.failed = false; changed = true }
      }
      if (changed) registryWaiters.forEach((w) => w())
    }).catch(() => {})
  }, 30000)
}

/** 订阅注册表变化（插件异步加载完成后刷新选择器）。 */
export function onPluginsChanged(cb: () => void): () => void {
  registryWaiters.add(cb)
  return () => { registryWaiters.delete(cb) }
}

const configOverrides = new Map<string, Record<string, unknown>>()
const serverConfigs = new Map<string, Record<string, unknown>>()
const configListeners = new Set<(id: string, config: Record<string, unknown>) => void>()

// 账号级配置同步（PLG-11）：启动时拉取开关与各插件配置，作为运行时默认值。
export function loadPluginConfigs(): void {
  void api.pluginConfigStatus().then(async (s) => {
    if (!s.syncEnabled) return
    await Promise.all([...registry.values()].map(async (p) => {
      try {
        const cfg = await api.getPluginConfig(p.manifest.id)
        serverConfigs.set(p.manifest.id, cfg.config)
        configOverrides.set(p.manifest.id, cfg.config)
      } catch { /* 无配置端点 / 离线：用本地缓存 */ }
    }))
  }).catch(() => {})
}

// 配置在设置页变更时通知已挂载插件读取新值（无需刷新，PLG-10）。
window.addEventListener('sonrai:plugin-config', (e) => {
  const { id, config } = (e as CustomEvent<{ id: string; config: Record<string, unknown> }>).detail || {}
  if (!id) return
  configOverrides.set(id, config)
  serverConfigs.set(id, config)
  configListeners.forEach((cb) => cb(id, config))
})

// ---------- 歌词缓存（插件共享，按曲目 id） ----------
// 值：null = 加载中；{ lyrics } = 完成（lyrics 可能为 null 表示无歌词）。
const lyricsCache = new Map<number, { lyrics: PluginLyrics | null } | null>()
const lyricsWaiters = new Set<() => void>()

function ensureLyrics(itemId: number): void {
  if (!itemId || lyricsCache.has(itemId)) return
  lyricsCache.set(itemId, null) // 标记加载中
  void api.lyrics(itemId).then((l) => {
    lyricsCache.set(itemId, {
      lyrics: l ? { synced: l.synced, offsetMs: l.offsetMs, lines: l.lines.map((x) => ({ startMs: x.startMs, text: x.text })), plain: l.plain } : null,
    })
    lyricsWaiters.forEach((w) => w())
  }).catch(() => {
    lyricsCache.set(itemId, { lyrics: null })
    lyricsWaiters.forEach((w) => w())
  })
}

// ---------- Context 实现 ----------
function snapshot(): PluginState {
  const st: PlayerState = usePlayer.getState()
  const item = st.currentItem
  const book = st.book
  const collectionId = book?.id ?? item?.collectionId ?? 0
  const hasArtwork = book ? !!book.artworkItemId : !!item?.hasArtwork
  // 插件宿主按需预取歌词（仅音乐曲目）；同步快照读缓存，异步完成后通知订阅者。
  const lyricId = !book && item ? item.id : 0
  if (lyricId) ensureLyrics(lyricId)
  const cached = lyricId ? lyricsCache.get(lyricId) : undefined
  const lyrics = cached ? cached.lyrics : null
  const lyricsReady = lyricId ? cached !== undefined && cached !== null : true
  // 第一行"真正开口唱"的时间：跳过元数据行（歌名 - 歌手 / 词 / 曲 / 编曲 / by: 等），
  // 前奏期间松鼠只做倾听口型，不跟着乐器乱唱。
  const metaLine = /^([\[(]?\s*(ti|ar|al|by|offset|词|曲|编曲|作词|作曲|演唱|lyrics?|music)[^\])]*[\])]?\s*[:：-])|^\s*(词|曲|编曲|作词|作曲)[：:]/
  const vocalLines = lyrics?.synced ? lyrics.lines.filter((l) => {
    const t = l.text.trim()
    if (!t || t === '·') return false
    if (metaLine.test(t)) return false
    // "歌名 - 歌手" 元数据行（LRC 常见的第 0 行），时间很早且含 " - "
    if (l.startMs < 1500 && /\s[-–—]\s/.test(t)) return false
    return true
  }) : []
  const firstLyricMs = vocalLines.length
    ? Math.max(0, Math.min(...vocalLines.map((l) => l.startMs)) - lyrics!.offsetMs)
    : -1
  return {
    playing: st.playing,
    positionSec: st.positionSec,
    durationSec: st.durationSec,
    rate: st.rate,
    volume: st.volume,
    contentKey: book ? `b:${book.id}` : item ? `i:${item.id}` : '',
    currentItem: item ? {
      id: item.id, collectionId: item.collectionId, title: item.title,
      artist: item.artist || '', hasArtwork: item.hasArtwork, contentType: item.contentType,
    } : null,
    title: book?.title || item?.title || '',
    artist: book ? (book.authors?.join(', ') || book.albumArtist || '') : (item?.artist || ''),
    artworkUrl: collectionId && hasArtwork ? api.artworkURL(collectionId, 'medium') : '',
    contentType: st.contentType,
    bookTitle: book?.title || null,
    theater: st.theater,
    expanded: st.expanded,
    view: hostView,
    firstLyricMs,
    lyricsReady,
  }
}

function detectMotion(): MotionMode {
  try {
    if (document.documentElement.dataset.lowPower === '1' || isCarEnvironment()) return 'static'
    if (matchMedia('(prefers-reduced-motion: reduce)').matches) return 'reduced'
  } catch { /* noop */ }
  return 'full'
}

interface InternalContext extends PluginContext {
  __emit(type: PluginEventType, payload?: unknown): void
  __dispose(): void
}

function makeContext(entry: RegisteredPlugin): InternalContext {
  const caps = new Set(entry.manifest.capabilities)
  const analysis = caps.has('audio-analysis') ? audioAnalysis() : null
  const cfgKey = `sonrai:plugin:${entry.manifest.id}`
  let config: Record<string, unknown> = { ...(entry.manifest.defaults || {}) }
  try {
    const raw = localStorage.getItem(cfgKey)
    if (raw) config = { ...config, ...JSON.parse(raw) }
  } catch { /* 隐私模式忽略 */ }
  // 设置页刚改过的配置覆盖本地缓存（PLG-10 即时生效）。
  const override = configOverrides.get(entry.manifest.id)
  if (override) config = { ...config, ...override }

  const listeners = new Set<() => void>()
  const events = new Map<PluginEventType, Set<(p?: unknown) => void>>()
  const unsub = usePlayer.subscribe(() => listeners.forEach((l) => l()))
  const onLyrics = () => listeners.forEach((l) => l())
  lyricsWaiters.add(onLyrics)
  const onCfg = (id: string, next: Record<string, unknown>) => {
    if (id !== entry.manifest.id) return
    config = { ...config, ...next }
    listeners.forEach((l) => l())
    self.__emit('configchange', config)
  }
  configListeners.add(onCfg)
  const onVis = () => self.__emit('visibilitychange', document.visibilityState === 'visible')

  let disposed = false
  const self: InternalContext = {
    id: entry.manifest.id,
    manifest: entry.manifest,
    getState: snapshot,
    subscribe(listener) { listeners.add(listener); return () => { listeners.delete(listener) } },
    on(event, cb) {
      if (!events.has(event)) events.set(event, new Set())
      events.get(event)!.add(cb)
      return () => { events.get(event)?.delete(cb) }
    },
    lyrics() {
      if (!caps.has('lyrics')) return null
      const id = usePlayer.getState().currentItem?.id ?? 0
      const hit = id ? lyricsCache.get(id) : undefined
      return hit ? hit.lyrics : null
    },
    amplitude() { return analysis ? analysis.amplitude() : 0 },
    frequencies() { return analysis ? analysis.frequencies() : new Uint8Array(0) },
    raf(cb) {
      if (!caps.has('raf')) return () => {}
      let id = 0, alive = true
      const loop = (t: number) => { if (!alive || disposed) return; cb(t); id = requestAnimationFrame(loop) }
      id = requestAnimationFrame(loop)
      return () => { alive = false; cancelAnimationFrame(id) }
    },
    setConfig(patch) {
      config = { ...config, ...patch }
      try { localStorage.setItem(cfgKey, JSON.stringify(config)) } catch { /* noop */ }
      self.__emit('configchange', config)
    },
    config: () => ({ ...config }),
    motion: detectMotion,
    showOSD(msg) { showOSD(msg) },
    log(level, msg) {
      if (level === 'error') console.error(`[sonrai-plugin:${entry.manifest.id}]`, msg)
      else console.warn(`[sonrai-plugin:${entry.manifest.id}]`, msg)
    },
    __emit(type, payload) { events.get(type)?.forEach((cb) => cb(payload)) },
    __dispose() {
      disposed = true
      unsub()
      lyricsWaiters.delete(onLyrics)
      configListeners.delete(onCfg)
      document.removeEventListener('visibilitychange', onVis)
      listeners.clear(); events.clear()
    },
  }
  document.addEventListener('visibilitychange', onVis)
  return self
}

// ---------- React 适配层 ----------
/**
 * 把一个插件工厂挂到 React 树。stage 容器由本组件创建，插件控制器拥有其内部结构。
 * 出错自动回退：宿主收到 onFatal 后切回内置样式。
 */
export function PluginStage({ entry, onFatal }: { entry: RegisteredPlugin; onFatal: () => void }) {
  const hostRef = useRef<HTMLDivElement>(null)
  const controllerRef = useRef<PluginController | null>(null)
  const [renderError, setRenderError] = useState(false)

  useEffect(() => {
    const host = hostRef.current
    if (!host) return
    let cancelled = false
    const ctx = makeContext(entry)

    try {
      const factory = entry.factory
      if (!factory) throw new Error('插件入口缺失')
      const ctrl = factory(ctx)
      if (cancelled) { ctrl.destroy(); return }
      ctrl.mount(host, ctx)
      controllerRef.current = ctrl
      ctrl.update?.(ctx, new Set(['playing', 'positionSec', 'contentKey', 'config'] as (keyof PluginState)[]))
    } catch (err) {
      console.error('[sonrai-plugin] 加载失败', err)
      setRenderError(true)
      onFatal()
      return () => {}
    }

    // 状态订阅：把 zustand 变化 + 歌词异步就绪映射为 Context 更新/事件
    let prev = snapshot()
    const diff = () => {
      const next = snapshot()
      const changed = new Set<keyof PluginState>()
      ;(Object.keys(next) as (keyof PluginState)[]).forEach((k) => {
        if (next[k] !== prev[k]) changed.add(k)
      })
      const ctrl = controllerRef.current
      if (ctrl?.update && changed.size) ctrl.update(ctx, changed)
      if (next.playing !== prev.playing) ctx.__emit(next.playing ? 'play' : 'pause')
      if (next.contentKey !== prev.contentKey) ctx.__emit('trackchange', next.contentKey)
      if (next.rate !== prev.rate) ctx.__emit('ratechange', next.rate)
      if (next.volume !== prev.volume) ctx.__emit('volumechange', next.volume)
      if (Math.abs(next.positionSec - prev.positionSec) > 3 && !next.playing) ctx.__emit('seek', next.positionSec)
      prev = next
    }
    const unsubscribe = usePlayer.subscribe(diff)
    lyricsWaiters.add(diff)
    const onView = () => diff()
    viewWaiters.add(onView)

    const ro = typeof ResizeObserver !== 'undefined' ? new ResizeObserver((entries) => {
      const r = entries[0]?.contentRect
      if (r) controllerRef.current?.resize?.(r.width, r.height, ctx)
    }) : null
    ro?.observe(host)

    return () => {
      cancelled = true
      unsubscribe()
      lyricsWaiters.delete(diff)
      viewWaiters.delete(onView)
      ro?.disconnect()
      controllerRef.current?.destroy()
      controllerRef.current = null
      ctx.__dispose()
      host.replaceChildren()
    }
  }, [entry, onFatal])

  if (renderError) return null
  return createElement('div', {
    ref: hostRef,
    className: 'fls-stage-inner plugin-stage-host',
    'data-plugin': entry.manifest.id,
  } as HTMLAttributes<HTMLDivElement>)
}

// 供设置页读取插件配置（预留）
export function pluginConfig(id: string): Record<string, unknown> {
  try { return JSON.parse(localStorage.getItem(`sonrai:plugin:${id}`) || '{}') } catch { return {} }
}
