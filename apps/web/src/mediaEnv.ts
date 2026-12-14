// 车机环境检测与媒体格式能力探测（CAR-01 / CAR-06 / PLA-01）。
// 被 player.ts 使用；独立于布局模块，避免循环依赖。
//
// 蔚来 ES8 车机浏览器（定制 Chromium/WebView）特点：
//  - 宽横屏 + 粗指针 + 无 hover（满足 CAR-01 自动识别）
//  - canPlayType() 常返回 "" 或 "maybe"，即使实际不支持 Opus/Ogg
//  - 媒体会话由车机系统接管，方向盘媒体键通过 Media Session action 路由
// 因此车机场景强制 MP3（最广泛兼容），不依赖 canPlayType 的保守结果。

export function isCarEnvironment(): boolean {
  try {
    const ua = navigator.userAgent || ''
    if (/Automotive|AndroidAuto|CarPlay|carplay|NIO|蔚来|ES8|ES6|ET7|ET5/i.test(ua)) return true
    const coarse = typeof matchMedia === 'function' && matchMedia('(pointer: coarse)').matches
    const noHover = typeof matchMedia === 'function' && !matchMedia('(hover: hover)').matches
    const w = window.innerWidth, h = window.innerHeight
    const landscapeWide = w >= 800 && h >= 380 && w / h >= 1.6
    return landscapeWide && !!coarse && !!noHover
  } catch {
    return false
  }
}

// canPlayType 的可靠答案只有 "probably"/"maybe"；"" 表示明确不支持。
// 车机 webview 常对 opus 返回 "maybe" 但实际解不了，故车机不采信 opus。
export function probeFormat(a: HTMLAudioElement): { mp3: boolean; m4a: boolean; opus: boolean; car: boolean } {
  const car = isCarEnvironment()
  const mp3 = a.canPlayType('audio/mpeg') !== ''
  const m4a = a.canPlayType('audio/mp4; codecs="mp4a.40.2"') !== ''
  const opus = !car && a.canPlayType('audio/ogg; codecs="opus"') === 'probably' // 车机禁用 opus；非车机只信 probably
  return { mp3, m4a, opus, car }
}
