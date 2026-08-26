# CareMesh Dispatch

CareMesh Dispatch 是面向养老机构、医疗设施公共区域及公共服务场所的机器人现场服务编排后端。它协调陪伴、引导、物资递送和巡检请求，并让监护人、照护人员、调度员、现场值守人员与维护人员在统一授权、风险和审计边界内协作。系统不处理挂号、问诊、处方或诊疗决策。

## 核心能力

- 服务端会话登录、撤销、过期和多角色授权。
- 请求从授权、风险分级、排队、设备分派、到场、执行、接管、复核到归档的状态流。
- SQLite 真实迁移、事务、版本并发控制、幂等和重启恢复。
- 设备、受限区域、充电位和时间窗冲突的资源裁决。
- 可取消的后台重排、补偿、重试、死信和人工升级。
- 敏感访问、越权尝试、接管和每次状态变化的持久化审计。

## 本地运行

需要 Go 1.24 或更高版本。

```bash
cp .env.example .env
CAREMESH_SEED_DEMO=true go run ./cmd/server
curl http://localhost:8080/healthz
curl http://localhost:8080/readyz
```

只有显式设置 `CAREMESH_SEED_DEMO=true` 时，首次启动才会写入开发种子账号；生产默认不创建固定账号。演示密码均为 `caremesh-dev-password1`：`guardian@example.test`、`dispatcher@example.test`、`attendant@example.test` 和 `maintainer@example.test`。

## 验证

```bash
go test ./... -count=1
go test -race ./... -count=1
go vet ./...
go build ./...
```

## Docker

```bash
docker build -t caremesh-dispatch .
docker run --rm -p 8080:8080 -v caremesh-data:/data caremesh-dispatch
```
