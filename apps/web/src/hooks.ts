import { useState } from 'react'

// BRS-02：按视图持久化排序偏好（localStorage），跨视图隔离。
export function usePersistentSort(key: string, initial = 'title') {
  const [sort, setSortState] = useState(() => localStorage.getItem(key) || initial)
  const setSort = (v: string) => { setSortState(v); localStorage.setItem(key, v) }
  return [sort, setSort] as const
}

// 排序值 → 后端参数（BRS-02 补全：播放次数/上次收听/剩余时长/完成度/系列序号）
export function sortParams(sort: string): { sortBy: string; order: string } {
  switch (sort) {
    case 'addedAt': return { sortBy: 'addedAt', order: 'desc' }
    case 'year': return { sortBy: 'year', order: 'desc' }
    case 'rating': return { sortBy: 'rating', order: 'desc' }
    case 'playCount': return { sortBy: 'playCount', order: 'desc' }
    case 'lastListened': return { sortBy: 'lastListened', order: 'desc' }
    case 'remainingSecs': return { sortBy: 'remainingSecs', order: 'asc' }
    case 'completion': return { sortBy: 'completion', order: 'desc' }
    case 'seriesPosition': return { sortBy: 'seriesPosition', order: 'asc' }
    default: return { sortBy: 'title', order: 'asc' }
  }
}
