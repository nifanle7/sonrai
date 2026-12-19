import type { IconName } from './Icon'
import { allPlugins, getPlugin } from '../plugins'

// 播放页样式 ID：内置预设 + 插件注册的动态 ID。
// 内置样式也走插件注册表（吃自己的狗粮）；此处保留字面量以兼容现有代码/持久化。
export type BuiltinStyle = 'classic' | 'immersive' | 'minimal' | 'split' | 'vinyl'
export type PlayerStyle = BuiltinStyle | (string & {})

// 播放页样式预设（参考主流平台）：
//  classic   — 左封面右信息（Apple Music 桌面）
//  immersive — 全屏模糊背景 + 居中大封面（Spotify）
//  minimal   — 无封面纯排版（Apple Music 歌词态）
//  split     — 左信息右列表（YouTube Music）
//  vinyl     — 圆形唱片旋转（网易云/黑胶）

export interface StyleMeta {
  id: PlayerStyle
  name: string
  desc: string
  icon: IconName
}

const BUILTIN_STYLES: StyleMeta[] = [
  { id: 'classic', name: '经典', desc: '左封面右信息', icon: 'layout-classic' },
  { id: 'immersive', name: '沉浸', desc: '全屏背景 + 居中大封面', icon: 'layout-immersive' },
  { id: 'minimal', name: '极简', desc: '纯文字排版', icon: 'layout-minimal' },
  { id: 'split', name: '分栏', desc: '信息与列表并列', icon: 'layout-split' },
  { id: 'vinyl', name: '唱片', desc: '旋转黑胶', icon: 'vinyl-disc' },
]

// 插件样式元数据：注册表 → 选择器（图标来自清单）。
function pluginStyles(): StyleMeta[] {
  return allPlugins().filter((p) => !p.failed && !!p.factory).map((p) => ({
    id: p.manifest.id as PlayerStyle,
    name: p.manifest.name,
    desc: p.manifest.description,
    icon: p.manifest.icon as IconName,
  }))
}

export function playerStyleMetas(): StyleMeta[] {
  return [...BUILTIN_STYLES, ...pluginStyles()]
}

// 兼容旧引用：保持 PLAYER_STYLES 导出（选择器改为调用 playerStyleMetas 以反映动态注册）。
export const PLAYER_STYLES: StyleMeta[] = BUILTIN_STYLES

const KEY = 'sonrai:playerStyle'

export function loadPlayerStyle(): PlayerStyle {
  const v = localStorage.getItem(KEY) as PlayerStyle | null
  if (v && playerStyleMetas().some((s) => s.id === v) && (isBuiltin(v) || getPlugin(v))) return v
  // 用户未显式选过样式时：
  // 1) 若已安装可用的音乐插件（如圣诞树），默认使用该插件，让安装后立即生效；
  // 2) 否则按屏幕宽度：宽屏黑胶、小屏极简（纯文字在小屏更清晰）。
  const firstPlugin = pluginStyles()[0]
  if (firstPlugin) return firstPlugin.id
  return window.matchMedia?.('(max-width: 1023px)').matches ? 'minimal' : 'vinyl'
}

export function isBuiltin(s: string): s is BuiltinStyle {
  return BUILTIN_STYLES.some((m) => m.id === s)
}

export function savePlayerStyle(s: PlayerStyle) {
  localStorage.setItem(KEY, s)
}
