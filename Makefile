VERSION ?= 0.47.0
BINARY  := bin/librecp
LDFLAGS := -s -w -X github.com/shafiqnoorzai/librecp/internal/config.Version=$(VERSION)

.PHONY: build run test vet fmt-check check release clean

build:
	@mkdir -p bin
	go build -trimpath -ldflags '$(LDFLAGS)' -o $(BINARY) ./cmd/librecp

run: build
	LIBRECP_ADDR=127.0.0.1:18080 LIBRECP_DATA_DIR=$${LIBRECP_DATA_DIR:-/tmp/librecp-dev} \
	LIBRECP_WEB_ROOT=$${LIBRECP_WEB_ROOT:-/tmp/librecp-dev/www} LIBRECP_DRY_RUN=1 $(BINARY) serve

test:
	go test ./...

vet:
	go vet ./...

fmt-check:
	@test -z "$$(gofmt -l cmd internal web)" || (echo "gofmt needed:"; gofmt -l cmd internal web; exit 1)

check: fmt-check vet test

release:
	@rm -rf dist && mkdir -p dist
	@for arch in amd64 arm64; do \
		echo "building linux/$$arch"; \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags '$(LDFLAGS)' -o dist/librecp ./cmd/librecp; \
		tar -czf dist/librecp-linux-$$arch.tar.gz -C dist librecp; \
		rm -f dist/librecp; \
	done
	@cd dist && sha256sum librecp-linux-*.tar.gz > checksums.txt && cat checksums.txt

clean:
	rm -rf bin dist
