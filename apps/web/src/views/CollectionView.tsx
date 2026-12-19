import { useEffect, useRef, useState } from 'react'
import { chapterAt, usePlayer } from '../player'
import { GridSkeleton } from './Books'
import ShareDialog from '../components/ShareDialog'
import Rating from '../components/Rating'
import Artwork from '../components/Artwork'
import { api, fmtDuration, type Chapter, type Collection, type MediaItem, type Playlist } from '../api'
import Icon from '../components/Icon'
import VirtualList from '../components/VirtualList'
import { toast } from '../components/feedback'

// 详情页：专辑（曲目表 BRS-11）/ 书（简介+章节表+进度 AUD-UI-02/03）
export default function CollectionView({ id }: { id: number }) {
  const [c, setC] = useState<Collection | null>(null)
  const [notFound, setNotFound] = useState(false)
  const [sharing, setSharing] = useState(false)
  const [enriching, setEnriching] = useState(false)
  const [enrichMsg, setEnrichMsg] = useState('')
  const st = usePlayer()
  const play = usePlayer((s) => s.playCollection)
  const radio = usePlayer((s) => s.startRadio)
  const playRandom = usePlayer((s) => s.playRandom)

  useEffect(() => {
    setC(null); setNotFound(false)
    api.collection(id).then(setC).catch(() => setNotFound(true))
  }, [id])

  if (notFound) return <div className="empty"><div className="big"><Icon name="warning" size={40} /></div><p>找不到这个条目（可能已被移除）</p></div>
  if (!c) return <GridSkeleton n={2} />

  const isBook = c.contentType === 'audiobook'
  const total = isBook ? (c.durationTotal || c.durationSec) : c.durationSec
  const prog = c.progress
  const pct = prog && total ? Math.min(100, (prog.positionSec / total) * 100) : 0
  const playingThis = st.book?.id === c.id

  return (
    <div>
      {enrichMsg && <div className="form-err" style={{ marginBottom: 12 }}>{enrichMsg}</div>}
      <div className={`detail-hero ${isBook ? 'book' : ''}`}>
        <CoverBig c={c} />
        <div className="meta">
          <h2>{c.title}</h2>
          <div style={{ display: 'flex', alignItems: 'center', gap: 10, margin: '8px 0' }}>
            <span style={{ fontSize: 13, color: 'var(--text-3)' }}>我的评分</span>
            <Rating type="collection" id={c.id} initial={(c as Collection & { rating?: number }).rating || 0} />
          </div>
          <p className="sub">
            {isBook
              ? [c.authors?.length ? `作者：${c.authors.join('、')}` : '', c.narrators?.length ? `朗读：${c.narrators.join('、')}` : ''].filter(Boolean).join(' · ')
              : `${c.albumArtist || c.artists?.[0] || '未知艺术家'}${c.year ? ` · ${c.year}` : ''}${c.genres?.[0] ? ` · ${c.genres[0]}` : ''}`}
          </p>
          <p className="sub">
            {isBook
              ? `${c.numItems} 章 · ${fmtDuration(total, true)}${c.chapterSource ? ` · 章节来源：${c.chapterSource === 'embedded' ? '内嵌' : '文件名合成'}` : ''}`
              : `${c.numItems} 首 · ${fmtDuration(total, true)}`}
            {isBook && c.series ? <span className="chip" style={{ marginLeft: 8 }}>系列：{c.series}{c.seriesPosition ? ` #${c.seriesPosition}` : ''}</span> : null}
          </p>

          {isBook && total > 0 && (
            <div className="progress-big" role="progressbar" aria-valuenow={Math.round(pct)} aria-valuemin={0} aria-valuemax={100}
              aria-valuetext={prog ? `已听 ${fmtDuration(prog.positionSec)}，共 ${fmtDuration(total)}` : '未开始'}>
              <i style={{ width: `${pct}%` }} />
            </div>
          )}
          {isBook && (
            <p className="progress-remaining">
              {!prog ? '未开始' : prog.completed ? '已听完' : `已听 ${Math.round(pct)}% · ${fmtDuration(Math.max(0, total - prog.positionSec), true)} 剩余`}
            </p>
          )}

          <div style={{ display: 'flex', gap: 10, marginTop: 14, alignItems: 'center', flexWrap: 'wrap' }}>
            <button className="btn ghost" onClick={() => setSharing(true)} aria-label="分享"><Icon name="share" size={15} /> 分享</button>
            <button className="btn ghost" disabled={enriching} onClick={async () => {
              setEnriching(true); setEnrichMsg('')
              try {
                const r = await api.enrichCollection(c.id)
                setEnrichMsg(r.matched
                  ? `刮削成功（${r.provider} ${Math.round((r.confidence || 0) * 100)}%）：补全 ${r.fieldsFilled?.join('、') || '无'}${r.coverSaved ? '、封面' : ''}`
                  : (r.error || '未找到匹配'))
                if (r.matched) { setC(await api.collection(c.id)) }
              } catch (e) { setEnrichMsg((e as Error).message) } finally { setEnriching(false) }
            }} title="从 MusicBrainz/OpenLibrary 补全元数据（默认关闭，可在设置开启）"><Icon name="sparkle" size={15} /> {enriching ? '刮削中…' : '刮削'}</button>
            <a className="btn ghost" href={api.downloadCollectionURL(c.id)} title="打包下载为 ZIP（含章节清单）"><Icon name="download" size={15} /> 下载</a>
            {!isBook && <button className="btn ghost" onClick={() => void playRandom('collection', c.id)} title="随机播放本专辑"><Icon name="shuffle" size={15} /> 随机播放</button>}
            {!isBook && <button className="btn ghost" title="以此专辑为种子开电台" onClick={() => void radio({ albumId: c.id })}><Icon name="disc" size={15} /> 用它开电台</button>}
            <button className="btn primary" onClick={() => void play(c)}
              aria-label={isBook && prog && !prog.completed ? '继续收听' : isBook ? '从头开始听' : '播放'}>
              <Icon name="play" size={16} filled /> {isBook && prog && !prog.completed ? '继续' : isBook ? '从头听' : '播放'}
            </button>
            {isBook && playingThis && <span className="chip"><Icon name="volume" size={13} /> 正在播放 · 第 {chapterAt(st.chapters, st.positionSec) + 1} 章</span>}
          </div>
        </div>
      </div>

      {isBook && c.synopsis && <p style={{ color: 'var(--text-2)', maxWidth: 760, lineHeight: 1.8, whiteSpace: 'pre-wrap' }}>{c.synopsis}</p>}

      {isBook ? <ChapterTable c={c} /> : <TrackTable c={c} />}
      {sharing && <ShareDialog kind="collection" itemId={c.id} title={c.title} isBook={isBook} onClose={() => setSharing(false)} />}
    </div>
  )
}

function CoverBig({ c }: { c: Collection }) {
  return <Artwork id={c.id} hasArtwork={!!c.artworkItemId} size="large" kind={c.contentType === 'audiobook' ? 'book' : 'music'} label={`${c.title} 封面`} className="ph" />
}

function TrackTable({ c }: { c: Collection }) {
  const play = usePlayer((s) => s.playCollection)
  const addNext = usePlayer((s) => s.queueAddNext)
  const items = c.items || []
  const [picker, setPicker] = useState<MediaItem | null>(null)
  if (!items.length) {
    return <div className="empty"><div className="big"><Icon name="music" size={40} /></div>
      <p>这个专辑目前没有可播放的曲目</p>
      <p className="page-sub">可能文件已移动或删除。到「设置 → 曲库」重新扫描即可更新。</p></div>
  }
  return (
    <table className="tracks">
      <thead><tr><th className="num">#</th><th>标题</th><th className="dur">时长</th><th /></tr></thead>
      <tbody>
        {items.map((m: MediaItem) => (
          <tr key={m.id} className="row" style={{ cursor: 'pointer' }} onClick={() => void play(c, m.id)}>
            <td className="num">{m.trackNumber || '·'}</td>
            <td><span className="tt">{m.title}</span>
              <div className="chapter-state">{m.artist}{m.bitrateKbps ? ` · ${m.bitrateKbps} kbps` : ''}{m.codec ? ` · ${m.codec.toUpperCase()}` : ''}</div></td>
            <td className="dur" style={{ width: 70 }}>{fmtDuration(m.durationSec)}</td>
            <td className="num" style={{ width: 100 }}>
              <button className="pbtn" title="下一首播放" aria-label="下一首播放"
                onClick={(e) => { e.stopPropagation(); addNext([m]) }}><Icon name="queue" size={16} /></button>
              <button className="pbtn" title="加入歌单" aria-label="加入歌单"
                onClick={(e) => { e.stopPropagation(); setPicker(m) }}><Icon name="plus" size={16} /></button>
            </td>
          </tr>
        ))}
      </tbody>
    {picker && <PlaylistPicker item={picker} onClose={() => setPicker(null)} />}
    </table>
  )
}

// 加入歌单选择器（DSK-03 右键菜单的 M1 简化：行内按钮）
function PlaylistPicker({ item, onClose }: { item: MediaItem; onClose: () => void }) {
  const [pls, setPls] = useState<Playlist[] | null>(null)
  useEffect(() => { void api.playlists().then((p) => setPls(p || [])) }, [])
  return (
    <div style={{ position: 'fixed', inset: 0, zIndex: 75, background: 'rgba(0,0,0,.5)', display: 'grid', placeItems: 'center' }} onClick={onClose}>
      <div style={{ background: 'var(--bg-1)', borderRadius: 'var(--r-lg)', padding: 'var(--sp-4)', minWidth: 280 }} onClick={(e) => e.stopPropagation()} role="menu" aria-label="加入歌单">
        <h3 style={{ marginTop: 0, fontSize: 15 }}>「{item.title}」加入歌单</h3>
        {pls?.filter((p) => !p.isSmart).map((p) => (
          <button key={p.id} role="menuitem" style={{ display: 'block', width: '100%', textAlign: 'left', padding: '8px 10px', borderRadius: 8 }}
          className="nav-item" onClick={async () => { await api.addPlaylistTracks(p.id, [item.id]); onClose() }}><Icon name="playlist" size={13} /> {p.name}</button>
        ))}
        {pls && !pls.some((p) => !p.isSmart) && <p className="page-sub">还没有普通歌单，先在「歌单」页新建。</p>}
      </div>
    </div>
  )
}

// 章节表（ABD-03：时长、已听/未听状态、当前章高亮）
function ChapterTable({ c }: { c: Collection }) {
  const st = usePlayer()
  const [dl, setDl] = useState<{ done: number; total: number } | null>(null)
  const downloadUnheard = async () => {
    if (!navigator.onLine) { setDl(null); toast('离线听书需在 Wi-Fi 下预先下载', 'error'); return }
    const prog = c.progress
    const startIdx = prog && !prog.completed ? Math.max(0, prog.chapterIndex) : 0
    const chs = (c.chapters || []).slice(startIdx)
    const items = c.items || []
    // 章节条目 = media_item（跨文件统一按条目缓存；内嵌章节单文件书则整本一条 URL）
    const urls: string[] = []
    const seen = new Set<number>()
    for (const ch of chs) {
      if (seen.has(ch.mediaItemId)) continue
      seen.add(ch.mediaItemId)
      const it = items.find((i) => i.id === ch.mediaItemId)
      if (it) urls.push(`/api/v1/stream/${it.id}?offline=1&format=opus`)
    }
    if (!urls.length) return
    setDl({ done: 0, total: urls.length })
    const reg = await navigator.serviceWorker?.ready
    reg?.active?.postMessage({ type: 'cache-chapters', urls })
    const onMsg = (ev: MessageEvent) => {
      if (ev.data?.type === 'chapters-cached') { setDl({ done: ev.data.done, total: ev.data.total }); removeEventListener('message', onMsg) }
      if (ev.data?.type === 'cache-progress') setDl({ done: ev.data.done, total: ev.data.total })
    }
    addEventListener('message', onMsg)
  }
  const play = usePlayer((s) => s.playCollection)
  const radio = usePlayer((s) => s.startRadio)
  const playRandom = usePlayer((s) => s.playRandom)
  const chs: Chapter[] = c.chapters || []
  const prog = c.progress
  const playingThis = st.book?.id === c.id
  const curIdx = playingThis ? chapterAt(st.chapters, st.positionSec) : (prog ? prog.chapterIndex : -1)
  const stateOf = (i: number): 'done' | 'cur' | 'todo' =>
    i === curIdx ? 'cur' : (curIdx >= 0 && i < curIdx ? 'done' : 'todo')
  const listRef = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (playingThis) listRef.current?.querySelector('.current')?.scrollIntoView({ block: 'nearest' })
  }, [curIdx, playingThis])

  return (
    <div ref={listRef} style={{ maxHeight: '60vh', overflowY: 'auto' }}>
      <div style={{ display: 'flex', gap: 10, alignItems: 'center', margin: '8px 0 12px' }}>
        <button className="btn ghost" onClick={downloadUnheard} disabled={!!dl && dl.done < dl.total}>
          {dl && dl.done < dl.total ? <>下载中 {dl.done}/{dl.total}…</> : '下载未听章节'}
        </button>
        {dl && dl.done >= dl.total && <span className="chip"><Icon name="check" size={13} /> 已缓存 {dl.total} 段，可离线听</span>}
        <span className="page-sub">倍速/进度离线可用；回线自动补报进度。</span>
      </div>
      {/* BRS-06：虚拟列表——单本 2000 章也只渲染可视行 */}
      <table className="tracks" aria-label="章节列表">
        <thead><tr><th className="num">#</th><th>章节</th><th>状态</th><th className="dur">时长</th><th className="dur">起点</th></tr></thead>
        <tbody style={{ display: 'block', height: `${chs.length * 42}px`, position: 'relative' }}>
          <VirtualList items={chs} rowHeight={42} as="tbody" style={{ maxHeight: '52vh' }}
            renderRow={(ch, i) => {
              const s = stateOf(i)
              const live = playingThis && s === 'cur'
              return (
                <tr key={ch.idx} className={`row ${s === 'cur' ? 'current' : ''}`} style={{ cursor: 'pointer', display: 'table', tableLayout: 'fixed', width: '100%' }}
                  onClick={() => { if (playingThis) void st.seek(ch.startSec + 0.05); else void play(c) }}
                  aria-label={ch.title}>
                  <td className="num">{i + 1}</td>
                  <td className="tt">{ch.title}
                    {live && <em style={{ color: 'var(--accent-2)', fontStyle: 'normal', fontSize: 12 }}> · {fmtDuration(Math.max(0, st.positionSec - ch.startSec))} / {fmtDuration(ch.endSec - ch.startSec)}</em>}
                  </td>
                  <td className="chapter-state">{s === 'done' ? '已听' : s === 'cur' ? (playingThis ? '正在播放' : '上次中断') : '未听'}</td>
                  <td className="dur">{fmtDuration(ch.endSec - ch.startSec)}</td>
                  <td className="dur">{fmtDuration(ch.startSec)}</td>
                </tr>
              )
            }} />
        </tbody>
      </table>
    </div>
  )
}


