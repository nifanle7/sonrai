#!/usr/bin/env node
// 校验 package-lock.json 里的每个 tarball 在官方 npm registry 都真实存在。
//
// 背景：国内镜像（registry.npmmirror.com）上可能存在官方源尚未同步的版本
// （例如 @jridgewell/trace-mapping@0.3.41 只在镜像上存在，官方源最高 0.3.31）。
// 本地有 npm 缓存时 npm ci 会成功，但 GitHub Actions 的干净 runner 无缓存，
// 拉取该 tarball 会 404，导致构建在数十秒内失败且难以定位。
//
// 用法：node scripts/check-lock-registry.mjs
// 退出码 0 = 全部可用；1 = 有包在官方源缺失或 lock 指向了非官方源。
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { dirname, join } from 'node:path'

const REGISTRY = 'https://registry.npmjs.org'
const here = dirname(fileURLToPath(import.meta.url))
const lockPath = join(here, '..', 'apps', 'web', 'package-lock.json')

const lock = JSON.parse(readFileSync(lockPath, 'utf8'))

// 收集所有 tarball URL
const tarballs = new Map() // url -> 包名
for (const [pkgPath, meta] of Object.entries(lock.packages || {})) {
  const url = meta?.resolved
  if (!url || !url.startsWith('http')) continue
  tarballs.set(url, pkgPath.replace(/^node_modules\//, '') || pkgPath)
}

const foreign = [...tarballs.keys()].filter((u) => !u.startsWith(REGISTRY))
if (foreign.length) {
  console.error(`✗ lock 文件中有 ${foreign.length} 个 tarball 不指向官方源 ${REGISTRY}：`)
  for (const u of foreign.slice(0, 10)) console.error(`  ${u}`)
  console.error('\n这些包可能只在镜像源存在，GitHub Actions（干净 runner）会拉取失败。')
  console.error('修复：npm install --package-lock-only --registry=' + REGISTRY)
  process.exit(1)
}

// 逐个校验 tarball 是否可下载（HEAD 请求，失败即 404）
const failures = []
let checked = 0
for (const [url, name] of tarballs) {
  const file = url.slice(url.indexOf('/-/') + 3)
  // name 可能是嵌套路径（wrap-ansi/node_modules/string-width）或 scope 包（@babel/code-frame）。
  // 真实包名（用于 registry 元数据 URL）：scope 包取 @scope/pkg，其余取最后一段。
  const segments = name.split('/')
  const realName = segments[0].startsWith('@') ? segments.slice(0, 2).join('/') : segments.at(-1)
  // 短名（用于从 tarball 文件名提取版本）：scope 包去掉 @scope/ 前缀。
  const shortName = realName.startsWith('@') ? realName.split('/')[1] : realName
  const version = file.replace(`${shortName}-`, '').replace(/\.tgz$/, '')
  const metaUrl = `${REGISTRY}/${realName}`
  try {
    const res = await fetch(metaUrl)
    if (!res.ok) { failures.push(`${name}@${version} — registry 返回 ${res.status}`); continue }
    const meta = await res.json()
    if (!meta.versions?.[version]) {
      failures.push(`${name}@${version} — 官方源无此版本（最新 ${meta['dist-tags']?.latest}）`)
    }
    checked++
  } catch (e) {
    failures.push(`${name}@${version} — 请求失败：${e.message}`)
  }
}

if (failures.length) {
  console.error(`✗ ${failures.length}/${tarballs.size} 个包在官方源不可用：`)
  for (const f of failures) console.error(`  ${f}`)
  console.error('\n修复：删除 package-lock.json 后用官方源重新生成：')
  console.error('  npm install --package-lock-only --registry=' + REGISTRY)
  process.exit(1)
}

console.log(`✓ lock 文件校验通过：${checked} 个包在 ${REGISTRY} 均可获取`)
