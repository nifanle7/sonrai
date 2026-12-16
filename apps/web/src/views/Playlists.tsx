import { useEffect, useRef, useState } from 'react'
import { api, fmtDuration, type Lyrics, type MediaItem, type Playlist, type SmartRule, type SmartFields } from '../api'
import { usePlayer } from '../player'
import ShareDialog from '../components/ShareDialog'
import Icon from '../components/Icon'
import Select from '../components/Select'
import Artwork from '../components/Artwork'
import { showOSD } from '../layouts/Shell'
import { confirmAction } from '../components/feedback'

// 歌单页（PLS-01/02 / BRS-07）：列表 + 打开 + 智能歌单规则构建器
export default function Playlists() {
  const [pls, setPls] = useState<Playlist[]>([])
  const [openId, setOpenId] = useState<number | null>(null)
  const [creating, setCreating] = useState(false)
  const load = () => void api.playlists().then((p) => setPls(p || [])).catch(() => {})
  useEffect(load, [])
  return (
    <div>
      <div className="page-head"><h2>歌单</h2>
        <button className="btn primary" onClick={() => setCreating(true)}>+ 新建</button>
      </div>
      {!pls.length && <div className="empty"><div className="big"><Icon name="music" size={40} /></div><p>还没有歌单。选专辑曲目 → 右键/菜单 → 加入歌单。</p></div>}
      <div className="grid">
        {pls.map((p) => <PlaylistCard key={p.id} p={p} onOpen={() => setOpenId(p.id)} />)}
      </div>
      {creating && <PlaylistEditor onDone={() => { setCreating(false); load() }} />}
      {openId !== null && <PlaylistDetail id={openId} onClose={() => { setOpenId(null); load() }} />}
    </div>
  )
}

function PlaylistCard({ p, onOpen }: { p: Playlist; onOpen: () => void }) {
  return (
    <div className="card" onClick={onOpen} role="button" tabIndex={0} onKeyDown={(e) => e.key === 'Enter' && onOpen()}>
      {p.coverArtworkId ? (
        <Artwork id={p.coverArtworkId} size="medium" className="cover" />
      ) : (
        <div className="cover" style={{ display: 'grid', placeItems: 'center', fontSize: 42, background: p.isSmart ? 'linear-gradient(160deg,#2dd4bf,#7c5cff)' : 'var(--grad-cover)' }}>
          <Icon name={p.isSmart ? 'sparkle' : 'playlist'} size={16} />
        </div>
      )}
      <div className="t">{p.name}</div>
      <p className="s">{p.isSmart ? '智能歌单' : `${p.numTracks} 首 · ${fmtDuration(p.durationSec, true)}`}</p>
    </div>
  )
}

function PlaylistDetail({ id, onClose }: { id: number; onClose: () => void }) {
  const m3uRef = useRef<HTMLInputElement>(null)
  const [data, setData] = useState<{ playlist: Playlist; items: MediaItem[] } | null>(null)
  const [sharing, setSharing] = useState(false)
  const [sel, setSel] = useState<Set<number>>(new Set())
  const play = usePlayer((s) => s.playQueue)
  const playRandom = usePlayer((s) => s.playRandom)

  // PLS-01 多选：点选切换；Shift 连选一段
  const lastIdx = useRef<number>(-1)
  const toggleSel = (id: number, range: boolean) => {
    const idx = items.findIndex((m) => m.id === id)
    setSel((prev) => {
      const next = new Set(prev)
      if (range && lastIdx.current >= 0) {
        const [a, b] = lastIdx.current < idx ? [lastIdx.current, idx] : [idx, lastIdx.current]
        for (let i = a; i <= b; i++) next.add(items[i].id)
      } else if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
    lastIdx.current = idx
  }
  const bulkFavorite = async (on: boolean) => {
    await Promise.all([...sel].map((id) => api.favorite('media_item', id, on).catch(() => null)))
    showOSD(on ? `已喜欢 ${sel.size} 首` : `已取消 ${sel.size} 首`)
    setSel(new Set())
  }
  const bulkRate = async (stars: number) => {
    await Promise.all([...sel].map((id) => api.setRating('media_item', id, stars).catch(() => null)))
    showOSD(`已评分 ${sel.size} 首`)
    setSel(new Set())
  }
  const bulkRemove = async () => {
    if (!await confirmAction({ title: '移出歌单', message: `从歌单移除 ${sel.size} 首？不会删除曲库文件。`, confirmText: '移出' })) return
    await Promise.all([...sel].map((id) => api.removePlaylistTrack(p.id, id).catch(() => null)))
    showOSD(`已移出 ${sel.size} 首`)
    setSel(new Set()); reload()
  }
  useEffect(() => { void api.getPlaylist(id).then(setData) }, [id])
  const reload = () => void api.getPlaylist(id).then(setData)
  if (!data) return null
  const p = data.playlist
  const items = data.items || []
  return (
    <div style={{ position: 'fixed', inset: 0, zIndex: 70, background: 'rgba(0,0,0,.55)', display: 'grid', placeItems: 'center' }} onClick={onClose}>
      <div style={{ background: 'var(--bg-1)', borderRadius: 'var(--r-xl)', width: 'min(720px, 94vw)', maxHeight: '86vh', overflow: 'auto', padding: 'var(--sp-5)' }}
        onClick={(e) => e.stopPropagation()} role="dialog" aria-label={p.name}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 12 }}>
          <h2 style={{ margin: 0, fontSize: 24 }}>{p.name} {p.isSmart && <span className="chip"><Icon name="sparkle" size={12} /> 动态求值</span>}</h2>
          <button className="pbtn" onClick={onClose} aria-label="关闭"><Icon name="close" size={16} /></button>
        </div>
        <div style={{ display: 'flex', gap: 8, marginBottom: 12, flexWrap: 'wrap' }}>
          <button className="btn primary" onClick={() => play(items, 0)} disabled={!items.length}><Icon name="play" size={15} filled /> 播放全部</button>
          <button className="btn ghost" onClick={() => void playRandom('playlist', p.id)} disabled={!items.length}><Icon name="shuffle" size={15} /> 随机播放</button>
          <a className="btn ghost" href={`/api/v1/playlists/${p.id}/export.m3u`}>导出 M3U</a>
          <a className="btn ghost" href={`/api/v1/playlists/${p.id}/export.json`}>导出 JSON</a>
          <a className="btn ghost" href={api.downloadPlaylistURL(p.id)} title="打包下载为 ZIP"><Icon name="download" size={15} /> 下载</a>
          <button className="btn ghost" onClick={() => setSharing(true)}><Icon name="share" size={15} /> 分享</button>
          <button className="btn ghost" onClick={() => { void api.deletePlaylist(p.id).then(onClose) }}>删除</button>
        </div>
        {!items.length && <p style={{ color: 'var(--text-2)' }}>空歌单{p.isSmart ? '（规则暂未命中曲目）' : '（右键曲目加入）'}</p>}
        {/* PLS-01：多选批量（Shift 连选 / 点选） */}
        {!p.isSmart && items.length > 0 && (
          <div className="pl-bulk">
            <label className="pl-bulk-all">
              <input type="checkbox" checked={sel.size === items.length && items.length > 0}
                onChange={(e) => setSel(e.target.checked ? new Set(items.map((m) => m.id)) : new Set<number>())} />
              <span>全选</span>
            </label>
            {sel.size > 0 && (
              <>
                <span className="page-sub">已选 {sel.size} 首</span>
                <button className="btn ghost" onClick={() => void bulkFavorite(true)}><Icon name="heart" size={14} /> 喜欢</button>
                <button className="btn ghost" onClick={() => void bulkFavorite(false)}><Icon name="heart" size={14} /> 取消喜欢</button>
                <Select className="btn ghost" value="" ariaLabel="批量评分"
                  onChange={(v) => { if (v) void bulkRate(Number(v)) }}
                  options={[{ value: '', label: '批量评分…' }, ...[1, 2, 3, 4, 5].map((n) => ({ value: String(n), label: `${n} 星` }))]} />
                <button className="btn ghost" onClick={() => void bulkRemove()} title="从歌单移除（不删除文件）"><Icon name="close" size={14} /> 移出歌单</button>
                <button className="btn ghost" onClick={() => setSel(new Set<number>())}>取消</button>
              </>
            )}
          </div>
        )}
        <table className="tracks"><tbody>
          {items.map((m, i) => (
            <tr key={m.id} className={`row ${sel.has(m.id) ? 'selected' : ''}`} style={{ cursor: 'pointer' }}
              onClick={(e) => { if (e.shiftKey) { toggleSel(m.id, true); return } if (e.metaKey || e.ctrlKey) { toggleSel(m.id, false); return } play(items, i) }}>
              {!p.isSmart && (
                <td className="num" onClick={(e) => e.stopPropagation()}>
                  <input type="checkbox" checked={sel.has(m.id)} onChange={() => toggleSel(m.id, false)} aria-label={`选择 ${m.title}`} />
                </td>
              )}
              <td className="num">{i + 1}</td>
              <td><span className="tt">{m.title}</span><div className="chapter-state">{m.artist}</div></td>
              <td className="dur">{fmtDuration(m.durationSec)}</td>
              {!p.isSmart && <td className="num"><button className="pbtn" style={{ width: 28, height: 28, fontSize: 12 }} aria-label="移出歌单"
                onClick={async (e) => { e.stopPropagation(); await api.removePlaylistTrack(p.id, m.id); reload() }}><Icon name="close" size={13} /></button></td>}
            </tr>
          ))}
        </tbody></table>
      {sharing && <ShareDialog kind="playlist" itemId={p.id} title={p.name} onClose={() => setSharing(false)} />}
      </div>
    </div>
  )
}

// 智能歌单规则构建器（BRS-07）
export const RULE_FIELDS: { id: SmartFields | string; label: string; ops: [string, string][] }[] = [
  { id: 'genre', label: '流派', ops: [['contains', '包含'], ['is', '是']] },
  { id: 'artist', label: '艺术家', ops: [['contains', '包含'], ['is', '是']] },
  { id: 'albumArtist', label: '专辑艺术家', ops: [['contains', '包含'], ['is', '是']] },
  { id: 'title', label: '标题', ops: [['contains', '包含']] },
  { id: 'year', label: '年份', ops: [['lt', '早于'], ['gt', '晚于'], ['is', '是']] },
  { id: 'format', label: '格式', ops: [['is', '是']] },
  { id: 'codec', label: '编码', ops: [['is', '是']] },
  { id: 'bitrate', label: '码率 ≥', ops: [['gt', '不低于']] },
  { id: 'sampleRate', label: '采样率 ≥', ops: [['gt', '不低于']] },
  { id: 'favorite', label: '已红心', ops: [['is', '是'], ['isNot', '否']] },
  { id: 'played', label: '播放过', ops: [['is', '是'], ['isNot', '否']] },
  { id: 'playCount', label: '播放次数', ops: [['gt', '≥'], ['lt', '≤']] },
  { id: 'addedInDays', label: '最近 N 天加入', ops: [['is', '内']] },
  { id: 'contentType', label: '内容类型', ops: [['is', '是']] },
]

function PlaylistEditor({ onDone }: { onDone: () => void }) {
  const [name, setName] = useState('')
  const [smart, setSmart] = useState(false)
  const [rules, setRules] = useState<SmartRule[]>([{ field: 'genre', op: 'contains', value: '' }])
  const [err, setErr] = useState('')
  return (
    <div style={{ position: 'fixed', inset: 0, zIndex: 70, background: 'rgba(0,0,0,.55)', display: 'grid', placeItems: 'center' }} onClick={onDone}>
      <div style={{ background: 'var(--bg-1)', borderRadius: 'var(--r-xl)', width: 'min(560px, 94vw)', padding: 'var(--sp-5)' }}
        onClick={(e) => e.stopPropagation()} role="dialog" aria-label="新建歌单">
        <h2 style={{ marginTop: 0 }}>新建歌单</h2>
        <label style={{ display: 'grid', gap: 6, marginBottom: 14 }}>名称
          <input className="inp" autoFocus value={name} onChange={(e) => setName(e.target.value)} placeholder="周日爵士" /></label>
        <label style={{ display: 'flex', gap: 8, alignItems: 'center', marginBottom: 12 }}>
          <input type="checkbox" checked={smart} onChange={(e) => setSmart(e.target.checked)} /> <Icon name="sparkle" size={14} /> 智能歌单（按规则动态求值，默认排除有声书）
        </label>
        {smart && (
          <div style={{ display: 'grid', gap: 8, marginBottom: 12 }}>
            <p className="page-sub" style={{ margin: 0 }}>满足以下<b>全部</b>条件：</p>
            {rules.map((r, i) => {
              const f = RULE_FIELDS.find((x) => x.id === r.field)!
              return (
                <div key={i} className="lib-row">
                  <Select style={{ flex: 2 }} value={r.field} ariaLabel="规则字段"
                    onChange={(v) => {
                      const nf = RULE_FIELDS.find((x) => x.id === v)!
                      setRules(rules.map((x, j) => j === i ? { field: nf.id as string, op: nf.ops[0][0], value: '' } : x))
                    }}
                    options={RULE_FIELDS.map((x) => ({ value: x.id, label: x.label }))} />
                  <Select style={{ flex: 1 }} value={r.op} ariaLabel="规则操作符"
                    onChange={(v) => setRules(rules.map((x, j) => j === i ? { ...x, op: v } : x))}
                    options={f.ops.map(([v, l]) => ({ value: v, label: l }))} />
                  {(r.field === 'favorite' || r.field === 'played') ? (
                    <Select style={{ flex: 1 }} value={r.value} ariaLabel="规则值"
                      onChange={(v) => setRules(rules.map((x, j) => j === i ? { ...x, value: v } : x))}
                      options={[{ value: 'true', label: '是' }, { value: 'false', label: '否' }]} />
                  ) : (
                    <input className="inp" style={{ flex: 1 }} value={r.value} placeholder="值" onChange={(e) => setRules(rules.map((x, j) => j === i ? { ...x, value: e.target.value } : x))} />
                  )}
                  <button className="pbtn" onClick={() => setRules(rules.filter((_, j) => j !== i))} aria-label="删规则"><Icon name="trash" size={14} /></button>
                </div>
              )
            })}
            <button className="btn ghost" onClick={() => setRules([...rules, { field: 'genre', op: 'contains', value: '' }])}>+ 添加条件</button>
          </div>
        )}
        {err && <div className="form-err" role="alert">{err}</div>}
        <div style={{ display: 'flex', gap: 8 }}>
          <button className="btn ghost" onClick={onDone}>取消</button>
          <button className="btn primary" style={{ flex: 1 }} onClick={async () => {
            setErr('')
            try {
              const body = smart ? rules.filter((r) => r.value !== '').map((r) => ({ field: r.field, op: r.op, value: r.value })) : []
              if (smart && !body.length) throw new Error('智能歌单至少需要一条规则')
              await api.createPlaylist(name, smart ? { matchAll: body } : undefined)
              onDone()
            } catch (e) { setErr((e as Error).message) }
          }}>创建</button>
        </div>
      </div>
    </div>
  )
}

// ---------- 歌词面板（FLS 音乐态页签） ----------
export function LyricsPanel() {
  const st = usePlayer()
  const item = st.currentItem
  const [ly, setLy] = useState<Lyrics | null>(null)
  const [missing, setMissing] = useState(false)
  const listRef = useRef<HTMLDivElement>(null)
  const cur = ly ? lineIndex(ly, st.positionSec * 1000) : -1

  useEffect(() => {
    setLy(null); setMissing(false)
    if (!item) return
    void api.lyrics(item.id).then((l) => { if (!l) setMissing(true); else setLy(l) }).catch(() => setMissing(true))
  }, [item?.id]) // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    listRef.current?.querySelector('.cur')?.scrollIntoView({ block: 'center', behavior: 'smooth' })
  }, [cur])

  const shift = (d: number) => { void api.lyricsOffset(item!.id, d).then(() => setLy((l) => l && { ...l, offsetMs: l.offsetMs + d })) }

  if (!item) return <div className="empty"><p>未在播放</p></div>
  if (missing) return <div className="empty" style={{ padding: '4vh' }}><p>此曲目没有歌词（支持同名 <code>.lrc</code> / <code>.txt</code> sidecar，或内嵌 USLT）。</p></div>
  if (!ly) return <div className="empty"><div className="sk sk-line" style={{ width: '60%' }} /></div>
  if (!ly.synced) return <div style={{ whiteSpace: 'pre-wrap', color: 'var(--text-2)', padding: 'var(--sp-4)', maxHeight: '30vh', overflowY: 'auto' }}>{ly.plain}</div>

  return (
    <div>
      <div style={{ display: 'flex', gap: 8, justifyContent: 'center', marginBottom: 8 }}>
        <button className="chip" onClick={() => shift(-200)} title="歌词整体提前 200ms">−200ms</button>
        <button className="chip" onClick={() => shift(200)} title="歌词整体推迟 200ms">+200ms</button>
        <span className="page-sub" style={{ alignSelf: 'center' }}>{ly.title}{ly.artist ? ` — ${ly.artist}` : ''}</span>
      </div>
      <div ref={listRef} style={{ maxHeight: '30vh', overflowY: 'auto', textAlign: 'center' }}>
        {ly.lines.map((l, i) => (
          <p key={i} className={i === cur ? 'cur' : ''} style={{
            margin: '8px 0', fontSize: i === cur ? 22 : 15, fontWeight: i === cur ? 800 : 400,
            color: i === cur ? 'var(--text-1)' : 'var(--text-3)', cursor: 'pointer', transition: 'all .2s',
          }} onClick={() => void st.seek(l.startMs / 1000 - ly.offsetMs / 1000)}>{l.text || '·'}</p>
        ))}
      </div>
    </div>
  )
}

function lineIndex(ly: Lyrics, ms: number): number {
  const eff = ms - ly.offsetMs
  let idx = -1
  for (const l of ly.lines) { if (l.startMs <= eff) idx++ }
  return idx
}
