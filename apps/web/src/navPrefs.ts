// 侧栏菜单显隐偏好（设备级，localStorage；默认全部显示）。
// 菜单按内容类型分组：通用 / 音乐 / 有声书 / 布局。
export type NavGroup = 'common' | 'music' | 'book' | 'layout'

export interface NavDef {
  id: string
  hash: string
  icon: string
  label: string
  group: NavGroup
}

// 与主导航一一对应；admin 成员项由调用方按权限决定是否渲染。
// 按组连续排列：通用 → 音乐 → 有声书，保证侧栏只出现一次分组标题。
export const NAV_ITEMS: NavDef[] = [
  { id: 'home', hash: '#/home', icon: 'home', label: '首页', group: 'common' },
  { id: 'search', hash: '#/search', icon: 'search', label: '搜索', group: 'common' },
  { id: 'groups', hash: '#/groups', icon: 'folder', label: '浏览', group: 'common' },
  { id: 'favorites', hash: '#/favorites', icon: 'heart', label: '收藏', group: 'common' },
  { id: 'stats', hash: '#/stats', icon: 'stats', label: '统计', group: 'common' },
  { id: 'users', hash: '#/users', icon: 'users', label: '成员', group: 'common' },
  { id: 'settings', hash: '#/settings', icon: 'settings', label: '设置', group: 'common' },
  { id: 'music', hash: '#/music', icon: 'music', label: '音乐', group: 'music' },
  { id: 'playlists', hash: '#/playlists', icon: 'playlist', label: '歌单', group: 'music' },
  { id: 'books', hash: '#/books', icon: 'book', label: '有声书', group: 'book' },
  { id: 'progress', hash: '#/progress', icon: 'clock', label: '我的进度', group: 'book' },
]

export const NAV_GROUP_LABELS: Record<NavGroup, string> = {
  common: '通用', music: '音乐', book: '有声书', layout: '布局',
}

const KEY = 'sonrai:navHidden'
export const NAV_CHANGE_EVENT = 'sonrai:navchange'

function load(): string[] {
  try {
    const raw = localStorage.getItem(KEY)
    if (!raw) return []
    const arr = JSON.parse(raw)
    return Array.isArray(arr) ? arr.filter((x) => typeof x === 'string') : []
  } catch { return [] }
}

export const navPrefs = {
  hiddenIds: (): string[] => load(),
  isHidden: (id: string): boolean => load().includes(id),
  toggle: (id: string): boolean => {
    const hidden = load()
    const next = hidden.includes(id) ? hidden.filter((x) => x !== id) : [...hidden, id]
    try { localStorage.setItem(KEY, JSON.stringify(next)) } catch { /* 隐私模式忽略 */ }
    dispatchEvent(new CustomEvent(NAV_CHANGE_EVENT))
    return next.includes(id)
  },
}
