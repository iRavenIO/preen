#!/bin/sh
# Proves that check-monitor.sh refuses what it should, on copies of the built extension.
# Usage: check-monitor-test.sh [extension]   (make monitor builds it)
# The tests have no real identity, so a signed extension that passes is not among the cases.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
name=dev.koushamad.preen.monitor.systemextension
built=${1:-$here/../../build/$name}
[ -d "$built" ] || { echo "check-monitor-test: no extension: run make monitor first" >&2; exit 1; }
tmp=$(mktemp -d "${TMPDIR:-/tmp}/preen-monitor-test.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

build=$(/usr/libexec/PlistBuddy -c 'Print :CFBundleVersion' "$built/Contents/Info.plist")
ext=$tmp/case/$name
bin=$ext/Contents/MacOS/dev.koushamad.preen.monitor
info=$ext/Contents/Info.plist

fresh() {
	rm -rf "$tmp/case"
	mkdir -p "$tmp/case"
	cp -R "$built" "$ext"
}
pb() { /usr/libexec/PlistBuddy -c "$1" "$info"; }

cases=0
failed=0
# run <label> <expected status> <expected text> <arguments of check-monitor.sh...>
run() {
	label=$1 want=$2 text=$3
	shift 3
	cases=$((cases + 1))
	rc=0
	"$here/check-monitor.sh" "$@" >"$tmp/out" 2>&1 || rc=$?
	if [ "$rc" -ne "$want" ] || ! grep -qF -- "$text" "$tmp/out"; then
		echo "FAIL: $label (status $rc): $(cat "$tmp/out")" >&2
		failed=$((failed + 1))
	fi
}
refused() { run "$1" 1 "$2" "$ext" "$build" --unsigned; }

fresh
run "as built" 0 "ok (unsigned)" "$ext" "$build" --unsigned

for key in CFBundleIdentifier CFBundleExecutable CFBundleName CFBundleDisplayName CFBundlePackageType \
	CFBundleInfoDictionaryVersion LSMinimumSystemVersion NSHumanReadableCopyright \
	NSSystemExtensionUsageDescription NSEndpointSecurityMachServiceName; do
	fresh
	pb "Set :$key changed"
	refused "changed $key" "exactly the expected keys"
done
fresh
pb "Set :CFBundleShortVersionString a b"
refused "changed CFBundleShortVersionString" "not a version"
fresh
pb "Set :CFBundleVersion 99999999"
refused "changed CFBundleVersion" "CFBundleVersion is not"
fresh
pb "Delete :NSSystemExtensionUsageDescription"
refused "missing key" "exactly the expected keys"
fresh
pb "Add :LSUIElement bool true"
refused "added key" "exactly the expected keys"
fresh
pb "Add :NSEndpointSecurityEarlyBoot bool true"
refused "early boot" "sets NSEndpointSecurityEarlyBoot"
fresh
pb "Add :NSEndpointSecurityEarlyBoot bool false"
refused "early boot key, false" "sets NSEndpointSecurityEarlyBoot"
fresh
run "wrong build number" 1 "CFBundleVersion is not" "$ext" 99999999 --unsigned
for arch in arm64 x86_64; do
	fresh
	lipo "$bin" -thin "$arch" -output "$tmp/thin"
	cat "$tmp/thin" > "$bin"
	refused "only $arch" "both architectures"
done
fresh
: > "$ext/Contents/extra"
refused "extra file" "exactly the expected files"
fresh
: > "$ext/Contents/embedded.provisionprofile"
refused "profile in an unsigned one" "exactly the expected files"
fresh
ln -s Info.plist "$ext/Contents/link"
refused "a link" "holds a link"
fresh
mv "$bin" "$tmp/real"
ln -s "$tmp/real" "$bin"
refused "the program is a link" "holds a link"
fresh
# A small program built here, for both architectures.
printf 'int main(void){return 0;}\n' > "$tmp/other.c"
xcrun clang -arch arm64 -arch x86_64 -o "$tmp/other" "$tmp/other.c"
cat "$tmp/other" > "$bin"
refused "another program" "does not link EndpointSecurity"
fresh
cat "$tmp/other" > "$bin"
cp "$tmp/other" "$tmp/case/preen"
refused "the engine in its place" "same file as another program"
fresh
run "unsigned, checked as signed" 1 "exactly the expected files" "$ext" "$build"
fresh
codesign --force -s - "$ext" >/dev/null 2>&1
: > "$ext/Contents/embedded.provisionprofile"
codesign --force -s - "$ext" >/dev/null 2>&1
run "signed ad hoc" 1 "signed ad hoc" "$ext" "$build"

# The network filter, by its own name, with the same script.
name=dev.koushamad.preen.network.systemextension
filter=$(dirname "$built")/$name
[ -d "$filter" ] || { echo "check-monitor-test: no filter: run make filter first" >&2; exit 1; }
built=$filter
build=$(/usr/libexec/PlistBuddy -c 'Print :CFBundleVersion' "$built/Contents/Info.plist")
ext=$tmp/case/$name
bin=$ext/Contents/MacOS/dev.koushamad.preen.network
info=$ext/Contents/Info.plist
fresh
run "the filter as built" 0 "ok (unsigned)" "$ext" "$build" --unsigned
for key in CFBundleName NSSystemExtensionUsageDescription NetworkExtension:NEMachServiceName \
	NetworkExtension:NEProviderClasses:com.apple.networkextension.filter-data; do
	fresh
	pb "Set :$key changed"
	refused "the filter with a changed $key" "exactly the expected keys"
done
fresh
cat "$tmp/other" > "$bin"
refused "another program as the filter" "does not link NetworkExtension"
fresh
printf '#import <Foundation/Foundation.h>\nint main(void){return 0;}\n' > "$tmp/noclass.m"
xcrun clang -arch arm64 -arch x86_64 -o "$tmp/noclass" "$tmp/noclass.m" -framework Foundation -Wl,-needed_framework,NetworkExtension
cat "$tmp/noclass" > "$bin"
refused "a filter without the class" "no class PreenFilterProvider"
fresh
run "the filter checked as signed" 1 "exactly the expected files" "$ext" "$build"
# Signed ad hoc, so only the refusals are reached: no team exists here.
adhoc() {
	codesign --force -s - "$ext" >/dev/null 2>&1
	: > "$ext/Contents/embedded.provisionprofile"
	codesign --force -s - "$ext" >/dev/null 2>&1
}
fresh
adhoc
run "a signed filter with the mark" 1 "still holds @TEAM@" "$ext" "$build"
fresh
pb "Set :NetworkExtension:NEMachServiceName TESTTEAM01.dev.koushamad.preen.network"
adhoc
run "the filter signed ad hoc" 1 "signed ad hoc" "$ext" "$build"

want_cases=38
[ "$cases" -eq "$want_cases" ] || { echo "check-monitor-test: ran $cases cases, expected $want_cases" >&2; exit 1; }
[ "$failed" -eq 0 ] || { echo "check-monitor-test: $failed failed" >&2; exit 1; }
echo "check-monitor-test: ok ($cases cases)"
