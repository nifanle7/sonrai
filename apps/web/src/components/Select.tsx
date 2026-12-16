import { useEffect, useLayoutEffect, useRef, useState, type CSSProperties } from 'react'
import Icon from './Icon'

// 统一下拉选择组件：替代浏览器原生 <select>，跟随主题、支持键盘与点击外部关闭。
export interface SelectOption {
  value: string
  label: string
  disabled?: boolean
}

export default function Select({
  value, onChange, options, className = 'inp', style, ariaLabel, placeholder, disabled = false, menuWidth, defaultValue,
}: {
  value?: string
  onChange: (value: string) => void
  options: SelectOption[]
  className?: string
  style?: CSSProperties
  ariaLabel?: string
  placeholder?: string
  disabled?: boolean
  menuWidth?: number
  defaultValue?: string
}) {
  // 非受控模式：未传 value 时用内部状态（避免调用方 onChange 后不重渲染导致 label 不更新）
  const [inner, setInner] = useState(defaultValue ?? options[0]?.value ?? '')
  const cur = value !== undefined ? value : inner
  const setCur = (v: string) => { if (value === undefined) setInner(v); onChange(v) }
  const [open, setOpen] = useState(false)
  const [active, setActive] = useState(0)
  const [pos, setPos] = useState<{ top: number; left: number; width: number; up: boolean } | null>(null)
  const btnRef = useRef<HTMLButtonElement>(null)
  const menuRef = useRef<HTMLDivElement>(null)

  const current = options.find((o) => o.value === cur)
  const label = current?.label ?? placeholder ?? cur

  const place = () => {
    const r = btnRef.current?.getBoundingClientRect()
    if (!r) return
    const w = menuWidth ?? Math.max(r.width, 140)
    const left = Math.min(Math.max(8, r.left), window.innerWidth - w - 8)
    const estH = Math.min(280, options.length * 38 + 12)
    const up = r.bottom + estH + 8 > window.innerHeight && r.top - estH - 8 > 0
    const top = up ? r.top - 6 : r.bottom + 6
    setPos({ top, left, width: w, up })
  }

  useLayoutEffect(() => { if (open) place() }, [open]) // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    if (!open) return
    const onDoc = (e: MouseEvent) => {
      if (btnRef.current?.contains(e.target as Node) || menuRef.current?.contains(e.target as Node)) return
      setOpen(false)
    }
    const onResize = () => setOpen(false)
    // 捕获滚动：祖先滚动时关闭菜单避免脱离按钮，但菜单自身滚动不能关闭（选项多时需要滚动选择）
    const onScroll = (e: Event) => {
      if (menuRef.current?.contains(e.target as Node)) return
      setOpen(false)
    }
    document.addEventListener('mousedown', onDoc)
    window.addEventListener('resize', onResize)
    window.addEventListener('scroll', onScroll, true)
    return () => {
      document.removeEventListener('mousedown', onDoc)
      window.removeEventListener('resize', onResize)
      window.removeEventListener('scroll', onScroll, true)
    }
  }, [open])

  useEffect(() => {
    if (open) {
      const idx = options.findIndex((o) => o.value === cur)
      setActive(idx >= 0 ? idx : 0)
      // 打开时聚焦按钮以接收键盘事件
      btnRef.current?.focus()
    }
  }, [open]) // eslint-disable-line react-hooks/exhaustive-deps

  const choose = (o: SelectOption) => {
    if (o.disabled) return
    setOpen(false)
    if (o.value !== cur) setCur(o.value)
  }

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (disabled) return
    if (!open) {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp' || e.key === 'Enter' || e.key === ' ') {
        e.preventDefault(); setOpen(true)
      }
      return
    }
    if (e.key === 'Escape') { e.preventDefault(); setOpen(false); return }
    if (e.key === 'ArrowDown') { e.preventDefault(); setActive((a) => Math.min(options.length - 1, a + 1)); return }
    if (e.key === 'ArrowUp') { e.preventDefault(); setActive((a) => Math.max(0, a - 1)); return }
    if (e.key === 'Home') { e.preventDefault(); setActive(0); return }
    if (e.key === 'End') { e.preventDefault(); setActive(options.length - 1); return }
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault()
      const o = options[active]
      if (o) choose(o)
    }
  }

  return (
    <span className="sel-root" style={style}>
      <button
        ref={btnRef}
        type="button"
        className={`${className} sel-trigger ${open ? 'open' : ''}`}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-label={ariaLabel}
        disabled={disabled}
        onClick={() => setOpen((o) => !o)}
        onKeyDown={onKeyDown}
      >
        <span className="sel-label">{label}</span>
        <Icon name="chevron" size={14} className="sel-caret" />
      </button>
      {open && pos && (
        <div
          ref={menuRef}
          className="sel-menu"
          role="listbox"
          aria-label={ariaLabel}
          style={{
            position: 'fixed',
            left: pos.left,
            width: pos.width,
            ...(pos.up ? { bottom: window.innerHeight - pos.top } : { top: pos.top }),
          }}
        >
          {options.map((o, i) => (
            <button
              key={o.value}
              type="button"
              role="option"
              aria-selected={o.value === cur}
              disabled={o.disabled}
              className={`sel-option ${o.value === cur ? 'is-active' : ''} ${i === active ? 'active' : ''}`}
              onMouseEnter={() => setActive(i)}
              onClick={() => choose(o)}
            >
              <span>{o.label}</span>
              {o.value === cur && <Icon name="check" size={14} />}
            </button>
          ))}
        </div>
      )}
    </span>
  )
}
