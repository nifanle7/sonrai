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
import PasswordDialog from '../components/PasswordDialog'
import Icon, { type IconName } from '../components/Icon'
import { navPrefs, NAV_CHANGE_EVENT, NAV_ITEMS } from '../navPrefs'

export default function Shell({ user, onLogout, onUser }: { user: User; onLogout: () => void; onUser: (u: User) => void }) {
  const { view, arg } = useHashRoute()
  const [navOpen, setNavOpen] = useState(false)
  const [navVer, setNavVer] = useState(0)
  const [userMenuOpen, setUserMenuOpen] = useState(false)
  const [pwdOpen, setPwdOpen] = useState(false)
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
    <button className={`nav-item ${(view || 'home') === id ? 'is-active' : ''}`} onClick={() => go(hash)} aria-current={(view || 'home') === id ? 'page' : undefined}>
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
        <FullscreenToggle />
        <footer>
          <div style={{ position: 'relative', display: 'flex', alignItems: 'center', gap: 8 }}>
            <button className="user-menu-trigger" style={{ display: 'flex', alignItems: 'center', gap: 8, flex: 1, minWidth: 0, background: 'none', border: 0, color: 'inherit', cursor: 'pointer', padding: 4, borderRadius: 8, textAlign: 'left' }}
              onClick={() => setUserMenuOpen((v) => !v)} aria-haspopup="menu" aria-expanded={userMenuOpen} aria-label="账号菜单">
              <span className="avatar" aria-hidden><Icon name="user" size={16} /></span>
              <span style={{ flex: 1, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{user.name || user.username}</span>
              <Icon name="down" size={14} />
            </button>
            {userMenuOpen && <>
              <div style={{ position: 'fixed', inset: 0, zIndex: 60 }} onClick={() => setUserMenuOpen(false)} />
              <div role="menu" style={{ position: 'absolute', left: 0, right: 0, bottom: 'calc(100% + 8px)', zIndex: 61,
                background: 'var(--bg-2)', border: '1px solid var(--line)', borderRadius: 12, padding: 6,
                boxShadow: '0 12px 32px rgba(0,0,0,.35)' }}>
                <button role="menuitem" style={menuItemStyle} onClick={() => { setUserMenuOpen(false); setPwdOpen(true) }}>
                  <Icon name="edit" size={16} /> 修改密码
                </button>
                <button role="menuitem" style={menuItemStyle} onClick={() => { setUserMenuOpen(false); location.hash = '#/settings' }}>
                  <Icon name="settings" size={16} /> 设置
                </button>
                <div style={{ height: 1, background: 'var(--line)', margin: '4px 2px' }} />
                <button role="menuitem" style={menuItemStyle} onClick={() => { setUserMenuOpen(false); onLogout() }}>
                  <Icon name="logout" size={16} /> 退出登录
                </button>
              </div>
            </>}
          </div>
        </footer>
      </nav>
      <main className="content" id="main">
        {navOpen && <div className="scrim" onClick={() => setNavOpen(false)} />}
        <button className="btn ghost mobtop" style={{ position: 'fixed', top: 12, left: 12, zIndex: 40 }} onClick={() => setNavOpen(true)} aria-label="打开菜单"><Icon name="list" size={20} /></button>
        {(view === 'home' || view === '') && <Home user={user} />}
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
          <button key={id} className={`mobile-tab ${(view || 'home') === id ? 'is-active' : ''}`} onClick={() => go(hash)} aria-current={(view || 'home') === id ? 'page' : undefined}>
            <Icon name={icon} size={20} /><span>{label}</span>
          </button>
        ))}
      </nav>
      <PlayerBar />
      {expanded && <FullScreenPlayer />}
      {pwdOpen && <PasswordDialog onClose={() => setPwdOpen(false)} />}
    </div>
  )
}

const menuItemStyle: React.CSSProperties = {
  display: 'flex', alignItems: 'center', gap: 10, width: '100%', padding: '9px 10px',
  background: 'none', border: 0, borderRadius: 8, color: 'inherit', cursor: 'pointer',
  fontSize: 14, textAlign: 'left',
}

// 兼容旧 import 路径：音量/倍速提示统一走 feedback.ts 的 Toast
import { showOSD } from '../components/feedback'
export { showOSD }
