import { useEffect, useState } from 'react'
import { api, type Playlist } from '../api'
import Icon from './Icon'
import { showOSD } from '../layouts/Shell'

// 加入歌单按钮（FLS 底部 / 任意位置复用）：弹出歌单列表，选择即把当前曲目加入。
export default function AddToPlaylist({ itemId, title, compact }: { itemId: number; title?: string; compact?: boolean }) {
  const [open, setOpen] = useState(false)
  const [pls, setPls] = useState<Playlist[] | null>(null)
  useEffect(() => {
    if (open) void api.playlists().then((p) => setPls(p || [])).catch(() => setPls([]))
  }, [open])
  if (!itemId) return null
  const add = async (p: Playlist) => {
    try {
      await api.addPlaylistTracks(p.id, [itemId])
      showOSD(`已加入歌单「${p.name}」`)
    } catch { showOSD('加入失败，请重试') }
    setOpen(false)
  }
  return (
    <>
      <button className={`pbtn addpl-btn ${compact ? 'compact' : ''}`} onClick={() => setOpen(true)}
        aria-label="加入歌单" title="加入歌单"><Icon name="plus" size={compact ? 16 : 20} /></button>
      {open && (
        <div className="addpl-backdrop" onClick={() => setOpen(false)}>
          <div className="addpl-card" onClick={(e) => e.stopPropagation()} role="menu" aria-label="加入歌单">
            <h3 style={{ marginTop: 0, fontSize: 15 }}>「{title || '当前歌曲'}」加入歌单</h3>
            {pls?.filter((p) => !p.isSmart).map((p) => (
              <button key={p.id} className="addpl-item" role="menuitem" onClick={() => void add(p)}>
                <Icon name="playlist" size={15} /> {p.name}
              </button>
            ))}
            {pls && !pls.some((p) => !p.isSmart) && <p className="page-sub">还没有普通歌单，先在「歌单」页新建。</p>}
          </div>
        </div>
      )}
    </>
  )
}
