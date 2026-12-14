// 歌词自动切换偏好（设备级，localStorage；默认均开启）。
// - autoOpenLyrics：切到有歌词的曲目时自动展开歌词页
// - autoCloseLyrics：切到无歌词的曲目时自动收起歌词模块
const KEY_OPEN = 'sonrai:autoOpenLyrics'
const KEY_CLOSE = 'sonrai:autoCloseLyrics'

function read(key: string): boolean {
  try {
    const v = localStorage.getItem(key)
    return v === null ? true : v === '1' // 默认 true
  } catch { return true }
}
function write(key: string, val: boolean) {
  try { localStorage.setItem(key, val ? '1' : '0') } catch { /* 隐私模式忽略 */ }
}

export const lyricsPrefs = {
  autoOpen: () => read(KEY_OPEN),
  autoClose: () => read(KEY_CLOSE),
  setAutoOpen: (v: boolean) => write(KEY_OPEN, v),
  setAutoClose: (v: boolean) => write(KEY_CLOSE, v),
}
