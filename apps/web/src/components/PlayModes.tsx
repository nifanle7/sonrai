import { usePlayer } from '../player'
import Icon from './Icon'

// 播放模式按钮：单击循环切换（顺序 → 列表循环 → 单曲循环 → 随机 → 顺序）。
// 徽标始终显示当前模式（∞=列表循环，1=单曲循环，? =随机），避免"看不出切到哪"。
export default function PlayModes({ compact }: { compact?: boolean }) {
  const shuffle = usePlayer((s) => s.shuffle)
  const repeat = usePlayer((s) => s.repeat)
  const cyclePlayMode = usePlayer((s) => s.cyclePlayMode)
  const mode = shuffle ? '随机播放' : repeat === 'one' ? '单曲循环' : repeat === 'all' ? '列表循环' : '顺序播放'
  const icon = shuffle ? 'shuffle' : repeat === 'one' ? 'repeat' : 'list'
  const active = shuffle || repeat !== 'off'
  const badge = shuffle ? '?' : repeat === 'one' ? '1' : repeat === 'all' ? '∞' : ''
  return (
    <button className={`mode-btn ${active ? 'is-active' : ''} ${compact ? 'compact' : ''}`}
      onClick={cyclePlayMode} aria-label={`播放模式：${mode}（点击切换）`} title={`播放模式：${mode}（点击切换）`}>
      <Icon name={icon} size={compact ? 16 : 18} filled={repeat === 'one'} />
      <span className="mode-badge">{badge}</span>
    </button>
  )
}
