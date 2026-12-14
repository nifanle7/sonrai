// Package web 内嵌编译好的 Web 客户端（单二进制交付，DEP-01/04）。
// 构建流程：apps/web `vite build` → outDir 输出到 apps/web/dist，
// CI/打包时复制至 apps/server/web/dist/ 再 go build（见 Makefile）。
package web

import "embed"

//go:embed all:dist
var Dist embed.FS
