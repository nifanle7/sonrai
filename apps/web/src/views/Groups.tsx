import Artwork from '../components/Artwork'
import { useEffect, useState } from 'react'
import { api } from '../api'
import Icon from '../components/Icon'
import { GridSkeleton } from './Books'

type GroupBy = 'series' | 'author' | 'narrator' | 'artist'
type ContentType = 'music' | 'audiobook'
type Group = { name: string; count: number; artworkId?: number; position?: number }

// ABD-10 / BRS-10：聚合浏览 —— 音乐按歌手，有声书按系列/作者/朗读者。
export default function Groups({ initial }: { initial: GroupBy }) {
  // 进入时按页签推断内容类型（歌手=音乐，其余=有声书）
  const [groupBy, setGroupBy] = useState<GroupBy>(initial)
  const [ct, setCt] = useState<ContentType>(initial === 'artist' ? 'music' : 'audiobook')
  const [groups, setGroups] = useState<Group[] | null>(null)

  useEffect(() => {
    setGroups(null)
    void api.collectionGroups(groupBy, ct).then((g) => setGroups(g || [])).catch(() => setGroups([]))
  }, [groupBy, ct])

  const tabs: { id: GroupBy; label: string; icon: 'music' | 'book' | 'star' | 'headphones'; ct: ContentType }[] = [
    { id: 'artist', label: '歌手', icon: 'music', ct: 'music' },
    { id: 'series', label: '系列', icon: 'book', ct: 'audiobook' },
    { id: 'author', label: '作者', icon: 'star', ct: 'audiobook' },
    { id: 'narrator', label: '朗读者', icon: 'headphones', ct: 'audiobook' },
  ]
  const pick = (t: typeof tabs[number]) => { setGroupBy(t.id); setCt(t.ct) }
  const cur = tabs.find((t) => t.id === groupBy)
  const unit = ct === 'music' ? '张专辑' : '本'

  return (
    <div>
      <div className="page-head"><h2>浏览</h2></div>
      <div className="chip-row" style={{ display: 'flex', gap: 8, marginBottom: 18, flexWrap: 'wrap' }}>
        {tabs.map((t) => (
          <button key={t.id} className={`chip ${groupBy === t.id ? 'is-active' : ''}`}
            style={groupBy === t.id ? { background: 'var(--accent)', color: 'var(--on-accent, #fff)' } : {}}
            onClick={() => pick(t)} aria-pressed={groupBy === t.id}>
            <Icon name={t.icon} size={15} /> {t.label}
          </button>
        ))}
      </div>
      {!groups ? <GridSkeleton n={8} /> : groups.length === 0 ? (
        <div className="empty"><div className="big"><Icon name={cur?.icon || 'folder'} size={40} /></div>
          <p>还没有{cur?.label}信息。为{ct === 'music' ? '专辑' : '有声书'}补充对应标签后即可在此浏览。</p></div>
      ) : (
        <div className="group-grid">
          {groups.map((g) => (
            <button key={g.name} className="group-card" title={`查看「${g.name}」的全部${ct === 'music' ? '专辑' : '作品'}`}
              onClick={() => { location.hash = `#/search?q=${encodeURIComponent(g.name)}` }}>
              {g.artworkId
                ? <Artwork id={g.artworkId} className="group-cover" />
                : <div className="group-cover ph"><Icon name={cur?.icon || 'folder'} size={32} /></div>}
              <span className="group-name">{g.name}</span>
              <span className="page-sub">{g.count} {unit}{g.position ? ` · 第 ${g.position} 册起` : ''}</span>
            </button>
          ))}
        </div>
      )}
    </div>
  )
}
