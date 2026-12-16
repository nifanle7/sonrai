import { useEffect, useRef, useState } from 'react'
import { showOSD } from './feedback'
import { copyText } from '../clipboard'
import { api, fmtDuration, type ShareLink } from '../api'
import Icon from './Icon'
import Select from './Select'

// 分享对话框（USR-05）：歌单/专辑/书 → 可过期、可密码；书默认仅试听第一章
export default function ShareDialog({ kind, itemId, title, isBook, onClose }: {
  kind: 'playlist' | 'collection'; itemId: number; title: string; isBook?: boolean; onClose: () => void
}) {
  const [password, setPassword] = useState('')
  const [days, setDays] = useState(0)
  const [wholeBook, setWholeBook] = useState(false)
  const [url, setUrl] = useState('')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)

  const create = async () => {
    setBusy(true); setErr('')
    try {
      const res = await api.createShare({
        kind, itemId,
        password: password.trim() || undefined,
        ttlSeconds: days > 0 ? days * 86400 : 0,
        previewSecs: isBook && wholeBook ? -1 : 0, // 0 → 服务端默认首章试听（ABD/USR-05）
      })
      setUrl(`${location.origin}${res.url}`)
    } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }

  return (
    <div style={{ position: 'fixed', inset: 0, zIndex: 80, background: 'rgba(0,0,0,.55)', display: 'grid', placeItems: 'center' }} onClick={onClose}>
      <div style={{ background: 'var(--bg-1)', borderRadius: 'var(--r-xl)', padding: 'var(--sp-5)', width: 'min(440px, 92vw)' }} onClick={(e) => e.stopPropagation()} role="dialog" aria-label={`分享 ${title}`}>
        <h3 style={{ marginTop: 0 }}>分享「{title}」</h3>
        {url ? (
          <>
            <input className="inp" readOnly value={url} style={{ fontFamily: 'monospace', fontSize: 13 }}
              onFocus={(e) => e.target.select()} aria-label="分享链接" />
            <div style={{ display: 'flex', gap: 8, marginTop: 12 }}>
              <button className="btn primary" style={{ flex: 1 }} onClick={async () => {
                // 复制失败时提示用户手动选择（局域网 HTTP 下 Clipboard API 不可用）
                if (await copyText(url)) onClose()
                else showOSD('复制失败，请手动选择链接复制')
              }}>复制链接</button>
              <button className="btn ghost" onClick={onClose}>完成</button>
            </div>
            <p className="page-sub" style={{ marginTop: 10 }}>对方浏览器直接听，无需账号。服务端强制只听不下载。</p>
          </>
        ) : (
          <>
            <div style={{ display: 'grid', gap: 12 }}>
              <label style={{ display: 'grid', gap: 6, fontSize: 14, color: 'var(--text-2)' }}>密码（可选）
                <input className="inp" value={password} onChange={(e) => setPassword(e.target.value)} placeholder="留空=公开" /></label>
              <label style={{ display: 'grid', gap: 6, fontSize: 14, color: 'var(--text-2)' }}>有效期
                <Select value={String(days)} onChange={(v) => setDays(Number(v))} ariaLabel="有效期"
                  options={[{ value: '0', label: '不过期' }, { value: '1', label: '1 天' }, { value: '7', label: '7 天' }, { value: '30', label: '30 天' }]} /></label>
              {isBook && (
                <label style={{ display: 'flex', gap: 8, alignItems: 'center', fontSize: 14 }}>
                  <input type="checkbox" checked={wholeBook} onChange={(e) => setWholeBook(e.target.checked)} />
                  整本可听（默认仅试听第一章）
                </label>
              )}
            </div>
            {err && <div className="form-err" role="alert">{err}</div>}
            <div style={{ display: 'flex', gap: 8, marginTop: 14 }}>
              <button className="btn ghost" onClick={onClose}>取消</button>
              <button className="btn primary" style={{ flex: 1 }} disabled={busy} onClick={create}>{busy ? '创建中…' : '生成链接'}</button>
            </div>
          </>
        )}
      </div>
    </div>
  )
}

// 我的分享（设置页）
export function SharesPanel() {
  const [links, setLinks] = useState<ShareLink[] | null>(null)
  const refresh = () => void api.myShares().then(setLinks).catch(() => setLinks([]))
  useEffect(refresh, [])
  if (!links) return null
  return (
    <section className="shelf">
      <h3>我的分享（USR-05）</h3>
      {!links.length && <p className="page-sub">还没有分享链接。</p>}
      {links.map((l) => (
        <div key={l.token} className="lib-row" style={{ marginBottom: 6 }}>
          <span className="chip"><Icon name={l.kind === 'playlist' ? 'playlist' : 'book'} size={12} /> {l.kind === 'playlist' ? '歌单' : l.previewSecs > 0 ? '试听' : '完整'}</span>
          <code style={{ fontSize: 12, flex: 1, overflow: 'hidden', textOverflow: 'ellipsis' }}>{l.url}</code>
          {l.hasPassword && <span className="chip"><Icon name="settings" size={12} /></span>}
          {l.expiresAt > 0 && <span className="chip">{new Date(l.expiresAt * 1000).toLocaleDateString()}</span>}
          <span className="page-sub">{l.accesses} 次访问</span>
          <button className="pbtn" aria-label="撤销" title="撤销" onClick={() => { void api.revokeShare(l.token).then(refresh) }}><Icon name="close" size={13} /></button>
        </div>
      ))}
    </section>
  )
}

// ---------- 分享落地页（公开，无账号） ----------
export function ShareLanding({ token }: { token: string }) {
  const [meta, setMeta] = useState<Awaited<ReturnType<typeof api.shareMeta>> | null>(null)
  const [pw, setPw] = useState('')
  const [needPw, setNeedPw] = useState(false)
  const [err, setErr] = useState('')
  const [cur, setCur] = useState(-1)
  const [playing, setPlaying] = useState(false)
  const audioRef = useRef<HTMLAudioElement | null>(null)

  const load = (password?: string) => {
    api.shareMeta(token, password).then((m) => { setMeta(m); setNeedPw(false) }).catch((e) => {
      if ((e as Error).message?.includes('密码')) setNeedPw(true)
      else if ((e as Error).message?.includes('过期')) setErr('链接已过期')
      else setErr((e as Error).message || '链接无效')
    })
  }
  useEffect(() => load(), []) // eslint-disable-line react-hooks/exhaustive-deps

  if (err) return <LandingShell><div className="empty"><div className="big"><Icon name="link" size={40} /></div><p>{err}</p></div></LandingShell>
  if (needPw && !meta) {
    return (
      <LandingShell>
        <form className="auth-card" style={{ maxWidth: 360 }} onSubmit={(e) => { e.preventDefault(); load(pw) }}>
          <h1 style={{ fontSize: 22 }}>受保护的分享</h1>
          <label>密码 <input className="inp" type="password" autoFocus value={pw} onChange={(e) => setPw(e.target.value)} /></label>
          <button className="btn primary block" disabled={!pw}>收听</button>
        </form>
      </LandingShell>
    )
  }
  if (!meta) return <LandingShell><div className="boot-skeleton" aria-busy="true"><div className="sk sk-cover" /><div className="sk sk-line w60" /></div></LandingShell>

  const items = meta.items || []
  const playAt = (i: number) => {
    const a = audioRef.current ?? (audioRef.current = new Audio())
    a.src = api.shareStreamURL(token, items[i].id, pw || undefined)
    a.playbackRate = 1
    void a.play().catch(() => {})
    setCur(i); setPlaying(true)
    a.onended = () => { if (i + 1 < items.length) playAt(i + 1); else setPlaying(false) }
  }
  const previewNote = meta.note || (meta.previewSecs > 0 ? `试听 ${Math.round(meta.previewSecs)} 秒` : '')

  return (
    <LandingShell>
      <div style={{ maxWidth: 640, margin: '0 auto', padding: 'var(--sp-6) var(--sp-4)' }}>
        <div className="brand" style={{ justifyContent: 'center', marginBottom: 'var(--sp-5)' }}><span className="dot" /> Sonrai 分享</div>
        <h1 style={{ textAlign: 'center', fontSize: 30, margin: '0 0 6px' }}>{meta.title}</h1>
        <p style={{ textAlign: 'center', color: 'var(--text-2)', margin: '0 0 8px' }}>{meta.artist || meta.items?.[0]?.artist || ''}</p>
        {previewNote && <p className="chip" style={{ display: 'table', margin: '0 auto var(--sp-4)' }}><Icon name="headphones" size={14} /> {previewNote} · 只听不下载</p>}
        {meta.synopsis && <p style={{ color: 'var(--text-2)', lineHeight: 1.7, textAlign: 'center' }}>{meta.synopsis}</p>}
        <audio ref={audioRef} />
        <table className="tracks"><tbody>
          {items.map((m, i) => (
            <tr key={m.id} className={`row ${i === cur ? 'current' : ''}`} style={{ cursor: 'pointer' }} onClick={() => playAt(i)}>
              <td className="num"><Icon name={i === cur && playing ? 'note' : 'play'} size={13} filled={i === cur && playing} /></td>
              <td className="tt">{m.title}<div className="chapter-state">{m.artist}</div></td>
              <td className="dur">{fmtDuration(m.durationSec)}</td>
            </tr>
          ))}
        </tbody></table>
        <p className="page-sub" style={{ textAlign: 'center', marginTop: 32 }}>由 Sonrai 自托管服务器提供 · <a className="chip" href="/">我也要用</a></p>
      </div>
    </LandingShell>
  )
}

function LandingShell({ children }: { children: React.ReactNode }) {
  return <div style={{ minHeight: '100dvh', background: 'var(--bg-0)', color: 'var(--text-1)' }}>{children}</div>
}
