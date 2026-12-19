# Sonrai 播放样式插件模板

复制本模板创建你自己的插件仓库：改 `manifest.json` 的 id/name/version，改 `src/entry.ts`，推送到 GitHub 并打 `v<version>` tag，CI 会自动编译、校验、打包并发布 Release。

## 目录结构

```
├── manifest.json         # 插件清单（宿主读取）
├── src/entry.ts          # 源码（TypeScript）
├── src/types.ts          # SDK 类型副本（自包含，不依赖主库）
├── tsconfig.json
├── package.json
├── style.css             # 样式（loader 自动注入）
├── assets/               # 可选资源
├── scripts/{build,validate,package}.mjs
└── .github/workflows/release.yml   # 打 tag 自动发 Release
```

## 本地开发

```bash
npm install
npm run build          # src/entry.ts → dist/entry.js
npm run validate       # 校验 manifest
npm run package        # 生成 dist/<id>-<version>.zip
```

`dist/` 是编译产物，不入库（已 .gitignore）；Release 只上传 zip 附件。
完整 Context API 见 Sonrai 文档 `docs/PLUGIN-DEV-GUIDE.md`。
