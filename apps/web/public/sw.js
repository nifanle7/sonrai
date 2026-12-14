// Sonrai PWA Service Worker（MOB-02 / PLA-10 / ABD-18 基础）
// 策略：
//  - 应用外壳（/、/assets/*）：stale-while-revalidate —— 离线可开应用（§8 首屏“离线可开外壳”）
//  - 封面/缩略图：cache-first 持久缓存（省流量，MOB-05）
//  - 串流与 API：NetworkOnly（进度不拦截，交给 IndexedDB 队列兜底）
//  - 离线进度补报：fetch 失败时把进度写 IndexedDB（sonrai:offline-progress），
//    回到网络后由主线程 SW 同步（ABD-18 冲突规则：时间戳最新胜出，§13 开放问题 8）
const VERSION = 'sonrai-v3'
const SHELL = ['/', '/manifest.webmanifest', '/icon.svg', '/icon-192.png', '/icon-512.png']
const DB_NAME = 'sonrai-offline'
const STORE = 'progress'

self.addEventListener('install', (e) => {
  e.waitUntil(caches.open(VERSION).then((c) => c.addAll(SHELL)).then(() => self.skipWaiting()))
})

self.addEventListener('activate', (e) => {
  e.waitUntil(
    caches.keys()
      .then((keys) => Promise.all(keys.filter((k) => k !== VERSION).map((k) => caches.delete(k))))
      .then(() => self.clients.claim()),
  )
})

// 打开 IndexedDB（SW 与页面共用）
function openDB() {
  return new Promise((resolve, reject) => {
    const req = indexedDB.open(DB_NAME, 1)
    req.onupgradeneeded = () => {
      const db = req.result
      if (!db.objectStoreNames.contains(STORE)) db.createObjectStore(STORE, { keyPath: 'ckey' })
    }
    req.onsuccess = () => resolve(req.result)
    req.onerror = () => reject(req.error)
  })
}

async function queueProgress(url, body) {
  const db = await openDB()
  const cid = new URL(url).pathname.split('/').pop()
  const rec = { ckey: cid, collectionId: Number(cid), body, queuedAt: Date.now(), token: url }
  const tx = db.transaction(STORE, 'readwrite')
  const store = tx.objectStore(STORE)
  const existing = await new Promise((res) => {
    const r = store.get(cid)
    r.onsuccess = () => res(r.result)
    r.onerror = () => res(null)
  })
  // 冲突：最新时间戳胜出（开放问题 8 的默认选择）
  if (!existing || (body.clientTs || Date.now()) >= (existing.body.clientTs || existing.queuedAt)) {
    tx.objectStore(STORE).put(rec)
  }
  await new Promise((res) => { tx.oncomplete = res })
}

self.addEventListener('fetch', (e) => {
  const req = e.request
  const url = new URL(req.url)
  if (req.method !== 'GET') {
    // 进度 PUT/beacon 失败 → 本地暂存，回线补报（CAR-05：闪断不丢进度）
    if (url.pathname.includes('/me/progress/')) {
      e.respondWith(
        req
          .clone()
          .json()
          .then((body) =>
            fetch(req).catch(async () => {
              await queueProgress(url.pathname, { ...body, clientTs: Date.now() })
              return new Response('{}', { status: 202 })
            }),
          ),
      )
    }
    return
  }
  // API/串流：只走网络（缓存音频体积不可控；离线下载章节 = ABD-18 P1 完整实现）
  if (url.pathname.startsWith('/api/') || url.pathname.startsWith('/rest/')) return

  // 离线听书（ABD-18）：带 ?offline=1 的章节条目流 cache-first（URL 稳定 = /stream/{itemId}）
  if (url.pathname.match(/\/api\/v1\/stream\/\d+$/) && url.searchParams.get('offline') === '1') {
    e.respondWith(
      caches.match(req).then(
        (hit) => hit || fetch(req).then((res) => {
          if (res.ok) { const cl = res.clone(); caches.open(VERSION + '-book').then((c) => c.put(req, cl)) }
          return res
        }),
      ),
    )
    return
  }

  // 封面：cache-first
  if (url.pathname.startsWith('/api/v1/artwork') || url.pathname.includes('/artwork/')) {
    e.respondWith(
      caches.match(req).then(
        (hit) =>
          hit ||
          fetch(req).then((res) => {
            if (res.ok) {
              const clone = res.clone()
              caches.open(VERSION + '-art').then((c) => c.put(req, clone))
            }
            return res
          }),
      ),
    )
    return
  }

  // 应用外壳与静态资源：SWR
  if (url.origin === self.location.origin) {
    e.respondWith(
      caches.match(req).then((cached) => {
        const net = fetch(req)
          .then((res) => {
            if (res.ok && (url.pathname.startsWith('/assets/') || SHELL.includes(url.pathname))) {
              const clone = res.clone()
              caches.open(VERSION).then((c) => c.put(req, clone))
            }
            return res
          })
          .catch(() => cached)
        return cached || net
      }),
    )
  }
})

// 页面消息：同步离线进度 / 批量预缓存章节（ABD-18）
self.addEventListener('message', (e) => {
  if (e.data?.type === 'cache-chapters') {
    e.waitUntil((async () => {
      const cache = await caches.open(VERSION + '-book')
      let done = 0
      const urls = e.data.urls || []
      for (const u of urls) {
        try {
          const res = await fetch(u, { credentials: 'same-origin' })
          if (res.ok) { await cache.put(u, res.clone()); done++ }
        } catch { /* 离线或失败：跳过 */ }
        e.ports?.[0]?.postMessage({ type: 'cache-progress', done, total: urls.length })
      }
      e.source?.postMessage({ type: 'chapters-cached', done, total: urls.length })
      if (e.data.quota) { // 清理已听章节：按传入 keys 删除
        for (const k of e.data.quota) await cache.delete(k)
      }
    })())
    return
  }
  if (e.data?.type === 'sync-offline-progress') {
    e.waitUntil(
      (async () => {
        const db = await openDB()
        const all = await new Promise((res) => {
          const r = db.transaction(STORE).objectStore(STORE).getAll()
          r.onsuccess = () => res(r.result)
        })
        for (const rec of all || []) {
          try {
            const resp = await fetch(`/api/v1/me/progress/${rec.collectionId}`, {
              method: 'PUT',
              credentials: 'same-origin',
              headers: { 'Content-Type': 'application/json' },
              body: JSON.stringify(rec.body),
            })
            if (resp.ok) {
              db.transaction(STORE, 'readwrite').objectStore(STORE).delete(rec.ckey)
            }
          } catch {
            /* 仍离线：保留到下次 */
          }
        }
        e.source?.postMessage({ type: 'offline-progress-synced', count: (all || []).length })
      })(),
    )
  }
})
