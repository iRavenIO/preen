# VERSION and BUILD_NUMBER can be given on the command line, so the Makefile
# also works in a git archive export that has no .git.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
# The leading 1 keeps the number above those of the releases up to 0.16.5, which began with 0:
# this repository may not hold their commits.
BUILD_NUMBER ?= $(shell printf '1%07d' $$(git rev-list --count HEAD 2>/dev/null || echo 0))
SIGN_ID ?= -
# The window is built against the macOS 26.5 SDK while it is installed. The SwiftUI of the
# macOS 27 SDK needs a macro plugin (SwiftUIMacros) that the command line tools do not ship.
APP_SDK ?= $(wildcard /Library/Developer/CommandLineTools/SDKs/MacOSX26.5.sdk)
SWIFT := $(if $(APP_SDK),SDKROOT=$(APP_SDK) )swift
LDFLAGS := -X main.version=$(VERSION)
# The helper judges data files by an X.Y.Z. A VERSION without one (no tag, no .git) takes the
# newest version of the changelog.
HELPER_VERSION = $(shell echo '$(VERSION)' | grep -E '^v?[0-9]+\.[0-9]+\.[0-9]+([-+].*)?$$' || sed -n 's/^\#\# \([0-9][0-9]*\.[0-9][0-9]*\.[0-9][0-9]*\).*/\1/p' CHANGELOG.md | head -n 1)

# A system extension goes into the app only with a real identity, the profile of the app and its
# own profile: MONITOR_PROFILE for real-time protection, FILTER_PROFILE for the network filter.
# macOS does not start a program that claims these entitlements without a profile.
MONITOR_PROFILE ?=
FILTER_PROFILE ?=
APP_PROFILE ?=
REALTIME := $(if $(strip $(MONITOR_PROFILE)),yes)
NETFILTER := $(if $(strip $(FILTER_PROFILE)),yes)
EXTENSIONS := $(REALTIME)$(NETFILTER)
# The app claims the network entitlements only when the filter is in it.
APP_ENTITLEMENTS := $(if $(NETFILTER),app-filter,app).entitlements.in
MONITOR_ID := dev.koushamad.preen.monitor
FILTER_ID := dev.koushamad.preen.network
FILTER := build/$(FILTER_ID).systemextension
MONITOR := build/$(MONITOR_ID).systemextension

# A wrong set of arguments stops here, before anything is built.
ifneq ($(filter app,$(MAKECMDGOALS)),)
ifneq ($(EXTENSIONS)$(strip $(APP_PROFILE)),)
ifeq ($(EXTENSIONS),)
$(error APP_PROFILE is set alone: set MONITOR_PROFILE or FILTER_PROFILE with it, or none)
endif
ifeq ($(strip $(APP_PROFILE)),)
$(error MONITOR_PROFILE and FILTER_PROFILE need APP_PROFILE, which is not set)
endif
ifeq ($(strip $(SIGN_ID)),-)
$(error The profiles need a real SIGN_ID: an ad hoc signature cannot carry their entitlements)
endif
ifeq ($(strip $(SIGN_ID)),)
$(error The profiles need a real SIGN_ID: it is empty)
endif
endif
endif

# A real identity gets the hardened runtime and a timestamp. Ad hoc gets neither.
# The whole value is compared: a name such as "A - B" is a real identity.
ifeq ($(strip $(SIGN_ID)),-)
SIGN_OPTS :=
else
SIGN_OPTS := --options runtime --timestamp
endif
SIGN := codesign --force $(SIGN_OPTS) -s "$(SIGN_ID)"

# The disk image people download is made by app/Tools/release.sh <version>, not by a target here:
# it needs SIGN_ID and the NOTARY_ variables in the environment.
.PHONY: build helper swift-app monitor filter test vet clean app app-test app-check check screens data data-publish built-in

APP := build/Preen.app
# The data that ships inside the app. Every other kind comes from a server after a sign-in.
# app/Tools/check-bundle.sh reads this line.
BUILT_IN := malware agent-rules blocklist-malware blocklist-cryptomining blocklist-phishing geocity geoip geomap geoshapes
APP_MONITOR := $(APP)/Contents/Library/SystemExtensions/$(MONITOR_ID).systemextension
APP_FILTER := $(APP)/Contents/Library/SystemExtensions/$(FILTER_ID).systemextension

# Shell fragments of the one recipe line that reads the profiles. $$ateam is the team of the app's
# profile. Every other profile must be of that team. No team id is printed.
MONITOR_TEAM = mteam=$$(app/Tools/check-profile.sh --team $(APP_MONITOR)/Contents/embedded.provisionprofile $(MONITOR_ID) com.apple.developer.endpoint-security.client) || exit 1;
MONITOR_SAME = [ "$$mteam" = "$$ateam" ] || { echo "the two profiles are of different teams" >&2; exit 1; }; \
	sed "s/@TEAM@/$$mteam/g" app/Bundle/monitor.entitlements.in > build/monitor.entitlements &&
NE_KEY := com.apple.developer.networking.networkextension
NE_VALUE := content-filter-provider-systemextension
GROUP_KEY := com.apple.security.application-groups
GROUP := @TEAM@.dev.koushamad.preen
FILTER_PROFILE_COPY = $(APP_FILTER)/Contents/embedded.provisionprofile
APP_PROFILE_COPY = $(APP)/Contents/embedded.provisionprofile
FILTER_CHECK = fteam=$$(app/Tools/check-profile.sh --team $(FILTER_PROFILE_COPY) $(FILTER_ID) $(NE_KEY) $(NE_VALUE)) || exit 1; \
	app/Tools/check-profile.sh $(FILTER_PROFILE_COPY) $(FILTER_ID) $(GROUP_KEY) '$(GROUP)' || exit 1; \
	app/Tools/check-profile.sh $(APP_PROFILE_COPY) dev.koushamad.preen $(NE_KEY) $(NE_VALUE) || exit 1; \
	app/Tools/check-profile.sh $(APP_PROFILE_COPY) dev.koushamad.preen $(GROUP_KEY) '$(GROUP)' || exit 1; \
	[ "$$fteam" = "$$ateam" ] || { echo "the profiles of the filter and of the app are of different teams" >&2; exit 1; }; \
	sed "s/@TEAM@/$$fteam/g" app/Bundle/filter.entitlements.in > build/filter.entitlements || exit 1; \
	sed "s/@TEAM@/$$fteam/g" $(APP_FILTER)/Contents/Info.plist > build/filter-Info.plist && \
	cat build/filter-Info.plist > $(APP_FILTER)/Contents/Info.plist || exit 1;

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
	cd core && CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "-X main.build=$(BUILD_NUMBER) -X main.version=$(HELPER_VERSION) -linkmode external -extldflags '-sectcreate __TEXT __info_plist $(CURDIR)/build/helper-Info.plist'" -o ../build/preen-helper-arm64 ./cmd/preen-helper
	cd core && CGO_ENABLED=1 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags "-X main.build=$(BUILD_NUMBER) -X main.version=$(HELPER_VERSION) -linkmode external -extldflags '-sectcreate __TEXT __info_plist $(CURDIR)/build/helper-Info.plist'" -o ../build/preen-helper-amd64 ./cmd/preen-helper
	lipo -create -output build/preen-helper build/preen-helper-arm64 build/preen-helper-amd64
	rm -f build/preen-helper-arm64 build/preen-helper-amd64

# The two-architecture form of swift build does not work with the command line
# tools: build each architecture and join them. The native build system keeps one
# folder per architecture; the newer default writes both to one place, so the
# second build would replace the first. The joined file is not named
# build/Preen: on a Mac's usual file system that is the same file as
# build/preen, the engine, and one would overwrite the other.
# strip takes out the debug entries: they name the folders of the Mac that built the app.
swift-app:
	mkdir -p build
	cd app && $(SWIFT) build -c release --arch arm64 --build-system native
	cd app && $(SWIFT) build -c release --arch x86_64 --build-system native
	lipo -create -output build/window-app app/.build/arm64-apple-macosx/release/Preen app/.build/x86_64-apple-macosx/release/Preen
	lipo -create -output build/preen-monitor app/.build/arm64-apple-macosx/release/PreenMonitor app/.build/x86_64-apple-macosx/release/PreenMonitor
	strip -S build/window-app build/preen-monitor

# The system extension on its own, not signed beyond what the linker does. Only the app target
# puts it into an app, and only with its profile and the app's.
monitor: swift-app
	rm -rf $(MONITOR)
	mkdir -p $(MONITOR)/Contents/MacOS
	cp build/preen-monitor $(MONITOR)/Contents/MacOS/$(MONITOR_ID)
	sed -e 's|@VERSION@|$(VERSION)|' -e 's|@BUILD_NUMBER@|$(BUILD_NUMBER)|' app/Bundle/monitor-Info.plist.in > $(MONITOR)/Contents/Info.plist

# The network filter's extension, unsigned, with @TEAM@ still in its Info.plist. Only the app target
# puts it into an app, fills in the team and signs it, and only with FILTER_PROFILE and APP_PROFILE.
filter: swift-app
	lipo -create -output build/preen-filter app/.build/arm64-apple-macosx/release/PreenFilter app/.build/x86_64-apple-macosx/release/PreenFilter
	strip -S build/preen-filter
	rm -rf $(FILTER)
	mkdir -p $(FILTER)/Contents/MacOS
	cp build/preen-filter $(FILTER)/Contents/MacOS/$(FILTER_ID)
	sed -e 's|@VERSION@|$(VERSION)|' -e 's|@BUILD_NUMBER@|$(BUILD_NUMBER)|' app/Bundle/filter-Info.plist.in > $(FILTER)/Contents/Info.plist

# Every test that runs code of the engine or the app goes through this: it cannot write into the real home.
SAFE := app/Tools/safe-test.sh
SWIFT_SAFE := $(if $(APP_SDK),SDKROOT=$(APP_SDK) )../$(SAFE) swift

test:
	cd core && ../$(SAFE) go test -count=1 ./...
	cd core && ../$(SAFE) go test -count=1 -tags preentest ./...
	cd app && $(SWIFT_SAFE) test
	app/Tools/safe-test-test.sh
	app/Tools/check-sources-test.sh
	app/Tools/check-profile-test.sh
	app/Tools/check-bundle-test.sh
	app/Tools/release-test.sh
	app/Tools/get-city-table-test.sh
	app/Tools/ci-test.sh
	app/Tools/ci-watch-test.sh
	app/Tools/ci-workflows-test.sh
	python3 app/Tools/demo/test_engine.py
	$(MAKE) monitor
	$(MAKE) filter
	app/Tools/check-monitor-test.sh

vet:
	cd core && go vet ./...
	cd core && go vet -tags preentest ./...
	@out=$$(cd core && gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	cd app && $(SWIFT) build
	app/Tools/check-sources.sh

# What a release needs besides the build: a notice for every data kind, and notices that are current.
check:
	@want=$$(awk '$$1 == "toolchain" { print $$2 }' core/go.mod); have=$$(cd core && go env GOVERSION); \
	[ -n "$$want" ] && [ "$$have" = "$$want" ] || \
		{ echo "core/go.mod wants the Go version $$want, this is $$have: the notices name the exact version" >&2; exit 1; }
	swift package resolve --package-path app
	mkdir -p build
	app/Tools/make-notices.sh build/THIRD-PARTY-NOTICES.new
	cmp build/THIRD-PARTY-NOTICES.new THIRD-PARTY-NOTICES || \
		{ echo "THIRD-PARTY-NOTICES is out of date: run app/Tools/make-notices.sh" >&2; exit 1; }

# Signs the data files. SEED_CMD is a command that prints the signing seed; there is no default. The seed
# goes to the tool through a pipe, never a flag or variable. Run by hand before a release; the result is
# committed in data/built/.
# GEO_SRC is the folder that holds GeoIP.dataset/geoip.bin and GeoMap.dataset/geomap.bin. When it is
# set, the geoip and geomap files are built too. There is no default. Each build gets its own pipe.
# BLOCK_SRC is a folder of firewall list sources (hosts files or bare names, downloaded by hand): for
# each list either a file <id>.txt or a folder <id> with one file for each source. Each one that exists
# is built as blocklist-<id>, with the name, source and licence of its row in data/blocklists.tsv (id,
# name, source, licence; tab separated), without the hosts of data/shared-hosts.txt.
# GEO_CITY_SRC is a city table in the AVGC format, made from DB-IP City Lite: when set,
# data/built/geocity.pdat is built from it (not in git).
# GEO_SHAPES_SRC is Natural Earth's ne_110m_admin_0_countries.geojson: when set, geoshapes.pdat is built.
data:
	@: $(if $(strip $(SEED_CMD)),,$(error make data needs SEED_CMD, a command that prints the signing seed))
	$(SEED_CMD) | (cd core && go run ./cmd/preen-data build --kind malware --version $$(date -u +%Y%m%d%H%M) --min-preen 0.13.0 --rules ../data/malware-rules.json --out ../data/built/malware.pdat)
	$(SEED_CMD) | (cd core && go run ./cmd/preen-data build --kind agent-rules --version $$(date -u +%Y%m%d%H%M) --min-preen 0.17.0 --rules ../data/agent-rules.json --out ../data/built/agent-rules.pdat)
	if [ -n "$(GEO_SRC)" ]; then \
		G=$$(cd "$(GEO_SRC)" && pwd) && \
		$(SEED_CMD) | (cd core && go run ./cmd/preen-data build --kind geoip --version $$(date -u +%Y%m%d%H%M) --min-preen 0.3.0 --source "$$G/GeoIP.dataset/geoip.bin" --out ../data/built/geoip.pdat) && \
		$(SEED_CMD) | (cd core && go run ./cmd/preen-data build --kind geomap --version $$(date -u +%Y%m%d%H%M) --min-preen 0.3.0 --source "$$G/GeoMap.dataset/geomap.bin" --out ../data/built/geomap.pdat); \
	fi
	if [ -n "$(BLOCK_SRC)" ]; then \
		B=$$(cd "$(BLOCK_SRC)" && pwd) && T=$$(pwd)/data/blocklists.tsv && \
		tail -n +2 "$$T" | while IFS="$$(printf '\t')" read -r id name src lic; do \
			S=""; \
			[ ! -f "$$B/$$id.txt" ] || S="$$B/$$id.txt"; \
			if [ -d "$$B/$$id" ]; then \
				[ -z "$$S" ] || { echo "BLOCK_SRC holds both $$id.txt and the folder $$id" >&2; exit 1; }; \
				S="$$B/$$id"; \
			fi; \
			[ -n "$$S" ] || continue; \
			$(SEED_CMD) | (cd core && go run ./cmd/preen-data build --kind "blocklist-$$id" --name "$$name" --source-name "$$src" --licence "$$lic" --version $$(date -u +%Y%m%d%H%M) --min-preen 0.3.0 --source "$$S" --shared-hosts ../data/shared-hosts.txt --out "../data/built/blocklist-$$id.pdat") || exit 1; \
		done; \
	fi
	if [ -n "$(GEO_CITY_SRC)" ]; then \
		C=$$(cd "$$(dirname "$(GEO_CITY_SRC)")" && pwd)/$$(basename "$(GEO_CITY_SRC)") && \
		$(SEED_CMD) | (cd core && go run ./cmd/preen-data build --kind geocity --version $$(date -u +%Y%m%d%H%M) --min-preen 0.3.0 --source "$$C" --out ../data/built/geocity.pdat); \
	fi
	if [ -n "$(GEO_SHAPES_SRC)" ]; then \
		S=$$(cd "$$(dirname "$(GEO_SHAPES_SRC)")" && pwd)/$$(basename "$(GEO_SHAPES_SRC)") && \
		$(SEED_CMD) | (cd core && go run ./cmd/preen-data build --kind geoshapes --version $$(date -u +%Y%m%d%H%M) --min-preen 0.3.0 --source "$$S" --out ../data/built/geoshapes.pdat); \
	fi

# Shows what would go to the server. SEND=1 with ADDRESS=https://server and SPACE=spc_... sends it;
# only a maintainer runs that. WITHDRAW=<kind> takes a kind out of the index. CA_FILE adds one authority for a local installation below .localhost.
# The key of the server comes from KEY_FILE or from KEY_CMD, a command that prints it, and goes to the
# tool through a pipe.
data-publish:
ifeq ($(SEND),1)
	@test -n "$(ADDRESS)" -a -n "$(SPACE)" || { echo "SEND=1 needs ADDRESS and SPACE" >&2; exit 2; }
	@: $(if $(strip $(KEY_FILE)$(KEY_CMD)),,$(error SEND=1 needs KEY_FILE or KEY_CMD))
	$(if $(KEY_FILE),cat "$(KEY_FILE)",$(KEY_CMD)) | (cd core && go run ./cmd/preen-data publish --dir ../data/built --send --address "$(ADDRESS)" --space "$(SPACE)" $(if $(WITHDRAW),--withdraw "$(WITHDRAW)") $(if $(CA_FILE),--ca-file "$(abspath $(CA_FILE))"))
else
	cd core && go run ./cmd/preen-data publish --dir ../data/built
endif

# The app builds without the city table, which is not in git. app/Tools/release.sh refuses without it.
built-in:
	@for k in $(BUILT_IN); do \
		[ -f data/built/$$k.pdat ] && continue; \
		case $$k in \
		geocity) echo "No city table: the map shows countries only. Get it with: app/Tools/get-city-table.sh"; continue ;; \
		blocklist-*) how='make data BLOCK_SRC=/path/to/lists' ;; \
		*) how='make data' ;; \
		esac; \
		echo "The app needs data/built/$$k.pdat, which is missing. Build it with: $$how" >&2; exit 1; \
	done

app: built-in build helper swift-app $(if $(REALTIME),monitor) $(if $(NETFILTER),filter)
	rm -rf $(APP)
	mkdir -p $(APP)/Contents/MacOS $(APP)/Contents/Helpers $(APP)/Contents/Resources $(APP)/Contents/Library/LaunchDaemons
	cp build/window-app $(APP)/Contents/MacOS/Preen
	cp build/preen-helper $(APP)/Contents/MacOS/preen-helper
	cp build/preen $(APP)/Contents/Helpers/preen
	cp app/Bundle/dev.koushamad.preen.helper.plist $(APP)/Contents/Library/LaunchDaemons/dev.koushamad.preen.helper.plist
	swift app/Tools/make-icon.swift $(APP)/Contents/Resources/Preen.icns
	cp LICENSE NOTICE THIRD-PARTY-NOTICES $(APP)/Contents/Resources/
	mkdir -p $(APP)/Contents/Resources/fonts
	cp app/Bundle/fonts/*.woff2 app/Bundle/fonts/*-LICENSE.txt $(APP)/Contents/Resources/fonts/
	mkdir -p $(APP)/Contents/Resources/data
	for k in $(BUILT_IN); do \
		[ $$k != geocity ] || [ -f data/built/$$k.pdat ] || continue; \
		cp data/built/$$k.pdat $(APP)/Contents/Resources/data/ || exit 1; \
	done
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
		'<key>NSHumanReadableCopyright</key><string>Copyright 2026 iRaven. Licensed under the Apache License 2.0.</string>' \
		$(if $(filter 1,$(SERVER_CHOICE)),'<key>PreenServerChoice</key><true/>') \
		'</dict></plist>' > $(APP)/Contents/Info.plist
ifneq ($(EXTENSIONS),)
	mkdir -p $(APP)/Contents/Library/SystemExtensions
ifneq ($(REALTIME),)
	cp -R $(MONITOR) $(APP)/Contents/Library/SystemExtensions/
else
	@echo "real-time protection is left out: MONITOR_PROFILE is not set"
endif
ifneq ($(NETFILTER),)
	cp -R $(FILTER) $(APP)/Contents/Library/SystemExtensions/
else
	@echo "the network filter is left out: FILTER_PROFILE is not set"
endif
# By content, not cp: a downloaded profile's quarantine mark must not come along.
ifneq ($(REALTIME),)
	cat "$$MONITOR_PROFILE" > $(APP_MONITOR)/Contents/embedded.provisionprofile
endif
ifneq ($(NETFILTER),)
	cat "$$FILTER_PROFILE" > $(APP_FILTER)/Contents/embedded.provisionprofile
endif
	cat "$$APP_PROFILE" > $(APP)/Contents/embedded.provisionprofile
# The copies in the app are checked, so what is checked is what ships. The team id is not printed.
	@$(if $(REALTIME),$(MONITOR_TEAM)) \
	ateam=$$(app/Tools/check-profile.sh --team $(APP)/Contents/embedded.provisionprofile dev.koushamad.preen com.apple.developer.system-extension.install) || exit 1; \
	app/Tools/check-profile.sh $(APP)/Contents/embedded.provisionprofile dev.koushamad.preen keychain-access-groups '$(GROUP)' || exit 1; \
	$(if $(NETFILTER),$(FILTER_CHECK)) \
	$(if $(REALTIME),$(MONITOR_SAME)) \
	sed "s/@TEAM@/$$ateam/g" app/Bundle/$(APP_ENTITLEMENTS) > build/app.entitlements
ifneq ($(NETFILTER),)
# The mark that make filter leaves never ships: macOS would not match the service name.
	@! grep -q '@TEAM@' $(APP_FILTER)/Contents/Info.plist build/filter.entitlements build/app.entitlements || \
		{ echo "@TEAM@ is left in a file of the network filter or the app" >&2; exit 1; }
endif
ifneq ($(REALTIME),)
	$(SIGN) -i $(MONITOR_ID) --entitlements build/monitor.entitlements $(APP_MONITOR)
endif
ifneq ($(NETFILTER),)
	$(SIGN) -i $(FILTER_ID) --entitlements build/filter.entitlements $(APP_FILTER)
endif
	$(SIGN) -i dev.koushamad.preen.engine $(APP)/Contents/Helpers/preen
	$(SIGN) -i dev.koushamad.preen.helper $(APP)/Contents/MacOS/preen-helper
	$(SIGN) -i dev.koushamad.preen --entitlements build/app.entitlements $(APP)
else
	@echo "real-time protection is left out: MONITOR_PROFILE and APP_PROFILE are not set"
	@echo "the network filter is left out: FILTER_PROFILE and APP_PROFILE are not set"
	$(SIGN) -i dev.koushamad.preen.engine $(APP)/Contents/Helpers/preen
	$(SIGN) -i dev.koushamad.preen.helper $(APP)/Contents/MacOS/preen-helper
	$(SIGN) -i dev.koushamad.preen $(APP)
endif
	codesign --verify --deep --strict $(APP)

app-test:
	@! grep -rn 'suiteName' app/Tests || { echo 'A test must not leave settings in the real home: use MemoryPreferenceStore.' >&2; exit 1; }
	cd app && $(SWIFT_SAFE) test

# Every suite that writes a picture. A new suite whose name does not end in ScreenTests is added here.
SCENES = ScreenTests|AgentWarningPanelTests|CalmScrollTests|FilesPagesTests|PreenUITests.FrameTests|ListPagesTests|NetworkPagesTests|PreenUITests.PartsTests|SettingsHostNamesTests|PreenUITests.TypeTests

screens:
	mkdir -p build/screens
	cd app && PREEN_SCREENS_DIR=$(CURDIR)/build/screens $(SWIFT_SAFE) test --filter '$(SCENES)'

app-check:
	app/Tools/check-bundle.sh $(APP)
	app/Tools/check-requirements.sh $(APP)

clean:
	rm -rf build app/.build
