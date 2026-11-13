VERSION := $(shell git describe --tags --always --dirty)
LDFLAGS := -X main.version=$(VERSION)

.PHONY: build test vet clean

build:
	mkdir -p build
	cd core && CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o ../build/cmm-arm64 ./cmd/cmm
	cd core && CGO_ENABLED=1 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o ../build/cmm-amd64 ./cmd/cmm
	lipo -create -output build/cmm build/cmm-arm64 build/cmm-amd64
	rm -f build/cmm-arm64 build/cmm-amd64

test:
	cd core && go test ./...
	cd core && go test -tags cmmtest ./...

vet:
	cd core && go vet ./...
	cd core && go vet -tags cmmtest ./...
	@out=$$(cd core && gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

clean:
	rm -rf build
