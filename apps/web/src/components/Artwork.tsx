import { useEffect, useState } from 'react'
import { api } from '../api'
import Icon, { type IconName } from './Icon'

// 统一封面组件：任一位置渲染封面都走这里，缺失/加载失败时显示渐变占位+图标，
// 彻底杜绝"裂图/空白/切歌后残留裂图"。hasArtwork=false 时根本不发起图片请求。
// kind 决定占位图标；size 对应 artwork 端点档位。
export default function Artwork({
  id, hasArtwork = true, kind = 'music', size = 'small', className = '', round = false,
  label = '', loading = 'lazy',
}: {
  id: number
  hasArtwork?: boolean
  kind?: IconName
  size?: 'small' | 'medium' | 'large'
  className?: string
  round?: boolean
  label?: string
  loading?: 'eager' | 'lazy'
}) {
  const [broken, setBroken] = useState(false)
  // 切到新封面时重置失败状态，避免上一张的裂图状态残留
  useEffect(() => setBroken(false), [id])
  if (!id || !hasArtwork || broken) {
    return <div className={`artwork-ph ${className} ${round ? 'round' : ''}`} aria-hidden={!label}
      title={label || undefined}><Icon name={kind} size={size === 'large' ? 64 : size === 'medium' ? 40 : 20} /></div>
  }
  return <img className={`${className} ${round ? 'round' : ''}`} src={api.artworkURL(id, size)}
    alt={label} loading={loading} onError={() => setBroken(true)} />
}
