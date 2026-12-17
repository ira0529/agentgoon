AgentGoon WebSocket transport
=============================

Server:
  ./agentgoon-server-linux-amd64 -listen 0.0.0.0:9445

Agent:
  ./agentgoon-linux-amd64 -server http://8.133.17.171:9445

The agent opens /ws on the controller and keeps the connection open.
