agentgoon 1.0.0
=============

安装步骤：
1. curl -fsSL -o /tmp/agentgoon-linux-amd64 http://10.152.108.26:9445/releases/1.0.0/agentgoon-linux-amd64
2. curl -fsSL -o /tmp/SHA256SUMS http://10.152.108.26:9445/releases/1.0.0/SHA256SUMS
3. cd /tmp && sha256sum -c SHA256SUMS
4. install -m 0755 agentgoon-linux-amd64 /tmp/agentgoon-agent-linux-amd64
5. /tmp/agentgoon-agent-linux-amd64
