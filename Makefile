.PHONY: build test web build-web dev clean

build: build-web
	mkdir -p bin
	go build -trimpath -o bin/shendu ./cmd/shendu

build-web:
	cd web && pnpm install --frozen-lockfile=false && pnpm build

test:
	go test ./...

clean:
	rm -rf bin internal/webui/dist
	mkdir -p internal/webui/dist
	touch internal/webui/dist/.gitkeep
