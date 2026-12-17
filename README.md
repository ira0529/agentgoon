# agentgoon 演示（Linux agent + 控制器）

一个最小化的命令控制演示，用于受控实验环境。agent 从配置的控制器轮询任务，在 `/bin/sh -c` 中执行命令，并把输出回传。

## 文件

- `agent/`：Go 编写的客户端源码，默认连接 `http://10.152.108.26:9444`
- `server/`：Go 编写的控制器源码，HTTP API + 交互式终端
- `bin/agentgoon-agent-linux-amd64`：Linux x86-64 静态二进制
- `bin/agentgoon-agent-linux-arm64`：Linux ARM64 静态二进制
- `bin/agentgoon-server-darwin-arm64`：macOS arm64 控制器二进制
- `Makefile`：本地构建命令

## 协议

| 方法 | 路径 | 用途 |
| --- | --- | --- |
| `GET` | `/api/task` | agent 轮询任务；无任务返回 `204` |
| `POST` | `/api/result` | agent 提交执行结果 JSON |
| `GET` | `/api/status` | 查看队列和待打印结果数量 |

任务示例：

```json
{"id":"t1","command":"uname -a","timeout_s":60}
```

结果示例：

```json
{"id":"t1","host":"worker-1","os":"linux","arch":"amd64","output":"Linux worker-1\n","exit_code":0,"completed_at":"2026-12-17T09:00:00Z"}
```

## 快速运行

在控制器主机上监听所有网卡：

```bash
./bin/agentgoon-server-darwin-arm64 -listen 0.0.0.0:9444
```

终端启动后直接输入命令，例如：

```text
uname -a
id
```

在 Linux 目标上：

```bash
chmod +x agentgoon-agent-linux-amd64
./agentgoon-agent-linux-amd64
```

默认服务器是 `http://10.152.108.26:9444`。也可以显式指定：

```bash
./agentgoon-agent-linux-amd64 -server http://10.152.108.26:9444 -poll 3
```

控制器需要监听 `10.152.108.26:9444`，且目标机器能路由到该地址。

## 本地构建

需要 Go 1.23 或更高版本：

```bash
make build
```

手动执行：

```bash
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o bin/agentgoon-agent-linux-amd64 ./agent
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o bin/agentgoon-agent-linux-arm64 ./agent
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o bin/agentgoon-server-darwin-arm64 ./server
```

## 说明

- 客户端使用纯 HTTP，加入代理环境变量时 Go 默认会遵循 `HTTP_PROXY`。
- 没有身份认证、重放保护或加密；应在隔离的实验网络中运行，不要直接暴露到不可信网络。
- 控制器任务队列只在内存中，重启后丢失。
- 输出上限默认每个任务 256 KiB，由 agent 的 `-max-output` 控制。
