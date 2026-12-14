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
  icon: string
}

export const PLAYER_STYLES: StyleMeta[] = [
  { id: 'classic', name: '经典', desc: '左封面右信息', icon: '▤' },
  { id: 'immersive', name: '沉浸', desc: '全屏背景 + 居中大封面', icon: '◉' },
  { id: 'minimal', name: '极简', desc: '纯文字排版', icon: '⌘' },
  { id: 'split', name: '分栏', desc: '信息与列表并列', icon: '▥' },
  { id: 'vinyl', name: '唱片', desc: '旋转黑胶', icon: '◎' },
]

const KEY = 'sonrai:playerStyle'

export function loadPlayerStyle(): PlayerStyle {
  const v = localStorage.getItem(KEY) as PlayerStyle | null
  return v && PLAYER_STYLES.some((s) => s.id === v) ? v : 'vinyl'
}

export function savePlayerStyle(s: PlayerStyle) {
  localStorage.setItem(KEY, s)
}
