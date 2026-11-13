VERSION := $(shell git describe --tags --always --dirty)
LDFLAGS := -X main.version=$(VERSION)

.PHONY: build test vet clean

build:
	mkdir -p build
	cd core && CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o ../build/preen-arm64 ./cmd/preen
	cd core && CGO_ENABLED=1 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o ../build/preen-amd64 ./cmd/preen
	lipo -create -output build/preen build/preen-arm64 build/preen-amd64
	rm -f build/preen-arm64 build/preen-amd64

test:
	cd core && go test ./...
	cd core && go test -tags preentest ./...

vet:
	cd core && go vet ./...
	cd core && go vet -tags preentest ./...
	@out=$$(cd core && gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

clean:
	rm -rf build
