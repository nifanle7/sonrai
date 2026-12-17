// 修改密码弹窗：从用户头像菜单打开，避免把账号安全操作埋在设置页里。
// 改密后服务端会同步刷新第三方客户端（Subsonic 协议）的登录凭据。

import { useState } from 'react'
import { api } from '../api'
import { showOSD } from './feedback'

export default function PasswordDialog({ onClose }: { onClose: () => void }) {
  const [oldPwd, setOldPwd] = useState('')
  const [newPwd, setNewPwd] = useState('')
  const [confirmPwd, setConfirmPwd] = useState('')
  const [fixPwd, setFixPwd] = useState('')
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState('')
  const [err, setErr] = useState('')

  const submit = async () => {
    setErr(''); setMsg('')
    if (newPwd.length < 8) { setErr('新密码至少 8 位'); return }
    if (newPwd !== confirmPwd) { setErr('两次输入的新密码不一致'); return }
    setBusy(true)
    try {
      await api.changePassword(oldPwd, newPwd)
      setOldPwd(''); setNewPwd(''); setConfirmPwd('')
      setMsg('密码已修改，使用密码登录的客户端请用新密码重新登录')
      showOSD('密码已修改')
    } catch (e) {
      setErr(e instanceof Error ? e.message : '修改失败')
    } finally { setBusy(false) }
  }

  const refreshCreds = async () => {
    setErr(''); setMsg('')
    setBusy(true)
    try {
      await api.refreshSubsonicCredentials(fixPwd)
      setFixPwd('')
      setMsg('已更新第三方客户端登录凭据，可用账号密码重新登录')
      showOSD('凭据已更新')
    } catch (e) {
      setErr(e instanceof Error ? e.message : '修复失败')
    } finally { setBusy(false) }
  }

  return (
    <div style={{ position: 'fixed', inset: 0, zIndex: 80, background: 'rgba(0,0,0,.55)', display: 'grid', placeItems: 'center' }} onClick={onClose}>
      <div style={{ width: 'min(460px, 92vw)', background: 'var(--bg-1)', border: '1px solid var(--line)', borderRadius: 'var(--r-xl)', padding: 'var(--sp-5)' }} onClick={(e) => e.stopPropagation()} role="dialog" aria-modal="true" aria-label="修改密码">
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 4 }}>
          <h3 style={{ margin: 0 }}>修改密码</h3>
          <button className="pbtn" onClick={onClose} aria-label="关闭">✕</button>
        </div>
        <p className="page-sub" style={{ margin: '0 0 8px' }}>
          修改后，使用账号密码的客户端需要用新密码重新登录；服务端会自动同步其登录凭据。
        </p>
        <div style={{ display: 'grid', gap: 10 }}>
          <input className="inp" type="password" autoFocus placeholder="当前密码" value={oldPwd} onChange={(e) => setOldPwd(e.target.value)} autoComplete="current-password" />
          <input className="inp" type="password" placeholder="新密码（至少 8 位）" value={newPwd} onChange={(e) => setNewPwd(e.target.value)} autoComplete="new-password" />
          <input className="inp" type="password" placeholder="确认新密码" value={confirmPwd} onChange={(e) => setConfirmPwd(e.target.value)} autoComplete="new-password" />
          <button className="btn primary lg block" disabled={busy || !oldPwd || !newPwd || !confirmPwd} onClick={() => void submit()}>
            {busy ? '提交中…' : '确认修改'}
          </button>
          {msg && <p className="page-sub" style={{ color: 'var(--ok, #3fb950)', margin: 0 }}>{msg}</p>}
          {err && <p className="page-sub" style={{ color: 'var(--danger, #f85149)', margin: 0 }}>{err}</p>}
        </div>

        <details style={{ marginTop: 14, borderTop: '1px solid var(--line)', paddingTop: 12 }}>
          <summary className="page-sub" style={{ cursor: 'pointer' }}>客户端无法用密码登录？</summary>
          <p className="page-sub" style={{ margin: '8px 0' }}>
            如果服务端更换过部署目录或数据卷，旧的登录凭据可能失效。验证当前密码后即可重新生成。
          </p>
          <div style={{ display: 'flex', gap: 8 }}>
            <input className="inp" type="password" placeholder="当前密码" value={fixPwd} onChange={(e) => setFixPwd(e.target.value)} />
            <button className="btn" disabled={busy || !fixPwd} onClick={() => void refreshCreds()}>刷新凭据</button>
          </div>
        </details>
      </div>
    </div>
  )
}
