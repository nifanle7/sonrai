// 插件入口（TypeScript 源码）。编译产物 dist/entry.js 是浏览器直接加载的 ESM。
// 完整 Context API 见 Sonrai 文档 docs/PLUGIN-DEV-GUIDE.md。
import type { PluginController, PluginContext, PluginFactory } from './types'

export const create: PluginFactory = (ctx: PluginContext): PluginController => {
  let stop: (() => void) | null = null
  return {
    mount(container, ctx) {
      const box = document.createElement('div')
      box.className = 'my-plugin-root'
      box.textContent = '你好，Sonrai 插件！'
      container.appendChild(box)
      stop = ctx.raf((t) => {
        box.style.opacity = String(0.6 + 0.4 * Math.sin(t / 500))
      })
    },
    destroy() {
      stop?.()
    },
  }
}
