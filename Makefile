# Sonrai · 开发/构建入口
GO       ?= go
NPM      ?= npm
VERSION  ?= 0.3.0
LDFLAGS  := -s -w -X main.Version=$(VERSION)

.PHONY: all web server build run dev dev-fresh stop dev-web docker docker-run multiarch clean check-contrast test smoke

all: check-contrast build

web:                      ## 构建前端并同步进服务端 embed 目录
	cd apps/web && $(NPM) install && $(NPM) run build
	rm -rf apps/server/web/dist && mkdir -p apps/server/web/dist
	cp -R apps/web/dist/. apps/server/web/dist/

server:                   ## 构建单二进制（含内嵌前端）
	cd apps/server && CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o ../../bin/sonrai ./cmd/sonrai

build: web server

run: build                ## 本机跑（开发数据目录 ./data）
	SONRAI_DATA_DIR=./data ./bin/sonrai serve

dev:                      ## 一键本地运行（构建 + 启动 + 自动初始化 fixture 曲库）
	./scripts/dev.sh

dev-fresh:                ## 清空数据目录后重新初始化
	./scripts/dev.sh --fresh

stop:                     ## 停止本地实例
	./scripts/stop.sh

docker-run:               ## Docker 一键运行（构建镜像 + 挂载 fixture）
	./scripts/docker-run.sh

dev-web:                  ## 前端热更新（vite :5173 代理到 :4535 后端）
	cd apps/web && $(NPM) run dev

IMAGE ?= nifanle7/sonrai

docker:                   ## 当前架构镜像
	docker build -t $(IMAGE):$(VERSION) -t $(IMAGE):latest .

multiarch:                ## 三架构镜像（DEP-01，需 buildx）
	docker buildx build --platform linux/amd64,linux/arm64,linux/arm/v7 \
	  -t $(IMAGE):$(VERSION) -t $(IMAGE):latest --push .

check-contrast:          ## VIS-02③：主题 WCAG AA 对比度门禁
	node scripts/check-contrast.mjs

test:                    ## 全部 Go 单元/冒烟回归（含 Subsonic 端点冒烟）
	cd apps/server && go test ./...

smoke:                   ## 仅 Subsonic 冒烟回归
	cd apps/server && go test ./internal/subsonic/ -run TestSmokeSubsonic -v

clean:
	rm -rf bin apps/web/dist apps/server/web/dist
