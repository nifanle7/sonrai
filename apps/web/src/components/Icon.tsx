import type { SVGProps } from 'react'

// 全站 SVG 图标库：取代 emoji，统一 currentColor / 24×24 视口（VIS 规范）。
// 用法：<Icon name="play" size={20} />
export type IconName =
  | 'home' | 'search' | 'music' | 'book' | 'playlist' | 'stats' | 'users' | 'settings' | 'car' | 'logout' | 'user'
  | 'play' | 'pause' | 'prev' | 'next' | 'back' | 'forward' | 'volume' | 'mute' | 'heart'
  | 'chevron' | 'style' | 'theater' | 'close' | 'share' | 'download' | 'sparkle' | 'link' | 'plus' | 'check'
  | 'note' | 'disc' | 'clock' | 'moon' | 'warning' | 'random' | 'grid' | 'list' | 'vinyl' | 'shuffle'
  | 'lyrics' | 'queue' | 'album' | 'chapter' | 'more' | 'arrow' | 'sort' | 'edit' | 'trash' | 'folder' | 'repeat' | 'headphones' | 'up' | 'down' | 'star' | 'heartbeat'
  | 'expand' | 'exit' | 'restart'
  | 'layout-classic' | 'layout-immersive' | 'layout-minimal' | 'layout-split' | 'vinyl-disc'

export interface IconProps extends Omit<SVGProps<SVGSVGElement>, 'name'> {
  name: IconName
  size?: number
  filled?: boolean
}

// 每个图标定义为 path 元素集合（stroke 风格）；filled=true 时部分图标切换为填充。
const PATHS: Record<IconName, (filled: boolean) => React.ReactNode> = {
  home: (f) => <path d="M3 10.5 12 3l9 7.5M5 9.5V21h14V9.5M9.5 21v-6.5h5V21" fill={f ? 'currentColor' : 'none'} />,
  search: () => <><circle cx="11" cy="11" r="7" /><path d="m20 20-3.5-3.5" /></>,
  music: () => <><path d="M9 18V5l11-2v13" /><circle cx="6" cy="18" r="3" /><circle cx="17" cy="16" r="3" /></>,
  book: () => <><path d="M4 4.5A2.5 2.5 0 0 1 6.5 2H20v18H6.5A2.5 2.5 0 0 0 4 22z" /><path d="M4 19.5A2.5 2.5 0 0 1 6.5 17H20" /></>,
  playlist: () => <><path d="M4 6h11M4 11h11M4 16h7" /><circle cx="17" cy="16" r="3" /><path d="M20 16V7l-3 1" /></>,
  stats: () => <><path d="M4 20V10M10 20V4M16 20v-7M22 20H2" /></>,
  users: () => <><circle cx="9" cy="8" r="3" /><path d="M3 20c0-3.3 2.7-5 6-5s6 1.7 6 5" /><path d="M16 5.5a3 3 0 0 1 0 5.5M18 15c2 .7 3 2.3 3 5" /></>,
  // 齿轮（lucide 风格）：圆心 + 8 个分明齿，19px 下也清晰可辨
  settings: () => (
    <>
      <circle cx="12" cy="12" r="3" />
      <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 0 1 0 2.83 2 2 0 0 1-2.83 0l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-2 2 2 2 0 0 1-2-2v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 0 1-2.83 0 2 2 0 0 1 0-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1-2-2 2 2 0 0 1 2-2h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 0 1 0-2.83 2 2 0 0 1 2.83 0l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 2-2 2 2 0 0 1 2 2v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 0 1 2.83 0 2 2 0 0 1 0 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 2 2 2 2 0 0 1-2 2h-.09a1.65 1.65 0 0 0-1.51 1z" />
    </>
  ),
  car: () => <><path d="M3 13 5 6h14l2 7M3 13v5h2v-2h14v2h2v-5M3 13h18" /><circle cx="7" cy="16" r="1" /><circle cx="17" cy="16" r="1" /></>,
  logout: () => <><path d="M10 4H5a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h5" /><path d="M14 8l4 4-4 4M18 12H9" /></>,
  user: (f) => <><circle cx="12" cy="8" r="4" fill={f ? 'currentColor' : 'none'} /><path d="M4 21c0-4 3.6-6 8-6s8 2 8 6" /></>,
  play: (f) => <path d="M8 5.5v13l11-6.5z" fill={f ? 'currentColor' : 'none'} strokeLinejoin="round" />,
  pause: (f) => <><rect x="6" y="5" width="4" height="14" rx="1" fill={f ? 'currentColor' : 'none'} /><rect x="14" y="5" width="4" height="14" rx="1" fill={f ? 'currentColor' : 'none'} /></>,
  prev: (f) => <><path d="M6 5v14" /><path d="M19 5.5v13L9 12z" fill={f ? 'currentColor' : 'none'} strokeLinejoin="round" /></>,
  next: (f) => <><path d="M18 5v14" /><path d="M5 5.5v13L15 12z" fill={f ? 'currentColor' : 'none'} strokeLinejoin="round" /></>,
  back: () => <><path d="M4 12a8 8 0 1 0 3-6.2" /><path d="M4 4v5h5" /><path d="M12 8v4l3 2" /></>,
  forward: () => <><path d="M20 12a8 8 0 1 1-3-6.2" /><path d="M20 4v5h-5" /><path d="M12 8v4l3 2" /></>,
  volume: () => <><path d="M4 9v6h4l5 4V5L8 9z" /><path d="M16 9a4 4 0 0 1 0 6M18.5 6.5a8 8 0 0 1 0 11" /></>,
  mute: () => <><path d="M4 9v6h4l5 4V5L8 9z" /><path d="m17 9 5 6M22 9l-5 6" /></>,
  heart: (f) => <path d="M12 20s-8-4.7-8-10a4.5 4.5 0 0 1 8-2.8A4.5 4.5 0 0 1 20 10c0 5.3-8 10-8 10z" fill={f ? 'currentColor' : 'none'} strokeLinejoin="round" />,
  // 心动模式：心电图脉冲线（区别于收藏红心，一眼可辨）
  heartbeat: (f) => <><path d="M2 12h4l2.2-5 3.4 10 2.6-7 1.8 2H22" fill="none" strokeLinejoin="round" strokeLinecap="round" /></>,
  chevron: () => <path d="m6 9 6 6 6-6" />,
  style: () => <><rect x="3" y="3" width="7" height="7" rx="1" /><rect x="14" y="3" width="7" height="7" rx="1" /><rect x="3" y="14" width="7" height="7" rx="1" /><rect x="14" y="14" width="7" height="7" rx="1" /></>,
  theater: () => <><path d="M8 3H3v5M16 3h5v5M8 21H3v-5M16 21h5v-5" /></>,
  close: () => <path d="M6 6l12 12M18 6 6 18" />,
  share: () => <><circle cx="18" cy="5" r="3" /><circle cx="6" cy="12" r="3" /><circle cx="18" cy="19" r="3" /><path d="m8.6 10.5 6.8-4M8.6 13.5l6.8 4" /></>,
  download: () => <><path d="M12 3v12m0 0 4-4m-4 4-4-4" /><path d="M4 17v3h16v-3" /></>,
  sparkle: () => <><path d="M12 2.5 13.7 9l6.3 1.7-6.3 1.7L12 19l-1.7-6.6L4 10.7 10.3 9z" /><path d="M19 3v3M17.5 4.5h3" /></>,
  link: () => <><path d="M10 14a4 4 0 0 0 6 .5l3-3a4 4 0 0 0-5.7-5.7L11.5 8" /><path d="M14 10a4 4 0 0 0-6-.5l-3 3a4 4 0 0 0 5.7 5.7l1.8-1.5" /></>,
  plus: () => <path d="M12 5v14M5 12h14" />,
  check: () => <path d="m5 12 4 4L19 6" />,
  note: () => <><path d="M9 18V5l11-2v13" /><circle cx="6" cy="18" r="3" /><circle cx="17" cy="16" r="3" /></>,
  disc: () => <><circle cx="12" cy="12" r="9" /><circle cx="12" cy="12" r="3" /><path d="M12 3a9 9 0 0 1 9 9" /></>,
  clock: () => <><circle cx="12" cy="12" r="9" /><path d="M12 7v5l3 2" /></>,
  moon: () => <path d="M20 14.5A8.5 8.5 0 0 1 9.5 4 8.5 8.5 0 1 0 20 14.5z" />,
  warning: () => <><path d="M12 3 2 20h20z" /><path d="M12 9v5M12 17h.01" /></>,
  random: () => <><path d="M3 6h4l10 12h4M3 18h4l3-4M14 10l3-4h4" /><path d="m18 4 3 2-3 2M18 16l3 2-3 2" /></>,
  grid: () => <><rect x="3" y="3" width="7" height="7" rx="1" /><rect x="14" y="3" width="7" height="7" rx="1" /><rect x="3" y="14" width="7" height="7" rx="1" /><rect x="14" y="14" width="7" height="7" rx="1" /></>,
  list: () => <><path d="M8 6h13M8 12h13M8 18h13" /><circle cx="3.5" cy="6" r="1" /><circle cx="3.5" cy="12" r="1" /><circle cx="3.5" cy="18" r="1" /></>,
  vinyl: () => <><circle cx="12" cy="12" r="9" /><circle cx="12" cy="12" r="2.5" /><path d="M12 3a9 9 0 0 1 9 9M12 21a9 9 0 0 1-9-9" /></>,
  shuffle: () => <><path d="M3 6h4l10 12h4M3 18h4l3-4M14 10l3-4h4" /><path d="m18 4 3 2-3 2M18 16l3 2-3 2" /></>,
  lyrics: () => <><path d="M4 5h16M4 10h12M4 15h16M4 20h9" /></>,
  queue: () => <><path d="M4 6h13M4 12h13M4 18h9" /><path d="M18 14v6l4-3z" /></>,
  album: () => <><rect x="3" y="3" width="18" height="18" rx="2" /><circle cx="12" cy="12" r="4" /></>,
  chapter: () => <><path d="M4 4h16v16H4z" /><path d="M8 8h8M8 12h8M8 16h5" /></>,
  more: () => <><circle cx="5" cy="12" r="1.5" /><circle cx="12" cy="12" r="1.5" /><circle cx="19" cy="12" r="1.5" /></>,
  arrow: () => <path d="M5 12h14m0 0-5-5m5 5-5 5" />,
  sort: () => <><path d="M4 7h16M7 12h10M10 17h4" /></>,
  edit: () => <><path d="m4 20 4-1 11-11-3-3L5 16z" /><path d="m14 6 3 3" /></>,
  trash: () => <><path d="M4 7h16M9 7V4h6v3M6 7l1 14h10l1-14" /><path d="M10 11v6M14 11v6" /></>,
  folder: () => <path d="M3 6h6l2 3h10v11H3z" />,
  repeat: () => <><path d="M4 9V7a3 3 0 0 1 3-3h11l-2.5-2.5M20 15v2a3 3 0 0 1-3 3H6l2.5 2.5" /><path d="m17 2 3 2-3 2M7 20l-3 2 3 2" /></>,
  headphones: () => <><path d="M4 14v-2a8 8 0 0 1 16 0v2" /><rect x="2" y="14" width="4" height="6" rx="1" /><rect x="18" y="14" width="4" height="6" rx="1" /></>,
  up: () => <path d="m6 15 6-6 6 6" />,
  down: () => <path d="m6 9 6 6 6-6" />,
  star: (f) => <path d="m12 2.5 2.9 6 6.6.9-4.8 4.6 1.2 6.5L12 17.4l-5.9 3.1 1.2-6.5-4.8-4.6 6.6-.9z" fill={f ? 'currentColor' : 'none'} strokeLinejoin="round" />,
  expand: () => <><path d="M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5" /><path d="m4 4 6 6m10-6-6 6M4 20l6-6m10 6-6-6" /></>,
  exit: () => <><path d="M14 4H6a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h8" /><path d="M18 8l4 4-4 4M22 12H10" /></>,
  restart: () => <><path d="M4 11a8 8 0 1 1 3 6.2" /><path d="M4 4v5h5" /><path d="M12 8v4l3 2" /></>,
  'layout-classic': () => <><rect x="3" y="4" width="8" height="16" rx="1.5" /><path d="M14 7h7M14 11h7M14 15h5" /></>,
  'layout-immersive': () => <><circle cx="12" cy="12" r="9" /><circle cx="12" cy="12" r="3.5" /><path d="M12 3v3M12 18v3M3 12h3M18 12h3" /></>,
  'layout-minimal': () => <><path d="M5 7h14M5 12h14M5 17h9" /></>,
  'layout-split': () => <><rect x="3" y="4" width="8" height="16" rx="1.5" /><rect x="13" y="4" width="8" height="16" rx="1.5" /></>,
  'vinyl-disc': () => <><circle cx="12" cy="12" r="9" /><circle cx="12" cy="12" r="2.5" /><path d="M12 3a9 9 0 0 1 9 9" /></>,
}

export default function Icon({ name, size = 20, filled = false, ...rest }: IconProps) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.8}
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
      {...rest}
    >
      {PATHS[name](filled)}
    </svg>
  )
}
