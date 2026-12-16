// 主题应用：集中设置 html[data-theme]，并同步浏览器 chrome 的 theme-color。
// 各主题的 color-scheme / --theme-color / --star 在 tokens.css 中声明，这里只读取并同步。
export const DEFAULT_THEME = 'netease'

export function applyTheme(id: string): void {
  document.documentElement.dataset.theme = id
  // 等样式生效后读取（dataset 变更即同步计算样式，无需 rAF）
  const cs = getComputedStyle(document.documentElement)
  const themeColor = cs.getPropertyValue('--theme-color').trim()
  const scheme = cs.getPropertyValue('--color-scheme').trim()
  const meta = document.querySelector<HTMLMetaElement>('meta[name="theme-color"]')
  if (meta && themeColor) meta.content = themeColor
  document.documentElement.style.colorScheme = scheme || 'dark'
}
