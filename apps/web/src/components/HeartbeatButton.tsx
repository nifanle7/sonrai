import { usePlayer } from '../player'
import Icon from './Icon'

// 心动模式：以红心歌曲为锚点，交替播放「自己加过心的原曲」与「相似曲」。
// 用独立的心电图脉冲图标 + 文字标签，和右侧纯红心的收藏按钮明显区分。
// 点一次开启（红心 + 相似无限交替），再点一次关闭；与电台/普通队列互斥。
export default function HeartbeatButton({ compact }: { compact?: boolean }) {
  const active = usePlayer((s) => s.heartbeatActive)
  const startHeartbeat = usePlayer((s) => s.startHeartbeat)
  const stopHeartbeat = usePlayer((s) => s.stopHeartbeat)
  return (
    <button className={`heartbeat-btn ${active ? 'is-active' : ''} ${compact ? 'compact' : ''}`}
      onClick={() => void (active ? stopHeartbeat() : startHeartbeat())}
      aria-pressed={active}
      aria-label={active ? '关闭心动模式' : '开启心动模式'}
      title={active ? '心动模式运行中：点击关闭' : '心动模式：红心歌曲与相似歌曲交替播放'}>
      <Icon name="heartbeat" size={compact ? 18 : 20} />
      {!compact && <span className="heartbeat-label">心动模式</span>}
    </button>
  )
}
