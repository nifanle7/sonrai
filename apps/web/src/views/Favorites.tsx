import { useEffect, useState } from 'react'
import { api, fmtDuration, type MediaItem } from '../api'
import { usePlayer } from '../player'
import Icon from '../components/Icon'
import { GridSkeleton } from './Books'

// 我的收藏（BRS-12）：所有加过红心的歌曲，点歌即播（以收藏列表为队列）
export default function Favorites() {
  const [items, setItems] = useState<MediaItem[] | null>(null)
  const playQueue = usePlayer((s) => s.playQueue)
  const playRandom = usePlayer((s) => s.playRandom)
  const [shuffled, setShuffled] = useState(false)

  const load = () => { void api.myFavoriteItems().then((it) => setItems(it || [])).catch(() => setItems([])) }
  useEffect(load, [])

  if (!items) return <GridSkeleton n={8} />
  const shown = shuffled ? [...items].sort(() => Math.random() - 0.5) : items
  const playAt = (idx: number) => {
    if (shown.length) playQueue(shown, idx)
  }

  return (
    <div>
      <div className="page-head">
        <h2>我的收藏</h2>
        <span className="page-sub">{items.length} 首红心歌曲</span>
      </div>
      {items.length > 0 && (
        <div style={{ display: 'flex', gap: 8, marginBottom: 14 }}>
          <button className="btn primary" onClick={() => playAt(0)}><Icon name="play" size={15} filled /> 播放全部</button>
          <button className="btn ghost" onClick={() => void playRandom('global')}><Icon name="random" size={15} /> 随机播放</button>
          <button className={`btn ghost ${shuffled ? 'primary' : ''}`} onClick={() => setShuffled(!shuffled)} aria-pressed={shuffled}>
            <Icon name="shuffle" size={15} /> 随机排序
          </button>
        </div>
      )}
      {items.length === 0
        ? <div className="empty"><div className="big"><Icon name="heart" size={40} /></div><p>还没有收藏。播放时点 ♡ 红心即可加入。</p></div>
        : (
          <div className="music-list">
            {shown.map((m, i) => (
              <div key={m.id} className="music-list-row" role="button" tabIndex={0}
                onClick={() => playAt(i)} onKeyDown={(e) => e.key === 'Enter' && playAt(i)}>
                <span className="music-list-num">{i + 1}</span>
                <img className="music-list-cover" src={api.artworkURL(m.collectionId, 'small')} alt=""
                  onError={(e) => ((e.target as HTMLImageElement).style.visibility = 'hidden')} />
                <span className="music-list-title">{m.title}<small>{m.artist || ''}</small></span>
                <span className="music-list-meta">{fmtDuration(m.durationSec)}</span>
              </div>
            ))}
          </div>
        )}
    </div>
  )
}
