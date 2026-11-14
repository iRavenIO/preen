VERSION := $(shell git describe --tags --always --dirty)
LDFLAGS := -X main.version=$(VERSION)

.PHONY: build test vet clean app app-test app-check screens

APP := build/Preen.app

build:
	mkdir -p build
	cd core && CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o ../build/preen-arm64 ./cmd/preen
	cd core && CGO_ENABLED=1 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o ../build/preen-amd64 ./cmd/preen
	lipo -create -output build/preen build/preen-arm64 build/preen-amd64
	rm -f build/preen-arm64 build/preen-amd64

test:
	cd core && go test -count=1 ./...
	cd core && go test -count=1 -tags preentest ./...
	cd app && swift test
	app/Tools/check-sources-test.sh

vet:
	cd core && go vet ./...
	cd core && go vet -tags preentest ./...
	@out=$$(cd core && gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	cd app && swift build
	app/Tools/check-sources.sh

app: build
	cd app && swift build -c release --arch arm64 --arch x86_64
	rm -rf $(APP)
	mkdir -p $(APP)/Contents/MacOS $(APP)/Contents/Helpers $(APP)/Contents/Resources
	cp app/.build/apple/Products/Release/Preen $(APP)/Contents/MacOS/Preen
	cp build/preen $(APP)/Contents/Helpers/preen
	swift app/Tools/make-icon.swift $(APP)/Contents/Resources/Preen.icns
	printf '%s\n' \
		'<?xml version="1.0" encoding="UTF-8"?>' \
		'<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">' \
		'<plist version="1.0"><dict>' \
		'<key>CFBundleIdentifier</key><string>dev.koushamad.preen</string>' \
		'<key>CFBundleName</key><string>Preen</string>' \
		'<key>CFBundleDisplayName</key><string>Preen</string>' \
		'<key>CFBundleExecutable</key><string>Preen</string>' \
		'<key>CFBundlePackageType</key><string>APPL</string>' \
		'<key>CFBundleIconFile</key><string>Preen</string>' \
		'<key>CFBundleShortVersionString</key><string>$(VERSION)</string>' \
		'<key>CFBundleVersion</key><string>$(VERSION)</string>' \
		'<key>LSMinimumSystemVersion</key><string>14.0</string>' \
		'<key>NSHighResolutionCapable</key><true/>' \
		'</dict></plist>' > $(APP)/Contents/Info.plist
	codesign --force --deep -s - $(APP)
	codesign --verify --deep --strict $(APP)

app-test:
	cd app && swift test

screens:
	cd app && PREEN_SCREENS_DIR=$(CURDIR)/docs/screens swift test --filter ScreenTests

app-check:
	app/Tools/check-bundle.sh $(APP)

clean:
	rm -rf build app/.build
