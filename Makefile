.PHONY: build build-web test race vet matrix check package smoke dev clean

build: build-web
	mkdir -p bin
	go build -trimpath -o bin/shendu ./cmd/shendu

build-web:
	cd web && pnpm install --frozen-lockfile && pnpm build

test:
	go test ./... -count=1

race:
	go test -race ./... -count=1

vet:
	go vet ./...

matrix: build
	./scripts/onboarding-matrix.py ./bin/shendu

check: build test race vet matrix
	cmp openapi.yaml internal/api/openapi.yaml
	git diff --check

package:
	./scripts/build-release.sh

smoke: build
	./scripts/smoke-clean-home.sh ./bin/shendu

dev: build
	./bin/shendu serve

clean:
	rm -rf bin dist internal/webui/dist
	mkdir -p internal/webui/dist
	touch internal/webui/dist/.gitkeep
