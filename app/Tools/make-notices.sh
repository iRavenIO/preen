#!/bin/sh
# Writes THIRD-PARTY-NOTICES: the name, version, licence and notice of every Go module that
# core/go.mod names (direct and indirect), and of the Go language itself, whose library and
# runtime are part of the programs, of the font in app/Bundle/fonts, which the app ships, and of the two
# projects whose hashes of macOS malware are in data/malware-rules.json, of odin-swift, the one Swift
# package the window links, and of the sources of the data the app ships (BUILT_IN in the Makefile).
# Beyond these, the window links only what macOS brings.
# Usage: make-notices.sh [output file]   (run from the repository root)
# It stops when a module has no licence file or a licence of a kind that is not on the list below:
# a new kind must be read by a person first. It also stops at a data kind without an entry here.
set -eu
out=${1:-THIRD-PARTY-NOTICES}
[ -f core/go.mod ] || { echo "make-notices: run it from the repository root" >&2; exit 2; }
font=app/Bundle/fonts/schibsted-grotesk-LICENSE.txt
rules=data/malware-rules.json
eset=data/eset-malware-ioc-LICENSE.txt
sigbase=data/signature-base-LICENSE.txt
phishing=data/phishing-database-LICENSE.txt
nocoin=data/nocoin-LICENSE.txt
stevenblack=data/steven-black-hosts-LICENSE.txt
fail() { echo "make-notices: $1" >&2; exit 1; }

# Every data kind of the app needs an entry: here, and its section below.
kinds=$(sed -n 's/^BUILT_IN := //p' Makefile)
[ -n "$kinds" ] || fail "the Makefile has no BUILT_IN line"
for k in $kinds; do
	case "$k" in
		malware) ;;                 # ESET malware-ioc and signature-base
		agent-rules) ;;             # Preen's own
		blocklist-malware) ;;       # URLhaus by way of malware-filter
		blocklist-phishing) ;;      # Phishing.Database
		blocklist-cryptomining) ;;  # NoCoin
		geoip|geocity) ;;           # DB-IP Lite
		geomap|geoshapes) ;;        # Natural Earth
		*) fail "no entry for the data kind $k: a person must name its source and licence" ;;
	esac
done

# heading <name> <address> <licence>
heading() {
	printf '%s\n' "================================================================================"
	printf '%s\n' "$1"
	printf '%s\n' "$2"
	printf 'Licence: %s\n' "$3"
	printf '%s\n\n' "================================================================================"
}

kind() {
	f=$1
	if grep -qiE 'GNU (LESSER |AFFERO )?GENERAL PUBLIC|Mozilla Public|Eclipse Public|Common Development and Distribution' "$f"; then
		echo copyleft; return
	fi
	apache=0; mit=0; bsd=0
	grep -q 'Apache License' "$f" && apache=1
	grep -q 'Permission is hereby granted, free of charge' "$f" && mit=1
	grep -q 'Redistribution and use in source and binary forms' "$f" && bsd=1
	case "$apache$mit$bsd" in
		100) echo 'Apache-2.0' ;;
		010) echo 'MIT' ;;
		001) echo 'BSD-3-Clause' ;;
		110) echo 'MIT and Apache-2.0' ;;
		*) echo unknown ;;
	esac
}

section() {
	name=$1; version=$2; dir=$3
	found=0
	for f in "$dir"/LICENSE "$dir"/LICENSE.txt "$dir"/LICENSE.md "$dir"/COPYING; do
		[ -f "$f" ] || continue
		found=1
		k=$(kind "$f")
		[ "$k" = copyleft ] && fail "$name has a licence that does not fit the Apache License 2.0: read $f"
		[ "$k" = unknown ] && fail "$name has a licence this script does not know: read $f"
		printf '%s\n' "================================================================================"
		printf '%s\n' "$name"
		printf 'Version: %s\n' "$version"
		printf 'Licence: %s\n' "$k"
		printf '%s\n\n' "================================================================================"
		cat "$f"
		printf '\n'
	done
	[ "$found" = 1 ] || fail "$name has no licence file in $dir"
	for f in "$dir"/NOTICE "$dir"/NOTICE.txt "$dir"/PATENTS; do
		[ -f "$f" ] || continue
		printf -- '--- %s of %s ---\n\n' "$(basename "$f")" "$name"
		cat "$f"
		printf '\n'
	done
}

tmp=$(mktemp "${TMPDIR:-/tmp}/preen-notices.XXXXXX")
mods=$(mktemp "${TMPDIR:-/tmp}/preen-modules.XXXXXX")
trap 'rm -f "$tmp" "$mods"' EXIT
# The list is made on its own: in a pipe a failure of go would pass as an empty list.
(cd core && go mod edit -json) >"$tmp" || fail "go mod edit failed"
sed -n 's/.*"Path": "\(.*\)",*/\1/p' "$tmp" | sort -u >"$mods"
[ -s "$mods" ] || fail "core/go.mod names no module"
{
	printf '%s\n' "Third-party notices for Preen"
	printf '\n%s\n' "Preen holds work of others. Each part below stays under its own licence, which"
	printf '%s\n' "asks that this notice travels with the program. Preen's own terms are in LICENSE"
	printf '%s\n\n' "(the Apache License 2.0) and NOTICE."
	goroot=$(cd core && go env GOROOT)
	golicence=""
	for d in "$goroot" "$goroot/.."; do
		[ -f "$d/LICENSE" ] && { golicence=$d; break; }
	done
	[ -n "$golicence" ] || fail "the Go licence file was not found near $goroot"
	go="The Go programming language (standard library and runtime)"
	section "$go" "$(cd core && go env GOVERSION)" "$golicence"
	# Homebrew keeps the licence one folder higher than the patents. The text is the same as from Go's own archive.
	if [ "$golicence" != "$goroot" ] && [ -f "$goroot/PATENTS" ]; then
		printf -- '--- PATENTS of %s ---\n\n' "$go"
		cat "$goroot/PATENTS"
		printf '\n'
	fi
	while read -r mod; do
		[ "$mod" = "$(cd core && go list -m)" ] && continue
		dir=$(cd core && go list -m -f '{{.Dir}}' "$mod")
		[ -n "$dir" ] || { (cd core && go mod download "$mod"); dir=$(cd core && go list -m -f '{{.Dir}}' "$mod"); }
		[ -n "$dir" ] || fail "$mod is not in the module cache"
		ver=$(cd core && go list -m -f '{{.Version}}' "$mod")
		section "$mod" "$ver" "$dir"
	done <"$mods"
	# The Swift packages build resolves it here; `swift package resolve --package-path app` alone does too.
	odin=app/.build/checkouts/odin-swift
	[ -d "$odin" ] || fail "odin-swift is not resolved: run swift package resolve --package-path app"
	rev=$(sed -n 's/.*odin-swift\.git", revision: "\([0-9a-f]*\)".*/\1/p' app/Package.swift)
	[ -n "$rev" ] || fail "app/Package.swift names no revision of odin-swift"
	[ "$(git -C "$odin" rev-parse HEAD)" = "$rev" ] || fail "the checkout of odin-swift is not $rev"
	section "odin-swift (sign-in and newer data)" "$rev" "$odin"
	[ -f "$font" ] || fail "the font's licence is missing: $font"
	printf '%s\n' "================================================================================"
	printf '%s\n' "Schibsted Grotesk (font, Latin subset, woff2)"
	printf 'Licence: %s\n' "SIL Open Font License 1.1"
	printf '%s\n\n' "================================================================================"
	tr -d '\r' < "$font"
	printf '\n'
	for f in "$rules" "$eset" "$sigbase" "$phishing" "$nocoin" "$stevenblack"; do [ -f "$f" ] || fail "missing: $f"; done
	printf '%s\n' "================================================================================"
	printf '%s\n' "ESET malware-ioc (hashes of macOS malware, in the malware rules)"
	printf '%s\n' "https://github.com/eset/malware-ioc"
	printf 'Licence: %s\n' "BSD-2-Clause"
	printf '%s\n\n' "================================================================================"
	cat "$eset"
	printf '\n'
	printf '%s\n' "================================================================================"
	printf '%s\n' "signature-base (hashes of macOS malware, in the malware rules)"
	printf '%s\n' "https://github.com/Neo23x0/signature-base"
	printf 'Licence: %s\n' "Detection Rule License (DRL) 1.1"
	printf '%s\n\n' "================================================================================"
	printf '%s\n' "The rules used and their authors:"
	sed -n 's|.*"source": "signature-base, \(.*\), Detection Rule License 1.1".*|- \1|p' "$rules" | sort -u
	printf '\n'
	cat "$sigbase"
	printf '\n'
	heading "URLhaus by way of malware-filter (the malware list of the network filter)" \
		"https://gitlab.com/malware-filter/urlhaus-filter" "CC0-1.0"
	heading "Phishing.Database (the phishing list of the network filter)" \
		"https://github.com/Phishing-Database/Phishing.Database" "MIT"
	cat "$phishing"
	printf '\n'
	heading "NoCoin (the cryptomining list of the network filter)" \
		"https://github.com/hoshsadiq/adblock-nocoin-list" "MIT"
	cat "$nocoin"
	printf '\n'
	heading "DB-IP Lite country and city (the places of network addresses)" \
		"https://db-ip.com" "CC BY 4.0, https://creativecommons.org/licenses/by/4.0/"
	printf '%s\n' "IP geolocation by DB-IP (db-ip.com), CC BY 4.0."
	printf '%s\n\n' "Preen stores the ranges in its own compact format."
	heading "Natural Earth (land, countries and country outlines of the maps)" \
		"https://www.naturalearthdata.com" "public domain"
	printf '%s\n\n' "The names and points of small territories that this set does not draw are iRaven's own."
	# The lists that are in data/built and not in the app.
	heading "Steven Black hosts (the social, gambling, adult and fake news lists in data/built, not in the app)" \
		"https://github.com/StevenBlack/hosts" "MIT"
	cat "$stevenblack"
	printf '\n'
	printf '%s\n' "These lists hold the work of the projects that the collection takes them from:"
	printf '%s\n' "- social: Sinfonietta (MIT)"
	printf '%s\n' "- gambling: hostsVN, Sinfonietta (MIT)"
	printf '%s\n' "- fake news: marktron/fakenews (MIT)"
	printf '%s\n' "- adult: hostsVN, Sinfonietta, pornhosts (MIT); brijrajparmar27, Tiuxo (CC BY 4.0,"
	printf '%s\n\n' "  https://creativecommons.org/licenses/by/4.0/)"
	printf '%s\n\n' "Preen keeps only the domain names and leaves out those on shared hosts."
} > "$tmp"
mv "$tmp" "$out"
rm -f "$mods"
trap - EXIT
echo "make-notices: wrote $out"
