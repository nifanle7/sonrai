import { useEffect, useState } from 'react'
import { api, fmtDuration, type Collection, type MediaItem, type RadioSeed } from '../api'
import { Card } from '../components/Cards'
import { usePlayer } from '../player'
import Icon, { type IconName } from '../components/Icon'
import Artwork from '../components/Artwork'

// 首页货架（BRS-09，模块化 + 可配置）：模块可显隐 / 排序 / 增删，配置存 localStorage。
type ModuleId = 'continue' | 'recent' | 'favorites' | 'books' | 'genres' | 'stats' | 'musicNew' | 'bookNew' | 'topRated' | 'history' | 'decades' | 'series' | 'topAlbums' | 'recentMusic' | 'dailyMix' | 'privateFm'

type ModuleGroup = 'music' | 'book' | 'common'
interface ModuleDef {
  id: ModuleId
  name: string
  icon: IconName
  desc: string
  group: ModuleGroup
  /** 互斥模块：内容高度重叠，同时开启时开启一个会自动关闭另一个 */
  exclusiveWith?: ModuleId[]
}

const MODULES: ModuleDef[] = [
  { id: 'continue', name: '继续收听', icon: 'play', desc: '未听完的音乐与书（书乐通用，与书架继续听互斥）', group: 'common', exclusiveWith: ['books'] },
  { id: 'recent', name: '最近加入', icon: 'clock', desc: '最近扫描入库（书乐通用，与新专辑/新书互斥）', group: 'common', exclusiveWith: ['musicNew', 'bookNew'] },
  { id: 'favorites', name: '我的收藏', icon: 'heart', desc: '收藏的专辑', group: 'common' },
  { id: 'books', name: '书架继续听', icon: 'book', desc: '有声书进度（与继续收听互斥）', group: 'book', exclusiveWith: ['continue'] },
  { id: 'genres', name: '按流派', icon: 'note', desc: '流派快捷入口', group: 'music' },
  { id: 'stats', name: '收听概览', icon: 'stats', desc: '本月听书/音乐时长', group: 'common' },
  { id: 'musicNew', name: '新专辑', icon: 'disc', desc: '最近入库的音乐（与最近加入互斥）', group: 'music', exclusiveWith: ['recent', 'bookNew'] },
  { id: 'bookNew', name: '新书上架', icon: 'book', desc: '最近入库的有声书（与最近加入互斥）', group: 'book', exclusiveWith: ['recent', 'musicNew'] },
  { id: 'topRated', name: '高分专辑', icon: 'star', desc: '评分 4 星以上的音乐', group: 'music' },
  { id: 'history', name: '最近播放', icon: 'clock', desc: '最近听过的曲目（书乐通用，与最近播放的音乐互斥）', group: 'common', exclusiveWith: ['recentMusic'] },
  { id: 'decades', name: '按年代', icon: 'disc', desc: '按发行年代快捷筛选', group: 'music' },
  { id: 'series', name: '系列书架', icon: 'book', desc: '有声书系列', group: 'book' },
  { id: 'topAlbums', name: '常听专辑', icon: 'disc', desc: '按播放次数排名的音乐专辑', group: 'music' },
  { id: 'recentMusic', name: '最近播放的音乐', icon: 'clock', desc: '最近听过的曲目（与最近播放互斥）', group: 'music', exclusiveWith: ['history'] },
  { id: 'dailyMix', name: '今日推荐', icon: 'sparkle', desc: '每天更新的私人推荐（基于红心与历史）', group: 'music' },
  { id: 'privateFm', name: '私人 FM', icon: 'random', desc: '无限电台：红心/最近/全局种子/心动模式', group: 'music' },
]

// 默认模块去重：recent 覆盖"最近加入"（含书乐），continue 覆盖"继续收听"（含书乐），
// 不再同时开启 musicNew / books 等重叠模块。
const DEFAULT_MODULES: ModuleId[] = ['continue', 'dailyMix', 'privateFm', 'recent', 'favorites', 'topAlbums']
const CONFIG_KEY = 'sonrai:homeModules'

function loadConfig(): ModuleId[] {
  try {
    const raw = localStorage.getItem(CONFIG_KEY)
    if (!raw) return DEFAULT_MODULES
    const arr = JSON.parse(raw)
    if (Array.isArray(arr)) return dedupe(arr.filter((x) => MODULES.some((m) => m.id === x)) as ModuleId[])
  } catch { /* ignore */ }
  return DEFAULT_MODULES
}

// 互斥去重：保留先出现的模块，移除与其互斥的后续模块（兼容旧配置）
function dedupe(ids: ModuleId[]): ModuleId[] {
  const out: ModuleId[] = []
  for (const id of ids) {
    const def = MODULES.find((m) => m.id === id)
    if (def?.exclusiveWith?.some((x) => out.includes(x))) continue
    if (out.includes(id)) continue
    out.push(id)
  }
  return out
}

export default function Home({ user }: { user?: import('../api').User } = {}) {
  const [modules, setModules] = useState<ModuleId[]>(loadConfig)
  const [editing, setEditing] = useState(false)
  const [tick, setTick] = useState(0)
  const [scan, setScan] = useState<{ total: number; done: number; running: boolean }>({ total: 0, done: 0, running: false })

  useEffect(() => {
    const on = () => setTick((t) => t + 1)
    addEventListener('sonrai:refresh', on)
    return () => removeEventListener('sonrai:refresh', on)
  }, [])
  useEffect(() => {
    const iv = setInterval(async () => {
      const s = await api.scanStatus().catch(() => [])
      const run = (s || []).filter((x) => x.status === 'running')
      setScan({ running: run.length > 0, total: run.reduce((a, b) => a + b.total, 0), done: run.reduce((a, b) => a + b.done, 0) })
    }, 2000)
    return () => clearInterval(iv)
  }, [])

  const save = (next: ModuleId[]) => {
    setModules(next); localStorage.setItem(CONFIG_KEY, JSON.stringify(next))
    // 写回服务端账号（异步；失败不影响本地生效）
    void api.patchMe({ home_modules: JSON.stringify(next) }).catch(() => {})
  }
  // 登录成功后：服务端配置优先，覆盖本地兜底
  useEffect(() => {
    if (user?.homeModules) {
      try {
        const arr = JSON.parse(user.homeModules)
        if (Array.isArray(arr)) {
          const valid = arr.filter((x) => MODULES.some((m) => m.id === x))
          setModules(valid); localStorage.setItem(CONFIG_KEY, JSON.stringify(valid))
        }
      } catch { /* ignore */ }
    }
  }, [user?.homeModules])
  const toggle = (id: ModuleId) => {
    if (modules.includes(id)) { save(modules.filter((x) => x !== id)); return }
    // 开启时自动关闭互斥模块（内容重叠），避免首页出现两个几乎一样的货架
    const def = MODULES.find((m) => m.id === id)
    const next = [...modules.filter((x) => !def?.exclusiveWith?.includes(x)), id]
    save(dedupe(next))
  }
  const move = (idx: number, dir: -1 | 1) => {
    const next = [...modules]
    const j = idx + dir
    if (j < 0 || j >= next.length) return
    ;[next[idx], next[j]] = [next[j], next[idx]]
    save(next)
  }

  return (
    <div>
      <div className="page-head">
        <h2>首页</h2>
        <span className="page-sub">
          {new Date().toLocaleDateString('zh-CN', { month: 'long', day: 'numeric', weekday: 'long' })}
        </span>
      </div>
      <div style={{ display: 'flex', justifyContent: 'flex-end', marginBottom: 8 }}>
        <button className={`btn ghost ${editing ? 'primary' : ''}`} onClick={() => setEditing(!editing)}>
          <Icon name={editing ? 'check' : 'settings'} size={15} /> {editing ? '完成' : '自定义首页'}
        </button>
      </div>

      {editing && (
        <section className="shelf home-config">
          <h3>自定义首页模块 <span className="page-sub" style={{ fontWeight: 400 }}>调整立即生效，下方页面实时跟随</span></h3>
          {(['common', 'music', 'book'] as ModuleGroup[]).map((group) => (
            <div key={group} className="home-config-group">
              <div className="home-config-group-title">
                <Icon name={group === 'music' ? 'music' : group === 'book' ? 'book' : 'grid'} size={15} />
                {group === 'music' ? '音乐模块' : group === 'book' ? '有声书模块' : '通用模块'}
              </div>
              <div className="home-config-list">
                {MODULES.filter((m) => m.group === group).map((m) => {
                  const on = modules.includes(m.id)
                  const idx = modules.indexOf(m.id)
                  return (
                    <div key={m.id} className={`home-config-row ${on ? 'is-active' : ''}`}>
                      <button className="home-config-toggle" onClick={() => toggle(m.id)} aria-pressed={on}>
                        <Icon name={on ? 'check' : 'plus'} size={15} />
                      </button>
                      <Icon name={m.icon} size={17} />
                      <div style={{ flex: 1 }}>
                        <b>{m.name}</b>
                        <div className="chapter-state">{m.desc}</div>
                        {m.exclusiveWith && <span className="module-exclusive-badge" title={`开启后自动关闭：${m.exclusiveWith.map((x) => MODULES.find((d) => d.id === x)?.name || x).join('、')}`}>互斥</span>}
                      </div>
                      {on && <span className="home-config-order" title="首页显示顺序">#{idx + 1}</span>}
                      {on && <>
                        <button className="pbtn" disabled={idx <= 0} onClick={() => move(idx, -1)} aria-label="上移"><Icon name="up" size={14} /></button>
                        <button className="pbtn" disabled={idx >= modules.length - 1} onClick={() => move(idx, 1)} aria-label="下移"><Icon name="down" size={14} /></button>
                      </>}
                    </div>
                  )
                })}
              </div>
            </div>
          ))}
        </section>
      )}

      {scan.running && (
        <div className="chip" style={{ marginBottom: 16, padding: '8px 14px' }} role="status">
          <Icon name="disc" size={14} /> 曲库扫描中… {scan.done}/{scan.total}（扫描未结束即可浏览）
        </div>
      )}

      {modules.map((id) => <HomeModule key={id} id={id} tick={tick} />)}
    </div>
  )
}

function HomeModule({ id, tick }: { id: ModuleId; tick: number }) {
  switch (id) {
    case 'continue': return <ContinueModule tick={tick} />
    case 'recent': return <RecentModule tick={tick} />
    case 'favorites': return <FavoritesModule />
    case 'books': return <BooksModule tick={tick} />
    case 'genres': return <GenresModule tick={tick} />
    case 'stats': return <StatsModule />
    case 'musicNew': return <TypeModule tick={tick} type="music" title="新专辑" />
    case 'bookNew': return <TypeModule tick={tick} type="audiobook" title="新书上架" />
    case 'topRated': return <TopRatedModule tick={tick} />
    case 'history': return <HistoryModule />
    case 'decades': return <DecadesModule tick={tick} />
    case 'series': return <SeriesModule tick={tick} />
    case 'topAlbums': return <TopAlbumsModule tick={tick} />
    case 'recentMusic': return <RecentMusicModule />
    case 'dailyMix': return <DailyMixModule tick={tick} />
    case 'privateFm': return <PrivateFmModule />
  }
}

// 模块类型徽标：已移除——首页各模块标题不再加"音乐/有声书"徽标（避免累赘）。
// 保留空组件以免改动全部调用点。
function ModuleType(_props: { kind: ModuleGroup }) {
  return null
}

// ---- 继续收听 ----
function ContinueModule({ tick }: { tick: number }) {
  const [items, setItems] = useState<Collection[]>([])
  useEffect(() => {
    void api.recent(12).then((r) => setItems((r || []).map((x) => ({
      ...x.collection,
      progress: { positionSec: x.positionSec, chapterIndex: x.chapterIndex, completed: x.completed,
        collectionId: x.collection.id, mediaItemId: 0, contentType: x.contentType, device: '', updatedAt: x.updatedAt } as never,
    })))).catch(() => {})
  }, [tick])
  if (!items.length) return null
  return (
    <section className="shelf">
      <h3><Icon name="play" size={18} /> 继续收听<ModuleType kind="common" /></h3>
      <div className="grid">{items.map((c) => <Card key={c.id} c={c} />)}</div>
    </section>
  )
}

// ---- 最近加入 ----
function RecentModule({ tick }: { tick: number }) {
  const [items, setItems] = useState<Collection[]>([])
  useEffect(() => {
    void api.collections({ sortBy: 'addedAt', order: 'desc', limit: 12 }).then((c) => setItems(c?.items || [])).catch(() => {})
  }, [tick])
  return (
    <section className="shelf">
      <h3><Icon name="clock" size={18} /> 最近加入<ModuleType kind="common" /></h3>
      {items.length
        ? <div className="grid">{items.map((c) => <Card key={c.id} c={c} />)}</div>
        : <div className="empty"><div className="big"><Icon name="sparkle" size={40} /></div><p>曲库还是空的。在 <b>设置 → 曲库</b> 添加目录，或等待首次扫描完成。</p></div>}
    </section>
  )
}

// ---- 今日推荐（网易云式每日私人推荐）：多列紧凑曲目列表 ----
// 用当天日期作 nonce，保证同一天列表稳定；基于红心+最近播放种子，逐级兜底。
function DailyMixModule({ tick }: { tick: number }) {
  const [items, setItems] = useState<MediaItem[]>([])
  const playQueue = usePlayer((s) => s.playQueue)
  const today = new Date().toISOString().slice(0, 10)
  useEffect(() => {
    let alive = true
    const seedDate = today + (tick ? '' : '')
    void api.radio({ favorite: true }, seedDate, 30).catch(() => ({ items: [] as MediaItem[] }))
      .then(async (r) => {
        let list = r.items || []
        if (list.length < 8) {
          const more = await api.radio({ recent: true }, seedDate, 30).catch(() => null)
          const ids = new Set(list.map((i) => i.id))
          list = [...list, ...(more?.items || []).filter((i) => !ids.has(i.id))]
        }
        if (list.length < 8) {
          const more = await api.radio({}, seedDate, 30).catch(() => null)
          const ids = new Set(list.map((i) => i.id))
          list = [...list, ...(more?.items || []).filter((i) => !ids.has(i.id))]
        }
        if (alive) setItems(list.slice(0, 24))
      }).catch(() => {})
    return () => { alive = false }
  }, [today, tick])
  if (!items.length) return null
  return (
    <section className="shelf daily-mix">
      <h3><Icon name="sparkle" size={18} /> 今日推荐 <span className="page-sub" style={{ fontWeight: 400 }}>{today} · 每天更新</span><ModuleType kind="music" /></h3>
      <div className="daily-track-grid">
        {items.map((m, i) => (
          <button key={m.id} className="daily-track" title={`播放 ${m.title}`}
            onClick={() => playQueue(items, i)}>
            <span className="daily-track-idx">{String(i + 1).padStart(2, '0')}</span>
            <Artwork id={m.collectionId} hasArtwork={m.hasArtwork} className="daily-track-cover" />
            <span className="daily-track-meta">
              <span className="daily-track-title">{m.title}</span>
              <small className="page-sub">{m.artist}</small>
            </span>
          </button>
        ))}
      </div>
    </section>
  )
}

// ---- 私人 FM（电台入口可视化）----
function PrivateFmModule() {
  const startRadio = usePlayer((s) => s.startRadio)
  const startHeartbeat = usePlayer((s) => s.startHeartbeat)
  const heartbeatActive = usePlayer((s) => s.heartbeatActive)
  const modes: { key: string; label: string; icon: IconName; seed?: RadioSeed; desc: string; onClick?: () => void; active?: boolean }[] = [
    { key: 'heartbeat', label: '心动模式', icon: 'heartbeat', desc: '红心原曲 + 相似曲，发现更多好歌', onClick: () => void startHeartbeat(), active: heartbeatActive },
    { key: 'fav', label: '红心电台', icon: 'heart', seed: { favorite: true }, desc: '根据我喜欢的歌曲' },
    { key: 'recent', label: '回忆电台', icon: 'clock', seed: { recent: true }, desc: '从最近听过出发' },
    { key: 'all', label: '随机电台', icon: 'random', seed: {}, desc: '全库无限随机' },
  ]
  return (
    <section className="shelf private-fm">
      <h3><Icon name="random" size={18} /> 私人 FM <ModuleType kind="music" /></h3>
      <div className="fm-grid">
        {modes.map((m) => (
          <button key={m.key} className={`fm-card ${m.active ? 'is-active' : ''}`}
            onClick={() => m.seed ? void startRadio(m.seed) : m.onClick?.()}>
            <Icon name={m.icon} size={26} filled={m.active} />
            <b>{m.label}</b>
            <small className="page-sub">{m.desc}</small>
          </button>
        ))}
      </div>
    </section>
  )
}

// ---- 我的收藏 ----
function FavoritesModule() {
  const [items, setItems] = useState<Collection[]>([])
  const [tick, setTick] = useState(0)
  useEffect(() => {
    const on = () => setTick((t) => t + 1)
    addEventListener('sonrai:refresh', on)
    void api.collections({ favorite: '1', limit: 12 }).then((c) => setItems(c?.items || [])).catch(() => [])
    return () => removeEventListener('sonrai:refresh', on)
  }, [tick])
  if (!items.length) return null
  return (
    <section className="shelf">
      <h3><Icon name="heart" size={18} /> 我的收藏<ModuleType kind="common" /></h3>
      <div className="grid">{items.map((c) => <Card key={c.id} c={c} />)}</div>
    </section>
  )
}

// ---- 书架继续听 ----
function BooksModule({ tick }: { tick: number }) {
  const [items, setItems] = useState<Collection[]>([])
  useEffect(() => {
    void api.collections({ contentType: 'audiobook', sortBy: 'addedAt', order: 'desc', limit: 12 })
      .then((c) => setItems((c?.items || []).filter((x) => x.progress && !x.progress.completed))).catch(() => {})
  }, [tick])
  if (!items.length) return null
  return (
    <section className="shelf">
      <h3><Icon name="book" size={18} /> 书架 · 继续听<ModuleType kind="book" /></h3>
      <div className="grid">{items.map((c) => <Card key={c.id} c={c} />)}</div>
    </section>
  )
}

// ---- 按流派 ----
function GenresModule({ tick }: { tick: number }) {
  const [genres, setGenres] = useState<string[]>([])
  useEffect(() => {
    void api.collections({ contentType: 'music', limit: 200 }).then((c) => {
      const s = new Set<string>()
      for (const x of c?.items || []) for (const g of x.genres || []) s.add(g)
      setGenres([...s].slice(0, 12))
    }).catch(() => {})
  }, [tick])
  if (!genres.length) return null
  return (
    <section className="shelf">
      <h3><Icon name="note" size={18} /> 按流派逛逛<ModuleType kind="music" /></h3>
      <div className="genre-chips">
        {genres.map((g) => <button key={g} className="chip" onClick={() => { location.hash = `#/search?q=${encodeURIComponent(g)}` }}>{g}</button>)}
      </div>
    </section>
  )
}

// ---- 分类型新上架（音乐 / 有声书） ----
function TypeModule({ tick, type, title }: { tick: number; type: 'music' | 'audiobook'; title: string }) {
  const [items, setItems] = useState<Collection[]>([])
  useEffect(() => {
    void api.collections({ contentType: type, sortBy: 'addedAt', order: 'desc', limit: 12 })
      .then((c) => setItems(c?.items || [])).catch(() => {})
  }, [tick, type])
  if (!items.length) return null
  return (
    <section className="shelf">
      <h3><Icon name={type === 'music' ? 'disc' : 'book'} size={18} /> {title}<ModuleType kind={type === 'music' ? 'music' : 'book'} /></h3>
      <div className="grid">{items.map((c) => <Card key={c.id} c={c} />)}</div>
    </section>
  )
}

// ---- 高分专辑 ----
// ---- 常听专辑（音乐统计 TopAlbums）----
function TopAlbumsModule({ tick }: { tick: number }) {
  const [items, setItems] = useState<Collection[]>([])
  useEffect(() => {
    void api.stats(30).then(async (st) => {
      const names = (st.topAlbums || []).slice(0, 8).map((f) => f.name)
      if (!names.length) { setItems([]); return }
      const all = await api.collections({ contentType: 'music', limit: 200 }).catch(() => null)
      const map = new Map((all?.items || []).map((c) => [c.title, c]))
      setItems(names.map((n) => map.get(n)).filter(Boolean) as Collection[])
    }).catch(() => {})
  }, [tick])
  if (!items.length) return null
  return (
    <section className="shelf">
      <h3><Icon name="disc" size={18} /> 常听专辑<ModuleType kind="music" /></h3>
      <div className="grid">{items.map((c) => <Card key={c.id} c={c} />)}</div>
    </section>
  )
}

// ---- 最近播放的音乐 ----
function RecentMusicModule() {
  const [items, setItems] = useState<Awaited<ReturnType<typeof api.history>>>([])
  const play = usePlayer((s) => s.playCollection)
  useEffect(() => { void api.history(12).then((h) => setItems((h || []).filter((x) => x.contentType === 'music'))).catch(() => {}) }, [])
  if (!items.length) return null
  return (
    <section className="shelf">
      <h3><Icon name="clock" size={18} /> 最近播放<ModuleType kind="music" /></h3>
      <div className="recent-music-grid">
        {items.map((h, i) => (
          <button key={`${h.mediaItemId}-${i}`} className="recent-music-item" title={`播放 ${h.title}`}
            onClick={() => { location.hash = `#/collection/${h.collectionId}` }}>
            <Artwork id={h.collectionId} hasArtwork={h.hasArtwork !== false} className="recent-music-cover" />
            <span className="recent-music-title">{h.title}</span>
            <small className="recent-music-artist">{h.artist}</small>
          </button>
        ))}
      </div>
    </section>
  )
}

function TopRatedModule({ tick }: { tick: number }) {
  const [items, setItems] = useState<Collection[]>([])
  useEffect(() => {
    void api.collections({ contentType: 'music', sortBy: 'rating', order: 'desc', limit: 12 })
      .then((c) => setItems((c?.items || []).filter((x) => (x.rating || 0) >= 4))).catch(() => {})
  }, [tick])
  if (!items.length) return null
  return (
    <section className="shelf">
      <h3><Icon name="star" size={18} /> 高分专辑<ModuleType kind="music" /></h3>
      <div className="grid">{items.map((c) => <Card key={c.id} c={c} />)}</div>
    </section>
  )
}

// ---- 最近播放 ----
function HistoryModule() {
  const [items, setItems] = useState<Awaited<ReturnType<typeof api.history>>>([])
  useEffect(() => { void api.history(8).then(setItems).catch(() => {}) }, [])
  if (!items.length) return null
  return (
    <section className="shelf">
      <h3><Icon name="clock" size={18} /> 最近播放<ModuleType kind="common" /></h3>
      <div className="history-grid">
        {items.map((h, i) => (
          <button key={`${h.mediaItemId}-${i}`} className="history-item" onClick={() => { location.hash = `#/collection/${h.collectionId}` }}>
            <span className="history-title">{h.title}</span>
            <span className="chapter-state">{h.artist}</span>
          </button>
        ))}
      </div>
    </section>
  )
}

// ---- 按年代 ----
function DecadesModule({ tick }: { tick: number }) {
  const [decades, setDecades] = useState<number[]>([])
  useEffect(() => {
    void api.collections({ contentType: 'music', limit: 300 }).then((c) => {
      const s = new Set<number>()
      for (const x of c?.items || []) if (x.year >= 1900) s.add(Math.floor(x.year / 10) * 10)
      setDecades([...s].sort((a, b) => b - a).slice(0, 10))
    }).catch(() => {})
  }, [tick])
  if (!decades.length) return null
  return (
    <section className="shelf">
      <h3><Icon name="disc" size={18} /> 按年代<ModuleType kind="music" /></h3>
      <div className="genre-chips">
        {decades.map((d) => <button key={d} className="chip" onClick={() => { location.hash = `#/search?q=${d}` }}>{d}s</button>)}
      </div>
    </section>
  )
}

// ---- 系列书架 ----
function SeriesModule({ tick }: { tick: number }) {
  const [items, setItems] = useState<Collection[]>([])
  useEffect(() => {
    void api.collections({ contentType: 'audiobook', limit: 200 }).then((c) => {
      const seen = new Set<string>()
      setItems((c?.items || []).filter((x) => x.series && !seen.has(x.series!) && seen.add(x.series!)).slice(0, 12))
    }).catch(() => {})
  }, [tick])
  if (!items.length) return null
  return (
    <section className="shelf">
      <h3><Icon name="book" size={18} /> 系列书架<ModuleType kind="book" /></h3>
      <div className="grid">{items.map((c) => <Card key={c.id} c={c} />)}</div>
    </section>
  )
}

// ---- 收听概览 ----
function StatsModule() {
  const [st, setSt] = useState<Awaited<ReturnType<typeof api.stats>> | null>(null)
  useEffect(() => { void api.stats(30).then(setSt).catch(() => {}) }, [])
  if (!st) return null
  return (
    <section className="shelf">
      <h3><Icon name="stats" size={18} /> 收听概览<ModuleType kind="common" /></h3>
      <div className="stat-grid">
        <div className="stat-card"><div className="stat-label">本月听书</div><div className="stat-value">{fmtDuration(st.listenedSeconds, true)}</div></div>
        <div className="stat-card"><div className="stat-label">听完的书</div><div className="stat-value">{st.thisYear.booksFinished} 本</div></div>
        <div className="stat-card"><div className="stat-label">完读率</div><div className="stat-value">{Math.round(st.completionRate)}%</div></div>
      </div>
      <button className="btn ghost" onClick={() => { location.hash = '#/stats' }}>查看完整统计 <Icon name="arrow" size={14} /></button>
    </section>
  )
}

export function TotalRemaining({ books }: { books: Collection[] }) {
  let left = 0
  let n = 0
  for (const b of books) {
    if (b.progress && !b.progress.completed) { left += Math.max(0, (b.durationTotal || b.durationSec) - b.progress.positionSec); n++ }
    else if (!b.progress) { left += b.durationTotal || b.durationSec; n++ }
  }
  if (!n) return null
  return <span className="page-sub">未听完剩余 {fmtDuration(left, true)}</span>
}
