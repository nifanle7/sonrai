import { useEffect, useState } from 'react'
import { api, type EnrichResult } from '../api'
import Icon from './Icon'

// 元数据刮削面板（LIB-06/10、ABD-14）。
// 隐私承诺：默认关闭、零外部请求；开启后结果只写服务端库，不写回用户文件。
type Status = Awaited<ReturnType<typeof api.enrichStatus>>

export default function EnrichPanel() {
  const [st, setSt] = useState<Status | null>(null)
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState('')
  const [results, setResults] = useState<EnrichResult[] | null>(null)
  const [scope, setScope] = useState<'all' | 'music' | 'audiobook'>('all')

  const reload = () => void api.enrichStatus().then(setSt).catch(() => {})
  useEffect(reload, [])

  const toggle = async (next: boolean) => {
    setBusy(true); setMsg('')
    try {
      const r = await api.setEnrichSettings({ enabled: next })
      setSt((cur) => cur ? { ...cur, ...r } : cur)
      setMsg(next ? '已开启刮削：现在会向所选提供方发起外部请求' : '已关闭刮削：恢复零外部请求')
    } catch (e) { setMsg(`操作失败：${(e as Error).message}`) } finally { setBusy(false) }
  }

  const setProvider = async (key: 'musicProvider' | 'bookProvider', value: string) => {
    try {
      const r = await api.setEnrichSettings({ [key]: value })
      setSt((cur) => cur ? { ...cur, ...r } : cur)
    } catch { /* ignore */ }
  }

  const runBatch = async () => {
    setBusy(true); setMsg(''); setResults(null)
    try {
      const r = await api.enrichBatch({
        contentType: scope === 'all' ? undefined : scope,
        onlyMissing: true,
        limit: 10,
      })
      setResults(r.results)
      const ok = r.results.filter((x) => x.matched).length
      setMsg(`已处理 ${r.processed} 项，成功匹配 ${ok} 项（封面保存 ${r.results.filter((x) => x.coverSaved).length} 张）`)
      reload()
    } catch (e) { setMsg(`批量刮削失败：${(e as Error).message}`) } finally { setBusy(false) }
  }

  if (!st) return null

  return (
    <section className="shelf">
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 12, flexWrap: 'wrap' }}>
        <div>
          <h3 style={{ margin: 0 }}>元数据刮削</h3>
          <p className="page-sub" style={{ margin: '4px 0 0' }}>
            从 MusicBrainz / OpenLibrary 补全封面、年份、简介、出版信息（LIB-06/10、ABD-14）
          </p>
        </div>
        <button className={`btn ${st.enabled ? 'ghost' : 'primary'}`} disabled={busy} onClick={() => void toggle(!st.enabled)}>
          {st.enabled ? '● 已开启（点击关闭）' : '○ 已关闭（点击开启）'}
        </button>
      </div>

      <div className="enrich-stat-row">
        <span className="chip">曲库总数 {st.total}</span>
        <span className="chip">已刮削 {st.enriched}</span>
        <span className="chip">缺封面 {st.missingCover}</span>
      </div>

      <div className="enrich-opts">
        <label>音乐源
          <select className="inp" value={st.musicProvider} onChange={(e) => void setProvider('musicProvider', e.target.value)}>
            <option value="musicbrainz">MusicBrainz + Cover Art Archive</option>
            <option value="off">关闭</option>
          </select>
        </label>
        <label>有声书源
          <select className="inp" value={st.bookProvider} onChange={(e) => void setProvider('bookProvider', e.target.value)}>
            <option value="openlibrary">OpenLibrary</option>
            <option value="off">关闭</option>
          </select>
        </label>
        <label>范围
          <select className="inp" value={scope} onChange={(e) => setScope(e.target.value as typeof scope)}>
            <option value="all">全部</option>
            <option value="music">仅音乐</option>
            <option value="audiobook">仅有声书</option>
          </select>
        </label>
        <button className="btn ghost" disabled={busy || !st.enabled} onClick={() => void runBatch()} style={{ alignSelf: 'end' }}>
          {busy ? '刮削中（每秒 ≤1 次请求）…' : '批量刮削缺失项'}
        </button>
      </div>

      <p className="page-sub" style={{ marginTop: 10 }}>
        <strong>隐私与边界：</strong>默认关闭且零外部请求（USR-06）；结果只写服务端库，<strong>不修改你的音频文件</strong>（ABD-21）；
        只填空缺字段、不覆盖已有标签（LIB-03）；下载封面受限速约束。也可在单条专辑/书详情页点「刮削」。
      </p>

      {msg && <div className="form-err" style={{ marginTop: 10 }}>{msg}</div>}
      {results && (
        <div className="enrich-results">
          {results.map((r) => (
            <div key={r.collectionId} className="enrich-result-row">
              <span className="enrich-result-title">{r.title}</span>
              {r.matched
                ? <span className="chip" style={{ background: 'var(--accent)', color: 'var(--on-accent, #fff)' }}>
                    <Icon name="check" size={12} /> {r.provider} {Math.round((r.confidence || 0) * 100)}%
                  </span>
                : <span className="chip" style={{ color: 'var(--text-3)' }}>{r.error || '未匹配'}</span>}
              {r.fieldsFilled && r.fieldsFilled.length > 0 && (
                <span className="chapter-state">补全：{r.fieldsFilled.join('、')}{r.coverSaved ? '、封面' : ''}</span>
              )}
            </div>
          ))}
        </div>
      )}
    </section>
  )
}
