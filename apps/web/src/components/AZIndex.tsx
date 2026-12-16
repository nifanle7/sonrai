import { useEffect, useRef, useState } from 'react'

// BRS-05：列表 A–Z 索引侧栏。点击字母滚动到首个以该字母/分区开头的行。
// CJK 与数字归入「#」区（后续可扩展拼音首字母排序键）。
const LETTERS = '#ABCDEFGHIJKLMNOPQRSTUVWXYZ'.split('')

export function groupLetter(title: string): string {
  const t = (title || '').trim().toUpperCase()
  if (!t) return '#'
  const first = t[0]
  // 拉丁字母按首字母；其它（中日韩、数字、符号）归入 #
  return first >= 'A' && first <= 'Z' ? first : '#'
}

// 用法：在列表容器旁渲染 <AZIndex items={rows} getTitle={(row)=>row.title} />
// 每行需带 data-az-key 属性（由 helper 生成）以便滚动定位。
export default function AZIndex({ count, onPick }: { count: Record<string, number>; onPick: (letter: string) => void }) {
  const [active, setActive] = useState<string>('A')
  const ref = useRef<HTMLDivElement>(null)
  // 滚轮/拖动快速滑动字母栏（移动端体验）
  useEffect(() => {
    const el = ref.current
    if (!el) return
    const pick = (clientY: number) => {
      const r = el.getBoundingClientRect()
      const idx = Math.max(0, Math.min(LETTERS.length - 1, Math.floor(((clientY - r.top) / r.height) * LETTERS.length)))
      const l = LETTERS[idx]
      setActive(l); onPick(l)
    }
    const move = (e: PointerEvent) => { if (e.buttons) pick(e.clientY) }
    el.addEventListener('pointermove', move)
    return () => el.removeEventListener('pointermove', move)
  }, [onPick])
  return (
    <div className="az-index" ref={ref} role="listbox" aria-label="字母索引">
      {LETTERS.map((l) => (
        <button key={l} role="option" aria-selected={active === l} aria-label={l === '#' ? '其他' : l}
          className={active === l ? 'is-active' : ''} disabled={!count[l]}
          onClick={() => { setActive(l); onPick(l) }}>{l}</button>
      ))}
    </div>
  )
}
