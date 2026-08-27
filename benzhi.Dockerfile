# 官方 Go 镜像，自带与 go.mod 匹配的完整工具链
FROM golang:1.24-bookworm

WORKDIR /app

# 先复制真实存在的依赖文件并下载依赖，保证容器内可以离线构建和测试
COPY go.mod go.sum ./
RUN GOTOOLCHAIN=local go mod download

# 复制完整项目；真实服务入口位于 ./cmd/server
COPY . .

# 预编译所有生产 package，并把编译缓存和依赖留在评测镜像内
RUN GOTOOLCHAIN=local go build ./...

CMD ["bash"]
