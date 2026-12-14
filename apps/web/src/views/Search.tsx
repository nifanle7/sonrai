import { useEffect, useRef, useState } from 'react'
import { api, fmtDuration, type Collection, type MediaItem } from '../api'
import { usePlayer } from '../player'
import { GridSkeleton } from './Books'
import Icon from '../components/Icon'

// 搜索（BRS-04）：即时联想 + 类型分组 + 高级语法 artist: / author: / narrator: / series:
export default function Search() {
  const [q, setQ] = useState('')
  const [res, setRes] = useState<{ collections: Collection[] | null; books: Collection[] | null; mediaItems: MediaItem[] | null } | null>(null)
  const [history, setHistory] = useState<string[]>(() => {
    try { return JSON.parse(localStorage.getItem('sonrai:search') || '[]') } catch { return [] }
  })
  const [busy, setBusy] = useState(false)
  const inputRef = useRef<HTMLInputElement>(null)
  const play = usePlayer((s) => s.playCollection)

  useEffect(() => { inputRef.current?.focus() }, [])
  useEffect(() => {
    if (!q.trim()) { setRes(null); return }
    setBusy(true)
    const t = setTimeout(() => {
      api.search(q).then(setRes).catch(() => setRes(null)).finally(() => setBusy(false))
      const h = [q, ...history.filter((x) => x !== q)].slice(0, 10)
      setHistory(h)
      localStorage.setItem('sonrai:search', JSON.stringify(h))
    }, 220)
    return () => clearTimeout(t)
  }, [q]) // eslint-disable-line react-hooks/exhaustive-deps

  const collections = res?.collections || []
  const books = res?.books || []
  const items = res?.mediaItems || []
  const nothing = res && !busy && !collections.length && !books.length && !items.length

  return (
    <div>
      <div className="page-head"><h2>搜索</h2></div>
      <div className="search-bar" style={{ position: 'static' }}>
        <input ref={inputRef} placeholder="搜曲目、专辑、书、作者…（支持 author:刘慈欣 series:三体）"
          value={q} onChange={(e) => setQ(e.target.value)} aria-label="搜索" />
      </div>

      {!q && (
        <>
          {history.length > 0 && <><div className="section-title">最近搜索</div>
            <div className="chips">{history.map((h) => <button key={h} className="chip" onClick={() => setQ(h)}>{h}</button>)}</div></>}
          <div className="empty" style={{ padding: '6vh 20px' }}><div className="big"><Icon name="search" size={40} /></div><p>输入关键词开始 · `/` 随时唤起</p></div>
        </>
      )}

      {busy && <GridSkeleton n={4} />}
      {nothing && <div className="empty"><div className="big"><Icon name="search" size={40} /></div><p>没有找到「{q}」</p></div>}

      {books.length > 0 && (<>
        <div className="section-title">有声书</div>
        <div className="grid">{books.map((c) => <BookHit key={c.id} c={c} />)}</div>
      </>)}
      {collections.length > 0 && (<>
        <div className="section-title">专辑</div>
        <div className="grid">{collections.map((c) => <AlbumHit key={c.id} c={c} />)}</div>
      </>)}
      {items.length > 0 && (<>
        <div className="section-title">曲目 / 章节</div>
        <table className="tracks"><tbody>
          {items.map((m) => (
            <tr key={m.id} className="row" onClick={() => void (async () => {
              const full = await api.collection(m.collectionId)
              play(full, m.id)
            })()}>
              <td className="num"><Icon name="play" size={13} filled /></td>
              <td><span className="tt">{m.title}</span><div className="chapter-state">{m.artist} · {m.contentType === 'audiobook' ? '有声书' : '音乐'}</div></td>
              <td className="dur">{fmtDuration(m.durationSec)}</td>
            </tr>
          ))}
        </tbody></table>
      </>)}
    </div>
  )
}

function Art({ c, className }: { c: Collection; className?: string }) {
  const [broken, setBroken] = useState(false)
  if (!c.artworkItemId || broken) {
    return <div className={`cover ${c.contentType === 'audiobook' ? 'book' : ''} ${className || ''}`} style={{ display: 'grid', placeItems: 'center', fontSize: 40 }}>
      <Icon name={c.contentType === 'audiobook' ? 'book' : 'music'} size={44} /></div>
  }
  return <img className={`cover ${c.contentType === 'audiobook' ? 'book' : ''} ${className || ''}`} src={api.artworkURL(c.id)} alt="" loading="lazy" onError={() => setBroken(true)} />
}

function BookHit({ c }: { c: Collection }) {
  const play = usePlayer((s) => s.playCollection)
  return (
    <div className="card" onClick={() => { location.hash = `#/collection/${c.id}` }}>
      <div style={{ position: 'relative' }}><Art c={c} />
        <button className="play-fab" aria-label="播放" onClick={(e) => { e.stopPropagation(); void play(c) }}><Icon name="play" size={15} filled /></button>
      </div>
      <div className="t">{c.title}</div>
      <p className="s">{c.authors?.join(', ') || c.narrators?.join(', ') || ''}</p>
    </div>
  )
}
function AlbumHit({ c }: { c: Collection }) {
  const play = usePlayer((s) => s.playCollection)
  return (
    <div className="card" onClick={() => { location.hash = `#/collection/${c.id}` }}>
      <div style={{ position: 'relative' }}><Art c={c} />
        <button className="play-fab" aria-label="播放" onClick={(e) => { e.stopPropagation(); void play(c) }}><Icon name="play" size={15} filled /></button>
      </div>
      <div className="t">{c.title}</div>
      <p className="s">{c.albumArtist || c.artists?.[0] || ''}</p>
    </div>
  )
}
