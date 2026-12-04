.PHONY: all web server clean

all: web server

web:
	cd web && npm ci --no-audit --no-fund && npm run build

server:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o loungechat ./cmd/loungechat

clean:
	rm -f loungechat
	git checkout -- internal/web/dist 2>/dev/null || true
