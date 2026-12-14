import { useCallback, useEffect, useMemo, useState } from 'react'
import { api, fmtDuration, type Collection, type MediaItem } from '../api'
import { Card } from '../components/Cards'
import { TotalRemaining } from './Home'
import Icon from '../components/Icon'
import { usePlayer } from '../player'
import { usePersistentSort, sortParams } from '../hooks'
import AZList from '../components/AZList'
import VirtualList from '../components/VirtualList'
import { groupLetter } from '../components/AZIndex'

type Seg = 'all' | 'reading' | 'new' | 'finished'

// 书架（ABD-10 / BRS-01）：进行中/未开始/已听完三段 + 排序 + 剩余汇总
export default function Books() {
  const [books, setBooks] = useState<Collection[]>([])
  const [seg, setSeg] = useState<Seg>('all')
  const [sort, setSort] = usePersistentSort('sonrai:bookSort')
  const [randomSort, setRandomSort] = useState(false)
  const playRandom = usePlayer((s) => s.playRandom)
  const [loading, setLoading] = useState(true)
  const [tick, setTick] = useState(0)
  useEffect(() => {
    const on = () => { setLoading(true); setTick((t) => t + 1) }
    addEventListener('sonrai:refresh', on)
    return () => removeEventListener('sonrai:refresh', on)
  }, [])

  useEffect(() => {
    void (async () => {
      const res = await api.collections({ contentType: 'audiobook', ...sortParams(sort), limit: 500 })
      setBooks(res.items || [])
      setLoading(false)
    })()
  }, [sort, tick])

  const state = (b: Collection) => b.progress?.completed ? 'finished' : b.progress ? 'reading' : 'new'
  const shown = books.filter((b) => seg === 'all' || state(b) === seg)
  const count = (s: Seg) => books.filter((b) => s === 'all' || state(b) === s).length

  if (loading) return <GridSkeleton n={8} />

  // 空状态可操作卡片（AUD-UI-07）
  if (!books.length) return (
    <div className="empty">
      <div className="big"><Icon name="book" size={40} /></div>
      <h3>还没有有声书</h3>
      <p>挂载 <code>/audiobooks</code> 并在设置里添加一个「有声书」类型的曲库即可。</p>
      <div className="card-inline">
        <p style={{ marginTop: 0 }}>docker-compose.yml 片段：</p>
        <pre style={{ margin: 0, whiteSpace: 'pre-wrap' }}>{`volumes:
  - /volume1/audiobooks:/audiobooks:ro  # 只读即可
  - ./data:/data`}</pre>
        <p style={{ marginBottom: 0 }}>目录命名支持 <code>系列名 (03) - 书名/</code> 与 <code>作者/书名/</code>。
          Audible 的 <code>.aax</code> 受 DRM 保护，Sonrai 不解析也不绕过——请在购买平台合法导出 MP3/M4B。</p>
      </div>
    </div>
  )

  return (
    <div>
      <div className="page-head">
        <h2>有声书</h2>
        <div style={{ display: 'flex', gap: 10, alignItems: 'center', flexWrap: 'wrap' }}>
          <button className="btn ghost" onClick={() => { location.hash = '#/groups/series' }} title="按系列浏览">
            <Icon name="folder" size={15} /> 按系列
          </button>
          <button className="btn ghost" onClick={() => { location.hash = '#/groups/author' }} title="按作者浏览">
            <Icon name="user" size={15} /> 按作者
          </button>
          <TotalRemaining books={books} />
          <select className="btn ghost" value={sort} onChange={(e) => setSort(e.target.value)} aria-label="排序">
            <option value="title">按书名</option>
            <option value="addedAt">按加入时间</option>
            <option value="lastListened">按上次收听</option>
            <option value="completion">按完成度</option>
            <option value="remainingSecs">按剩余时长</option>
            <option value="seriesPosition">按系列序号</option>
          </select>
        </div>
      </div>
      <div style={{ display: 'flex', gap: 8, marginBottom: 20, flexWrap: 'wrap' }}>
        {([['all', `全部 ${count('all')}`], ['reading', `在听 ${count('reading')}`], ['new', `未开始 ${count('new')}`], ['finished', `已听完 ${count('finished')}`]] as [Seg, string][]).map(([k, label]) => (
          <button key={k} className={`chip ${seg === k ? 'on' : ''}`} style={seg === k ? { background: 'var(--accent)', color: 'var(--on-accent, #fff)' } : {}} onClick={() => setSeg(k)} aria-pressed={seg === k}>{label}</button>
        ))}
      </div>
      <AZList titles={shown.map((b) => b.title)}>
        <div className="grid">{shown.map((b) => <Card key={b.id} c={b} azKey={groupLetter(b.title)} />)}</div>
      </AZList>
    </div>
  )
}

// 音乐（BRS-01）：专辑 + 艺术家视图，支持 CD 平铺 / 列表 / 竖版黑胶三种视图
type MusicView = 'grid' | 'list' | 'vinyl' | 'songs'
const MUSIC_VIEW_KEY = 'sonrai:musicView'

export function Music() {
  const [albums, setAlbums] = useState<Collection[]>([])
  const [sort, setSort] = usePersistentSort('sonrai:musicSort')
  const [randomSort, setRandomSort] = useState(true) // 默认随机排序：进入音乐页即打散展示
  const playRandom = usePlayer((s) => s.playRandom)
  const [view, setView] = useState<MusicView>(() => {
    const v = localStorage.getItem(MUSIC_VIEW_KEY) as MusicView
    return v === 'list' || v === 'vinyl' || v === 'songs' ? v : 'grid'
  })
  const [loading, setLoading] = useState(true)
  const [tick2, setTick2] = useState(0)
  const play = usePlayer((s) => s.playCollection)
  useEffect(() => {
    const on = () => { setLoading(true); setTick2((t) => t + 1) }
    addEventListener('sonrai:refresh', on)
    return () => removeEventListener('sonrai:refresh', on)
  }, [])
  useEffect(() => {
    void (async () => {
      const res = await api.collections({ contentType: 'music', ...sortParams(sort), limit: 500 })
      setAlbums(res.items || [])
      setLoading(false)
    })()
  }, [sort, tick2])
  const setV = (v: MusicView) => { setView(v); localStorage.setItem(MUSIC_VIEW_KEY, v) }
  const shown = useMemo(
    () => (randomSort ? [...albums].sort(() => Math.random() - 0.5) : albums),
    [albums, randomSort],
  )
  if (loading) return <GridSkeleton n={8} />
  if (!albums.length) return (
    <div className="empty"><div className="big"><Icon name="music" size={40} /></div><h3>音乐库是空的</h3>
      <p>挂载 <code>/music</code>（只读即可），在 <b>设置 → 曲库</b> 添加音乐类型的音频库。</p></div>
  )
  return (
    <div>
      <div className="page-head"><h2>音乐</h2>
        <div className="music-toolbar">
          <button className="btn ghost" onClick={() => { location.hash = '#/groups/artist' }} title="按歌手浏览专辑">
            <Icon name="user" size={15} /> 按歌手
          </button>
          <select className="btn ghost" value={sort} onChange={(e) => setSort(e.target.value)} aria-label="排序">
            <option value="title">按专辑名</option><option value="addedAt">按加入时间</option>
            <option value="year">按年份</option><option value="rating">按评分</option><option value="playCount">按播放次数</option>
          </select>
          <div className="view-switch" role="group" aria-label="视图">
            <button className={view === 'grid' ? 'on' : ''} onClick={() => setV('grid')} aria-label="CD 平铺" title="CD 平铺"><Icon name="grid" size={17} /></button>
            <button className={view === 'list' ? 'on' : ''} onClick={() => setV('list')} aria-label="列表" title="列表"><Icon name="list" size={17} /></button>
            <button className={view === 'vinyl' ? 'on' : ''} onClick={() => setV('vinyl')} aria-label="竖版黑胶" title="竖版黑胶"><Icon name="vinyl" size={17} /></button>
            <button className={view === 'songs' ? 'on' : ''} onClick={() => setV('songs')} aria-label="歌曲" title="歌曲"><Icon name="note" size={17} /></button>
          </div>
        </div>
      </div>
      {view !== 'songs' && (
        <div className="album-actions">
          <button className={`btn ghost ${randomSort ? 'primary' : ''}`} onClick={() => setRandomSort(!randomSort)} aria-pressed={randomSort}>
            <Icon name="shuffle" size={15} /> 随机排序
          </button>
          <button className="btn ghost" onClick={() => void playRandom('global')}>
            <Icon name="random" size={15} /> 随机播放
          </button>
        </div>
      )}
      {view === 'grid' && <AZList titles={shown.map((a) => a.title)}>
        <div className="grid">{shown.map((a) => <Card key={a.id} c={a} azKey={groupLetter(a.title)} />)}</div>
      </AZList>}
      {view === 'list' && (
        <div className="music-list">
          {shown.map((a, i) => (
            <div key={a.id} className="music-list-row" role="button" tabIndex={0} data-az={groupLetter(a.title)} onClick={() => void play(a)} onKeyDown={(e) => e.key === 'Enter' && void play(a)}>
              <span className="music-list-num">{i + 1}</span>
              <img className="music-list-cover" src={api.artworkURL(a.id, 'small')} alt="" />
              <span className="music-list-title">{a.title}<small>{a.albumArtist || a.artists?.[0] || ''}</small></span>
              <span className="music-list-meta">{a.numItems} 首 · {fmtDuration(a.durationSec, true)}</span>
              <button className="play-fab" aria-label="播放" onClick={(e) => { e.stopPropagation(); void play(a) }}><Icon name="play" size={14} filled /></button>
            </div>
          ))}
        </div>
      )}
      {view === 'vinyl' && (
        <div className="vinyl-rack" role="list">
          {shown.map((a) => (
            <div key={a.id} className="vinyl-rack-slot" role="listitem">
              <button className="vinyl-record" onClick={() => void play(a)} title={`播放「${a.title}」`}>
                {/* 唱片本体（黑胶纹路 + 中心标签），悬停时向右滑出 */}
                <span className="vinyl-record-disc">
                  <span className="vinyl-record-grooves" />
                  <span className="vinyl-record-label" style={{ backgroundImage: `url(${api.artworkURL(a.id, 'small')})` }} />
                  <span className="vinyl-record-hole" />
                </span>
                {/* 封套（封面图），悬停时向左滑出露出唱片 */}
                <span className="vinyl-record-sleeve">
                  <img src={api.artworkURL(a.id, 'medium')} alt="" />
                  <span className="vinyl-record-play"><Icon name="play" size={18} filled /></span>
                </span>
              </button>
              <div className="vinyl-rack-meta">
                <span className="vinyl-rack-title">{a.title}</span>
                <span className="vinyl-rack-artist">{a.albumArtist || a.artists?.[0] || ''}</span>
              </div>
            </div>
          ))}
        </div>
      )}
      {view === 'songs' && <SongsView />}
    </div>
  )
}

export function GridSkeleton({ n }: { n: number }) {
  return <div className="grid" aria-busy="true">{Array.from({ length: n }).map((_, i) => (
    <div key={i} className="card" style={{ cursor: 'default' }}><div className="sk cover" /><div className="sk" style={{ height: 12, width: '70%', marginTop: 10 }} /><div className="sk" style={{ height: 10, width: '45%', marginTop: 6 }} /></div>
  ))}</div>
}

export function fmtHours(sec: number) { return fmtDuration(sec, true) }


// 歌曲视图：跨专辑平铺全部歌曲（点歌即以该曲为起点建立全库随机队列）
function SongsView() {
  const [items, setItems] = useState<MediaItem[]>([])
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(true)
  const [more, setMore] = useState(false)   // 正在加载下一页
  const [shuffled, setShuffled] = useState(true) // 默认随机排序
  const playRandom = usePlayer((s) => s.playRandom)
  const playQueue = usePlayer((s) => s.playQueue)
  const PAGE = 500
  // BRS-06：分页加载（不再截断 500 首），滚动到底部继续加载
  const loadMore = useCallback(async () => {
    if (more || loading) return
    setMore(true)
    try {
      const r = await api.allItems(PAGE, items.length)
      setItems((prev) => [...prev, ...(r.items || [])])
      setTotal(r.total || 0)
    } catch { /* ignore */ }
    setMore(false)
  }, [items.length, more, loading])
  useEffect(() => {
    void (async () => {
      try {
        const r = await api.allItems(PAGE, 0)
        setItems(r.items || [])
        setTotal(r.total || 0)
      } catch { /* ignore */ }
      setLoading(false)
    })()
  }, [])
  // Hooks 必须在任何 early return 之前（React #310：hook 数量必须恒定）
  const shown = useMemo(
    () => (shuffled ? [...items].sort(() => Math.random() - 0.5) : items),
    [items, shuffled],
  )
  if (loading) return <GridSkeleton n={8} />
  if (!items.length) return <div className="empty"><p>还没有歌曲</p></div>
  return (
    <div>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 12, gap: 8, flexWrap: 'wrap' }}>
        <span className="page-sub">共 {total || items.length} 首{items.length < total ? `（已加载 ${items.length}）` : ''} · 点任意歌曲播放</span>
        <div style={{ display: 'flex', gap: 8 }}>
          <button className={`btn ghost ${shuffled ? 'primary' : ''}`} onClick={() => setShuffled(!shuffled)} aria-pressed={shuffled}>
            <Icon name="shuffle" size={15} /> 随机排序
          </button>
          <button className="btn ghost" onClick={() => void playRandom('global')}><Icon name="random" size={15} /> 随机播放全部</button>
        </div>
      </div>
      {/* BRS-06：虚拟列表——5 万行也只渲染可视行 */}
      {/* BRS-06：高度自适应填满可用空间（宽屏不再留下大片空白） */}
      <VirtualList items={shown} rowHeight={62} className="songs-virtual" onReachEnd={() => void loadMore()}
        renderRow={(m, i) => (
          <div key={m.id} className="music-list-row" role="button" tabIndex={0} style={{ display: 'flex', alignItems: 'center', gap: 14, padding: '10px 14px' }}
            onClick={() => playQueue(shown, i)}
            onKeyDown={(e) => e.key === 'Enter' && playQueue(shown, i)} title="播放这首歌">
            <span className="music-list-num">{i + 1}</span>
            <img className="music-list-cover" src={api.artworkURL(m.collectionId, 'small')} alt="" onError={(e) => ((e.target as HTMLImageElement).style.visibility = 'hidden')} />
            <span className="music-list-title">{m.title}<small>{m.artist || ''}</small></span>
            <span className="music-list-meta">{fmtDuration(m.durationSec)}</span>
          </div>
        )} />
    </div>
  )
}
