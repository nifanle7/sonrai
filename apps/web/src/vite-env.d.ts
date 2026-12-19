/// <reference types="vite/client" />

// Vite 的 ?inline 导入返回 CSS 文本字符串（用于插件样式自注入）。
declare module '*.css?inline' {
  const css: string
  export default css
}
