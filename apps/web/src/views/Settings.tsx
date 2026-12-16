import { useEffect, useState } from 'react'
import { api, type Library, type User } from '../api'
import { copyWithToast } from '../clipboard'
import { SharesPanel } from '../components/ShareDialog'
import EnrichPanel from '../components/EnrichPanel'
import { syncUserPrefs, syncSilencePrefs, applyReplayGain, syncCrossfade } from '../player'
import Icon from '../components/Icon'
import Select from '../components/Select'
import { lyricsPrefs } from '../lyricsPrefs'
import { navPrefs, NAV_ITEMS, NAV_GROUP_LABELS, type NavGroup } from '../navPrefs'
import { showOSD } from '../layouts/Shell'
import { applyTheme } from '../theme'
import { confirmAction, toast } from '../components/feedback'

// VIS-02：6 套内置主题（每套都渲染真实微缩界面预览）
const THEMES = [
  { id: 'midnight', name: 'Sonrai 午夜', cls: 't-midnight', desc: '默认 · 暗色' },
  { id: 'paper', name: '纸白', cls: 't-paper', desc: '浅色 · 温润' },
  { id: 'sunset', name: '暖阳', cls: 't-sunset', desc: '暗色 · 暖调' },
  { id: 'neon', name: '霓虹', cls: 't-neon', desc: '暗色 · 高饱和' },
  { id: 'arctic', name: '极地', cls: 't-arctic', desc: '浅色 · 冷调' },
  { id: 'contrast', name: '高对比', cls: 't-contrast', desc: '无障碍优先' },
  { id: 'spotify', name: 'Spotify', cls: 't-spotify', desc: '绿 · 沉浸暗色' },
  { id: 'netease', name: '网易云', cls: 't-netease', desc: '红 · 经典暗色' },
  { id: 'applemusic', name: 'Apple Music', cls: 't-applemusic', desc: '粉白 · 明亮' },
  { id: 'qqmusic', name: 'QQ 音乐', cls: 't-qqmusic', desc: '青蓝 · 清爽' },
]

// 设置（VIS-02 主题选择器 + USR-03 偏好 + 管理员曲库管理）
export default function Settings({ user, onUser }: { user: User; onUser: (u: User) => void }) {
  const [libs, setLibs] = useState<Library[]>([])
  const [status, setStatus] = useState<string[]>([])
  const [np, setNp] = useState<{ username: string; device: string }[]>([])
  const [editingLib, setEditingLib] = useState<Library | null>(null)
  const [tab, setTab] = useState<'common' | 'music' | 'book'>('common')
  const [version, setVersion] = useState('')

  useEffect(() => {
    if (user.isAdmin) void api.libraries().then((l) => setLibs(l || [])).catch(() => {})
    void fetch('/health').then((r) => r.json()).then((h) => {
      setStatus([`服务 ${h.status} · DB ${h.db ? 'ok' : '×'} · FFmpeg ${h.ffmpeg ? 'ok' : '×'} · 空闲 ${Math.round(h.uptimeSeconds / 60)} 分钟`])
      if (h.version) setVersion(h.version)
    }).catch(() => {})
    void fetch('/api/v1/me/nowplaying', { credentials: 'same-origin' }).then((r) => r.json()).then((v) => setNp(Array.isArray(v) ? v : [])).catch(() => {})
  }, [user])

  return (
    <div>
      <div className="page-head"><h2>设置</h2></div>
      <div className="home-tabs" role="tablist" aria-label="设置分区">
        {([['common', '通用', 'grid'], ['music', '音乐', 'music'], ['book', '有声书', 'book']] as const).map(([k, label, icon]) => (
          <button key={k} role="tab" aria-selected={tab === k} className={`home-tab ${tab === k ? 'is-active' : ''}`}
            onClick={() => setTab(k)}><Icon name={icon} size={15} /> {label}</button>
        ))}
      </div>

      {/* 通用：主题 */}
      {tab === 'common' && <section className="shelf">
        <h3>主题（切换即时生效）</h3>
        <div className="theme-grid">
          {THEMES.map((t) => (
            <button key={t.id} className={`theme-card ${user.theme === t.id ? 'is-active' : ''}`} onClick={async () => {
              // 立即应用（不等网络），同步 theme-color / color-scheme，再持久化
              applyTheme(t.id)
              try {
                const updated = await api.patchMe({ theme: t.id })
                onUser({ ...updated, theme: t.id })
              } catch {
                onUser({ ...user, theme: t.id }) // 离线：本地生效
              }
            }}>
              <div className={`mini ${t.cls}`}>
                <div className="mc" />
                <div className="ml"><i /><i /><i style={{ width: '50%' }} /></div>
              </div>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'baseline' }}>
                <span>{t.name}</span>
                <small style={{ color: 'var(--text-3)', fontSize: 11 }}>{t.desc}</small>
              </div>
            </button>
          ))}
        </div>
      </section>}

      {/* 侧栏菜单显隐配置：按音乐/有声书/通用分组，逐项开关 */}
      {tab === 'common' && <section className="shelf nav-config">
        <h3>侧栏菜单 <span className="page-sub" style={{ fontWeight: 400 }}>按需显示/隐藏，设置即时生效</span></h3>
        {(['common', 'music', 'book'] as NavGroup[]).map((g) => (
          <div key={g} className="nav-config-group">
            <div className="nav-config-title">{NAV_GROUP_LABELS[g]}</div>
            <div className="nav-config-list">
              {NAV_ITEMS.filter((n) => n.group === g).map((n) => {
                const id = n.id
                const visible = !navPrefs.isHidden(id)
                // "设置"不允许隐藏，避免用户把自己锁在外面
                const locked = id === 'settings'
                return (
                  <button key={id} className={`nav-config-chip ${visible ? 'is-active' : ''}`}
                    disabled={locked} aria-pressed={visible}
                    onClick={() => navPrefs.toggle(id)}>
                    <Icon name={visible ? 'check' : 'plus'} size={13} /> {n.label}
                  </button>
                )
              })}
            </div>
          </div>
        ))}
      </section>}

      {/* ===== 音乐专属设置 ===== */}
      {tab === 'music' && <section className="shelf">
        <h3>音乐播放偏好 <ModuleTypeBadge kind="music" /></h3>
        <div style={{ display: 'grid', gap: 12, maxWidth: 420 }}>
          <label>最高码率（kbps，0=不限）
            <input className="inp" type="number" step="32" defaultValue={user.maxBitrate}
              onBlur={async (e) => onUser(await api.patchMe({ max_bitrate: Number(e.target.value) }))} />
          </label>
          <label>切歌交叉淡入淡出（秒，仅音乐；0=关闭）
            <Select defaultValue={String(Number(localStorage.getItem('sonrai:crossfade') || 0))} ariaLabel="切歌交叉淡入淡出"
              onChange={(v) => { const sec = Number(v); localStorage.setItem('sonrai:crossfade', String(sec)); syncCrossfade(sec) }}
              options={[0, 1, 2, 3, 5, 8, 12].map((v) => ({ value: String(v), label: v === 0 ? '关闭' : `${v} 秒` }))} />
          </label>
          <div className="setting-switch-row">
            <label htmlFor="autoOpenLyrics">切到有歌词的曲目时自动展开歌词页</label>
            <input id="autoOpenLyrics" type="checkbox" defaultChecked={lyricsPrefs.autoOpen()}
              onChange={(e) => lyricsPrefs.setAutoOpen(e.target.checked)} />
          </div>
          <div className="setting-switch-row">
            <label htmlFor="autoCloseLyrics">切到无歌词的曲目时自动收起歌词</label>
            <input id="autoCloseLyrics" type="checkbox" defaultChecked={lyricsPrefs.autoClose()}
              onChange={(e) => lyricsPrefs.setAutoClose(e.target.checked)} />
          </div>
          <label>响度归一化（ReplayGain，PLA-07）
            <Select value={user.replayGainMode || 'off'} ariaLabel="响度归一化"
              onChange={async (mode) => { const u = await api.patchMe({ replaygain_mode: mode }); applyReplayGain(mode as 'off' | 'track' | 'album', u.replayGainPreGain || 0); onUser(u) }}
              options={[{ value: 'off', label: '关闭（bit-perfect 直通）' }, { value: 'track', label: '曲目增益' }, { value: 'album', label: '专辑增益' }]} />
          </label>
          <label>前置增益（dB，可负）
            <input className="inp" type="number" step="0.5" min="-12" max="12" defaultValue={user.replayGainPreGain || 0}
              onBlur={async (e) => { const db = Number(e.target.value); const u = await api.patchMe({ replaygain_pregain: db }); applyReplayGain((u.replayGainMode as 'off' | 'track' | 'album') || 'off', db); onUser(u) }} />
          </label>
        </div>
      </section>}

      {/* ===== 有声书专属设置 ===== */}
      {tab === 'book' && <section className="shelf">
        <h3>有声书播放偏好 <ModuleTypeBadge kind="book" /></h3>
        <div style={{ display: 'grid', gap: 12, maxWidth: 420 }}>
          <label>听书默认倍速
            <input className="inp" type="number" step="0.05" min="0.5" max="3.5" defaultValue={user.bookDefaultRate || 1}
              onChange={async (e) => { const u = await api.patchMe({ book_default_rate: Number(e.target.value) }); syncUserPrefs({ bookDefaultRate: u.bookDefaultRate }); onUser(u) }} />
          </label>
          <label>书快进/快退步长（秒）
            <Select value={String(user.bookSkipFwd)} ariaLabel="书快进/快退步长"
              onChange={async (v) => { const n = Number(v); onUser(await api.patchMe({ book_skip_fwd: n, book_skip_back: n })) }}
              options={[15, 30, 45, 60].map((sec) => ({ value: String(sec), label: `±${sec}s` }))} />
          </label>
          <label>跳过空白（听书，秒；0=关闭）
            <Select value={String(user.silenceSkipSec ?? 0)} ariaLabel="跳过空白"
              onChange={async (v) => { const sec = Number(v); const u = await api.patchMe({ silence_skip_sec: sec }); syncSilencePrefs({ silenceSkipSec: u.silenceSkipSec, silenceSkipDb: u.silenceSkipDb }); onUser(u) }}
              options={[0, 1, 2, 3, 5, 8].map((v) => ({ value: String(v), label: v === 0 ? '关闭' : `≥${v} 秒` }))} />
          </label>
          <label>空白判定阈值（dBFS，越小越严格）
            <Select value={String(user.silenceSkipDb ?? -50)} ariaLabel="空白判定阈值"
              onChange={async (v) => { const db = Number(v); const u = await api.patchMe({ silence_skip_db: db }); syncSilencePrefs({ silenceSkipSec: u.silenceSkipSec, silenceSkipDb: u.silenceSkipDb }); onUser(u) }}
              options={[-40, -50, -60].map((v) => ({ value: String(v), label: `${v} dB` }))} />
          </label>
        </div>
      </section>}

      {user.isAdmin && tab === 'common' && <section className="shelf">
          <h3>曲库（管理员）</h3>
          <table className="tracks">
            <tbody>{libs.map((l) => (
              <tr key={l.id} className="row">
                <td className="tt">{l.name}</td>
                <td><code style={{ fontSize: 12 }}>{l.path}</code></td>
                <td><span className="chip">{l.contentType}</span></td>
                <td className="dur">{l.lastScanAt ? new Date(l.lastScanAt * 1000).toLocaleString() : '未扫描'}</td>
                <td className="dur" style={{ whiteSpace: 'nowrap' }}>
                  <button className="btn ghost" onClick={() => void api.scanLibrary(l.id, 'full')}>重新扫描</button>{' '}
                  <button className="btn ghost" onClick={() => setEditingLib(l)} aria-label="编辑曲库">编辑</button>{' '}
                  <button className="btn ghost" style={{ color: 'var(--danger)' }} onClick={() => {
                    void confirmAction({ title: '删除曲库', message: `删除曲库「${l.name}」？\n该库内的所有专辑/书、章节映射和听书进度都会被删除，不可恢复。`, confirmText: '删除', danger: true })
                      .then((ok) => { if (!ok) return
                        void api.deleteLibrary(l.id).then(() => void api.libraries().then(setLibs)).catch((e) => toast((e as Error).message, 'error'))
                      })
                  }} aria-label="删除曲库">删除</button>
                </td>
              </tr>
            ))}</tbody>
          </table>
          <LibraryEditor library={editingLib} onDone={() => { setEditingLib(null); void api.libraries().then(setLibs) }} onCancel={() => setEditingLib(null)} />
          <p className="page-sub">提示：Docker 部署时把 <code>/music</code>、<code>/audiobooks</code> 以只读方式挂载进容器，再把上面路径填成容器内路径。</p>
        </section>}

      {tab === 'common' && <section className="shelf">
        <h3>活跃会话（正在播放）</h3>
        {np.length ? <ul style={{ color: 'var(--text-2)', fontSize: 14 }}>{np.map((x, i) => <li key={i}>{x.username} · {x.device}</li>)}</ul>
          : <p className="page-sub">无</p>}
        {status.map((s) => <p key={s} className="page-sub">{s}</p>)}
      </section>}

      {tab === 'common' && user.isAdmin && <EnrichPanel />}

      {tab === 'common' && <SharesPanel />}

      {tab === 'common' && <section className="shelf">
        <h3>快捷键</h3>
        <p className="page-sub" style={{ lineHeight: 2 }}>
          <kbd>空格</kbd> 播放/暂停 · <kbd>←/→</kbd> ±5s（书 ±30s 由 Shift） · <kbd>[ / ]</kbd> 上一章/下一章 · <kbd>&lt; / &gt;</kbd> 倍速 ·
          <kbd>F</kbd> 全屏播放页/影院态 · <kbd>T</kbd> 睡眠定时 · <kbd>B</kbd> 打书签 · <kbd>/</kbd> 搜索 · <kbd>L</kbd> 喜欢 · <kbd>?</kbd> 更多
        </p>
      </section>}

      {tab === 'common' && <section className="shelf">
        <h3>修改密码</h3>
        <PasswordPanel />
      </section>}

      {tab === 'common' && <section className="shelf">
        <h3>API 密钥（USR-02）</h3>
        <ApiKeysPanel />
      </section>}

      {tab === 'common' && (
        <section className="shelf about-shelf">
          <h3>关于 Sonrai</h3>
          <div className="about-card">
            <div className="about-head">
              <img className="about-logo" src="/icon.svg" alt="Sonrai" width={48} height={48} />
              <div>
                <div className="about-name">Sonrai</div>
                <div className="about-desc">自托管音乐 + 有声书服务器与流媒体服务</div>
              </div>
            </div>
            <dl className="about-list">
              <div><dt>版本</dt><dd>{version ? `v${version}` : '—'}</dd></div>
              <div><dt>作者</dt><dd>夜航船夫</dd></div>
              <div><dt>联系方式</dt><dd><a href="mailto:sonrai@uncoverman.com">sonrai@uncoverman.com</a></dd></div>
              <div><dt>GitHub</dt><dd><a href="https://github.com/nifanle7/sonrai" target="_blank" rel="noopener noreferrer">github.com/nifanle7/sonrai</a></dd></div>
              <div><dt>许可</dt><dd>AGPL-3.0</dd></div>
            </dl>
            <p className="page-sub about-note">零云依赖、单容器、单数据卷，默认只读你的媒体文件。</p>
          </div>
        </section>
      )}
    </div>
  )
}

function ModuleTypeBadge({ kind }: { kind: 'music' | 'book' }) {
  return <span className={`module-type-chip ${kind}`} style={{ marginLeft: 8, fontSize: 12 }}>{kind === 'music' ? '音乐' : '有声书'}</span>
}

function LibraryEditor({ library, onDone, onCancel }: { library: Library | null; onDone: () => void; onCancel: () => void }) {
  const editing = !!library
  const [path, setPath] = useState(library?.path || '')
  const [name, setName] = useState(library?.name || '')
  const [ct, setCt] = useState<string>(library?.contentType || 'music')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  // library 切换时同步表单（同一组件在编辑/新增间复用）
  useEffect(() => { setPath(library?.path || ''); setName(library?.name || ''); setCt(library?.contentType || 'music'); setErr('') }, [library])

  const save = () => {
    if (!path.trim()) { setErr('路径不能为空'); return }
    setBusy(true); setErr('')
    void (editing ? api.patchLibrary(library!.id, { name, path, contentType: ct }) : api.addLibrary({ name, path, contentType: ct }))
      .then(onDone)
      .catch((e) => setErr((e as Error).message))
      .finally(() => setBusy(false))
  }

  return (
    <div style={{ display: 'flex', gap: 8, marginTop: 12, flexWrap: 'wrap', alignItems: 'center' }}>
      <input className="inp" placeholder="容器内路径，如 /music" value={path} onChange={(e) => setPath(e.target.value)} style={{ flex: 2, minWidth: 180 }} />
      <input className="inp" placeholder="名称（可选）" value={name} onChange={(e) => setName(e.target.value)} style={{ flex: 1, minWidth: 120 }} />
      <Select value={ct} onChange={setCt} ariaLabel="内容类型"
        options={[{ value: 'music', label: '音乐' }, { value: 'audiobook', label: '有声书' }]} style={{ width: 120, flex: 'none' }} />
      <button className="btn primary" disabled={busy} onClick={save}>{busy ? '保存中…' : editing ? '保存修改' : '添加'}</button>
      {editing && <button className="btn ghost" onClick={onCancel}>取消编辑</button>}
      {err && <span style={{ color: 'var(--danger)', alignSelf: 'center' }}>{err}</span>}
    </div>
  )
}

// API Key 管理（USR-02）：个人访问令牌的创建/列表/撤销，供 Subsonic 客户端与脚本使用。
function ApiKeysPanel() {
  const [keys, setKeys] = useState<{ id: number; name: string; prefix: string; createdAt: number; lastUsedAt: number | null }[] | null>(null)
  const [name, setName] = useState('')
  const [fresh, setFresh] = useState('')
  const [busy, setBusy] = useState(false)
  const load = () => { void api.apiKeys().then(setKeys).catch(() => setKeys([])) }
  useEffect(load, [])
  const create = async () => {
    if (!name.trim()) return
    setBusy(true)
    try {
      const r = await api.createApiKey(name.trim())
      setFresh(r.key); setName(''); load()
    } finally { setBusy(false) }
  }
  return (
    <div style={{ display: 'grid', gap: 10, maxWidth: 520 }}>
      <p className="page-sub" style={{ margin: 0 }}>API Key 用于 Subsonic 客户端或脚本访问；请妥善保存，创建后只显示一次。</p>
      <div style={{ display: 'flex', gap: 8 }}>
        <input className="inp" placeholder="密钥名称，如「手机 Subsonic」" value={name} onChange={(e) => setName(e.target.value)} />
        <button className="btn primary apikey-create" disabled={busy || !name.trim()} onClick={() => void create()}>{busy ? '创建中…' : '创建'}</button>
      </div>
      {fresh && <div className="apikey-fresh">新建密钥：<code>{fresh}</code>
        <button className="btn ghost" onClick={() => { void copyWithToast(fresh) }}>复制</button>
        <button className="btn ghost" onClick={() => setFresh('')}>我已保存</button>
      </div>}
      <div className="stage-list">
        {keys?.length === 0 && <p className="page-sub">还没有 API Key。</p>}
        {keys?.map((k) => (
          <div key={k.id} className="apikey-row">
            <span className="stage-main">{k.name} <small className="page-sub">{k.prefix} · 创建于 {new Date(k.createdAt * 1000).toLocaleDateString()}{k.lastUsedAt ? ` · 最近使用 ${new Date(k.lastUsedAt * 1000).toLocaleDateString()}` : ''}</small></span>
            <button className="btn ghost apikey-revoke" aria-label="撤销密钥" title="撤销该密钥"
              onClick={() => { void confirmAction({ title: '撤销密钥', message: `撤销密钥「${k.name}」？使用它的客户端将立即失效。`, confirmText: '撤销', danger: true })
                .then((ok) => { if (ok) void api.revokeApiKey(k.id).then(load) }) }}>
              <Icon name="trash" size={14} /> 撤销
            </button>
          </div>
        ))}
      </div>
    </div>
  )
}

// 修改密码（USR-04）：自助改密并刷新 Subsonic token+salt 凭据副本，
// 使音流等第三方客户端可用新密码直接登录；也提供"修复第三方客户端登录"按钮
// （密钥变更导致存量凭据失效时，无需管理员介入）。
function PasswordPanel() {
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
      setMsg('密码已修改，音流等第三方客户端请使用新密码重新登录')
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
      setMsg('已修复第三方客户端登录凭据，音流现在可以用账号密码登录了')
    } catch (e) {
      setErr(e instanceof Error ? e.message : '修复失败')
    } finally { setBusy(false) }
  }

  return (
    <div style={{ display: 'grid', gap: 10, maxWidth: 520 }}>
      <p className="page-sub" style={{ margin: 0 }}>
        修改密码后，音流等第三方客户端需用新密码重新登录（服务端会同步刷新其登录凭据）。
      </p>
      <input className="inp" type="password" placeholder="当前密码" value={oldPwd} onChange={(e) => setOldPwd(e.target.value)} />
      <input className="inp" type="password" placeholder="新密码（至少 8 位）" value={newPwd} onChange={(e) => setNewPwd(e.target.value)} />
      <input className="inp" type="password" placeholder="确认新密码" value={confirmPwd} onChange={(e) => setConfirmPwd(e.target.value)} />
      <div style={{ display: 'flex', gap: 8 }}>
        <button className="btn primary" disabled={busy || !oldPwd || !newPwd} onClick={() => void submit()}>{busy ? '提交中…' : '修改密码'}</button>
      </div>
      {msg && <p className="page-sub" style={{ color: 'var(--ok, #3fb950)' }}>{msg}</p>}
      {err && <p className="page-sub" style={{ color: 'var(--danger, #f85149)' }}>{err}</p>}

      <details style={{ marginTop: 8 }}>
        <summary className="page-sub" style={{ cursor: 'pointer' }}>第三方客户端无法登录？</summary>
        <p className="page-sub" style={{ margin: '8px 0' }}>
          若服务端曾更换部署目录或密钥，旧的登录凭据会失效。输入当前密码即可一键修复。
        </p>
        <div style={{ display: 'flex', gap: 8 }}>
          <input className="inp" type="password" placeholder="当前密码" value={fixPwd} onChange={(e) => setFixPwd(e.target.value)} />
          <button className="btn" disabled={busy || !fixPwd} onClick={() => void refreshCreds()}>修复登录</button>
        </div>
      </details>
    </div>
  )
}
