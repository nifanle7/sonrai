import { useState } from 'react'
import { api, type User } from '../api'
import Icon from '../components/Icon'

// 首启向导（DEP-18）：创建管理员即可完成；已挂载的媒体目录由服务端自动识别并扫描
export default function Setup({ onDone, onAlreadyInitialized }: { onDone: (u: User) => void; onAlreadyInitialized?: () => void }) {
  const [username, setUsername] = useState('admin')
  const [password, setPassword] = useState('')
  const [password2, setPassword2] = useState('')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)

  const valid = !!username.trim() && password.length >= 8 && password === password2

  const submit = async () => {
    if (!valid || busy) return
    setBusy(true); setErr('')
    try {
      // 不传目录：服务端自动识别已挂载的标准目录并触发扫描
      const res = await api.setup({ admin: { username: username.trim(), password } })
      if (res.user) onDone(res.user)
    } catch (x) {
      const e = x as Error & { status?: number }
      // 409：服务端其实已完成初始化（例如刚才只是网络抖动），直接回到登录
      if (e.status === 409 && onAlreadyInitialized) { onAlreadyInitialized(); return }
      setErr(e.message || '初始化失败')
    } finally { setBusy(false) }
  }

  return (
    <div className="auth-wrap">
      <div className="auth-card" style={{ width: 'min(480px, 100%)' }}>
        <div className="logo" aria-hidden><Icon name="disc" size={20} /></div>
        <h1>欢迎使用 Sonrai</h1>
        <p className="muted" style={{ marginTop: -8 }}>
          创建管理员账号即可开始。已挂载的媒体目录（如 <code>/music</code>、<code>/books</code>、<code>/audiobooks</code>）会自动识别并扫描，无需手动填写。
        </p>

        <form className="setup-step" onSubmit={(e) => { e.preventDefault(); void submit() }}>
          <h3>创建管理员账号</h3>
          <label>用户名 <input className="inp" autoFocus value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" /></label>
          <label>密码（≥ 8 位） <input className="inp" type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" /></label>
          <label>确认密码 <input className="inp" type="password" value={password2} onChange={(e) => setPassword2(e.target.value)} autoComplete="new-password" /></label>
          {err && <div role="alert" className="form-err">{err}</div>}
          <button type="submit" className="btn primary lg block" disabled={!valid || busy}>
            {busy ? '创建中…' : '完成并进入'}
          </button>
          <p className="page-sub" style={{ margin: 0 }}>也可以稍后在 <b>设置 → 曲库</b> 中添加或修改目录。</p>
        </form>
      </div>
    </div>
  )
}
