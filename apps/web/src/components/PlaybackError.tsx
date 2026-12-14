import { usePlayer } from '../player'
import Icon from './Icon'

// 播放错误反馈条（交互审计 P0）：断流/跳转失败/自动播放被拦截时给出可见反馈与重试入口。
export default function PlaybackError({ compact }: { compact?: boolean }) {
  const error = usePlayer((s) => s.error)
  const toggle = usePlayer((s) => s.toggle)
  if (!error) return null
  return (
    <div className={`playback-error ${compact ? 'compact' : ''}`} role="alert" aria-live="polite">
      <Icon name="warning" size={compact ? 14 : 16} />
      <span>{error}</span>
      <button className="btn ghost" onClick={() => void toggle()}>重试播放</button>
    </div>
  )
}
