import { useEffect, useMemo, useState } from 'react'
import { api, fmtDuration, type Collection } from '../api'
import { chapterAt, usePlayer } from '../player'
import { Cover } from '../components/Cards'
import Icon from '../components/Icon'
import Artwork from '../components/Artwork'
import FullscreenToggle from '../components/FullscreenToggle'
import Search from '../views/Search'

// 车机布局（§7.3）：一眼可读，任意界面一步回到播放。
// CAR-01 自动识别：宽横屏 + 粗指针 + 无 hover；提供常驻手动开关（切换不清队列/进度）。
export function detectCar(): boolean {
  const coarse = matchMedia?.('(pointer: coarse)').matches
  const noHover = !matchMedia?.('(hover: hover)').matches
  const w = window.innerWidth, h = window.innerHeight
  const landscapeWide = w >= 800 && h >= 380 && w / h >= 1.6
  const uaAuto = /Automotive|AndroidAuto|CarPlay|carplay/i.test(navigator.userAgent)
  return uaAuto || (landscapeWide && !!coarse && !!noHover)
}

export function useCarMode() {
  const [car, setCar] = useState<boolean>(() => {
    const pref = localStorage.getItem('sonrai:layout')
    if (pref === 'car') return true
    if (pref === 'normal') return false
    return detectCar()
  })
  const toggle = () => {
    const v = !car
    setCar(v)
    localStorage.setItem('sonrai:layout', v ? 'car' : 'normal') // 按设备记忆
    if (!v) usePlayer.getState().openFLS(false)
  }
  return { car, toggle }
}

type Pane = 'now' | 'browse'

export default function CarLayout({ onExit }: { onExit: () => void }) {
  const st = usePlayer()
  const [pane, setPane] = useState<Pane>(() => (st.book || st.currentItem ? 'now' : 'browse'))
  const [searchOpen, setSearchOpen] = useState(false)
  // 正在播放 → 默认回"现在"（CAR-02 默认首屏即全屏播放）
  useEffect(() => { if (st.book || st.currentItem) setPane('now') }, [st.book?.id, st.currentItem?.id]) // eslint-disable-line react-hooks/exhaustive-deps
  // 搜索可从 hash 触发（旧行为），也可由浏览页按钮打开
  useEffect(() => {
    const onHash = () => { if (location.hash === '#/search') setSearchOpen(true) }
    addEventListener('hashchange', onHash)
    if (location.hash === '#/search') setSearchOpen(true)
    return () => removeEventListener('hashchange', onHash)
  }, [])
  useEffect(() => {
    if (!searchOpen) return
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') setSearchOpen(false) }
    addEventListener('keydown', onKey)
    return () => removeEventListener('keydown', onKey)
  }, [searchOpen])

  return (
    <div className="car-root">
      <div className="car-topbar">
        <button className="car-tab car-exit" onClick={onExit} aria-label="退出车机模式" title="退出车机模式"><Icon name="exit" size={26} /></button>
        <div className="car-brand"><img className="car-brand-mark" src="/icon.svg" alt="" aria-hidden /> Sonrai</div>
        <nav className="car-tabs" aria-label="车机导航">
          <button className={`car-tab ${pane === 'now' ? 'is-active' : ''}`} onClick={() => setPane('now')}>正在播放</button>
          <button className={`car-tab ${pane === 'browse' ? 'is-active' : ''}`} onClick={() => setPane('browse')}>找内容</button>
        </nav>
        <span className="car-fullscreen"><FullscreenToggle /></span>
      </div>

      {pane === 'now' ? <CarNow /> : <CarBrowse onPlay={() => setPane('now')} onSearch={() => setSearchOpen(true)} />}

      {searchOpen && (
        <div className="car-search-overlay" role="dialog" aria-modal="true" aria-label="搜索">
          <div className="car-search-top">
            <span className="car-search-title"><Icon name="search" size={24} /> 搜索</span>
            <button className="car-chip" onClick={() => { setSearchOpen(false); if (location.hash === '#/search') location.hash = '#/home' }} aria-label="关闭搜索"><Icon name="close" size={20} /> 返回</button>
          </div>
          <div className="car-search-body"><Search /></div>
        </div>
      )}
    </div>
  )
}

// CAR-02：巨幅播放卡片 —— 大封面、曲名/书名+章节、切歌 ≥96px、±30s、刻意无拖动进度条
function CarNow() {
  const st = usePlayer()
  const book = st.contentType === 'audiobook' && st.book
  const ci = book ? chapterAt(st.chapters, st.positionSec) : -1
  const ch = book ? st.chapters[ci] : null
  const sleepLeft = st.sleepAt !== null ? Math.max(0, st.sleepAt - st.positionSec) : null

  if (!st.book && !st.currentItem) {
    return <div className="car-now"><div className="car-empty"><div style={{ fontSize: 90 }}><Icon name="car" size={72} /></div><p>点「找内容」选一张专辑或一本书。</p></div></div>
  }
  return (
    <div className="car-now">
      <div className="car-cover">{book ? <Cover c={st.book!} size="large" /> : <Artwork id={st.currentItem!.collectionId} hasArtwork={st.currentItem!.hasArtwork} size="large" />}</div>
      <div className="car-info">
        {book ? (
          <>
            <h1>{st.book!.title}</h1>
            <p className="car-sub">第 {ci + 1}/{st.chapters.length} 章 · {ch?.title}</p>
            <p className="car-sub big">{Math.round((st.positionSec / (st.durationSec || 1)) * 100)}% · {fmtDuration(Math.max(0, st.durationSec - st.positionSec), true)} 剩余</p>
          </>
        ) : (
          <>
            <h1>{st.currentItem?.title}</h1>
            <p className="car-sub">{st.currentItem?.artist}</p>
            <p className="car-sub big">{fmtDuration(st.positionSec)} / {fmtDuration(st.durationSec)}</p>
          </>
        )}
        {/* CAR-02 无拖动进度条：静态进度示意（可访问性文本播报） */}
        <div className="car-progressline" role="progressbar" aria-valuenow={Math.round((st.positionSec / (st.durationSec || 1)) * 100)} aria-valuemin={0} aria-valuemax={100}
          aria-valuetext={book && ch ? `第 ${ci + 1} 章 ${ch.title}，共 ${fmtDuration(ch.endSec - ch.startSec)}` : fmtDuration(st.positionSec)}>
          <i style={{ width: `${(st.positionSec / (st.durationSec || 1)) * 100}%` }} />
        </div>
      </div>

      <div className="car-controls">
        <button className="car-btn" onClick={() => void (book ? st.prevChapter() : st.prevTrack())} aria-label={book ? '上一章' : '上一曲'}><Icon name="prev" size={26} /><span>{book ? '上一章' : '上一曲'}</span></button>
        <button className="car-btn" onClick={() => void st.skipBy(book ? -30 : -5)} aria-label="后退"><Icon name="back" size={26} /><span>{book ? '-30秒' : '-5秒'}</span></button>
        <button className="car-btn main" onClick={() => void st.toggle()} aria-label={st.playing ? '暂停' : '播放'}>{st.playing ? <Icon name="pause" size={30} filled /> : <Icon name="play" size={30} filled />}</button>
        <button className="car-btn" onClick={() => void st.skipBy(book ? 30 : 5)} aria-label="前进"><Icon name="forward" size={26} /><span>{book ? '+30秒' : '+5秒'}</span></button>
        <button className="car-btn" onClick={() => void (book ? st.nextChapter() : st.nextTrack())} aria-label={book ? '下一章' : '下一曲'}><Icon name="next" size={26} /><span>{book ? '下一章' : '下一曲'}</span></button>
      </div>

      {/* CAR-11：倍速 4 档大按钮 + 回到本章开头 + 快捷定时 */}
      <div className="car-quick">
        {book && ([1, 1.25, 1.5, 2] as const).map((r) => (
          <button key={r} className={`car-chip ${Math.abs(st.rate - r) < 0.01 ? 'is-active' : ''}`} onClick={() => void st.setRate(r)}>{r}×</button>
        ))}
        {book && <button className="car-chip" onClick={() => ch && void st.seek(ch.startSec)}><Icon name="restart" size={18} /> 本章开头</button>}
        <button className="car-chip" onClick={() => st.setSleep(st.sleepAt !== null ? null : 30 * 60)} aria-pressed={st.sleepAt !== null}>
          {sleepLeft !== null ? <><Icon name="moon" size={14} /> {Math.ceil(sleepLeft / 60)}分</> : '睡眠 30分'}
        </button>
        {!book && <button className="car-chip" onClick={() => st.setVolume(st.volume > 0.6 ? 0.3 : 0.8)}><Icon name="volume" size={14} /> {Math.round(st.volume * 100)}</button>}
      </div>
    </div>
  )
}

// CAR-03：只保留大目标浏览 —— 收藏 / 歌单（含智能）/ 书架"继续听" / 艺术家横滑；搜索入口标注停车使用
function CarBrowse({ onPlay, onSearch }: { onPlay: () => void; onSearch: () => void }) {
  const [recentBooks, setRecentBooks] = useState<Collection[]>([])
  const [favAlbums, setFavAlbums] = useState<Collection[]>([])
  const play = usePlayer((s) => s.playCollection)

  useEffect(() => {
    void (async () => {
      const r = await api.recent(10).catch(() => [])
      setRecentBooks((r || []).map((x) => x.collection))
      const f = await api.collections({ favorite: '1', limit: 12 }).catch(() => null)
      setFavAlbums(f?.items || [])
    })()
  }, [])

  const shelf = (title: string, items: Collection[]) => items.length === 0 ? null : (
    <section className="car-shelf">
      <h2>{title}</h2>
      <div className="car-scroller">
        {items.map((c) => (
          <button key={c.id} className="car-card" onClick={() => { void play(c); onPlay() }}>
            <Cover c={c} size="small" />
            <span className="t">{c.title}</span>
            {c.progress && !c.progress.completed && c.durationTotal
              ? <span className="p">{Math.round((c.progress.positionSec / c.durationTotal) * 100)}%</span>
              : <span className="p">{c.contentType === 'audiobook' ? '未开始' : ''}</span>}
          </button>
        ))}
      </div>
    </section>
  )

  return (
    <div className="car-browse" role="region" aria-label="车机浏览">
      <div className="car-browse-head">
        <h1>找内容</h1>
        <button className="car-search-note" onClick={onSearch} aria-label="搜索（请在停车时使用）"><Icon name="search" size={16} /> 搜索 <small>（请停车时使用）</small></button>
      </div>
      {shelf('继续听', recentBooks.filter((c) => c.contentType === 'audiobook'))}
      {shelf('收藏', favAlbums)}
      {!recentBooks.length && !favAlbums.length && (
        <p className="car-empty-note">曲库还是空的 —— 停车后在电脑上把音乐和有声书挂进 Docker 卷即可。</p>
      )}
    </div>
  )
}
