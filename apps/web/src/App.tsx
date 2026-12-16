import { useEffect, useState } from 'react'
import { api, type User } from './api'
import { usePlayer, syncUserPrefs, syncSilencePrefs, applyReplayGain, syncCrossfade } from './player'
import Setup from './views/Setup'
import Shell from './layouts/Shell'
import { useCarMode } from './layouts/CarLayout'
import { ShareLanding } from './components/ShareDialog'
import Icon from './components/Icon'
import { applyTheme, DEFAULT_THEME } from './theme'

// 极简 hash 路由（M0 不引入 router 依赖）：#/books #/music #/search #/collection/:id #/settings
export function useHashRoute() {
  const [hash, setHash] = useState(location.hash || '#/home')
  useEffect(() => {
    const on = () => setHash(location.hash || '#/home')
    addEventListener('hashchange', on)
    return () => removeEventListener('hashchange', on)
  }, [])
  const parts = hash.replace(/^#\//, '').split('/')
  return { hash, view: parts[0] || 'home', arg: parts[1], arg2: parts[2] }
}

export default function App() {
  const [offline, setOffline] = useState(!navigator.onLine)
  const [phase, setPhase] = useState<'loading' | 'setup' | 'login' | 'app' | 'unreachable'>('loading')
  const [bootTry, setBootTry] = useState(0)
  const [user, setUser] = useState<User | null>(null)
  const init = usePlayer((s) => s.init)

  const { view, arg } = useHashRoute()
  useEffect(() => {
    let alive = true
    void (async () => {
      // 更新重启 / 车机刚联网时接口可能暂时不可达：网络失败 ≠ 未初始化。
      // 只有服务端明确返回 initialized:false 才进入首启向导，否则重试后提示无法连接。
      let st: Awaited<ReturnType<typeof api.setupStatus>> | null = null
      for (let i = 0; i < 4 && alive; i++) {
        try {
          st = await api.setupStatus()
          break
        } catch {
          await new Promise((r) => setTimeout(r, 600 * (i + 1)))
        }
      }
      if (!alive) return
      if (!st) { setPhase('unreachable'); return }
      if (!st.initialized) { setPhase('setup'); return }
      try {
        const u = await api.me()
        if (!alive) return
        setUser(u)
        syncUserPrefs({ bookDefaultRate: u.bookDefaultRate }) // ABD-05：听书默认倍速
        syncSilencePrefs({ silenceSkipDb: u.silenceSkipDb, silenceSkipSec: u.silenceSkipSec }) // ABD-08
        // PLA-07：ReplayGain 模式（track/album/off）+ 前置增益
        applyReplayGain((u.replayGainMode as 'off' | 'track' | 'album') || 'off', u.replayGainPreGain || 0)
        syncCrossfade(Number(localStorage.getItem('sonrai:crossfade') || 0)) // PLA-08
        setPhase('app')
      } catch { if (alive) setPhase('login') }
    })()
    return () => { alive = false }
  }, [bootTry])

  useEffect(() => { if (phase === 'app') void init() }, [phase, init])

  // 主题（VIS-02）：用户偏好（默认网易云），同步 theme-color / color-scheme
  useEffect(() => {
    applyTheme(user?.theme || DEFAULT_THEME)
  }, [user])

  useEffect(() => {
    const on = () => setOffline(false), off = () => setOffline(true)
    addEventListener('online', on); addEventListener('offline', off)
    return () => { removeEventListener('online', on); removeEventListener('offline', off) }
  }, [])

  if (view === 's' && arg) return <ShareLanding token={arg} />
  if (phase === 'loading') return <div className="boot-skeleton" aria-busy="true"><div className="sk sk-cover" /><div className="sk sk-line w60" /><div className="sk sk-line w40" /></div>
  if (phase === 'unreachable') return (
    <div className="auth-wrap">
      <div className="auth-card">
        <img className="logo" src="/icon.svg" alt="" aria-hidden />
        <h1>Sonrai</h1>
        <p className="muted">无法连接服务器{offline ? '（当前离线）' : ''}。如果是刚更新或重启，请稍候重试。</p>
        <button className="btn primary lg block" onClick={() => { setPhase('loading'); setBootTry((t) => t + 1) }}>重试</button>
      </div>
    </div>
  )
  if (phase === 'setup') return <Setup onDone={(u) => { setUser(u); syncUserPrefs({ bookDefaultRate: u.bookDefaultRate }); setPhase('app') }} onAlreadyInitialized={() => setPhase('login')} />
  if (phase === 'login') return <Login onDone={(u) => { setUser(u); syncUserPrefs({ bookDefaultRate: u.bookDefaultRate }); setPhase('app') }} />
  return (<>
    {offline && <div className="offline-chip" role="status"><Icon name="warning" size={14} /> 离线中 — 外壳可用，进度将回线补报</div>}
    <LayoutSwitch user={user!} onLogout={() => { void api.logout().catch(() => {}); setPhase('login') }} onUser={setUser} />
  </>)
}

// 布局开关：车机 ⇄ 标准（CAR-01 手动开关；按设备记忆；不清队列与进度）
function LayoutSwitch(props: { user: User; onLogout: () => void; onUser: (u: User) => void }) {
  const { car, toggle } = useCarMode()
  if (car) return <CarLayoutWrapper onExit={toggle} {...props} />
  return <Shell {...props} onCarMode={toggle} />
}

import CarLayout from './layouts/CarLayout'
function CarLayoutWrapper({ onExit, ...rest }: { onExit: () => void; user: User; onLogout: () => void; onUser: (u: User) => void }) {
  return <CarLayout onExit={onExit} />
}

function Login({ onDone }: { onDone: (u: User) => void }) {
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  return (
    <div className="auth-wrap">
      <form className="auth-card" onSubmit={async (e) => {
        e.preventDefault(); setBusy(true); setErr('')
        try { onDone(await api.login(username, password, navigator.userAgent.slice(0, 60))) }
        catch (x) { setErr((x as Error).message || '登录失败') }
        finally { setBusy(false) }
      }}>
        <img className="logo" src="/icon.svg" alt="" aria-hidden />
        <h1>Sonrai</h1>
        <p className="muted">你的音乐与有声书，跑在自己的硬件上。</p>
        <label>用户名 <input autoFocus value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" /></label>
        <label>密码 <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" /></label>
        {err && <div role="alert" className="form-err">{err}</div>}
        <button className="btn primary lg" disabled={busy}>{busy ? '登录中…' : '登录'}</button>
      </form>
    </div>
  )
}
