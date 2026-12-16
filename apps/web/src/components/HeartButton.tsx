import { useEffect, useState } from 'react'
import { api } from '../api'
import Icon from './Icon'
import { showOSD } from '../layouts/Shell'

// 收藏（红心）按钮：播放条与全屏页共用，状态从服务端读取（跨设备同步），localStorage 仅离线兜底。
export default function HeartButton({ itemId, size = 20, compact }: { itemId: number; size?: number; compact?: boolean }) {
  const [fav, setFav] = useState(false)
  useEffect(() => {
    if (!itemId) return
    let alive = true
    const cached = localStorage.getItem(`sonrai:like:${itemId}`) === '1'
    setFav(cached) // 立即本地兜底
    void api.isFavorite('media_item', itemId).then((r) => {
      if (!alive) return
      setFav(r.favorite)
      localStorage.setItem(`sonrai:like:${itemId}`, r.favorite ? '1' : '0')
    }).catch(() => { /* 离线：保留本地状态 */ })
    return () => { alive = false }
  }, [itemId])
  if (!itemId) return null
  const toggle = () => {
    const next = !fav
    setFav(next)
    localStorage.setItem(`sonrai:like:${itemId}`, next ? '1' : '0')
    void api.favorite('media_item', itemId, next).catch(() => {})
    showOSD(next ? '已加入喜欢' : '已取消喜欢')
  }
  return (
    <button className={`heart-btn ${fav ? 'is-active' : ''} ${compact ? 'compact' : ''}`} onClick={toggle}
      aria-pressed={fav} aria-label={fav ? '取消收藏' : '收藏'} title={fav ? '取消收藏' : '收藏（L）'}>
      <Icon name="heart" size={size} filled={fav} />
    </button>
  )
}
