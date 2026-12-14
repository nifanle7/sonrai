import { useEffect, useState } from 'react'
import { api, fmtDuration, type UserStats } from '../api'
import Icon from '../components/Icon'
import { usePlayer } from '../player'

// BRS-15：我的进度 —— 在听的书、剩余汇总、按近 7 天日均估算的预计完成天数。
export default function Progress() {
  const [st, setSt] = useState<UserStats | null>(null)
  const play = usePlayer((s) => s.playCollection)
  useEffect(() => { void api.stats(30).then(setSt).catch(() => setSt(null)) }, [])

  if (!st) return <div className="empty"><p>加载中…</p></div>
  const books = st.inProgress || []
  const eta = st.etaDays > 0 ? st.etaDays : 0

  return (
    <div>
      <div className="page-head">
        <h2>我的进度</h2>
        <span className="page-sub">{books.length} 本在听 · 剩余 {fmtDuration(st.remainingSeconds, true)}</span>
      </div>

      <div className="progress-summary">
        <div className="pstat"><b>{st.booksFinished}</b><span>已听完</span></div>
        <div className="pstat"><b>{books.length}</b><span>在听</span></div>
        <div className="pstat"><b>{fmtDuration(st.remainingSeconds, true)}</b><span>剩余总时长</span></div>
        <div className="pstat">
          <b>{eta > 0 ? `${eta} 天` : '—'}</b>
          <span>预计听完{st.dailyAvgSeconds > 0 ? `（日均 ${fmtDuration(st.dailyAvgSeconds, true)}）` : ''}</span>
        </div>
      </div>

      {books.length === 0 ? (
        <div className="empty"><div className="big"><Icon name="book" size={40} /></div>
          <p>还没有在听的书。打开一本有声书开始播放，进度会自动记录。</p></div>
      ) : (
        <div className="progress-list">
          {books.map((b) => (
            <div key={b.id} className="progress-row" role="button" tabIndex={0}
              onClick={() => { location.hash = `#/collection/${b.id}` }}
              onKeyDown={(e) => e.key === 'Enter' && (location.hash = `#/collection/${b.id}`)}>
              <img className="progress-cover" src={api.artworkURL(b.artworkItemId || b.id, 'small')} alt=""
                onError={(e) => ((e.target as HTMLImageElement).style.visibility = 'hidden')} />
              <div className="progress-main">
                <div className="progress-title">{b.title}</div>
                <div className="page-sub">
                  {b.authors?.join(', ') || ''}{b.series ? ` · ${b.series}` : ''}
                </div>
                <div className="progress-bar"><i style={{ width: `${Math.min(100, b.percent)}%` }} /></div>
                <div className="page-sub">
                  {b.percent.toFixed(1)}% · 剩余 {fmtDuration(b.remainingSec, true)}
                </div>
              </div>
              <button className="btn ghost" onClick={(e) => { e.stopPropagation(); void play({ id: b.id } as never) }}>
                <Icon name="play" size={14} filled /> 继续
              </button>
            </div>
          ))}
        </div>
      )}
    </div>
  )
}
