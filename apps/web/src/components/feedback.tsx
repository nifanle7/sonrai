// 统一反馈层：Toast（替代原生 alert + 旧 OSD）与确认对话框（替代原生 confirm）。
// 函数式 API，无需挂载到 React 树；在任意模块（含非 React 代码）均可调用。
import { createElement } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import Icon, { type IconName } from './Icon'

export type ToastType = 'info' | 'success' | 'error'

let toastTimer: number | undefined

/** 统一 Toast：显示在屏幕上方，2.6 秒后淡出；error 停留更久（4 秒）。 */
export function toast(text: string, type: ToastType = 'info'): void {
  document.getElementById('sonrai-toast')?.remove()
  const icon: IconName = type === 'error' ? 'warning' : type === 'success' ? 'check' : 'sparkle'
  const el = document.createElement('div')
  el.id = 'sonrai-toast'
  el.className = `toast toast-${type}`
  // 用 React 渲染图标以保持图标系统一致
  const iconBox = document.createElement('span')
  iconBox.className = 'toast-icon'
  createRoot(iconBox).render(createElement(Icon, { name: icon, size: 17 }))
  const label = document.createElement('span')
  label.textContent = text
  el.append(iconBox, label)
  document.body.appendChild(el)
  window.clearTimeout(toastTimer)
  toastTimer = window.setTimeout(() => el.remove(), type === 'error' ? 4000 : 2600)
}

/** 旧 OSD 别名（音量/倍速提示等），保持调用点兼容。 */
export function showOSD(text: string) { toast(text, 'info') }

export interface ConfirmOptions {
  title: string
  message: string
  confirmText?: string
  danger?: boolean
}

/** 统一确认对话框：返回 Promise<boolean>，语义与原生 confirm 一致但样式统一。 */
export function confirmAction(opts: ConfirmOptions): Promise<boolean> {
  return new Promise((resolve) => {
    const host = document.createElement('div')
    host.className = 'confirm-host'
    document.body.appendChild(host)
    const root: Root = createRoot(host)
    let settled = false
    const done = (v: boolean) => {
      if (settled) return
      settled = true
      root.unmount()
      host.remove()
      document.removeEventListener('keydown', onKey)
      resolve(v)
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') { e.preventDefault(); done(false) }
    }
    document.addEventListener('keydown', onKey)

    root.render(createElement(ConfirmDialog, { ...opts, onConfirm: () => done(true), onCancel: () => done(false) }))
  })
}

function ConfirmDialog({ title, message, confirmText = '确认', danger, onConfirm, onCancel }: ConfirmOptions & { onConfirm: () => void; onCancel: () => void }) {
  return (
    <div className="confirm-backdrop" onMouseDown={(e) => { if (e.target === e.currentTarget) onCancel() }}>
      <div className="confirm-card" role="alertdialog" aria-modal="true" aria-label={title} aria-describedby="confirm-msg">
        <div className="confirm-head"><Icon name={danger ? 'warning' : 'sparkle'} size={22} /><h3>{title}</h3></div>
        <p id="confirm-msg" className="confirm-message">{message}</p>
        <div className="confirm-actions">
          <button className="btn ghost" onClick={onCancel} autoFocus>取消</button>
          <button className={`btn ${danger ? 'danger' : 'primary'}`} onClick={onConfirm}>{confirmText}</button>
        </div>
      </div>
    </div>
  )
}
