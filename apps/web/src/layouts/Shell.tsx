import { useEffect, useState } from 'react'
import { api, type User } from '../api'
import { usePlayer } from '../player'
import { useHashRoute } from '../App'
import PlayerBar from '../components/PlayerBar'
import FullScreenPlayer from '../components/FullScreenPlayer'
import Home from '../views/Home'
import Books from '../views/Books'
import Music from '../views/Music'
import CollectionView from '../views/CollectionView'
import Search from '../views/Search'
import Settings from '../views/Settings'
import Playlists from '../views/Playlists'
import Users, { Stats } from '../views/Users'
import Favorites from '../views/Favorites'
import Progress from '../views/Progress'
import Groups from '../views/Groups'
import FullscreenToggle from '../components/FullscreenToggle'
import Icon, { type IconName } from '../components/Icon'
import { navPrefs, NAV_CHANGE_EVENT, NAV_ITEMS } from '../navPrefs'

export default function Shell({ user, onLogout, onUser, onCarMode }: { user: User; onLogout: () => void; onUser: (u: User) => void; onCarMode?: () => void }) {
  const { view, arg } = useHashRoute()
  const [navOpen, setNavOpen] = useState(false)
  const [navVer, setNavVer] = useState(0)
  const expanded = usePlayer((s) => s.expanded)
  const contentType = usePlayer((s) => s.contentType)

  // SSE 事件流（API-03）：扫描完成等 → 广播页面刷新
  useEffect(() => {
    const es = new EventSource('/api/v1/events')
    es.onmessage = (e) => {
      try {
        const ev = JSON.parse(e.data)
        if (ev.type === 'scan_completed') dispatchEvent(new CustomEvent('sonrai:refresh'))
      } catch { /* ignore */ }
    }
    return () => es.close()
  }, [])

  // 菜单显隐配置变更（设置页修改后广播）→ 重绘侧栏
  useEffect(() => {
    const on = () => setNavVer((v) => v + 1)
    addEventListener(NAV_CHANGE_EVENT, on)
    return () => removeEventListener(NAV_CHANGE_EVENT, on)
  }, [])

  // 键盘快捷键（DSK-02）
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement
      if (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.isContentEditable) return
      const p = usePlayer.getState()
      const book = p.contentType === 'audiobook'
      switch (e.key) {
        case ' ': e.preventDefault(); void p.toggle(); break
        case 'ArrowRight': void p.skipBy(e.shiftKey ? (book ? 30 : 5) : 5); break
        case 'ArrowLeft': void p.skipBy(e.shiftKey ? -(book ? 30 : 5) : -5); break
        case 'ArrowUp': e.preventDefault(); p.setVolume(Math.min(1, p.volume + (e.shiftKey ? 0.02 : 0.1))); showOSD(`音量 ${Math.round(usePlayer.getState().volume * 100)}%`); break
        case 'ArrowDown': e.preventDefault(); p.setVolume(Math.max(0, p.volume - (e.shiftKey ? 0.02 : 0.1))); showOSD(`音量 ${Math.round(usePlayer.getState().volume * 100)}%`); break
        case 'f': case 'F':
          if (!p.expanded) p.openFLS(true)
          else p.toggleTheater() // 已在 FLS 内：F 切影院态（DSK-02/FLS-03）
          break
        case '[': void p.prevTrack(); break
        case ']': void p.nextTrack(); break
        case 'n': case 'N': void p.nextTrack(); break
        case 'p': case 'P': void p.prevTrack(); break
        case 'l': case 'L': if (p.currentItem || p.book) { const cid = p.book?.id ?? p.currentItem?.collectionId!; void api.favorite(p.book ? 'collection' : 'media_item', p.book ? cid : p.currentItem!.id, true) } break
        case '<': void p.setRate(Math.max(0.5, Math.round((p.rate - 0.1) * 10) / 10)); showOSD(`${usePlayer.getState().rate.toFixed(1)}×`); break
        case '>': void p.setRate(Math.min(3.5, Math.round((p.rate + 0.1) * 10) / 10)); showOSD(`${usePlayer.getState().rate.toFixed(1)}×`); break
        case 't': case 'T': window.dispatchEvent(new CustomEvent('sonrai:opentimer')); break
        case 'b': case 'B': window.dispatchEvent(new CustomEvent('sonrai:bookmark')); break
        case '/': e.preventDefault(); location.hash = '#/search'; break
        case 'k': if (e.metaKey || e.ctrlKey) { e.preventDefault(); location.hash = '#/search' } break
        case 'Escape': if (p.expanded) p.openFLS(false); break
      }
    }
    addEventListener('keydown', onKey)
    return () => removeEventListener('keydown', onKey)
  }, [])

  const go = (h: string) => { location.hash = h; setNavOpen(false) }
  const nav = (id: string, hash: string, icon: IconName, label: string) => (
    <button className={`nav-item ${(view || 'home') === id ? 'active' : ''}`} onClick={() => go(hash)} aria-current={(view || 'home') === id ? 'page' : undefined}>
      <Icon name={icon} size={19} />{label}
    </button>
  )

  return (
    <div className={`shell ${navOpen ? 'nav-open' : ''}`}>
      <nav className="sidebar" aria-label="主导航" data-nav-ver={navVer}>
        <div className="brand"><img className="brand-mark" src="/icon.svg" alt="" aria-hidden /> Sonrai</div>
        {NAV_ITEMS.map((item, i) => {
          // 分组标题：音乐组/有声书组前插入分隔符
          const prev = NAV_ITEMS[i - 1]
          const showSep = !prev || prev.group !== item.group
          const hidden = navPrefs.isHidden(item.id)
          if (item.id === 'users' && !user.isAdmin) return null
          if (hidden) return null
          return (
            <span key={item.id}>
              {showSep && <div className="nav-sep">{item.group === 'music' ? '音乐' : item.group === 'book' ? '有声书' : '通用'}</div>}
              {nav(item.id, item.hash, item.icon as IconName, item.label)}
            </span>
          )
        })}
        <div className="nav-sep">布局</div>
        {onCarMode && <button className="nav-item" onClick={onCarMode}><Icon name="car" size={19} />车机模式</button>}
        <FullscreenToggle />
        <footer>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <span className="avatar" aria-hidden><Icon name="user" size={16} /></span>
            <span style={{ flex: 1 }}>{user.name || user.username}</span>
            <button className="pbtn" style={{ width: 30, height: 30 }} onClick={onLogout} title="登出" aria-label="登出"><Icon name="logout" size={16} /></button>
          </div>
        </footer>
      </nav>
      <main className="content" id="main">
        {navOpen && <div className="scrim" onClick={() => setNavOpen(false)} />}
        <button className="btn ghost mobtop" style={{ position: 'fixed', top: 12, left: 12, zIndex: 40 }} onClick={() => setNavOpen(true)} aria-label="打开菜单"><Icon name="list" size={20} /></button>
        {(view === 'home' || view === '') && <Home />}
        {view === 'books' && <Books />}
        {view === 'groups' && <Groups initial={(arg as 'series' | 'author' | 'narrator') || 'series'} />}
        {view === 'music' && <Music />}
        {view === 'search' && <Search />}
        {view === 'favorites' && <Favorites />}
        {view === 'playlists' && <Playlists />}
        {view === 'stats' && <Stats />}
        {view === 'progress' && <Progress />}
        {view === 'users' && user.isAdmin && <Users />}
        {view === 'settings' && <Settings user={user} onUser={onUser} />}
        {view === 'collection' && arg && <CollectionView id={Number(arg)} />}
      </main>
      {/* MOB-01：移动端底部 Tab（首页/音乐/有声书/收藏/搜索），迷你播放条之上 */}
      <nav className="mobile-tabs" aria-label="底部导航">
        {([['home', '#/home', 'home', '首页'], ['music', '#/music', 'music', '音乐'], ['books', '#/books', 'book', '有声书'], ['favorites', '#/favorites', 'heart', '收藏'], ['search', '#/search', 'search', '搜索']] as [string, string, IconName, string][]).map(([id, hash, icon, label]) => (
          <button key={id} className={`mobile-tab ${(view || 'home') === id ? 'on' : ''}`} onClick={() => go(hash)} aria-current={(view || 'home') === id ? 'page' : undefined}>
            <Icon name={icon} size={20} /><span>{label}</span>
          </button>
        ))}
      </nav>
      <PlayerBar />
      {expanded && <FullScreenPlayer />}
    </div>
  )
}

// 音量/倍速 OSD（FLS-05：浮现 800ms 淡出）
let osdTimer: number | undefined
export function showOSD(text: string) {
  document.getElementById('sonrai-osd')?.remove()
  const el = document.createElement('div')
  el.id = 'sonrai-osd'
  el.className = 'osd'
  el.textContent = text
  document.body.appendChild(el)
  window.clearTimeout(osdTimer)
  osdTimer = window.setTimeout(() => el.remove(), 850)
}
