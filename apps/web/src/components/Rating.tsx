import { useEffect, useState } from 'react'
import { api } from '../api'
import Icon from './Icon'

// 星级评分（BRS-02/03）：5 星，逐用户；点击已选星数可清除
export default function Rating({ type, id, initial = 0, size = 20, onChange }: {
  type: 'collection' | 'media_item'; id: number; initial?: number; size?: number; onChange?: (v: number) => void
}) {
  const [stars, setStars] = useState(initial)
  const [hover, setHover] = useState(0)
  useEffect(() => { setStars(initial) }, [initial, id])

  const set = async (v: number) => {
    const next = v === stars ? 0 : v // 再点同一星 → 清除
    setStars(next)
    onChange?.(next)
    try { await api.setRating(type, id, next) } catch { /* 离线时本地保留 */ }
  }
  const shown = hover || stars
  return (
    <span className="rating" role="radiogroup" aria-label="评分" onMouseLeave={() => setHover(0)}>
      {[1, 2, 3, 4, 5].map((n) => (
        <button key={n} role="radio" aria-checked={stars === n} aria-label={`${n} 星`}
          className={`star ${n <= shown ? 'is-active' : ''}`}
          onMouseEnter={() => setHover(n)} onClick={(e) => { e.stopPropagation(); void set(n) }}>
          <Icon name="star" size={size} filled={n <= shown} />
        </button>
      ))}
    </span>
  )
}
