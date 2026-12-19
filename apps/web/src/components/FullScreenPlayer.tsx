import { useCallback, useEffect, useRef, useState } from 'react'
import { api, fmtDuration, type Collection } from '../api'
import type { PlayerState } from '../player'
import { chapterAt, usePlayer } from '../player'
import { Seek } from './PlayerBar'
import { showOSD } from '../layouts/Shell'
import { lyricsPrefs } from '../lyricsPrefs'
import Icon from './Icon'
import Artwork from './Artwork'
import PlayModes from './PlayModes'
import AddToPlaylist from './AddToPlaylist'
import HeartButton from './HeartButton'
import HeartbeatButton from './HeartbeatButton'
import PlaybackError from './PlaybackError'
import { loadPlayerStyle, savePlayerStyle, playerStyleMetas, isBuiltin, type PlayerStyle } from './playerStyles'
import { getPlugin, PluginStage, setHostView, onPluginsChanged } from '../plugins/runtime'

// 舞台视图：播放（含多种样式）/ 歌词 / 专辑 / 章节 / 队列
// 常驻底部控制栏 —— 切换面板或样式时播放器始终在场（FLS-04）。
type Stage = 'play' | 'lyrics' | 'album' | 'chapters' | 'queue' | 'bookmarks'

export default function FullScreenPlayer() {
  const st = usePlayer()
  const book: Collection | null = st.contentType === 'audiobook' ? (st.book as Collection | null) : null
  const [stage, setStage] = useState<Stage>('play')
  const [style, setStyle] = useState<PlayerStyle>(loadPlayerStyle)
  const [, setPluginTick] = useState(0)
  const [styleOpen, setStyleOpen] = useState(false)
  const styleBtnRef = useRef<HTMLButtonElement>(null)
  const stylePickerRef = useRef<HTMLDivElement>(null)
  const [idle, setIdle] = useState(false)
  const close = () => { st.openFLS(false); if (st.theater) st.toggleTheater() }
  const closeToHome = () => { close(); location.hash = '#/home' }
  const hasAlbum = !book && !!st.currentItem?.collectionId
  // 当前曲目是否有歌词：用于"切到无歌词曲目时自动收起"（用户开关），
  // 歌词页签本身始终保留，用户可手动点进去看到"暂无歌词"提示。
  const lyricsHasValueRef = useRef(false)
  const lyricItemId = st.currentItem?.id ?? 0
  useEffect(() => {
    if (!lyricItemId || book) { lyricsHasValueRef.current = false; return }
    let alive = true
    api.lyrics(lyricItemId)
      .then((l) => {
        if (!alive) return
        lyricsHasValueRef.current = !!l
        // 切到有歌词的曲目时自动展开歌词页（用户开关，默认开）
        // 仅在播放页/歌词页时自动展开，不打断用户在队列/专辑等页的操作
        if (l && lyricsPrefs.autoOpen()) {
          setStage((cur) => (cur === 'play' || cur === 'lyrics' ? 'lyrics' : cur))
        }
      })
      .catch(() => { if (alive) lyricsHasValueRef.current = false })
      .finally(() => {
        if (!alive) return
        // 切到无歌词曲目且用户开启"自动收起"：仅在探测完成时离开歌词页一次；
        // 之后用户手动点歌词页签仍可进入并看到"暂无歌词"提示（不被弹回）。
        if (!lyricsPrefs.autoClose()) return
        setStage((cur) => {
          if (cur !== 'lyrics') return cur
          return lyricsHasValueRef.current ? cur : 'play'
        })
      })
    return () => { alive = false }
  }, [lyricItemId, book])

  const pickStyle = (s: PlayerStyle) => { setStyle(s); savePlayerStyle(s); setStyleOpen(false) }

  // 把底部 tab 的视图状态同步给插件宿主（松鼠用「歌词」tab 切换歌词布局）。
  useEffect(() => { setHostView(stage === 'lyrics' ? 'lyrics' : 'play') }, [stage])

  // 外部插件异步加载完成后刷新样式选择器。
  // 插件异步加载完成后：若用户从未显式选过样式，自动切到首个可用插件，
  // 让「安装插件后立即生效」，避免挂载时插件尚未注册导致 loadPlayerStyle 拿到内置默认。
  useEffect(() => onPluginsChanged(() => {
    setPluginTick((n) => n + 1)
    const KEY = 'sonrai:playerStyle'
    if (!localStorage.getItem(KEY)) {
      const p = playerStyleMetas().find((m) => !isBuiltin(m.id))
      if (p) setStyle(p.id)
    }
  }), [])

  // 插件致命错误：回退到内置黑胶样式，提示用户，避免卡死播放页。
  // 用稳定引用，避免每次渲染重建回调导致插件 effect 反复重挂。
  const onPluginFatal = useCallback(() => {
    setStyle('vinyl'); savePlayerStyle('vinyl')
    try { showOSD('播放样式插件出错，已切回默认样式') } catch { /* noop */ }
  }, [])

  // 样式选择器：点击外部或 Escape 关闭（与 Select 一致的行为）
  useEffect(() => {
    if (!styleOpen) return
    const onDown = (e: PointerEvent) => {
      const t = e.target as Node
      if (styleBtnRef.current?.contains(t) || stylePickerRef.current?.contains(t)) return
      setStyleOpen(false)
    }
    const onDownCompat = (e: MouseEvent) => onDown(e as unknown as PointerEvent)
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') setStyleOpen(false) }
    document.addEventListener('pointerdown', onDown)
    document.addEventListener('mousedown', onDownCompat)
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('pointerdown', onDown)
      document.removeEventListener('mousedown', onDownCompat)
      document.removeEventListener('keydown', onKey)
    }
  }, [styleOpen])

  // 切歌保持当前布局：仅当内容类型变化（音乐↔有声书）导致当前页签不适用时才回到播放页。
  // 旧实现依赖 currentItem.id，切歌会把歌词页强制打回播放页（用户报告的问题）。
  useEffect(() => {
    setStage((cur) => {
      if (st.contentType === 'audiobook' && (cur === 'lyrics' || cur === 'album')) return 'play'
      if (st.contentType !== 'audiobook' && cur === 'chapters') return 'play'
      if (cur === 'album' && !st.currentItem?.collectionId) return 'play'
      return cur
    })
  }, [st.contentType, st.currentItem?.collectionId]) // eslint-disable-line react-hooks/exhaustive-deps

  // 浏览器返回键收起全屏页
  useEffect(() => {
    history.pushState({ sonraiFls: true }, '')
    const onPop = () => {
      if (usePlayer.getState().expanded) {
        usePlayer.getState().openFLS(false)
        history.pushState({ sonraiFls: true }, '')
      }
    }
    addEventListener('popstate', onPop)
    return () => removeEventListener('popstate', onPop)
  }, [])

  // 书签事件（B）
  useEffect(() => {
    const onBm = () => {
      if (!st.book) return
      const ci = chapterAt(st.chapters, st.positionSec)
      void api.createBookmark({ collectionId: st.book.id, positionSec: Math.floor(st.positionSec), chapterIndex: ci, comment: '' })
        .then(() => showOSD('已打书签'))
    }
    addEventListener('sonrai:bookmark', onBm)
    return () => removeEventListener('sonrai:bookmark', onBm)
  }, [st.book, st.positionSec, st.chapters])

  // FLS-03：影院态 5 秒闲置淡出控件与光标，任意输入即恢复。
  useEffect(() => {
    if (!st.theater) { setIdle(false); return }
    let timer: number | undefined
    const wake = () => {
      setIdle(false)
      clearTimeout(timer)
      timer = window.setTimeout(() => setIdle(true), 5000)
    }
    wake()
    const events = ['mousemove', 'pointerdown', 'keydown', 'touchstart', 'wheel']
    events.forEach((e) => addEventListener(e, wake, { passive: true }))
    return () => { clearTimeout(timer); events.forEach((e) => removeEventListener(e, wake)) }
  }, [st.theater])

  // MOB-06：书态双击左/右半区 = −15/+30s
  const [hint, setHint] = useState<{ side: 'l' | 'r'; n: number } | null>(null)
  const onDouble = (e: React.MouseEvent) => {
    if ((e.target as HTMLElement).closest('button')) return
    const st2 = usePlayer.getState()
    if (!st2.book && st2.contentType !== 'audiobook') return
    if (localStorage.getItem('sonrai:dblTap') === 'off') return
    const x = e.clientX / window.innerWidth
    const delta = x < 0.5 ? -15 : 30
    void st2.skipBy(delta)
    setHint({ side: x < 0.5 ? 'l' : 'r', n: delta })
    setTimeout(() => setHint(null), 750)
  }

  const tabs: { id: Stage; label: string; show: boolean }[] = [
    { id: 'play', label: '播放', show: true },
    // 歌词按钮始终保留：无歌词时点击也能进入歌词页看到"暂无歌词"提示
    { id: 'lyrics', label: '歌词', show: !book },
    { id: 'album', label: '专辑', show: hasAlbum },
    { id: 'chapters', label: '章节', show: !!book },
    { id: 'bookmarks', label: '书签', show: !!book },
    { id: 'queue', label: '队列', show: true },
  ]

  return (
    <div className={`fls fls-style-${style} ${book ? 'fls-book' : ''} ${st.theater && idle ? 'idle' : ''}`} role="dialog" aria-modal="true" aria-label="正在播放" onDoubleClick={onDouble}>
      {hint && <div className="tap-hint" style={hint.side === 'l' ? { left: '8%' } : { right: '8%' }}>{hint.n > 0 ? `+${hint.n}s` : `${hint.n}s`}</div>}
      <PlaybackError />

      {/* 沉浸样式：全屏模糊封面背景 */}
      {style === 'immersive' && <ImmersiveBackdrop st={st} book={book} />}

      <div className="fls-header">
        <button className="pbtn" onClick={close} aria-label="收起（Esc）" title="收起（Esc / 浏览器返回）"><Icon name="chevron" size={20} /></button>
        <div className="fls-head-center">
          <span className="fls-kind">{book ? '有声书' : '音乐'}</span>
          {st.currentItem?.bitrateKbps ? <span className="chip">{st.currentItem.bitrateKbps} kbps</span> : null}
        </div>
        <div className="fls-head-right">
          <button ref={styleBtnRef} className={`pbtn ${styleOpen ? 'is-active' : ''}`} onClick={() => setStyleOpen(!styleOpen)} aria-label="切换播放页样式" aria-expanded={styleOpen} title="播放页样式"><Icon name="style" size={18} /></button>
          <button className="btn ghost fls-home" onClick={closeToHome} aria-label="返回主界面" title="返回主界面首页"><Icon name="home" size={17} /><span>主界面</span></button>
          <button className="pbtn" onClick={() => st.toggleTheater()} aria-label="影院态（F）" title="影院态"><Icon name="theater" size={18} /></button>
        </div>
      </div>

      {styleOpen && (
        <div ref={stylePickerRef} className="style-picker" role="menu" aria-label="播放页样式">
          {playerStyleMetas().filter((s) => {
            if (isBuiltin(s.id)) return true
            const p = getPlugin(s.id)
            return !!p && (p.manifest.media === 'both' || p.manifest.media === st.contentType)
          }).map((s) => (
            <button key={s.id} role="menuitemradio" aria-checked={style === s.id}
              className={`style-opt ${style === s.id ? 'is-active' : ''}`} onClick={() => pickStyle(s.id)}>
              <span className="style-ico"><Icon name={s.icon} size={18} /></span>
              <span className="style-txt"><b>{s.name}</b><small>{s.desc}</small></span>
            </button>
          ))}
        </div>
      )}

      <div className="fls-stage">
        {stage === 'play' && (
          isBuiltin(style) ? (
            <PlayStage st={st} book={book} style={style} onAlbum={() => setStage('album')} onLyrics={() => setStage('lyrics')} />
          ) : getPlugin(style) && (getPlugin(style)!.manifest.media === 'both' || getPlugin(style)!.manifest.media === st.contentType) ? (
            <PluginStage entry={getPlugin(style)!} onFatal={onPluginFatal} />
          ) : (
            <PlayStage st={st} book={book} style="vinyl" onAlbum={() => setStage('album')} onLyrics={() => setStage('lyrics')} />
          )
        )}
        {stage === 'lyrics' && !book && (isBuiltin(style)
          ? <VinylLyricsStage st={st} style={style} />
          : getPlugin(style) ? <PluginStage entry={getPlugin(style)!} onFatal={onPluginFatal} />
          : <LyricsStage itemId={st.currentItem?.id ?? 0} />)}
        {stage === 'album' && hasAlbum && <AlbumStage collectionId={st.currentItem!.collectionId} onClose={() => setStage('play')} />}
        {stage === 'chapters' && book && <ChaptersStage />}
        {stage === 'bookmarks' && book && <BookmarksStage onJump={() => setStage('play')} />}
        {stage === 'queue' && <QueueStage />}
      </div>

      <div className="fls-bottom">
        <nav className="fls-tabs" aria-label="播放页视图">
          {tabs.filter((t) => t.show).map((t) => (
            <button key={t.id} className={`fls-tab ${stage === t.id ? 'is-active' : ''}`}
              onClick={() => setStage(t.id)} aria-pressed={stage === t.id}>{t.label}</button>
          ))}
          <button className="fls-tab" onClick={() => window.dispatchEvent(new CustomEvent('sonrai:opentimer'))}><Icon name="clock" size={15} /> 定时</button>
        </nav>

        <div className="fls-seek">
          <Seek big pct={st.durationSec ? (st.positionSec / st.durationSec) * 100 : 0}
            chapters={book ? st.chapters : []} total={st.durationSec} onSeek={(s) => void st.seek(s)} />
          <div className="fls-times">
            <span>{fmtDuration(st.positionSec)}</span>
            <span>{book ? '' : `-${fmtDuration(Math.max(0, st.durationSec - st.positionSec))}`}</span>
            <span>{fmtDuration(st.durationSec)}</span>
          </div>
        </div>

        <div className="fls-controls-row">
          <div className="fls-wing left">
            {!book && <>
              <HeartButton itemId={st.currentItem?.id ?? 0} size={22} />
              <AddToPlaylist itemId={st.currentItem?.id ?? 0} title={st.currentItem?.title} />
            </>}
          </div>
          <div className="fls-ctrls">
            {book ? (
              <>
                <FBtn label="上一章" kbd="[" onClick={() => void st.prevChapter()}><Icon name="prev" size={22} /></FBtn>
                <FBtn label="-30s" onClick={() => void st.skipBy(-30)}><Icon name="back" size={22} /></FBtn>
                <button className="fbtn main" onClick={() => void st.toggle()} aria-label={st.playing ? '暂停' : '播放'}>{st.playing ? <Icon name="pause" size={30} filled /> : <Icon name="play" size={30} filled />}</button>
                <FBtn label="+30s" onClick={() => void st.skipBy(30)}><Icon name="forward" size={22} /></FBtn>
                <FBtn label="下一章" kbd="]" onClick={() => void st.nextChapter()}><Icon name="next" size={22} /></FBtn>
                <button className="fls-rate" onClick={() => void st.setRate(st.rate >= 3 ? 1 : Math.round((st.rate + 0.25) * 100) / 100)} title="倍速（&lt; / &gt;）">{st.rate.toFixed(2).replace(/0$/, '')}×</button>
              </>
            ) : (
              <>
                <FBtn label="上一曲" onClick={() => void st.prevTrack()}><Icon name="prev" size={22} /></FBtn>
                <button className="fbtn main" onClick={() => void st.toggle()} aria-label={st.playing ? '暂停' : '播放'}>{st.playing ? <Icon name="pause" size={30} filled /> : <Icon name="play" size={30} filled />}</button>
                <FBtn label="下一曲" onClick={() => void st.nextTrack()}><Icon name="next" size={22} /></FBtn>
              </>
            )}
          </div>
          <div className="fls-wing right">
            {!book && <HeartbeatButton />}
            <PlayModes />
            <span className="volume-wrap fls-volume">
              <button className="pbtn" onClick={() => st.setVolume(st.volume > 0 ? 0 : 1)} aria-label="静音"><Icon name="volume" size={18} /></button>
              <input type="range" min={0} max={1} step={0.01} value={st.volume} aria-label="音量（↑↓ 键）"
                onChange={(e) => st.setVolume(Number(e.target.value))} />
            </span>
          </div>
        </div>
      </div>

      <SleepTimerModal />
    </div>
  )
}

// 沉浸样式背景：模糊放大封面 + 暗化
function ImmersiveBackdrop({ st, book }: { st: PlayerState; book: Collection | null }) {
  const cid = book?.id ?? st.currentItem?.collectionId
  if (!cid) return null
  return (
    <div className="fls-immersive-bg" aria-hidden>
      <Artwork id={cid} size="large" className="fls-immersive-img" />
      <div className="fls-immersive-veil" />
    </div>
  )
}

// ---------- 舞台：播放（5 种样式） ----------
function PlayStage({ st, book, style, onAlbum, onLyrics }: {
  st: PlayerState; book: Collection | null; style: PlayerStyle; onAlbum: () => void; onLyrics: () => void
}) {
  const cover = book
    ? { id: book.id, artworkItemId: book.artworkItemId, title: book.title }
    // 用真实 hasArtwork 判断封面有无，避免无封面曲目尝试加载 404 导致裂图
    : (st.currentItem ? { id: st.currentItem.collectionId, artworkItemId: st.currentItem.hasArtwork ? 1 : 0, title: st.currentItem.title } : null)

  const meta = (
    <div className="play-meta">
      {book ? (
        <>
          <div className="chapter-line">第 {chapterAt(st.chapters, st.positionSec) + 1} 章 · {st.chapters[chapterAt(st.chapters, st.positionSec)]?.title}</div>
          <h1>{book.title}</h1>
          <p className="artist">{book.authors?.join(', ') || book.albumArtist}</p>
          <p className="progress-remaining">
            {Math.round((st.positionSec / (st.durationSec || 1)) * 100)}% · {fmtDuration(Math.max(0, st.durationSec - st.positionSec), true)} 剩余
          </p>
        </>
      ) : (
        <>
          <h1>{st.currentItem?.title || '未在播放'}</h1>
          <p className="artist">{st.currentItem?.artist}</p>
        </>
      )}
    </div>
  )

  const albumLink = !book && st.currentItem?.collectionId ? (
    <button className="album-link" onClick={onAlbum} title="查看专辑与曲目列表">
      <span className="album-link-icon"><Icon name="disc" size={16} /></span><span>查看所属专辑</span><span className="album-link-arrow"><Icon name="arrow" size={16} /></span>
    </button>
  ) : null

  if (style === 'minimal') {
    return (
      <div className="fls-stage-inner ps-minimal">
        <div className="ps-minimal-inner">
          <div className="ps-kicker">{book ? '有声书' : '正在播放'}</div>
          <h1 className="ps-mini-title">{book ? book.title : st.currentItem?.title}</h1>
          <p className="ps-mini-artist">{book ? (book.authors?.join(', ') || book.albumArtist) : st.currentItem?.artist}</p>
          {albumLink}
          <button className="ps-lyrics-hint" onClick={onLyrics}>查看歌词 <Icon name="arrow" size={14} /></button>
        </div>
      </div>
    )
  }

  if (style === 'vinyl') {
    // 黑胶主题：唱片持续旋转，右侧曲目信息 + 同步歌词同屏（切歌/暂停不影响歌词显示）
    return (
      <div className="fls-stage-inner ps-vinyl-play">
        <div className="vinyl-wrap">
          <div className={`vinyl-disc spinning ${st.playing ? '' : 'paused'}`}>
            <div className="vinyl-grooves" />
            <div className="vinyl-label">{cover ? <CoverBig c={cover} round /> : null}</div>
          </div>
          <Tonearm playing={st.playing} />
        </div>
        <div className="ps-vinyl-play-info">
          <h1>{st.currentItem?.title || book?.title || '未在播放'}</h1>
          <p className="artist">{st.currentItem?.artist || book?.authors?.join(', ') || ''}</p>
        </div>
      </div>
    )
  }

  if (style === 'split') {
    return (
      <div className="fls-stage-inner ps-split">
        <div className="ps-split-left">
          <div className="ps-split-cover"><CoverBig c={cover} /></div>
          {meta}
          {albumLink}
        </div>
        <div className="ps-split-right">
          <LyricsStage itemId={st.currentItem?.id ?? 0} compact />
        </div>
      </div>
    )
  }

  // classic / immersive：左封面右信息（immersive 时封面更大更居中）
  return (
    <div className="fls-stage-inner play-stage">
      <div className="play-cover-wrap">
        <CoverBig c={cover} />
      </div>
      <div className="play-info">
        {meta}
        {albumLink}
      </div>
    </div>
  )
}

// ---------- 舞台：歌词 ----------
function LyricsStage({ itemId, style, compact }: { itemId: number; style?: PlayerStyle; compact?: boolean }) {
  // P0-2：细粒度订阅——歌词行只需 positionSec，避免播放状态其它字段变化触发重渲染
  const positionSec = usePlayer((s) => s.positionSec)
  const seek = usePlayer((s) => s.seek)
  const currentItem = usePlayer((s) => s.currentItem)
  const [ly, setLy] = useState<Awaited<ReturnType<typeof api.lyrics>>>(null)
  const [loading, setLoading] = useState(true)
  const listRef = useRef<HTMLDivElement>(null)
  const cur = ly && ly.synced ? lineIndex(ly, positionSec * 1000) : -1
  // 黑胶舞台内嵌歌词保持 vinyl 视觉；其它内嵌场景（分栏）用紧凑左对齐
  const lyStyle = style || (compact ? 'split' : 'classic')

  useEffect(() => {
    setLoading(true); setLy(null)
    if (!itemId) { setLoading(false); return }
    void api.lyrics(itemId).then(setLy).catch(() => setLy(null)).finally(() => setLoading(false))
  }, [itemId])

  useEffect(() => {
    // 只滚动歌词容器本身，不用 scrollIntoView（它会连带滚动所有可滚动祖先，
    // 导致黑胶舞台整体上下位移）。手动计算当前行相对容器的偏移。
    const box = listRef.current
    const line = box?.querySelector('.ly-cur') as HTMLElement | null
    if (!box || !line) return
    const target = line.offsetTop - box.clientHeight / 2 + line.clientHeight / 2
    box.scrollTo({ top: Math.max(0, target), behavior: lyStyle === 'minimal' ? 'auto' : 'smooth' })
  }, [cur, lyStyle])

  const shift = (d: number) => {
    if (!ly) return
    void api.lyricsOffset(itemId, d).then(() => setLy({ ...ly, offsetMs: ly.offsetMs + d }))
  }

  return (
    <div className={`fls-stage-inner lyrics-stage ly-${lyStyle} ${compact ? 'compact' : ''}`}>
      {!compact && lyStyle !== 'minimal' && (
        <div className="lyrics-context">
          <Artwork id={currentItem?.collectionId ?? 0} hasArtwork={currentItem?.hasArtwork ?? false} className="lyrics-mini-cover" />
          <div style={{ textAlign: 'left' }}>
            <div className="lyrics-title">{currentItem?.title}</div>
            <div className="lyrics-artist">{currentItem?.artist}</div>
          </div>
          {ly && <div className="lyrics-shift">
            <button className="chip" onClick={() => shift(-200)} title="歌词提前 0.2 秒">−0.2s</button>
            <button className="chip" onClick={() => shift(200)} title="歌词推迟 0.2 秒">+0.2s</button>
          </div>}
        </div>
      )}

      {/* 极简：单句大字模式（当前句 + 上一句淡出，点任意区域看完整列表） */}
      {lyStyle === 'minimal' && ly && ly.synced && (
        <div className="ly-solo">
          {cur >= 0 && <div className="ly-solo-prev">{ly.lines[cur - 1]?.text || ''}</div>}
          <div className="ly-solo-cur" onClick={() => void seek(ly.lines[cur].startMs / 1000 - ly.offsetMs / 1000)}>
            {ly.lines[cur]?.text || '·'}
          </div>
          <div className="ly-solo-next">{ly.lines[cur + 1]?.text || ''}</div>
          <div className="ly-solo-shift">
            <button className="chip" onClick={(e) => { e.stopPropagation(); shift(-200) }} title="歌词提前 0.2 秒">−0.2s</button>
            <button className="chip" onClick={(e) => { e.stopPropagation(); shift(200) }} title="歌词推迟 0.2 秒">+0.2s</button>
          </div>
        </div>
      )}

      {/* 唱片：黑胶氛围，暖色高亮 */}
      {lyStyle === 'vinyl' && <div className="ly-vinyl-deco" aria-hidden><Icon name="note" size={200} /></div>}

      <div className="lyrics-scroll" ref={listRef}>
        {loading && <div className="lyrics-placeholder">歌词加载中…</div>}
        {!loading && !ly && <div className="lyrics-placeholder">此曲目暂无歌词<br /><small>支持同名 .lrc / .txt 或内嵌歌词</small></div>}
        {ly && !ly.synced && <div className="lyrics-plain">{ly.plain}</div>}
        {/* 极简单句模式下隐藏滚动列表，仅保留当前句（避免重复） */}
        {ly && ly.synced && lyStyle !== 'minimal' && ly.lines.map((l, i) => (
          <p key={i} className={`lyric-line ${i === cur ? 'ly-cur' : ''} ${i < cur ? 'ly-past' : ''}`}
            onClick={() => void seek(l.startMs / 1000 - ly.offsetMs / 1000)}>
            {l.text || '·'}
          </p>
        ))}
      </div>
    </div>
  )
}

// 黑胶唱臂：SVG 精细绘制。结构 = 平衡锤 → 支点轴承 → 细长主管 → 弯折关节 → 刷头（含唱针）
function Tonearm({ playing }: { playing: boolean }) {
  return (
    <svg className={`vinyl-tonearm ${playing ? 'is-active' : 'off'}`} viewBox="0 0 96 300" aria-hidden="true">
      <defs>
        {/* 主管金属：亮面 + 暗边，模拟圆柱反光 */}
        <linearGradient id="armTube" x1="0" y1="0" x2="1" y2="0">
          <stop offset="0%" stopColor="#3d434b" />
          <stop offset="22%" stopColor="#a8aeb7" />
          <stop offset="42%" stopColor="#f2f4f7" />
          <stop offset="58%" stopColor="#b5bbc4" />
          <stop offset="100%" stopColor="#3a3f47" />
        </linearGradient>
        {/* 弯折关节：稍暗，区分材质 */}
        <linearGradient id="armJoint" x1="0" y1="0" x2="1" y2="0">
          <stop offset="0%" stopColor="#2f343b" />
          <stop offset="45%" stopColor="#8d949e" />
          <stop offset="100%" stopColor="#2b3037" />
        </linearGradient>
        {/* 支点轴承 */}
        <radialGradient id="armPivot" cx="34%" cy="26%" r="74%">
          <stop offset="0%" stopColor="#ffffff" />
          <stop offset="38%" stopColor="#c3c8cf" />
          <stop offset="70%" stopColor="#6d747e" />
          <stop offset="100%" stopColor="#282d34" />
        </radialGradient>
        {/* 刷头：香槟金渐变 */}
        <linearGradient id="armHead" x1="0" y1="0" x2="0.6" y2="1">
          <stop offset="0%" stopColor="#f7e4cc" />
          <stop offset="38%" stopColor="#d9b183" />
          <stop offset="72%" stopColor="#a87c52" />
          <stop offset="100%" stopColor="#6b4a30" />
        </linearGradient>
        {/* 唱针 */}
        <linearGradient id="armStylus" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stopColor="#fff3d6" />
          <stop offset="55%" stopColor="#e0b872" />
          <stop offset="100%" stopColor="#8a6438" />
        </linearGradient>
      </defs>

      {/* 平衡锤（支点后方配重） */}
      <rect x="34" y="6" width="16.5" height="12" rx="3.8" fill="#5a616b" />
      <rect x="34" y="6" width="16.5" height="4.2" rx="2.1" fill="#8f959e" opacity="0.75" />
      {/* 支点轴承 */}
      <circle cx="42" cy="26" r="11" fill="url(#armPivot)" />
      <circle cx="42" cy="26" r="3.9" fill="#3a4048" opacity="0.55" />

      {/* 主管：从轴承向下，略收细 */}
      <path d="M42 30 L42 190" stroke="url(#armTube)" strokeWidth="6" strokeLinecap="round" />
      {/* 高光细线（增强金属质感） */}
      <path d="M39.4 34 L39.4 188" stroke="#ffffff" strokeWidth="1.9" opacity="0.55" strokeLinecap="round" />

      {/* 弯折关节：加粗过渡，圆角衔接 */}
      <path d="M42 186 L42 202 Q42 210 47 218 L57 234"
        stroke="url(#armJoint)" strokeWidth="11" strokeLinecap="round" strokeLinejoin="round" fill="none" />
      {/* 关节处小圆销 */}
      <circle cx="42" cy="203" r="5.5" fill="#6b727c" />
      <circle cx="41" cy="201.5" r="2" fill="#aeb4bd" opacity="0.8" />

      {/* 刷头：沿弯折方向倾斜，顶端精确接在关节末端 */}
      <g transform="rotate(28 56 233)">
        <rect x="46.5" y="233" width="18.5" height="23" rx="4.2" fill="url(#armHead)" />
        <rect x="46.5" y="233" width="18.5" height="5.3" rx="2.6" fill="#f7e4cc" opacity="0.55" />
        {/* 唱针 */}
        <rect x="50" y="255" width="12" height="8" rx="2.2" fill="url(#armStylus)" />
        <rect x="52" y="261" width="8" height="2.4" rx="1.2" fill="#5c4228" opacity="0.8" />
      </g>
    </svg>
  )
}

// 黑胶样式歌词页：左侧转动唱片 + 右侧同步歌词；其它样式直接歌词舞台
function VinylLyricsStage({ st, style }: { st: PlayerState; style: PlayerStyle }) {
  if (style !== 'vinyl') return <LyricsStage itemId={st.currentItem?.id ?? 0} style={style} />
  const cover = st.currentItem ? { id: st.currentItem.collectionId, artworkItemId: st.currentItem.collectionId ? 1 : 0, title: st.currentItem.title } : null
  return (
    <div className="fls-stage-inner ps-vinyl">
      <div className="vinyl-wrap">
        <div className={`vinyl-disc spinning ${st.playing ? '' : 'paused'}`}>
          <div className="vinyl-grooves" />
          <div className="vinyl-label">{cover ? <CoverBig c={cover} round /> : null}</div>
        </div>
        <Tonearm playing={st.playing} />
      </div>
      <div className="ps-vinyl-info">
        <div className="play-meta"><h1>{st.currentItem?.title}</h1><p className="artist">{st.currentItem?.artist}</p></div>
        <div className="ps-vinyl-lyrics"><LyricsStage itemId={st.currentItem?.id ?? 0} style="vinyl" compact /></div>
      </div>
    </div>
  )
}

function lineIndex(ly: NonNullable<Awaited<ReturnType<typeof api.lyrics>>>, ms: number): number {
  const eff = ms - ly.offsetMs
  let idx = -1
  for (const l of ly.lines) { if (l.startMs <= eff) idx++ }
  return idx
}

// ---------- 舞台：专辑页 ----------
function AlbumStage({ collectionId, onClose }: { collectionId: number; onClose: () => void }) {
  const st = usePlayer()
  const [c, setC] = useState<Collection | null>(null)
  useEffect(() => { void api.collection(collectionId).then(setC).catch(() => setC(null)) }, [collectionId])
  const jumpTo = (itemId: number) => {
    const i = st.queue.findIndex((q) => q.mediaItemId === itemId)
    if (i >= 0) void st.jumpTo(i)
    else if (c) void st.playCollection(c, itemId)
  }
  const openDetail = () => { onClose(); st.openFLS(false); location.hash = `#/collection/${collectionId}` }

  if (!c) return <div className="fls-stage-inner"><div className="lyrics-placeholder">专辑加载中…</div></div>
  return (
    <div className="fls-stage-inner album-stage">
      <div className="album-head">
        <Artwork id={c.id} hasArtwork={!!c.artworkItemId} size="medium" className="album-cover" label={c.title} />
        <div className="album-meta">
          <div className="album-kind"><Icon name="album" size={14} /> 专辑</div>
          <h1>{c.title}</h1>
          <p className="artist">{c.albumArtist || c.artists?.[0] || ''}</p>
          <p className="album-sub">{c.numItems || c.items?.length || 0} 首 · {fmtDuration(c.durationSec, true)}{c.year ? ` · ${c.year}` : ''}</p>
          <button className="btn ghost album-detail-btn" onClick={openDetail}>查看专辑详情 <Icon name="arrow" size={14} /></button>
        </div>
      </div>
      <div className="album-tracks">
        {(c.items || []).map((m, i) => {
          const cur = st.currentItem?.id === m.id
          return (
            <div key={m.id} className={`album-track ${cur ? 'cur' : ''}`} role="button" tabIndex={0}
              onClick={() => jumpTo(m.id)} onKeyDown={(e) => e.key === 'Enter' && jumpTo(m.id)}>
              <span className="album-track-num">{cur && st.playing ? <Icon name="note" size={13} /> : i + 1}</span>
              <span className="album-track-title">{m.title}</span>
              <span className="album-track-dur">{fmtDuration(m.durationSec)}</span>
            </div>
          )
        })}
      </div>
    </div>
  )
}

// ---------- 舞台：章节 ----------
// 书签时间线（ABD-09 / AUD-UI-06）：以书为单位隔离，支持命名/跳转/删除/JSON 导出
function BookmarksStage({ onJump }: { onJump: () => void }) {
  const st = usePlayer()
  const cid = st.book?.id ?? 0
  const [list, setList] = useState<{ id: number; positionSec: number; comment: string; createdAt: number; chapterIndex?: number }[] | null>(null)
  const [name, setName] = useState('')
  const [confirm, setConfirm] = useState<number | null>(null)
  const load = () => { void api.bookmarks(cid).then((b) => setList(b || [])).catch(() => setList([])) }
  useEffect(load, [cid])
  const add = async () => {
    const ci = chapterAt(st.chapters, st.positionSec)
    await api.createBookmark({ collectionId: cid, positionSec: Math.floor(st.positionSec), chapterIndex: ci, comment: name.trim() || `书签 ${fmtDuration(st.positionSec)}` })
    setName(''); load(); showOSD('已添加书签')
  }
  const jump = (sec: number) => { void st.seek(sec + 0.05); onJump() }
  const exp = () => {
    const blob = new Blob([JSON.stringify(list, null, 2)], { type: 'application/json' })
    const a = document.createElement('a')
    a.href = URL.createObjectURL(blob); a.download = `sonrai-bookmarks-${cid}.json`; a.click()
    URL.revokeObjectURL(a.href)
  }
  return (
    <div className="fls-stage-inner bookmark-stage">
      <div className="stage-title">书签 · {list?.length ?? 0}</div>
      <div className="bm-add">
        <input className="inp" value={name} onChange={(e) => setName(e.target.value)} placeholder="给当前位置起个名字（可选）"
          onKeyDown={(e) => e.key === 'Enter' && void add()} />
        <button className="btn primary" onClick={() => void add()}><Icon name="plus" size={15} /> 添加当前位置</button>
        {!!list?.length && <button className="btn ghost" onClick={exp} title="导出 JSON"><Icon name="download" size={15} /> 导出</button>}
      </div>
      <div className="stage-list">
        {list?.length === 0 && <div className="empty"><p>还没有书签。听到精彩处点「添加当前位置」。</p></div>}
        {list?.map((b) => (
          <div key={b.id} className="stage-row" role="button" tabIndex={0} onClick={() => jump(b.positionSec)}
            onKeyDown={(e) => e.key === 'Enter' && jump(b.positionSec)}>
            <span className="stage-main">{b.comment || '未命名书签'} <small className="page-sub">{new Date(b.createdAt * 1000).toLocaleString()}</small></span>
            <span className="stage-side">{b.chapterIndex !== undefined && st.chapters[b.chapterIndex] ? `第${b.chapterIndex + 1}章 · ` : ''}{fmtDuration(b.positionSec)}</span>
            <button className="pbtn" aria-label="删除书签" title="删除" onClick={(e) => { e.stopPropagation(); setConfirm(b.id) }}><Icon name="trash" size={15} /></button>
            {confirm === b.id && (
              <span className="bm-confirm" onClick={(e) => e.stopPropagation()}>
                删除？<button className="btn ghost" onClick={() => setConfirm(null)}>取消</button>
                <button className="btn danger" onClick={() => { void api.deleteBookmark(b.id).then(() => { setConfirm(null); load() }) }}>删除</button>
              </span>
            )}
          </div>
        ))}
      </div>
    </div>
  )
}

function ChaptersStage() {
  const st = usePlayer()
  const cur = chapterAt(st.chapters, st.positionSec)
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => { ref.current?.querySelector('.cur')?.scrollIntoView({ block: 'center' }) }, [cur])
  return (
    <div className="fls-stage-inner" ref={ref}>
      <div className="stage-title">章节 · {st.chapters.length}（来源：{st.book?.chapterSource === 'embedded' ? '内嵌' : '文件名合成'}）</div>
      <div className="stage-list">
        {st.chapters.map((c, i) => (
          <div key={c.idx} className={`stage-row ${i === cur ? 'cur' : ''}`} role="button" tabIndex={0}
            onClick={() => void st.seek(c.startSec + 0.05)} onKeyDown={(e) => e.key === 'Enter' && void st.seek(c.startSec + 0.05)}>
            <span className="stage-num">{i + 1}</span>
            <span className="stage-main">{c.title}</span>
            <span className="stage-side">{fmtDuration(c.startSec)}</span>
          </div>
        ))}
      </div>
    </div>
  )
}

// ---------- 舞台：队列 ----------
function QueueStage() {
  const st = usePlayer()
  const qRef = useRef<HTMLDivElement>(null)
  const [drag, setDrag] = useState<{ from: number; over: number } | null>(null)
  return (
    <div className="fls-stage-inner">
      <div className="stage-title">
        {st.radioSeed ? '电台队列' : '播放队列'}（{st.queue.length}）
        {!!st.queue.length && <button className="btn ghost queue-clear" onClick={() => st.queueClear()}>清空队列</button>}
      </div>
      {!st.queue.length && <div className="lyrics-placeholder">队列为空。从专辑/歌单点「播放」建立队列。</div>}
      <div className="stage-list" ref={qRef}>
        {st.queue.map((q, i) => (
          <div key={`${q.mediaItemId}-${i}`} className={`stage-row queue-row ${i === st.queueIndex ? 'cur' : ''} ${drag?.from === i ? 'dragging' : ''}`}
            role="button" tabIndex={0} draggable
            onClick={() => void st.jumpTo(i)} onKeyDown={(e) => e.key === 'Enter' && void st.jumpTo(i)}
            onDragStart={(e) => { setDrag({ from: i, over: i }); e.dataTransfer.effectAllowed = 'move' }}
            onDragOver={(e) => { e.preventDefault(); setDrag((d) => d ? { ...d, over: i } : d) }}
            onDrop={(e) => { e.preventDefault(); if (drag) st.queueReorder(drag.from, i); setDrag(null) }}
            onDragEnd={() => setDrag(null)}>
            <span className="stage-num" title="拖拽可重排">{i === st.queueIndex && st.playing ? <Icon name="note" size={13} /> : i + 1}</span>
            <span className="stage-main">{q.title}<span className="chapter-state">{q.artist}</span></span>
            <button className="pbtn" aria-label="从队列移除"
              onClick={(e) => { e.stopPropagation(); st.queueRemove(i) }}><Icon name="close" size={12} /></button>
          </div>
        ))}
      </div>
    </div>
  )
}

function FBtn({ children, label, kbd, onClick }: { children: React.ReactNode; label: string; kbd?: string; onClick: () => void }) {
  return (
    <span className="fbtn-wrap">
      <button className="fbtn" onClick={onClick} aria-label={label} title={kbd ? `${label}（${kbd}）` : label}>{children}</button>
      <span className="fbtn-label">{label}</span>
    </span>
  )
}

function CoverBig({ c, round }: { c: { id: number; artworkItemId: number; title: string } | null; round?: boolean }) {
  return <Artwork id={c?.id || 0} hasArtwork={!!c?.artworkItemId} size="large" className="fls-cover" round={round} kind={c?.title ? 'music' : 'book'} label={c?.title || ''} /> 
}

// 睡眠定时（ABD-06 / AUD-UI-05）
function SleepTimerModal() {
  const [open, setOpen] = useState(false)
  const st = usePlayer()
  useEffect(() => {
    const on = () => setOpen(true)
    addEventListener('sonrai:opentimer', on)
    return () => removeEventListener('sonrai:opentimer', on)
  }, [])
  if (!open) return null
  const opts = [5, 15, 30, 45, 60, 90]
  return (
    <div className="timer-backdrop" onClick={() => setOpen(false)}>
      <div className="timer-card" onClick={(e) => e.stopPropagation()} role="dialog" aria-label="睡眠定时">
        <h3 style={{ marginTop: 0 }}>睡眠定时</h3>
        <div className="rate-pop" style={{ justifyContent: 'flex-start' }}>
          {opts.map((m) => <button key={m} className="chip" onClick={() => { st.setSleep(m * 60); setOpen(false) }}>{m} 分钟</button>)}
        </div>
        {st.book && <button className="btn ghost block" style={{ marginTop: 12 }} onClick={() => { st.setSleep(1, true); setOpen(false) }}>本章结束后停止</button>}
        {st.sleepAt !== null && <button className="btn ghost block" style={{ marginTop: 8 }} onClick={() => { st.setSleep(null); setOpen(false) }}>取消定时</button>}
        <p style={{ color: 'var(--text-3)', fontSize: 12 }}>到点淡出 3 秒后暂停，并保存真实位置。</p>
      </div>
    </div>
  )
}
