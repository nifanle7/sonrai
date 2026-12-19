// 设置页「播放样式插件」管理面板（PLG-01~16）。
// 管理员：上传/URL 拉取/启停/卸载/回滚；全员：查看列表与配置项（配置面板由 configSchema 生成）。
import { useEffect, useRef, useState } from 'react'
import { api, type PluginIndex, type PluginRecord } from '../api'
import { confirmAction, toast } from '../components/feedback'
import Icon from '../components/Icon'

type SchemaProp = { type?: string; title?: string; description?: string; default?: unknown; enum?: unknown[]; minimum?: number; maximum?: number; step?: number }

export default function PluginsPanel({ isAdmin }: { isAdmin: boolean }) {
  const [list, setList] = useState<PluginRecord[] | null>(null)
  const [busy, setBusy] = useState(false)
  const [url, setUrl] = useState('')
  const [showUrl, setShowUrl] = useState(false)
  const [configFor, setConfigFor] = useState<string | null>(null)
  const [syncEnabled, setSyncEnabled] = useState(false)
  const [index, setIndex] = useState<PluginIndex | null>(null)
  const fileRef = useRef<HTMLInputElement>(null)
  const load = () => { void api.plugins().then(setList).catch(() => setList([])) }
  useEffect(() => {
    load()
    void api.pluginConfigStatus().then((s) => setSyncEnabled(s.syncEnabled)).catch(() => {})
    void api.pluginIndex().then(setIndex).catch(() => {})
  }, [])

  const withBusy = async (fn: () => Promise<unknown>) => {
    setBusy(true)
    try { await fn(); load() } catch (e) { toast(`操作失败：${(e as Error).message}`, 'error') } finally { setBusy(false) }
  }

  const upload = (file: File, conflict: 'error' | 'replace') =>
    withBusy(async () => {
      try {
        await api.installPlugin(file, conflict)
        toast(`已安装插件：${file.name}`)
      } catch (e) {
        const err = e as Error & { status?: number; oldVersion?: string; newVersion?: string }
        if (err.status === 409) {
          const ok = await confirmAction({
            title: '插件已存在',
            message: `已安装 v${err.oldVersion}，新版本 v${err.newVersion}。是否升级覆盖？旧版本将保留备份可回滚。`,
            confirmText: '升级覆盖',
          })
          if (ok) await withBusy(() => api.installPlugin(file, 'replace').then(() => toast('已升级')))
        } else throw e
      }
    })

  const installURL = () => {
    if (!url.trim()) return
    void withBusy(async () => {
      try { const r = await api.installPluginURL(url.trim()); toast(`已安装：${r.name}`); setUrl('') }
      catch (e) {
        const err = e as Error & { status?: number; oldVersion?: string; newVersion?: string }
        if (err.status === 409) {
          const ok = await confirmAction({ title: '插件已存在', message: `已安装 v${err.oldVersion}，新版本 v${err.newVersion}。是否升级覆盖？`, confirmText: '升级覆盖' })
          if (ok) await api.installPluginURL(url.trim(), 'replace').then(() => { toast('已升级'); setUrl('') })
        } else throw e
      }
    })
  }

  return (
    <div className="plugins-panel">
      {isAdmin && <div className="plugins-actions">
        <input ref={fileRef} type="file" accept=".zip,application/zip" style={{ display: 'none' }}
          onChange={(e) => { const f = e.target.files?.[0]; if (f) void upload(f, 'error'); e.target.value = '' }} />
        <button className="btn primary" disabled={busy} onClick={() => fileRef.current?.click()}>
          <Icon name="plus" size={15} /> 上传插件 (.zip)
        </button>
        <button className="btn ghost" disabled={busy} onClick={() => setShowUrl((v) => !v)}>URL 拉取</button>
      </div>}
      {isAdmin && showUrl && <div className="plugins-url-row">
        <input className="inp" placeholder="插件 zip 地址（http/https）" value={url} onChange={(e) => setUrl(e.target.value)}
          onKeyDown={(e) => { if (e.key === 'Enter') installURL() }} />
        <button className="btn primary" disabled={busy || !url.trim()} onClick={installURL}>拉取安装</button>
      </div>}

      {/* 官方插件索引：一键安装（服务端按 sha256 校验） */}
      {index && index.plugins.length > 0 && <div className="plugin-index">
        <h4>官方插件</h4>
        <div className="plugin-index-list">
          {index.plugins.map((e) => {
            const installed = list?.some((p) => p.id === e.id)
            return (
              <div key={e.id} className="plugin-index-row">
                <div className="plugin-index-info">
                  <b>{e.name}</b> <span className="plugin-ver">v{e.version}</span>
                  <p className="page-sub">{e.description}</p>
                </div>
                <div className="plugin-row-actions">
                  {e.repo && <a className="btn ghost" href={e.repo} target="_blank" rel="noopener noreferrer" title="在 GitHub 查看插件详情"><Icon name="link" size={14} /> 详情</a>}
                  {e.builtin ? (
                    <span className="plugin-badge on">内置</span>
                  ) : isAdmin && (
                    <button className="btn ghost" disabled={busy || installed} title={installed ? '已安装' : '从官方源安装'}
                      onClick={() => void withBusy(async () => {
                        await api.installPluginURL(e.url)
                        toast(`已安装官方插件：${e.name}`)
                      })}>
                      {installed ? '已安装' : '一键安装'}
                    </button>
                  )}
                </div>
              </div>
            )
          })}
        </div>
      </div>}

      {list === null ? <p className="page-sub">加载中…</p> : list.length === 0 ? (
        <p className="page-sub">还没有安装外部插件。内置样式（经典/沉浸/极简/分栏/唱片/松鼠）始终可用。</p>
      ) : (
        <div className="plugins-grid">
          {list.map((p) => (
            <div key={p.id} className={`plugin-card ${p.enabled ? '' : 'is-disabled'}`}>
              <div className="plugin-card-head">
                <div className="plugin-card-title">
                  <b>{p.name}</b><span className="plugin-ver">v{p.version}</span>
                </div>
                <span className={`plugin-badge ${p.enabled ? 'on' : ''}`}>{p.enabled ? '已启用' : '已停用'}</span>
              </div>
              <p className="plugin-desc">{p.description || '（无描述）'}</p>
              <div className="plugin-meta">
                <span>作者：{p.author || '—'}</span><span>许可：{p.license || '—'}</span>
                <span>适用：{p.media === 'both' ? '音乐 / 有声书' : p.media === 'music' ? '音乐' : '有声书'}</span>
                <span>来源：{p.source === 'url' ? 'URL' : p.source === 'preinstall' ? '预装' : '本地上传'}</span>
              </div>
              <div className="plugin-actions">
                {(() => {
                  const repo = (p.manifest?.repo as string) || index?.plugins.find((e) => e.id === p.id)?.repo
                  return repo ? <a className="btn ghost" href={repo} target="_blank" rel="noopener noreferrer" title="在 GitHub 查看插件详情"><Icon name="link" size={14} /> 详情</a> : null
                })()}
                <button className="btn ghost" onClick={() => setConfigFor(configFor === p.id ? null : p.id)}>
                  <Icon name="settings" size={14} /> 配置
                </button>
                {isAdmin && <>
                  <button className="btn ghost" disabled={busy} onClick={() => void withBusy(() => api.setPluginEnabled(p.id, !p.enabled))}>
                    {p.enabled ? '停用' : '启用'}
                  </button>
                  {p.hasBackup && <button className="btn ghost" disabled={busy} title="回滚到升级前版本" onClick={() => void withBusy(() => api.rollbackPlugin(p.id))}>回滚</button>}
                  <button className="btn ghost plugin-uninstall" disabled={busy} onClick={() => void confirmAction({
                    title: '卸载插件', message: `卸载「${p.name}」？将删除插件文件，当前使用者会回到默认样式。`,
                    confirmText: '卸载', danger: true,
                  }).then((ok) => { if (ok) void withBusy(() => api.uninstallPlugin(p.id)) })}><Icon name="trash" size={14} /> 卸载</button>
                </>}
              </div>
              {configFor === p.id && <PluginConfig id={p.id} manifest={p.manifest} syncEnabled={syncEnabled} isAdmin={isAdmin} />}
            </div>
          ))}
        </div>
      )}
    </div>
  )
}

// 由 manifest.configSchema 生成配置表单；支持账号级同步（PLG-11）与管理员锁定（PLG-12）。
function PluginConfig({ id, manifest, syncEnabled, isAdmin }: {
  id: string; manifest?: Record<string, unknown>; syncEnabled: boolean; isAdmin: boolean
}) {
  const schema = (manifest?.configSchema || {}) as { properties?: Record<string, SchemaProp> }
  const props = schema.properties || {}
  const entries = Object.entries(props)
  const localKey = `sonrai:plugin:${id}`

  const [values, setValues] = useState<Record<string, unknown>>({})
  const [locked, setLocked] = useState<Record<string, unknown>>({})
  const [ready, setReady] = useState(false)

  const refresh = () => {
    if (syncEnabled) {
      void api.getPluginConfig(id).then((s) => {
        setValues(s.config); setLocked(s.locked); setReady(true)
      }).catch(() => { toast('加载配置失败', 'error'); setReady(true) })
    } else {
      let local: Record<string, unknown> = {}
      try { local = JSON.parse(localStorage.getItem(localKey) || '{}') } catch { /* ignore */ }
      setValues(local); setLocked({}); setReady(true)
    }
  }
  useEffect(refresh, [id, syncEnabled])

  const persist = async (next: Record<string, unknown>) => {
    setValues(next)
    if (syncEnabled) {
      try {
        const s = await api.putPluginConfig(id, next)
        setValues(s.config); setLocked(s.locked)
      } catch (e) { toast(`保存失败：${(e as Error).message}`, 'error'); return }
    } else {
      localStorage.setItem(localKey, JSON.stringify(next))
    }
    window.dispatchEvent(new CustomEvent('sonrai:plugin-config', { detail: { id, config: next } }))
    toast('配置已保存')
  }

  const importConfig = (file: File) => {
    void file.text().then(async (text) => {
      let obj: unknown
      try { obj = JSON.parse(text) } catch { toast('JSON 解析失败', 'error'); return }
      if (!obj || typeof obj !== 'object' || Array.isArray(obj)) { toast('配置需为 JSON 对象', 'error'); return }
      try {
        const s = syncEnabled ? await api.importPluginConfig(id, obj as Record<string, unknown>) : null
        if (s) { setValues(s.config); setLocked(s.locked); localStorage.setItem(localKey, JSON.stringify(s.config)) }
        else { localStorage.setItem(localKey, JSON.stringify(obj)); setValues(obj as Record<string, unknown>) }
        window.dispatchEvent(new CustomEvent('sonrai:plugin-config', { detail: { id, config: s ? s.config : obj } }))
        toast('配置已导入')
      } catch (e) { toast(`导入失败：${(e as Error).message}`, 'error') }
    })
  }

  const exportConfig = () => {
    const blob = new Blob([JSON.stringify(values, null, 2)], { type: 'application/json' })
    const a = document.createElement('a')
    a.href = URL.createObjectURL(blob); a.download = `sonrai-plugin-${id}.json`; a.click()
    URL.revokeObjectURL(a.href)
  }

  const lockField = async (name: string, lock: boolean) => {
    const value = values[name] ?? props[name]?.default
    try {
      if (lock) await api.lockPluginConfig(id, name, value)
      else await api.unlockPluginConfig(id, name)
      refresh(); toast(lock ? `已锁定「${name}」` : `已解锁「${name}」`)
    } catch (e) { toast(`操作失败：${(e as Error).message}`, 'error') }
  }

  if (!ready) return <p className="plugin-config-empty">配置加载中…</p>
  if (!entries.length) return <p className="plugin-config-empty">该插件无可配置项。</p>

  const field = ([name, prop]: [string, SchemaProp]) => {
    const v = values[name] ?? prop.default
    const isLocked = Object.prototype.hasOwnProperty.call(locked, name)
    return (
      <div className={`plugin-config-row ${isLocked ? 'is-locked' : ''}`} key={name}>
        <span>{prop.title || name}{isLocked && <small className="plugin-lock-tag">已锁定</small>}</span>
        <span className="plugin-config-field">
          {prop.enum ? (
            <select value={String(v ?? '')} disabled={isLocked} onChange={(e) => void persist({ ...values, [name]: e.target.value })}>
              {prop.enum.map((opt) => <option key={String(opt)} value={String(opt)}>{String(opt)}</option>)}
            </select>
          ) : prop.type === 'boolean' ? (
            <input type="checkbox" checked={!!v} disabled={isLocked} onChange={(e) => void persist({ ...values, [name]: e.target.checked })} />
          ) : prop.type === 'number' || prop.type === 'integer' ? (
            <input type="number" value={Number(v ?? 0)} min={prop.minimum} max={prop.maximum} step={prop.step ?? 1}
              disabled={isLocked} onChange={(e) => void persist({ ...values, [name]: Number(e.target.value) })} />
          ) : (
            <input type="text" value={String(v ?? '')} disabled={isLocked} onChange={(e) => void persist({ ...values, [name]: e.target.value })} />
          )}
          {isAdmin && <button className="plugin-lock-btn" title={isLocked ? '解除锁定' : '锁定为当前值（成员端只读）'}
            onClick={() => void lockField(name, !isLocked)}>{isLocked ? '解锁' : '锁定'}</button>}
        </span>
      </div>
    )
  }

  return (
    <div className="plugin-config">
      <div className="plugin-config-title">
        配置项 {syncEnabled ? <small className="plugin-sync-tag">账号同步</small> : <small className="plugin-sync-tag off">设备本地</small>}
      </div>
      {entries.map(field)}
      <div className="plugin-config-tools">
        <button className="btn ghost" onClick={() => {
          const defs: Record<string, unknown> = {}
          entries.forEach(([n, p]) => { defs[n] = p.default })
          void persist(defs)
        }}>恢复默认</button>
        <button className="btn ghost" onClick={exportConfig}>导出 JSON</button>
        <label className="btn ghost plugin-import-btn">导入 JSON
          <input type="file" accept=".json,application/json" style={{ display: 'none' }}
            onChange={(e) => { const f = e.target.files?.[0]; if (f) importConfig(f); e.target.value = '' }} />
        </label>
      </div>
    </div>
  )
}
