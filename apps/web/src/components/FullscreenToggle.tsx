import { useEffect, useState } from 'react'
import Icon from './Icon'

// 全局全屏切换（任意界面可用）：调用 Fullscreen API 让整个页面进入/退出全屏。
// 车机 webview 不支持时按钮仍显示但点击无副作用（PS：FLS 影院态另有视觉全屏等效）。
export default function FullscreenToggle() {
  const [on, setOn] = useState(false)
  useEffect(() => {
    const sync = () => setOn(!!document.fullscreenElement)
    document.addEventListener('fullscreenchange', sync)
    return () => document.removeEventListener('fullscreenchange', sync)
  }, [])
  const toggle = () => {
    if (document.fullscreenElement) void document.exitFullscreen?.().catch(() => {})
    else void document.documentElement.requestFullscreen?.().catch(() => {})
  }
  return (
    <button className="nav-item fullscreen-toggle" onClick={toggle} aria-pressed={on}
      aria-label={on ? '退出全屏' : '进入全屏'} title={on ? '退出全屏' : '进入全屏（任意界面）'}>
      <Icon name={on ? 'close' : 'theater'} size={18} />
      <span>{on ? '退出全屏' : '全屏显示'}</span>
    </button>
  )
}
