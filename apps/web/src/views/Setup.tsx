import { useState } from 'react'
import { api, type User } from '../api'
import Icon, { type IconName } from '../components/Icon'

interface LibDraft { name: string; path: string; contentType: 'music' | 'audiobook' }

// 首启向导（DEP-18）：建管理员 → 选目录并声明内容类型 → 完成（无需先编辑配置文件）
export default function Setup({ onDone }: { onDone: (u: User) => void }) {
  const [step, setStep] = useState(0)
  const [username, setUsername] = useState('admin')
  const [password, setPassword] = useState('')
  const [password2, setPassword2] = useState('')
  const [libs, setLibs] = useState<LibDraft[]>([
    { name: '我的音乐', path: '/music', contentType: 'music' },
    { name: '有声书', path: '/audiobooks', contentType: 'audiobook' },
  ])
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)

  const validStep0 = username.trim() && password.length >= 8 && password === password2
  // 允许不添加任何目录直接完成（稍后再到 设置→曲库 添加）；已填的目录必须合法
  const chosen = libs.filter((l) => l.path.trim())
  const validStep1 = chosen.every((l) => !!l.contentType)

  const submit = async () => {
    setBusy(true); setErr('')
    try {
      const res = await api.setup({ admin: { username, password }, libraries: chosen })
      if (res.user) onDone(res.user)
    } catch (x) {
      const e = x as Error & { status?: number; body?: { error?: string } }
      setErr(e.message === '目录不存在或不可读' || e.message?.includes('目录不存在')
        ? `${e.message}（Docker 部署时请填容器内路径，并确保已挂载）` : e.message || '初始化失败')
    } finally { setBusy(false) }
  }

  return (
    <div className="auth-wrap">
      <div className="auth-card" style={{ width: 'min(560px, 100%)' }}>
        <div className="logo" aria-hidden><Icon name="disc" size={20} /></div>
        <h1>欢迎使用 Sonrai</h1>
        <p className="muted" style={{ marginTop: -8 }}>三步开始：创建管理员 → 指向你的目录（可跳过，稍后在设置中添加）→ 完成。</p>

        {step === 0 && (
          <div className="setup-step">
            <h3>① 创建管理员账号</h3>
            <label>用户名 <input className="inp" autoFocus value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" /></label>
            <label>密码（≥ 8 位） <input className="inp" type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" /></label>
            <label>确认密码 <input className="inp" type="password" value={password2} onChange={(e) => setPassword2(e.target.value)} autoComplete="new-password" /></label>
            <button className="btn primary lg block" disabled={!validStep0} onClick={() => setStep(1)}>下一步</button>
          </div>
        )}

        {step === 1 && (
          <div className="setup-step">
            <h3>② 指向你的音频目录</h3>
            <p className="page-sub">填容器内路径（如 Compose 挂载的 <code>/music</code>、<code>/audiobooks</code>）。只挂一种也能跑。</p>
            {libs.map((l, i) => (
              <div className="lib-row" key={i}>
                <select className="inp" style={{ width: 120, flex: 'none' }} value={l.contentType}
                  onChange={(e) => setLibs(libs.map((x, j) => j === i ? { ...x, contentType: e.target.value as 'music' | 'audiobook' } : x))}>
                  <option value="music">音乐</option>
                  <option value="audiobook">有声书</option>
                </select>
                <input className="inp" style={{ flex: 2 }} placeholder="路径，如 /music" value={l.path}
                  onChange={(e) => setLibs(libs.map((x, j) => j === i ? { ...x, path: e.target.value } : x))} />
                <input className="inp" style={{ flex: 1, minWidth: 100 }} placeholder="名称" value={l.name}
                  onChange={(e) => setLibs(libs.map((x, j) => j === i ? { ...x, name: e.target.value } : x))} />
                <button className="pbtn" aria-label="删除" onClick={() => setLibs(libs.filter((_, j) => j !== i))}><Icon name="close" size={14} /></button>
              </div>
            ))}
            <button className="btn ghost" onClick={() => setLibs([...libs, { name: '', path: '', contentType: 'music' }])}>+ 添加目录</button>
            {err && <div role="alert" className="form-err">{err}</div>}
            <div style={{ display: 'flex', gap: 10 }}>
              <button className="btn ghost" onClick={() => setStep(0)}>上一步</button>
              <button className="btn primary lg" style={{ flex: 1 }} disabled={!validStep1 || busy} onClick={submit}>
                {busy ? '创建中…' : chosen.length ? '完成并开始扫描' : '跳过目录，直接完成'}
              </button>
            </div>
          </div>
        )}
      </div>
    </div>
  )
}
