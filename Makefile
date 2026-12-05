# VERSION and BUILD_NUMBER can be given on the command line, so the Makefile
# also works in a git archive export that has no .git.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
BUILD_NUMBER ?= $(shell printf '%08d' $$(git rev-list --count HEAD 2>/dev/null || echo 0))
SIGN_ID ?= -
# The window is built against the macOS 26.5 SDK while it is installed. The SwiftUI of the
# macOS 27 SDK needs a macro plugin (SwiftUIMacros) that the command line tools do not ship.
APP_SDK ?= $(wildcard /Library/Developer/CommandLineTools/SDKs/MacOSX26.5.sdk)
SWIFT := $(if $(APP_SDK),SDKROOT=$(APP_SDK) )swift
LDFLAGS := -X main.version=$(VERSION)

# A real identity gets the hardened runtime and a timestamp. Ad hoc gets neither.
SIGN_OPTS := $(if $(filter -,$(SIGN_ID)),,--options runtime --timestamp)
SIGN := codesign --force $(SIGN_OPTS) -s "$(SIGN_ID)"

# The disk image people download is made by app/Tools/release.sh <version>, not by a target here:
# it needs SIGN_ID and the NOTARY_ variables in the environment.
.PHONY: build helper swift-app test vet clean app app-test app-check screens data

APP := build/Preen.app

build:
	mkdir -p build
	cd core && CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o ../build/preen-arm64 ./cmd/preen
	cd core && CGO_ENABLED=1 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o ../build/preen-amd64 ./cmd/preen
	lipo -create -output build/preen build/preen-arm64 build/preen-amd64
	rm -f build/preen-arm64 build/preen-amd64

# The root helper: one binary per architecture, the Info.plist embedded in
# __TEXT,__info_plist, joined with lipo.
helper:
	mkdir -p build
	sed 's/@BUILD_NUMBER@/$(BUILD_NUMBER)/' app/Bundle/helper-Info.plist.in > build/helper-Info.plist
	cd core && CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "-X main.build=$(BUILD_NUMBER) -linkmode external -extldflags '-sectcreate __TEXT __info_plist $(CURDIR)/build/helper-Info.plist'" -o ../build/preen-helper-arm64 ./cmd/preen-helper
	cd core && CGO_ENABLED=1 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags "-X main.build=$(BUILD_NUMBER) -linkmode external -extldflags '-sectcreate __TEXT __info_plist $(CURDIR)/build/helper-Info.plist'" -o ../build/preen-helper-amd64 ./cmd/preen-helper
	lipo -create -output build/preen-helper build/preen-helper-arm64 build/preen-helper-amd64
	rm -f build/preen-helper-arm64 build/preen-helper-amd64

# The two-architecture form of swift build does not work with the command line
# tools: build each architecture and join them. The native build system keeps one
# folder per architecture; the newer default writes both to one place, so the
# second build would replace the first. The joined file is not named
# build/Preen: on a Mac's usual file system that is the same file as
# build/preen, the engine, and one would overwrite the other.
swift-app:
	mkdir -p build
	cd app && $(SWIFT) build -c release --arch arm64 --build-system native
	cd app && $(SWIFT) build -c release --arch x86_64 --build-system native
	lipo -create -output build/window-app app/.build/arm64-apple-macosx/release/Preen app/.build/x86_64-apple-macosx/release/Preen

test:
	cd core && go test -count=1 ./...
	cd core && go test -count=1 -tags preentest ./...
	cd app && $(SWIFT) test
	app/Tools/check-sources-test.sh

vet:
	cd core && go vet ./...
	cd core && go vet -tags preentest ./...
	@out=$$(cd core && gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	cd app && $(SWIFT) build
	app/Tools/check-sources.sh

# Signs the data files with the key in Vault. The seed goes to the tool through a pipe, never a
# flag or variable. Run by hand before a release; the result is committed in data/built/.
# GEO_SRC is the folder that holds GeoIP.dataset/geoip.bin and GeoMap.dataset/geomap.bin. When it is
# set, the geoip and geomap files are built too. There is no default. Each build gets its own pipe.
# BLOCK_SRC is a folder of firewall list sources (hosts files or bare names, downloaded by hand), one
# <id>.txt per built-in list. Each <id>.txt that exists is built as blocklist-<id>, with the name,
# source and licence of its row in data/blocklists.tsv (id, name, source, licence; tab separated).
# GEO_CITY_SRC is Aviary's geocity.bin: when set, data/built/geocity.pdat is built from it (not in git).
# GEO_SHAPES_SRC is Natural Earth's ne_110m_admin_0_countries.geojson: when set, geoshapes.pdat is built.
data:
	vault kv get -field=seed kv/preen/data-signing | (cd core && go run ./cmd/preen-data build --kind malware --version $$(date -u +%Y%m%d%H%M) --min-preen 0.3.0 --rules ../data/malware-rules.json --out ../data/built/malware.pdat)
	if [ -n "$(GEO_SRC)" ]; then \
		G=$$(cd "$(GEO_SRC)" && pwd) && \
		vault kv get -field=seed kv/preen/data-signing | (cd core && go run ./cmd/preen-data build --kind geoip --version $$(date -u +%Y%m%d%H%M) --min-preen 0.3.0 --source "$$G/GeoIP.dataset/geoip.bin" --out ../data/built/geoip.pdat) && \
		vault kv get -field=seed kv/preen/data-signing | (cd core && go run ./cmd/preen-data build --kind geomap --version $$(date -u +%Y%m%d%H%M) --min-preen 0.3.0 --source "$$G/GeoMap.dataset/geomap.bin" --out ../data/built/geomap.pdat); \
	fi
	if [ -n "$(BLOCK_SRC)" ]; then \
		B=$$(cd "$(BLOCK_SRC)" && pwd) && T=$$(pwd)/data/blocklists.tsv && \
		tail -n +2 "$$T" | while IFS="$$(printf '\t')" read -r id name src lic; do \
			[ -f "$$B/$$id.txt" ] || continue; \
			vault kv get -field=seed kv/preen/data-signing | (cd core && go run ./cmd/preen-data build --kind "blocklist-$$id" --name "$$name" --source-name "$$src" --licence "$$lic" --version $$(date -u +%Y%m%d%H%M) --min-preen 0.3.0 --source "$$B/$$id.txt" --out "../data/built/blocklist-$$id.pdat") || exit 1; \
		done; \
	fi
	if [ -n "$(GEO_CITY_SRC)" ]; then \
		C=$$(cd "$$(dirname "$(GEO_CITY_SRC)")" && pwd)/$$(basename "$(GEO_CITY_SRC)") && \
		vault kv get -field=seed kv/preen/data-signing | (cd core && go run ./cmd/preen-data build --kind geocity --version $$(date -u +%Y%m%d%H%M) --min-preen 0.3.0 --source "$$C" --out ../data/built/geocity.pdat); \
	fi
	if [ -n "$(GEO_SHAPES_SRC)" ]; then \
		S=$$(cd "$$(dirname "$(GEO_SHAPES_SRC)")" && pwd)/$$(basename "$(GEO_SHAPES_SRC)") && \
		vault kv get -field=seed kv/preen/data-signing | (cd core && go run ./cmd/preen-data build --kind geoshapes --version $$(date -u +%Y%m%d%H%M) --min-preen 0.3.0 --source "$$S" --out ../data/built/geoshapes.pdat); \
	fi

app: build helper swift-app
	rm -rf $(APP)
	mkdir -p $(APP)/Contents/MacOS $(APP)/Contents/Helpers $(APP)/Contents/Resources $(APP)/Contents/Library/LaunchDaemons
	cp build/window-app $(APP)/Contents/MacOS/Preen
	cp build/preen-helper $(APP)/Contents/MacOS/preen-helper
	cp build/preen $(APP)/Contents/Helpers/preen
	cp app/Bundle/dev.koushamad.preen.helper.plist $(APP)/Contents/Library/LaunchDaemons/dev.koushamad.preen.helper.plist
	swift app/Tools/make-icon.swift $(APP)/Contents/Resources/Preen.icns
	cp LICENSE LICENSE-APP.md THIRD-PARTY-NOTICES $(APP)/Contents/Resources/
	mkdir -p $(APP)/Contents/Resources/data
	cp data/built/*.pdat $(APP)/Contents/Resources/data/
	cp data/test-sample/preen-test-sample.sh $(APP)/Contents/Resources/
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
		'<key>CFBundleVersion</key><string>$(BUILD_NUMBER)</string>' \
		'<key>LSMinimumSystemVersion</key><string>14.0</string>' \
		'<key>NSHighResolutionCapable</key><true/>' \
		'<key>NSHumanReadableCopyright</key><string>Copyright (c) 2026 iRaven. All rights reserved.</string>' \
		'</dict></plist>' > $(APP)/Contents/Info.plist
	$(SIGN) -i dev.koushamad.preen.engine $(APP)/Contents/Helpers/preen
	$(SIGN) -i dev.koushamad.preen.helper $(APP)/Contents/MacOS/preen-helper
	$(SIGN) -i dev.koushamad.preen $(APP)
	codesign --verify --deep --strict $(APP)

app-test:
	cd app && $(SWIFT) test

screens:
	cd app && PREEN_SCREENS_DIR=$(CURDIR)/docs/screens swift test --filter ScreenTests

app-check:
	app/Tools/check-bundle.sh $(APP)
	app/Tools/check-requirements.sh $(APP)

clean:
	rm -rf build app/.build
