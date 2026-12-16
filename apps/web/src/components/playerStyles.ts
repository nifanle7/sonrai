import type { IconName } from './Icon'

// 播放页样式预设（参考主流平台）：
//  classic   — 左封面右信息（Apple Music 桌面）
//  immersive — 全屏模糊背景 + 居中大封面（Spotify）
//  minimal   — 无封面纯排版（Apple Music 歌词态）
//  split     — 左信息右列表（YouTube Music）
//  vinyl     — 圆形唱片旋转（网易云/黑胶）
export type PlayerStyle = 'classic' | 'immersive' | 'minimal' | 'split' | 'vinyl'

export interface StyleMeta {
  id: PlayerStyle
  name: string
  desc: string
  icon: IconName
}

export const PLAYER_STYLES: StyleMeta[] = [
  { id: 'classic', name: '经典', desc: '左封面右信息', icon: 'layout-classic' },
  { id: 'immersive', name: '沉浸', desc: '全屏背景 + 居中大封面', icon: 'layout-immersive' },
  { id: 'minimal', name: '极简', desc: '纯文字排版', icon: 'layout-minimal' },
  { id: 'split', name: '分栏', desc: '信息与列表并列', icon: 'layout-split' },
  { id: 'vinyl', name: '唱片', desc: '旋转黑胶', icon: 'vinyl-disc' },
]

const KEY = 'sonrai:playerStyle'

export function loadPlayerStyle(): PlayerStyle {
  const v = localStorage.getItem(KEY) as PlayerStyle | null
  if (v && PLAYER_STYLES.some((s) => s.id === v)) return v
  // 小屏浏览器（<1024px）默认极简：纯文字排版在小屏更清晰，黑胶/大封面会挤压播控。
  // 用户显式选择过样式时尊重其选择（跨设备各自记忆）。
  return window.matchMedia?.('(max-width: 1023px)').matches ? 'minimal' : 'vinyl'
}

export function savePlayerStyle(s: PlayerStyle) {
  localStorage.setItem(KEY, s)
}
