import React from 'react'
import { createRoot } from 'react-dom/client'
import App from './App'
import ErrorBoundary from './components/ErrorBoundary'
import './styles/tokens.css'
import './styles/app.css'

createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <ErrorBoundary><App /></ErrorBoundary>
  </React.StrictMode>,
)

// PWA：注册 Service Worker（MOB-02；离线外壳 + 进度离线暂存回线补报，ABD-18/CAR-05）
if ('serviceWorker' in navigator) {
  window.addEventListener('load', () => {
    navigator.serviceWorker.register('/sw.js', { scope: '/' }).catch(() => {})
    const sync = () => navigator.serviceWorker.ready
      .then((reg) => reg.active?.postMessage({ type: 'sync-offline-progress' }))
      .catch(() => {})
    addEventListener('online', sync)
    document.addEventListener('visibilitychange', () => document.visibilityState === 'visible' && sync())
  })
}
