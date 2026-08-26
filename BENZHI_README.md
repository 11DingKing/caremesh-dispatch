# BENZHI_README

这是一个使用 Go 与 SQLite 构建的现场服务编排后端，用于协调养老、医疗公共区域和公共场所中的机器人陪伴、引导、物资递送与巡检流程。

## 环境要求

- Go 1.24 或更高版本；模块为 `github.com/11DingKing/caremesh-dispatch`。
- 本地直接运行时需要可写的 SQLite 数据库路径，默认使用 `./caremesh.db`。
- Docker 构建支持 `linux/amd64` 与 `linux/arm64`，镜像内保留完整 Go 工具链。

## 标准构建、运行和测试命令

在仓库根目录或容器的 `/app` 目录执行：

```bash
# 编译
GOTOOLCHAIN=local go build ./...

# 启动真实后端入口
CAREMESH_ADDR=:8080 CAREMESH_DATABASE=./caremesh.db CAREMESH_SEED_DEMO=true GOTOOLCHAIN=local go run ./cmd/server

# 测试
GOTOOLCHAIN=local go test ./... -count=1
GOTOOLCHAIN=local go test -race ./... -count=1
GOTOOLCHAIN=local go vet ./...
```

服务启动后可访问 `http://localhost:8080/healthz` 检查存活状态，访问 `http://localhost:8080/readyz` 检查数据库和 migration 是否就绪。

## Docker 构建和进入容器

```bash
chmod +x build_benzhi_docker.sh
./build_benzhi_docker.sh caremesh-benzhi-amd64 linux/amd64
./build_benzhi_docker.sh caremesh-benzhi-arm64 linux/arm64
docker run -it caremesh-benzhi-amd64:latest
docker run -it --platform linux/arm64 caremesh-benzhi-arm64:latest
```

生产入口镜像使用仓库根目录的 `Dockerfile` 构建，默认运行 `/app/caremesh`；评测镜像使用 `benzhi.Dockerfile` 构建并默认进入 Bash，以便在同一源码和工具链环境中执行构建与测试。
