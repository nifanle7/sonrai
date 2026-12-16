# 更新日志

本项目遵循语义化版本。每个版本的变更记录在此文件。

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
  多架构镜像（amd64 / arm64 / armv7）、跨平台二进制与校验和。
