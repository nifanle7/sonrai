import { useEffect, useState } from 'react'
import Icon from '../components/Icon'
import Select from '../components/Select'
import { api, fmtDuration, type Library, type User } from '../api'
import { confirmAction } from '../components/feedback'

// 用户管理（USR-01/03/08、ABD-15）：成员 CRUD + 库授权 + 内容分级 + 重置听书进度
export default function Users() {
  const [users, setUsers] = useState<User[] | null>(null)
  const [libs, setLibs] = useState<Library[]>([])
  const [creating, setCreating] = useState(false)
  const [editing, setEditing] = useState<User | null>(null)
  const [err, setErr] = useState('')

  const load = () => {
    void api.users().then(setUsers).catch((e) => setErr((e as Error).message))
    void api.libraries().then((l) => setLibs(l || [])).catch(() => {})
  }
  useEffect(load, [])

  const remove = async (u: User) => {
    if (!await confirmAction({ title: '删除成员', message: `删除成员「${u.username}」？其收藏、歌单、听书进度将一并删除，不可恢复。`, confirmText: '删除', danger: true })) return
    setErr('')
    try { await api.deleteUser(u.id); load() } catch (e) { setErr((e as Error).message) }
  }

  return (
    <div>
      <div className="page-head">
        <h2>成员</h2>
        <button className="btn primary" onClick={() => setCreating(true)}>+ 新建成员</button>
      </div>
      <p className="page-sub" style={{ marginBottom: 16 }}>
        每位成员有独立的收藏、歌单与<strong>听书进度</strong>（互不干扰）。管理员可查看聚合统计，但默认看不到成员逐条收听明细（USR-08）。
      </p>
      {err && <div className="form-err" role="alert" style={{ marginBottom: 12 }}>{err}</div>}

      <table className="tracks">
        <thead><tr><th>成员</th><th>角色</th><th>可访问曲库</th><th>分级上限</th><th>最近登录</th><th /></tr></thead>
        <tbody>
          {(users || []).map((u) => (
            <tr key={u.id} className="row">
              <td>
                <span className="tt">{u.name || u.username}</span>
                <div className="chapter-state">@{u.username}</div>
              </td>
              <td>{u.isAdmin ? <span className="chip" style={{ background: 'var(--accent)', color: 'var(--on-accent, #fff)' }}>管理员</span> : <span className="chip">成员</span>}</td>
              <td className="chapter-state">
                {u.isAdmin ? '全部' : (u.libraryIds?.length ? libs.filter((l) => u.libraryIds!.includes(l.id)).map((l) => l.name).join('、') : '未授权')}
              </td>
              <td className="chapter-state">{u.contentRatingMax || '不限'}</td>
              <td className="chapter-state">{u.lastLoginAt ? new Date(u.lastLoginAt * 1000).toLocaleString() : '从未'}</td>
              <td style={{ whiteSpace: 'nowrap' }}>
                <button className="btn ghost" onClick={() => setEditing(u)}>编辑</button>{' '}
                <button className="btn ghost" onClick={() => remove(u)} style={{ color: 'var(--danger)' }}>删除</button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>

      {(creating || editing) && (
        <UserEditor user={editing} libs={libs}
          onClose={() => { setCreating(false); setEditing(null) }}
          onSaved={() => { setCreating(false); setEditing(null); load() }} />
      )}
    </div>
  )
}

function UserEditor({ user, libs, onClose, onSaved }: { user: User | null; libs: Library[]; onClose: () => void; onSaved: () => void }) {
  const isNew = !user
  const [username, setUsername] = useState(user?.username || '')
  const [name, setName] = useState(user?.name || '')
  const [password, setPassword] = useState('')
  const [isAdmin, setIsAdmin] = useState(user?.isAdmin ?? false)
  const [libIDs, setLibIDs] = useState<number[]>(user?.libraryIds || [])
  const [rating, setRating] = useState(user?.contentRatingMax || '')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)

  const save = async () => {
    setBusy(true); setErr('')
    try {
      if (isNew) {
        if (!username.trim() || password.length < 8) throw new Error('用户名必填，密码至少 8 位')
        await api.createUser({ username, password, name, isAdmin, libraryIds: libIDs })
      } else {
        const body: Record<string, unknown> = { name, is_admin: isAdmin ? 1 : 0, content_rating_max: rating, libraryIds: libIDs }
        if (password) body.password = password
        await api.patchUser(user!.id, body)
      }
      onSaved()
    } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }

  const toggleLib = (id: number) => setLibIDs((cur) => cur.includes(id) ? cur.filter((x) => x !== id) : [...cur, id])

  return (
    <div className="timer-backdrop" onClick={onClose}>
      <div className="timer-card" style={{ minWidth: 420, maxWidth: '92vw' }} onClick={(e) => e.stopPropagation()} role="dialog" aria-label={isNew ? '新建成员' : '编辑成员'}>
        <h3 style={{ marginTop: 0 }}>{isNew ? '新建成员' : `编辑「${user!.username}」`}</h3>
        <div style={{ display: 'grid', gap: 10 }}>
          {isNew && <label>用户名 <input className="inp" value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="off" /></label>}
          <label>显示名 <input className="inp" value={name} onChange={(e) => setName(e.target.value)} placeholder="可选" /></label>
          <label>{isNew ? '密码（≥8 位）' : '重置密码（留空不改）'}
            <input className="inp" type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" /></label>
          <label style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
            <input type="checkbox" checked={isAdmin} onChange={(e) => setIsAdmin(e.target.checked)} /> 管理员（全部曲库 + 系统设置）
          </label>
          <div>
            <div style={{ fontSize: 13, color: 'var(--text-2)', marginBottom: 6 }}>可访问曲库（USR-01 / ABD-15）</div>
            <div className="chips">
              {libs.map((l) => (
                <button key={l.id} className={`chip ${libIDs.includes(l.id) ? 'is-active' : ''}`}
                  style={libIDs.includes(l.id) ? { background: 'var(--accent)', color: 'var(--on-accent, #fff)' } : {}}
                  onClick={() => toggleLib(l.id)} aria-pressed={libIDs.includes(l.id)}>
                  {l.name} <small style={{ opacity: .7 }}>({l.contentType === 'audiobook' ? '书' : '音乐'})</small>
                </button>
              ))}
              {!libs.length && <span className="page-sub">还没有曲库</span>}
            </div>
          </div>
          <label>内容分级上限（ABD-15）
            <Select value={rating} onChange={setRating} ariaLabel="内容分级上限"
              options={[{ value: '', label: '不限' }, { value: 'everyone', label: '全年龄' }, { value: 'teen', label: '青少年' }, { value: 'adult', label: '成人' }]} />
          </label>
        </div>
        {err && <div className="form-err" role="alert" style={{ marginTop: 10 }}>{err}</div>}
        <div style={{ display: 'flex', gap: 8, marginTop: 16 }}>
          <button className="btn ghost" onClick={onClose}>取消</button>
          <button className="btn primary" style={{ flex: 1 }} disabled={busy} onClick={save}>{busy ? '保存中…' : '保存'}</button>
        </div>
      </div>
    </div>
  )
}

// ---------- 统计页（BRS-13 / ABD-17） ----------
export function Stats() {
  const [st, setSt] = useState<Awaited<ReturnType<typeof api.stats>> | null>(null)
  const [history, setHistory] = useState<Awaited<ReturnType<typeof api.history>> | null>(null)
  const [tab, setTab] = useState<'all' | 'music' | 'book'>('all')

  useEffect(() => {
    void api.stats(30).then(setSt).catch(() => {})
    void api.history(30).then(setHistory).catch(() => {})
  }, [])

  if (!st) return <div className="boot-skeleton"><div className="sk sk-line w60" /><div className="sk sk-line w40" /></div>
  const maxDaily = Math.max(1, ...(st.daily || []).map((d) => d.seconds))

  return (
    <div>
      <div className="page-head"><h2>我的统计</h2><span className="page-sub">仅你可见（USR-08）</span></div>
      <div className="home-tabs" role="tablist" aria-label="统计分区">
        {([['all', '全部', 'grid'], ['music', '音乐', 'music'], ['book', '有声书', 'book']] as const).map(([k, label, icon]) => (
          <button key={k} role="tab" aria-selected={tab === k} className={`home-tab ${tab === k ? 'is-active' : ''}`}
            onClick={() => setTab(k)}><Icon name={icon} size={15} /> {label}</button>
        ))}
      </div>

      {/* 通用/音乐/有声书分区 primero: 顶部卡片按 tab */}
      {(tab === 'all' || tab === 'music') && (
        <div className="stat-grid">
          <StatCard label="音乐播放" value={`${st.musicPlays} 次`} sub="累计播放" />
          <StatCard label="听歌时长" value={fmtDuration(st.musicSeconds, true)} sub="累计" />
          <StatCard label="常听歌手" value={`${st.topArtists?.length || 0} 位`} sub="Top 榜" />
          <StatCard label="常听专辑" value={`${st.topAlbums?.length || 0} 张`} sub="Top 榜" />
        </div>
      )}
      {tab === 'book' && (
        <div className="stat-grid">
          <StatCard label="今年听完" value={`${st.thisYear.booksFinished} 本`} sub={`${st.thisYear.year} 年度`} />
          <StatCard label="累计听书" value={fmtDuration(st.listenedSeconds, true)} sub="全部时间" />
          <StatCard label="完读率" value={`${Math.round(st.completionRate)}%`} sub={`${st.booksFinished}/${st.booksStarted + st.booksFinished} 本`} />
          <StatCard label="剩余待听" value={fmtDuration(st.remainingSeconds, true)} sub="未听完的书" />
        </div>
      )}

      {/* 音乐年度回顾（Wrapped Lite） */}
      {tab !== 'book' && st.musicYear && (st.musicYear.plays > 0 || st.musicYear.tracks > 0) && (
        <section className="shelf music-year">
          <h3><Icon name="music" size={18} /> {st.musicYear.year} 音乐回顾</h3>
          <div className="stat-grid">
            <StatCard label="播放次数" value={`${st.musicYear.plays}`} sub="全年" />
            <StatCard label="听过歌手" value={`${st.musicYear.artists}`} sub="不同艺人" />
            <StatCard label="收藏专辑" value={`${st.musicYear.albums}`} sub="不同专辑" />
            <StatCard label="累计时长" value={`${st.musicYear.totalHours}h`} sub="全年听歌" />
          </div>
        </section>
      )}

      {/* 音乐 Top 榜 */}
      {tab !== 'book' && (st.topArtists?.length || st.topAlbums?.length || st.topTracks?.length) ? (
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(280px, 1fr))', gap: 24 }}>
          {!!st.topArtists?.length && (
            <section className="shelf"><h3>常听歌手（音乐）</h3>
              {st.topArtists.map((a) => <FacetRow key={a.name} name={a.name} secs={a.seconds} count={a.count} unit="次" />)}
            </section>
          )}
          {!!st.topAlbums?.length && (
            <section className="shelf"><h3>常听专辑</h3>
              {st.topAlbums.map((a) => <FacetRow key={a.name} name={a.name} secs={a.seconds} count={a.count} unit="次" />)}
            </section>
          )}
          {!!st.topTracks?.length && (
            <section className="shelf"><h3>常听歌曲</h3>
              {st.topTracks.map((a) => <FacetRow key={a.name} name={a.name} secs={a.seconds} count={a.count} unit="次" />)}
            </section>
          )}
        </div>
      ) : null}

      {/* 音乐每日趋势 */}
      {tab !== 'book' && st.musicDaily && st.musicDaily.length > 0 && (
        <section className="shelf">
          <h3>最近音乐收听趋势</h3>
          <p className="page-sub">按天统计听歌时长，点击柱子或 Tab 聚焦查看数值</p>
          <ChartBars data={st.musicDaily} unit="music" />
        </section>
      )}

      {tab !== 'music' && st.daily && st.daily.length > 0 && (
        <section className="shelf">
          <h3>最近 30 天听书</h3>
          <p className="page-sub">按天统计听书时长，点击柱子或 Tab 聚焦查看数值</p>
          <ChartBars data={st.daily} unit="book" />
        </section>
      )}

      {tab !== 'music' && <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(280px, 1fr))', gap: 24 }}>
        {st.topAuthors && st.topAuthors.length > 0 && (
          <section className="shelf"><h3>常听作者</h3>
            {st.topAuthors.map((a) => <FacetRow key={a.name} name={a.name} secs={a.seconds} count={a.count} />)}
          </section>
        )}
        {st.topSeries && st.topSeries.length > 0 && (
          <section className="shelf"><h3>常听系列</h3>
            {st.topSeries.map((a) => <FacetRow key={a.name} name={a.name} secs={a.seconds} count={a.count} />)}
          </section>
        )}
      </div>}

      {history && history.length > 0 && (() => {
        // 按当前分区过滤最近播放：音乐 tab 只显示音乐，有声书 tab 只显示书
        const filtered = history.filter((h) =>
          tab === 'all' ? true : tab === 'music' ? h.contentType === 'music' : h.contentType === 'audiobook')
        if (!filtered.length) return null
        return (
        <section className="shelf">
          <h3>最近播放{tab === 'music' ? '（音乐）' : tab === 'book' ? '（有声书）' : ''}</h3>
          <table className="tracks"><tbody>
            {filtered.map((h, i) => (
              <tr key={`${h.mediaItemId}-${i}`} className="row" style={{ cursor: 'pointer' }}
                onClick={() => { location.hash = `#/collection/${h.collectionId}` }}>
                <td className="tt">{h.title}</td>
                <td className="chapter-state">{h.artist}</td>
                <td className="dur">{new Date(h.playedAt * 1000).toLocaleDateString()}</td>
              </tr>
            ))}
          </tbody></table>
        </section>
        )
      })()}
    </div>
  )
}

function StatCard({ label, value, sub }: { label: string; value: string; sub: string }) {
  return (
    <div className="stat-card">
      <div className="stat-label">{label}</div>
      <div className="stat-value">{value}</div>
      <div className="stat-sub">{sub}</div>
    </div>
  )
}

// 带坐标与数值的柱状图（可解读）：底部显示首/中/末日期，顶部标注峰值。
function ChartBars({ data, unit }: { data: { day: string; seconds: number }[]; unit: 'music' | 'book' }) {
  const [active, setActive] = useState<number | null>(null)
  if (!data.length) return null
  const max = Math.max(1, ...data.map((d) => d.seconds))
  const peak = data.reduce((a, b) => (b.seconds > a.seconds ? b : a), data[0])
  const label = (d: { day: string }) => d.day.slice(5) // MM-DD
  const shown = active !== null ? data[active] : null
  return (
    <div className="chart-wrap">
      <div className="chart-peak">
        {shown
          ? <>选中 {shown.day} · <b>{fmtDuration(shown.seconds, true)}</b></>
          : <>峰值 {peak.day.slice(5)} · {fmtDuration(peak.seconds, true)}</>}
      </div>
      <div className={`bar-chart ${unit}`} role="group" aria-label={`按天${unit === 'music' ? '听歌' : '听书'}时长，共 ${data.length} 天`}>
        {data.map((d, i) => (
          <button key={d.day} type="button" className={`bar ${unit === 'music' ? 'music-bar' : ''} ${i === active ? 'is-active' : ''}`}
            style={{ height: `${Math.max(3, (d.seconds / max) * 100)}%` }}
            aria-label={`${d.day}，${fmtDuration(d.seconds, true)}`}
            title={`${d.day} · ${fmtDuration(d.seconds, true)}`}
            onClick={() => setActive((cur) => cur === i ? null : i)}
            onFocus={() => setActive(i)} onBlur={() => setActive((cur) => cur === i ? null : cur)} />
        ))}
      </div>
      <div className="chart-axis">
        <span>{label(data[0])}</span>
        <span>{data.length > 2 ? label(data[Math.floor(data.length / 2)]) : ''}</span>
        <span>{label(data[data.length - 1])}</span>
      </div>
      <div className="chart-unit">单位：时长 · 共 {data.length} 天 · 点击或 Tab 聚焦柱子查看数值</div>
    </div>
  )
}

function FacetRow({ name, secs, count, unit = '本' }: { name: string; secs: number; count: number; unit?: string }) {
  return (
    <div className="facet-row">
      <span className="facet-name">{name}</span>
      <span className="facet-meta">{count} {unit} · {secs > 0 ? fmtDuration(secs, true) : '—'}</span>
    </div>
  )
}
