import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// dev-web：前端 :5173 代理到后端 :4535。
// 后端 withCSRF 要求写请求的 Origin.Host 与（X-Forwarded-Host 或 Host）一致；
// Vite 代理会把 Host 改成 target(:4535)，所以这里把浏览器真实 Host 透传为
// X-Forwarded-Host，使本地开发登录 / 写请求不被 CSRF 拒绝。
function devProxy(target: string) {
  return {
    target,
    changeOrigin: false,
    configure: (proxy: {
      on: (event: string, cb: (req: ProxyReq, res: unknown) => void) => void
    }) => {
      proxy.on('proxyReq', (req) => {
        const headers = req.getHeaders()
        const origin = headers.origin
        const host = (typeof origin === 'string' && origin ? new URL(origin).host : headers.host) || 'localhost:5173'
        req.setHeader('X-Forwarded-Host', String(host))
        req.setHeader('X-Forwarded-Proto', 'http')
      })
    },
  }
}

interface ProxyReq {
  getHeaders(): Record<string, string | string[] | undefined>
  setHeader(name: string, value: string): void
}

export default defineConfig({
  plugins: [react()],
  build: { outDir: 'dist', emptyOutDir: true },
  server: {
    proxy: Object.fromEntries(['/api', '/rest', '/health', '/plugins'].map((p) => [p, devProxy('http://localhost:4535')])),
  },
})
