// 剪贴板工具：兼容非安全上下文（局域网 HTTP 访问时 navigator.clipboard 不可用）。
//
// navigator.clipboard 只在 HTTPS 或 localhost 下可用；用 IP + HTTP 访问时它是
// undefined，直接调用会静默失败（界面提示"已复制"但实际没复制）。
// 这里提供 execCommand 兜底，并统一返回成功与否，便于调用方给出准确提示。

import { showOSD } from './components/feedback'

/**
 * 复制文本到剪贴板。优先用异步 Clipboard API，失败时回退 execCommand。
 * @returns 是否复制成功
 */
export async function copyText(text: string): Promise<boolean> {
  if (!text) return false
  // 1) 现代 API（需安全上下文）
  try {
    if (navigator?.clipboard?.writeText) {
      await navigator.clipboard.writeText(text)
      return true
    }
  } catch {
    // 权限被拒或非安全上下文 → 走兜底
  }
  // 2) 兜底：隐藏 textarea + execCommand（局域网 HTTP 下可用）
  try {
    const ta = document.createElement('textarea')
    ta.value = text
    ta.setAttribute('readonly', '')
    ta.style.position = 'fixed'
    ta.style.top = '-1000px'
    ta.style.opacity = '0'
    document.body.appendChild(ta)
    ta.focus()
    ta.select()
    ta.setSelectionRange(0, ta.value.length)
    const ok = document.execCommand('copy')
    document.body.removeChild(ta)
    return ok
  } catch {
    return false
  }
}

/**
 * 复制文本并给出提示（成功/失败都提示，避免"静默失败"）。
 */
export async function copyWithToast(text: string, okMsg = '已复制', failMsg = '复制失败，请手动选择文本') {
  const ok = await copyText(text)
  showOSD(ok ? okMsg : failMsg)
  return ok
}
