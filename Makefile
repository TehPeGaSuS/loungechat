.PHONY: all web server clean test

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

all: web server

web:
	cd web && npm ci --no-audit --no-fund && npm run build

server:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X loungechat/internal/core.Version=$(VERSION)" -o loungechat ./cmd/loungechat

clean:
	rm -f loungechat
	git checkout -- internal/web/dist 2>/dev/null || true

test:
	go vet ./...
	go test ./...
