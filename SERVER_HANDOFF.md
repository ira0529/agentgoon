# AgentGoon Server 使用交接文档

## 1. 当前部署信息

| 项目 | 值 |
| --- | --- |
| 公网主机 | `8.133.17.171` |
| SSH 用户 | `root` |
| SSH 私钥 | `/Users/admin/.ssh/id_ed25519` |
| Controller 端口 | `9445` |
| 公网访问地址 | `http://8.133.17.171:9445` |
| Server 二进制 | `/opt/agentgoon-server-linux-amd64` |
| Server 日志 | `/tmp/agentgoon-server.log` |
| Server PID 文件 | `/tmp/agentgoon-server.pid` |
| 当前 Agent 下载地址 | `http://8.133.17.171:8000/releases/1.0.0/agentgoon-linux-amd64` |

登录服务器：

```bash
ssh -i /Users/admin/.ssh/id_ed25519 root@8.133.17.171
```

## 2. Server 状态检查

### 2.1 查看进程

```bash
ssh -i /Users/admin/.ssh/id_ed25519 root@8.133.17.171 \
  'ps -ef | grep "[a]gentgoon-server"'
```

### 2.2 查看监听端口

```bash
ssh -i /Users/admin/.ssh/id_ed25519 root@8.133.17.171 \
  'ss -lntp | grep 9445'
```

### 2.3 查看 HTTP 状态

```bash
curl -s http://8.133.17.171:9445/api/status
```

返回示例：

```json
{"queue":0,"results":0}
```

字段说明：

```text
queue   等待 Agent 领取的任务数量
results 已提交但尚未被打印的结果数量
```

### 2.4 查看当前 TCP 连接

```bash
ssh -i /Users/admin/.ssh/id_ed25519 root@8.133.17.171 \
  'ss -ntp | grep ":9445"'
```

当前没有进行中的连接，表示尚无 Agent 正处于轮询连接状态。

### 2.5 查看日志

```bash
ssh -i /Users/admin/.ssh/id_ed25519 root@8.133.17.171 \
  'tail -n 30 /tmp/agentgoon-server.log'
```

当前日志只有启动行：

```text
controller listening on 0.0.0.0:9445
```

## 3. Server 启停

### 3.1 查看 PID

```bash
ssh -i /Users/admin/.ssh/id_ed25519 root@8.133.17.171 \
  'cat /tmp/agentgoon-server.pid'
```

### 3.2 停止

```bash
ssh -i /Users/admin/.ssh/id_ed25519 root@8.133.17.171 \
  'kill $(cat /tmp/agentgoon-server.pid)'
```

### 3.3 后台启动

```bash
ssh -i /Users/admin/.ssh/id_ed25519 root@8.133.17.171 \
  'cd /opt && nohup ./agentgoon-server-linux-amd64 -listen 0.0.0.0:9445 > /tmp/agentgoon-server.log 2>&1 & echo $! > /tmp/agentgoon-server.pid'
```

### 3.4 前台交互启动

用于输入命令并实时查看返回结果：

```bash
ssh -i /Users/admin/.ssh/id_ed25519 root@8.133.17.171
cd /opt
./agentgoon-server-linux-amd64 -listen 0.0.0.0:9445
```

启动后，每输入一行就是一条命令：

```text
uname -a
id
ps aux
```

终端中会出现类似输出：

```text
[queued] t1: uname -a
[result] t1 host=... exit=0
...
```

说明：

- 当前后台启动方式没有保持 stdin，所以无法通过后台进程直接输入任务；
- 如需实际下发命令并查看输出，需要使用前台交互命令行；
- 如果 Server 已经在后台运行，先停止再前台启动。

## 4. HTTP API

### 4.1 获取状态

```bash
curl -s http://8.133.17.171:9445/api/status
```

### 4.2 Agent 轮询任务

```bash
curl -i http://8.133.17.171:9445/api/task
```

无任务时：

```http
HTTP/1.1 204 No Content
```

有任务时返回 JSON：

```json
{"id":"t1","command":"uname -a","timeout_s":60}
```

### 4.3 Agent 提交结果

```bash
curl -X POST http://8.133.17.171:9445/api/result \
  -H 'Content-Type: application/json' \
  -d '{"id":"t1","host":"worker-1","os":"linux","arch":"amd64","output":"Linux worker-1\n","exit_code":0,"completed_at":"2026-12-17T09:00:00Z"}'
```

## 5. Agent 下载

当前公网下载地址：

```bash
curl -fsSL -o /workspace/agentgoon-linux-amd64 \
  http://8.133.17.171:8000/releases/1.0.0/agentgoon-linux-amd64
```

当前 Agent 默认连接：

```text
http://8.133.17.171:9445
```

当前 SHA-256：

```text
1fa8f709c1e8646c4f1317e2c852916f1f76df2a6db8a4a2e2b69297e022a060
```

## 6. 当前限制

- Server 任务队列只保存在内存中，Server 重启后清空。
- Server 没有持久化结果存储。
- Server 没有认证、TLS 加密和访问控制。
- 当前只提供 `/api/status`、`/api/task`、`/api/result`。
- 当前没有查询历史结果的 HTTP 接口。
- 当前后台运行的 Server 没有交互 stdin；要下发命令需用前台交互启动。
- 公网已暴露的 `8000` 服务用于文件下载；`9445` 服务用于 Controller。

## 7. 当前状态

截至本文档编写时：

```text
监听地址: 8.133.17.171:9445
状态: {"queue":0,"results":0}
活跃连接: 无
```

尚未观察到 Agent 成功连接并发起任务轮询。
