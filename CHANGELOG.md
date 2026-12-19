# 更新日志

本项目遵循语义化版本。每个版本的变更记录在此文件。

## v0.3.8 — 插件系统与偏好账号化

本版本引入**播放样式插件系统**（含官方插件索引、插件模板与校验工具），并把菜单显隐、
首页模块等界面偏好改为**跟随账号存储**，同时完成一批首页/播放/设置体验优化与数据一致性修复。

### 重大改进

- **播放样式插件系统（PLG-01~16）**
  - 新增插件运行时：manifest 校验、能力白名单、沙箱化样式注入、配置 schema 表单、崩溃隔离与回退。
  - 服务端插件管理：上传 / URL 拉取（sha256 校验）、安装/启停/卸载/回滚、官方插件索引一键安装。
  - 官方插件索引：星河圣诞树（松鼠歌手暂不展示，开发中）。
  - 插件模板与校验脚本，便于开发者用独立仓库发布插件。
  - 设置页「插件」分区：安装、启停、配置、导入导出、账号级配置同步与管理员锁定；
    插件卡片新增「详情」按钮直达 GitHub 仓库。
  - 安装插件后若用户未显式选过样式，自动采用插件作为默认播放样式。

- **界面偏好账号化**：侧栏菜单显隐（`navHidden`）、首页模块配置（`homeModules`）改为存服务端用户偏好，
  登录/初始化/刷新时同步到本地，localStorage 仅作离线兜底；换设备、换浏览器、重新登录均保持一致。
  - 修复登录成功回调未同步服务端配置的问题（此前只在页面初次加载时同步）。

### 体验优化

- **首页**：缺省封面占位统一（渐变底 + 居中图标）、最近播放改为专辑卡片网格、
  今日推荐改为多列紧凑曲目列表、私人 FM 四入口、无播放时底部播放栏显示友好占位。
- **播放器**：白胶样式缺省封面居中修复、沉浸背景加深黑色占比、歌词页签常驻、
  播放栏空状态、移动端播放按钮裁切修复（调高 `--bar-h`）。
- **设置页**：按通用/音乐/有声书分区（每选项只出现一次）、删除活跃会话、精简说明文字、
  移除界面上的内部需求编号、扫描按钮即时反馈、曲库路径填写引导（真实路径 vs Docker 路径）、
  关于区块改用软件图标。
- **统计页**：分区过滤最近播放；修复 Facet 字段名导致的「未知时长」「294 本」文案错误；
  柱状图增加峰值标注与日期轴。

### 稳定性与正确性

- **陈旧文件清理**：全量扫描后清理磁盘上已不存在的媒体项，按 `collection_id` 精确重算统计，
  详情页加载时按实际曲目校正 `num_items/duration_sec`，修复搜索结果点击后详情页下半空白。
- **播放队列**：队尾续池失败回卷、单曲队列点下一曲先续池、上一曲/下一曲断言修正。
- **配置可靠性**：`applyUserPrefs` 统一三条登录路径的用户偏好同步；PWA 外壳缓存策略更新。

### 工程

- 新增 `.gitignore` 排除独立插件仓库骨架；Vite 开发代理透传 `X-Forwarded-Host` 以通过 CSRF 校验。
- README 更新：软件截图、开源与版权声明、联系方式。

## v0.3.7 — 心动模式、首页体验与镜像瘦身

本版本聚焦「听歌发现」与「首页/统计体验」：新增心动模式、重做首页推荐与私人 FM、
统一封面降级与下拉组件、完善设置分区与关于信息，并完成镜像大幅瘦身。

### 重大改进

- **心动模式（Heartbeat）**：新增播放器按钮（迷你条 + 全屏页），以红心曲目为锚点，
  交替穿插「同艺术家 → 同流派跨界 → 全局惊喜」的相似曲，构建无限发现队列；
  红心池一次拉取、续池轮转，重复曲目自动过滤。
- **首页推荐重做**：
  - 今日推荐改为多列紧凑曲目列表（宽屏 3~4 列），基于红心/最近播放种子，
    按日期固定当天列表，无红心时自动兜底到全局，保证始终有内容。
  - 私人 FM 升级为四种电台入口：红心电台 / 回忆电台 / 随机电台 / **心动模式**。
  - 最近播放改为专辑卡片网格，封面居中、缺省渐变占位统一。
  - 常听专辑、新书上架、系列书架等模块缺省封面样式统一。
- **设置与统计分区**：设置页拆为「通用 / 音乐 / 有声书」三个互斥分区，
  每个选项只出现一次；统计页同样分区，最近播放按内容类型过滤。
- **账号菜单与修改密码**：侧栏底部账号改为弹出菜单，新增「修改密码」对话框；
  设置页补充 Subsonic / OpenSubsonic 客户端使用 API Key 的说明。

### 体验优化

- **统一前端下拉组件**：替换全部 18 处浏览器原生 `<select>`，主题一致、支持键盘操作、
  点击外部关闭与视口自动翻转。
- **封面降级统一**：新增全局 `Artwork` 组件，封面缺失/加载失败时显示渐变占位，
  杜绝裂图；修复黑胶视图、沉浸样式、车机卡片等因替换组件导致的布局问题。
- **歌词按钮常驻**：播放器歌词页签始终保留，无歌词时点击可看到「此曲目暂无歌词」提示；
  无歌词自动收起仅在切歌探测完成时触发一次。
- **黑胶缺省封面居中**：修复占位图标偏移、沉浸背景黑色占比过低（加深遮罩）。
- **初始化向导**：允许不添加目录直接完成，之后再到设置页添加曲库。
- **布局收敛**：移除不适配新能源车大屏的独立「车机模式」，统一使用响应式标准布局；
  车机相关适配（MP3 强制、媒体会话歌词、方向盘按键）保留。
- **宽屏优化**：歌曲列表高度自适应填满可用区域，消除下方空白。

### 稳定性与正确性

- **文件移动/删除后自动清理**：全量扫描结束后清理磁盘上已不存在的陈旧媒体项，
  相同内容哈希的进度/书签/收藏/播放记录迁移到新路径；恢复播放队列时过滤幽灵条目，
  修复「切歌切着播不出来」「同一文件显示两遍」。
- **播放队列**：队尾续池失败时回卷队列开头而非停止；单曲队列点下一曲先续池，
  避免"切了还是同一首"。
- **车机天际屏**：封面改用免认证端点（系统 UI 不带浏览器 cookie）；
  标题先显示歌名、5 秒后切换为逐行歌词；无歌词时自动隐藏歌词模块（可开关）。
- **统计聚合**：后端新增歌手/专辑/曲目 Top 榜与音乐每日时长、年度音乐回顾字段；
  修复 Facet 字段名不一致导致的「未知时长」与「294 本」文案错误；
  柱状图增加峰值标注、日期轴与单位。

### 镜像与构建

- **镜像瘦身**：内置 FFmpeg 由 `apk add ffmpeg`（约 130MB，含大量视频/GPU 依赖）改为
  现成的 musl 静态二进制（shaka-project/static-ffmpeg-binaries `n7.1-2`，构建时固定
  SHA256 校验），保留 MP3 / Opus / AAC / FLAC 编码、atempo 倍速、concat 分章与封面抽取
  全部能力。镜像体积：amd64 148MB→105MB、arm64 132MB→81MB。
- **封面兼容**：精简 FFmpeg 不含 PNG 解码器，内嵌 PNG 封面抽取改为流拷贝回退
  （Go 侧 `image.Decode` 解析），保证 PNG/JPEG/GIF 封面均可用。
- **架构收敛**：官方镜像与裸二进制不再提供 `linux/arm/v7`，仅保留 `amd64 / arm64`。

## v0.3.6 — 第三方客户端兼容性与登录体系加固

本版本聚焦 Subsonic/OpenSubsonic 协议兼容性（音流 / Musiver 等客户端）、
登录凭据可靠性，以及首启向导在容器/NAS 环境的开箱体验。

### 重大改进

- **Subsonic token+salt 登录凭据不再因部署变化失效**
  原实现按数据目录绝对路径派生加密密钥，Docker 容器重建或挂载路径变化后，
  存量 `subsonic_secret` 无法解密，导致第三方客户端「密码正确却登录失败」且无任何日志。
  现在密钥持久化到数据库 `meta` 表（优先级：`SONRAI_SUBSONIC_SECRET` 环境变量 > 库内密钥），
  与容器生命周期、目录路径彻底解耦；解密失败会记录告警日志。
- **设置页新增「修改密码」**
  用户可自助改密（需验证旧密码），服务端同步刷新 Subsonic 凭据副本，
  音流等客户端用新密码即可登录——无需再在 docker-compose 里配置
  `SONRAI_SUBSONIC_USER/PASSWORD`。
- **设置页新增「第三方客户端无法登录？→ 修复登录」**
  存量凭据失效时，验证当前密码即可重写凭据副本，无需管理员介入。
- **支持 OpenSubsonic 标准 `apiKey` 参数**
  `?apiKey=<key>`（不带 `u`）或 `?t=<key>`（不带 `u`）均可用 API Key 认证。

### Subsonic / OpenSubsonic 兼容性

- 缺省返回 **XML**（属性式 `<subsonic-response status="ok">`），`f=json` 返回 JSON——
  修正此前始终返回 JSON 导致音流「response parse error」的问题。
- `getAlbum` 的曲目列表按规范**嵌套在 `<album>` 内**；`duration` 改为**整数秒**（XSD 要求）。
- `getOpenSubsonicExtensions` 免认证（规范要求公开访问）。
- 新增端点：`getCoverArt`（含 `ia-`/`al-` 两种 id 与封面回退）、
  `getLyricsBySongId`（`lyricsList/structuredLyrics` 结构）、经典 `getLyrics`、
  `getScanStatus`（真实曲目数 + Navidrome 风格 albumCount/artistCount/folderCount/lastScan）、
  `getPlaylists`/`getPlaylist`/`createPlaylist`/`updatePlaylist`/`deletePlaylist`
  （曲目元素名按规范使用 `<entry>`）、`getGenres`/`getSongsByGenre`/`getTopSongs`/
  `getRandomSongs`/`getSimilarSongs`、`getStatistics`、`getPlayQueue`/`savePlayQueue`/
  `reportPlayback`、`star`/`unstar`/`setRating`（响应带 `starred`/`userRating`）。
- `search3` 支持 `songOffset`/`albumOffset`/`artistOffset` 分页（此前每页返回同一批数据，
  导致音流无限滚动、曲目大量重复）；末页不再输出空 `<song/>` 元素（幽灵"未知时长"曲目）。
- 歌曲列表过滤掉有声书与伪艺术家（`_broadcast_` 等）；stream 支持 `timeOffset`
  与 `estimateContentLength`，修复起播进度条抖动。
- `getUser` 返回用户可访问的 `folder` 列表。

### 首启向导与 Web

- 首启向导简化为「创建管理员即可」：服务端自动识别已挂载的 `/music`、`/books`、
  `/audiobooks` 目录并扫描；未挂载的可稍后在设置里添加。
- 前端启动流程区分「网络不可达」与「未初始化」：更新/重启期间接口暂时不可达时重试而非误进首启向导；
  新增「无法连接服务器 → 重试」页面。
- **修复 API Key 生成后「复制」按钮无效**：局域网 HTTP 下 `navigator.clipboard` 不可用，
  新增 `clipboard.ts` 工具（`execCommand` 兜底），成功/失败都有明确提示；分享链接复制同样修复。

### 测试

- 新增 Subsonic 全端点冒烟测试（`smoke_test.go`，覆盖认证、格式协商、浏览、检索、歌单 CRUD、
  收藏评分、歌词、封面、串流、分页与统计），已加入 `make smoke` / `make test`。
- 新增 token 凭据持久化、自助修复、密钥优先级等单元测试（`token_test.go`）。

---

## v0.3.4 — 车机天际屏专辑封面修复

### 修复

- **车机天际屏不显示专辑封面（蔚来 ES8 等）**
  天际屏是独立显示设备，与车机大屏并行读取 Media Session 数据展示，不投屏网页。
  页面 DOM 里的封面一直正常，但系统 UI 拿到的 metadata 有两处缺陷，导致天际屏丢弃封面：

  - **artwork 声明尺寸与实际像素不符**：前端声明 `800x800`，而后端 `artwork-public`
    端点只识别 `small`/`medium`，`large` 被静默降级为 400px。系统 UI 按 `sizes` 选源，
    拿到放大后的模糊图，部分车机直接拒绝渲染。
    后端改用统一的 `artworkSize()`，`large` 现在真正返回 800×800；
    前端 `poster()` 也改为优先提供 `large`。

  - **album 字段恒为空字符串**：且歌词逐行更新时会重写整个 metadata 对象，
    把 album 再次清空。现已在播放器状态中记录专辑名（`playQueue` 等拿不到专辑名的路径
    走异步补全），歌词更新时保留 album 与 artwork。

- **专辑确实无封面时不再返回必然 404 的 URL**：
  `poster()` 现在接受 `hasArtwork`，无封面时返回空数组，系统 UI 回退到默认图标。

### 新增

- **封面访问诊断日志**：开启 `SONRAI_LOG_LEVEL=debug` 后，
  `artwork-public` 的每次请求会记录 `cid` / `size` / `user-agent`。
  用于确认车机媒体服务是否真的来拉取封面图片：
  - 日志**有**记录 → 车机确实请求了图片，问题在渲染环节
  - 日志**无**记录 → 车机未请求，问题在 Media Session 一侧

### 其它

- **默认镜像源改为 GHCR**（`ghcr.io/nifanle7/sonrai`）。
  实测国内网络访问 Docker Hub 官方源 `registry-1.docker.io` 常直接超时
  （`Client.Timeout exceeded while waiting for headers`），
  而 GHCR 直连通常正常。发布流水线仍然同时推送两个仓库。
  使用 Docker Hub 源时建议配合镜像加速前缀或 NAS 侧的 registry-mirrors 配置。
- **发布流水线不再掩盖 Docker Hub 问题**：镜像可达性校验中，Docker Hub 不可达
  现在会显式报错（此前只是 warning，会出现"流水线全绿但镜像拉不到"的情况）。
- 新增 `verify-registry.yml` 手动诊断工作流，可在 Actions 页一键确认
  两个 registry 上的镜像与 tag 是否真实存在。

---

## v0.3.3 — 修复 CI 依赖解析

- 根因：全局 `~/.npmrc` 把 npm 指向 `registry.npmmirror.com`，本地安装依赖时会把
  `package-lock.json` 里全部 116 个 `resolved` 改写为国内地址，GitHub Actions 的境外
  runner 拉取超时，导致 web 构建与镜像构建连锁失败。
- 用官方源重新生成 lock 文件；新增 `apps/web/.npmrc` 锁定官方 registry，
  防止本地安装再次改写；CI / Release 的 `npm ci` 显式指定 registry。
- 修复 Docker Hub 推送条件判断（`continue-on-error` 的 Action 步骤须用 `conclusion`
  而非 `outcome`）。

---

## v0.3.1 — 启用 Docker Hub 发布

- 镜像推送拆分为两个独立步骤：GHCR（必需，使用内置 `GITHUB_TOKEN`）与
  Docker Hub（best-effort，使用 `DOCKERHUB_USERNAME` / `DOCKERHUB_TOKEN`）。
  Docker Hub 登录失败不再阻断 GHCR 发布。
- 发布后校验两个 registry 的镜像是否可达。

---

## v0.3.0 — Subsonic API 扩展 + 主题系统

- **Subsonic / OpenSubsonic**：新增 `token+salt`(md5) 登录、XML 响应格式、
  歌单管理与 `getUser`、`getLyricsBySongId` 歌词扩展、`star`/`unstar`/`setRating`
  收藏评分、流派/随机/统计端点；补齐未实现端点，避免落到 SPA 首页导致客户端解析失败。
- **前端**：主题系统与主题色同步；抽取 `Artwork` / `Select` / `feedback` 组件；
  设置页与各视图改进。
- **工程**：单元测试与调试脚本不随源码发布（`.gitignore` / `.git/info/exclude` /
  `.dockerignore` 三层隔离）；Windows 构建支持（按构建标签拆分 `syscall.Statfs`）。

---

## v0.2.0 — 首次公开发布

- M0 / M1 / M2 全部交付：扫描入库、串流播放、有声书章节合成与跨文件 seek、
  断点续听、歌单与智能歌单、歌词、队列面板、文件监听与轮询降级、PWA、
  分享链接、车机布局、首启向导、Docker 部署。
- 发布工程：AGPL-3.0 全文、CI（编译检查 + 前端构建 + 镜像冒烟）、
  多架构镜像（amd64 / arm64）、跨平台二进制与校验和。
