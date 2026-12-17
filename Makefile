.PHONY: build test clean

GO ?= go
GOFLAGS ?= -trimpath -ldflags='-s -w'

build:
	mkdir -p bin
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 $(GO) build $(GOFLAGS) -o bin/agentgoon-agent-linux-amd64 ./agent
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(GO) build $(GOFLAGS) -o bin/agentgoon-agent-linux-arm64 ./agent
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 $(GO) build $(GOFLAGS) -o bin/agentgoon-server-darwin-arm64 ./server

test:
	$(GO) test -race ./...

clean:
	rm -rf bin
