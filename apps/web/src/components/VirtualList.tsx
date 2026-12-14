import { useEffect, useRef, useState } from 'react'

// BRS-06：轻量虚拟列表（零第三方依赖）——只渲染可视区内的行，2000 章/5 万行仍流畅。
// 用法：<VirtualList items={rows} rowHeight={44} renderRow={(item, i) => <tr .../>} />
//      表格场景用 renderRow 返回 <tr>，容器用 as="tbody" 包裹。
export default function VirtualList<T>({
  items,
  rowHeight = 44,
  renderRow,
  overscan = 6,
  className = '',
  style,
  as: Tag = 'div',
  onReachEnd,
}: {
  items: T[]
  rowHeight?: number
  renderRow: (item: T, index: number) => React.ReactNode
  overscan?: number
  className?: string
  style?: React.CSSProperties
  as?: any
  onReachEnd?: () => void
}) {
  const ref = useRef<HTMLDivElement>(null)
  const [scrollTop, setScrollTop] = useState(0)
  const [height, setHeight] = useState(400)

  useEffect(() => {
    const el = ref.current
    if (!el) return
    const measure = () => setHeight(el.clientHeight || 400)
    measure()
    if (typeof ResizeObserver !== 'undefined') {
      const ro = new ResizeObserver(measure)
      ro.observe(el)
      return () => ro.disconnect()
    }
    addEventListener('resize', measure)
    return () => removeEventListener('resize', measure)
  }, [])

  const rafRef = useRef<number | null>(null)
  const onScroll = (e: React.UIEvent<HTMLDivElement>) => {
    const t = e.currentTarget.scrollTop
    const el = e.currentTarget
    if (rafRef.current !== null) return // rAF 节流：每帧最多一次
    rafRef.current = requestAnimationFrame(() => {
      rafRef.current = null
      // 仅当起始行变化才更新，避免同一行内滚动反复重渲染
      setScrollTop((prev) => (Math.floor(prev / rowHeight) === Math.floor(t / rowHeight) ? prev : t))
      if (onReachEnd) {
        const total = items.length * rowHeight
        if (total > 0 && t + el.clientHeight >= total - rowHeight * 4) onReachEnd()
      }
    })
  }
  useEffect(() => () => { if (rafRef.current !== null) cancelAnimationFrame(rafRef.current) }, [])

  const total = items.length * rowHeight
  const start = Math.max(0, Math.floor(scrollTop / rowHeight) - overscan)
  const end = Math.min(items.length, Math.ceil((scrollTop + height) / rowHeight) + overscan)
  const view = items.slice(start, end)

  return (
    <div ref={ref} className={className} style={{ overflowY: 'auto', position: 'relative', ...style }}
      onScroll={onScroll} data-virtual="1">
      <div style={{ height: total, position: 'relative' }}>
        <Tag style={{ position: 'absolute', top: start * rowHeight, left: 0, right: 0, width: '100%', display: 'table', tableLayout: 'fixed' }}>
          {view.map((it, i) => renderRow(it, start + i))}
        </Tag>
      </div>
    </div>
  )
}
