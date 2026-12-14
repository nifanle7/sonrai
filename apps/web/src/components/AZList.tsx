import { useMemo, useRef } from 'react'
import AZIndex, { groupLetter } from './AZIndex'

// BRS-05：带 A–Z 索引的列表容器。子项通过 data-az 标记所属字母，点击索引滚动到首个匹配项。
export default function AZList({ children, titles, className }: { children: React.ReactNode; titles: string[]; className?: string }) {
  const ref = useRef<HTMLDivElement>(null)
  const counts = useMemo(() => {
    const c: Record<string, number> = {}
    titles.forEach((t) => { const l = groupLetter(t); c[l] = (c[l] || 0) + 1 })
    return c
  }, [titles])
  const pick = (letter: string) => {
    const el = ref.current?.querySelector(`[data-az="${letter}"]`) as HTMLElement | null
    if (el && ref.current) ref.current.scrollTop = el.offsetTop - ref.current.offsetTop - 8
  }
  return (
    <div className={`az-wrap ${className || ''}`}>
      <div className="az-content" ref={ref}>{children}</div>
      <AZIndex count={counts} onPick={pick} />
    </div>
  )
}
