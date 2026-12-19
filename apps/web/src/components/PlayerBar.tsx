import { useEffect, useRef, useState } from 'react'
import { api, fmtDuration } from '../api'
import { chapterAt, usePlayer } from '../player'
import Icon, { type IconName } from '../components/Icon'
import Artwork from './Artwork'
import PlayModes from './PlayModes'
import HeartButton from './HeartButton'
import HeartbeatButton from './HeartbeatButton'
import PlaybackError from './PlaybackError'

// 迷你播放条：按内容类型切换双皮肤（PLA-14 / DSK-01：书态=封面+书名+第N章+剩余+倍速+定时）
export default function PlayerBar() {
  const st = usePlayer()
  // MOB-01：迷你条上滑展开 FLS、下滑收起（仅移动端布局）
  // 必须在早返回之前声明：否则从未播放→开始播放时 hook 数变化触发 React error #310。
  const swipe = useRef<{ y: number; t: number } | null>(null)
  // 未播放时保留播放栏位置，显示轻量占位，避免底部出现突兀的空白带
  if (!st.book && !st.currentItem) {
    return (
      <div className="player-wrap">
        <div className="player-bar player-bar-idle" role="region" aria-label="播放器（未播放）">
          <div className="pb-left" style={{ cursor: 'default' }}>
            <div className="ph" style={{ width: 52, height: 52, borderRadius: 10, background: 'var(--grad-cover)', display: 'grid', placeItems: 'center' }}><Icon name="music" size={20} /></div>
            <div style={{ minWidth: 0 }}>
              <div className="pb-title" style={{ color: 'var(--text-3)' }}>还没有播放</div>
              <div className="pb-artist">去「音乐 / 有声书」挑一首开始吧</div>
            </div>
          </div>
        </div>
      </div>
    )
  }

  const book = st.contentType === 'audiobook' && st.book
  const chs = st.chapters
  const ci = book ? chapterAt(chs, st.positionSec) : 0
  const ch = chs[ci]
  const dur = st.durationSec
  const pct = dur ? Math.min(100, (st.positionSec / dur) * 100) : 0
  const title = book ? st.book!.title : (st.currentItem?.title || '')
  const sub = book
    ? `第 ${ci + 1}/${chs.length} 章 · ${ch?.title || ''}`
    : (st.currentItem?.artist || '')
  const left = book ? fmtDuration(Math.max(0, dur - st.positionSec), true) : ''
  const sleepLeft = st.sleepAt !== null ? Math.max(0, st.sleepAt - st.positionSec) : null

  const onTouchStart = (e: React.TouchEvent) => { swipe.current = { y: e.touches[0].clientY, t: Date.now() } }
  const onTouchEnd = (e: React.TouchEvent) => {
    if (!swipe.current) return
    const dy = e.changedTouches[0].clientY - swipe.current.y
    if (Date.now() - swipe.current.t < 400 && Math.abs(dy) > 48) {
      if (dy < 0) st.openFLS(true)
    }
    swipe.current = null
  }
  return (
    <div className="player-wrap">
      <PlaybackError compact />
      <div className="player-bar" role="region" aria-label="播放器" onTouchStart={onTouchStart} onTouchEnd={onTouchEnd}>
      <div className="pb-left" onClick={() => st.openFLS(true)} title="进入全屏播放页（F）" role="button" tabIndex={0}
        onDoubleClick={() => st.openFLS(true)}
        onKeyDown={(e) => e.key === 'Enter' && st.openFLS(true)}>
        {book
          ? <CoverOf c={st.book!} />
          : (st.currentItem?.hasArtwork
              ? <CoverOf c={{ id: st.currentItem.collectionId, artworkItemId: st.currentItem.collectionId }} />
              : <div className="ph" style={{ width: 52, height: 52, borderRadius: 10, background: 'var(--grad-cover)', display: 'grid', placeItems: 'center' }}><Icon name="music" size={20} /></div>)}
        <div style={{ minWidth: 0 }}>
          <div className="pb-title">{title}</div>
          <div className="pb-artist">{sub}</div>
        </div>
      </div>

      <div className="pb-center">
        <div className="pb-ctrls">
          {book ? (
            <>
              <button className="pbtn" onClick={() => void st.prevChapter()} aria-label="上一章" title="上一章 ["><Icon name="prev" size={16} /></button>
              <button className="pbtn" onClick={() => void st.skipBy(-30)} aria-label="后退 30 秒" title="-30s"><Icon name="back" size={16} /></button>
              <button className="pbtn main" onClick={() => void st.toggle()} aria-label={st.playing ? '暂停' : '播放'}>{st.playing ? <Icon name="pause" size={18} /> : <Icon name="play" size={18} filled />}</button>
              <button className="pbtn" onClick={() => void st.skipBy(30)} aria-label="前进 30 秒" title="+30s"><Icon name="forward" size={16} /></button>
              <button className="pbtn" onClick={() => void st.nextChapter()} aria-label="下一章" title="下一章 ]"><Icon name="next" size={16} /></button>
            </>
          ) : (
            <>
              <button className="pbtn" onClick={() => void st.prevTrack()} aria-label="上一曲"><Icon name="prev" size={16} /></button>
              <button className="pbtn main" onClick={() => void st.toggle()} aria-label={st.playing ? '暂停' : '播放'}>{st.playing ? <Icon name="pause" size={18} /> : <Icon name="play" size={18} filled />}</button>
              <button className="pbtn" onClick={() => void st.nextTrack()} aria-label="下一曲"><Icon name="next" size={16} /></button>
              {!book && <PlayModes compact />}
            </>
          )}
        </div>
        <div className="seek-line">
          <span>{fmtDuration(st.positionSec)}</span>
          <Seek pct={pct} chapters={book ? chs : []} total={dur} onSeek={(sec) => void st.seek(sec)} />
          <span>{fmtDuration(dur)}</span>
        </div>
      </div>

      <div className="pb-right">
        {!book && <HeartbeatButton compact />}
        {!book && st.currentItem && <HeartButton itemId={st.currentItem.id} size={17} compact />}
        {!book && st.radioSeed && (
          <button className="rate-chip" title="刷新换一批" onClick={() => void st.startRadio(st.radioSeed!, true)}><Icon name="shuffle" size={14} /> 换一批</button>
        )}
        {book && <>
          <span className="progress-remaining" style={{ marginRight: 4 }}>{left}</span>
          <RateChip />
          {sleepLeft !== null && <span className="sleep-chip" title="睡眠定时"><Icon name="moon" size={13} /> {fmtDuration(sleepLeft)}</span>}
        </>}
        <VolumeMini />
        <button className="pbtn" onClick={() => st.openFLS(true)} aria-label="展开全屏播放页" title="展开"><Icon name="expand" size={16} /></button>
      </div>
      </div>
    </div>
  )
}

function CoverOf({ c }: { c: { id: number; artworkItemId: number } }) {
  return <Artwork id={c.id} hasArtwork={!!c.artworkItemId} className="ph" round={false} />
}

export function Seek({ pct, chapters, total, onSeek, big }: { pct: number; chapters: { startSec: number; title: string }[]; total: number; onSeek: (sec: number) => void; big?: boolean }) {
  const elRef = useRef<HTMLDivElement>(null)
  const drag = useRef<{ active: boolean; pct: number }>({ active: false, pct: 0 })
  const [, force] = useState(0)
  const onSeekRef = useRef(onSeek)
  onSeekRef.current = onSeek
  const totalRef = useRef(total)
  totalRef.current = total

  useEffect(() => {
    const move = (e: PointerEvent) => {
      if (!drag.current.active || !elRef.current) return
      drag.current.pct = pointerPct(e.clientX, elRef.current)
      force((x) => x + 1)
    }
    const up = (e: PointerEvent) => {
      if (!drag.current.active || !elRef.current) return
      drag.current.active = false
      drag.current.pct = pointerPct(e.clientX, elRef.current)
      const t = totalRef.current
      if (t) onSeekRef.current((drag.current.pct / 100) * t)
      force((x) => x + 1)
    }
    window.addEventListener('pointermove', move)
    window.addEventListener('pointerup', up)
    window.addEventListener('pointercancel', up)
    return () => {
      window.removeEventListener('pointermove', move)
      window.removeEventListener('pointerup', up)
      window.removeEventListener('pointercancel', up)
    }
  }, [])

  const onDown = (e: React.PointerEvent) => {
    if (!elRef.current) return
    e.preventDefault() // 阻止文本选中/原生拖拽干扰
    drag.current.active = true
    drag.current.pct = pointerPct(e.clientX, elRef.current)
    force((x) => x + 1)
  }
  const shown = drag.current.active ? drag.current.pct : pct
  return (
    <div className={`seek ${big ? 'big' : ''}`} ref={elRef} role="slider" aria-label="播放进度" tabIndex={0}
      aria-valuemin={0} aria-valuemax={Math.round(total)} aria-valuenow={Math.round((shown / 100) * total)}
      aria-valuetext={`${fmtDuration((shown / 100) * total)}，共 ${fmtDuration(total)}${chapters.length > 1 ? `，第 ${chapters.filter((c) => c.startSec <= (shown / 100) * total).length} 章` : ''}`}
      onPointerDown={onDown}
      onKeyDown={(e) => { if (e.key === 'ArrowRight') onSeek(Math.min(total, (pct / 100) * total + 5)); if (e.key === 'ArrowLeft') onSeek(Math.max(0, (pct / 100) * total - 5)) }}>
      <div className="rail">
        <div className="fill" style={{ width: `${shown}%` }} />
        <div className="knob" style={{ left: `${shown}%` }} />
        {chapters.length > 1 && chapters.length < 800 && (
          <span className="marks" aria-hidden>
            {chapters.map((c) => <i key={c.startSec} style={{ left: `${(c.startSec / total) * 100}%` }} title={c.title} />)}
          </span>
        )}
      </div>
    </div>
  )
}

function pointerPct(clientX: number, el: HTMLElement) {
  const r = el.getBoundingClientRect()
  return Math.min(100, Math.max(0, ((clientX - r.left) / r.width) * 100))
}


export function RateChip() {
  const rate = usePlayer((s) => s.rate)
  const setRate = usePlayer((s) => s.setRate)
  return <button className="rate-chip" onClick={() => {
    const steps = [1, 1.1, 1.25, 1.3, 1.5, 1.75, 2, 2.5, 3]
    const next = steps.find((s) => s > rate + 0.001) ?? 1
    void setRate(next)
  }} title="倍速（< / > 调节）">{rate.toFixed(2).replace(/0$/, '')}×</button>
}

function VolumeMini() {
  const v = usePlayer((s) => s.volume)
  const setVolume = usePlayer((s) => s.setVolume)
  return (
    <span className="volume-wrap" style={{ gap: 4 }}>
      <button className="pbtn" onClick={() => setVolume(v > 0 ? 0 : 1)} aria-label={v > 0 ? '静音' : '取消静音'}><Icon name={v > 0 ? 'volume' : 'mute'} size={16} /></button>
      <input type="range" min={0} max={1} step={0.01} value={v} style={{ width: 72 }}
        onChange={(e) => setVolume(Number(e.target.value))} aria-label="音量" />
    </span>
  )
}
