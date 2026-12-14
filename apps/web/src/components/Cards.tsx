import { api, fmtDuration, type Collection } from '../api'
import { usePlayer } from '../player'

export function Cover({ c, className = '', size = 'medium' }: { c: Collection; className?: string; size?: string }) {
  const [broken, setBroken] = useState(false)
  const isBook = c.contentType === 'audiobook'
  if (!c.artworkItemId || broken) {
    return <div className={`cover ${isBook ? 'book' : ''} ${className}`} aria-hidden
      style={{ display: 'grid', placeItems: 'center', fontSize: 44, color: 'rgba(255,255,255,0.85)' }}>
      <Icon name={isBook ? 'book' : 'music'} size={44} />
    </div>
  }
  return <img className={`cover ${isBook ? 'book' : ''} ${className}`} loading="lazy"
    src={api.artworkURL(c.id, size)} alt="" onError={() => setBroken(true)} />
}
import { useState } from 'react'
import Icon, { type IconName } from '../components/Icon'

export function Card({ c, onOpen, azKey }: { c: Collection; onOpen?: () => void; azKey?: string }) {
  const play = usePlayer((s) => s.playCollection)
  const isBook = c.contentType === 'audiobook'
  const pct = c.progress && c.durationTotal ? Math.min(100, Math.round((c.progress.positionSec / c.durationTotal) * 100)) : 0
  const done = c.progress?.completed
  return (
    <div className="card" role="button" tabIndex={0} data-az={azKey}
      onClick={onOpen ?? (() => { location.hash = `#/collection/${c.id}` })}
      onKeyDown={(e) => { if (e.key === 'Enter') (onOpen ?? (() => location.assign(`#/collection/${c.id}`)))() }}>
      <div style={{ position: 'relative' }}>
        <Cover c={c} />
        {isBook && pct > 0 && !done && <ProgressRing pct={pct} />}
        {isBook && done && <span className="badge-done"><Icon name="check" size={12} /> 听完</span>}
        <button className="play-fab" aria-label={isBook ? '继续听' : '播放'} onClick={(e) => {
          e.stopPropagation()
          void play(c)
        }}><Icon name="play" size={16} filled /></button>
      </div>
      <div className="t" title={c.title}>{c.title}</div>
      <p className="s">{isBook
        ? (c.authors?.join(', ') || c.narrators?.join(', ') || '')
        : (c.albumArtist || c.artists?.[0] || '')}</p>
    </div>
  )
}

// ABD-10：进度环
export function ProgressRing({ pct }: { pct: number }) {
  const r = 13, circ = 2 * Math.PI * r
  return (
    <span className="ring" aria-hidden>
      <svg width="34" height="34" viewBox="0 0 34 34">
        <circle className="bg" cx="17" cy="17" r={r} fill="none" strokeWidth="4" />
        <circle className="fg" cx="17" cy="17" r={r} fill="none" strokeWidth="4"
          strokeDasharray={circ} strokeDashoffset={circ * (1 - pct / 100)} />
      </svg>
      <span className="pct">{pct}%</span>
    </span>
  )
}

export function fmtLeft(c: Collection): string {
  const total = c.durationTotal || c.durationSec
  if (!c.progress || !total) return fmtDuration(total, true)
  const left = Math.max(0, total - c.progress.positionSec)
  return `${fmtDuration(left, true)} 剩余`
}
