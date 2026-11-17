#!/bin/sh
# Writes THIRD-PARTY-NOTICES: the name, version, licence and notice of every Go module that
# core/go.mod names (direct and indirect), and of the Go language itself, whose library and
# runtime are part of the programs. The window links only what macOS brings.
# Usage: make-notices.sh [output file]   (run from the repository root)
# It stops when a module has no licence file or a licence of a kind that is not on the list below:
# a new kind must be read by a person first.
set -eu
out=${1:-THIRD-PARTY-NOTICES}
[ -f core/go.mod ] || { echo "make-notices: run it from the repository root" >&2; exit 2; }
fail() { echo "make-notices: $1" >&2; exit 1; }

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
		[ "$k" = copyleft ] && fail "$name has a licence that does not allow Preen's terms: read $f"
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
trap 'rm -f "$tmp"' EXIT
{
	printf '%s\n' "Third-party notices for Preen"
	printf '\n%s\n' "Preen holds work of others. Each part below stays under its own licence, which"
	printf '%s\n' "asks that this notice travels with the program. Preen's own terms are in LICENSE"
	printf '%s\n\n' "(the source code) and LICENSE-APP.md (the app and its installer)."
	goroot=$(cd core && go env GOROOT)
	golicence=""
	for d in "$goroot" "$goroot/.."; do
		[ -f "$d/LICENSE" ] && { golicence=$d; break; }
	done
	[ -n "$golicence" ] || fail "the Go licence file was not found near $goroot"
	section "The Go programming language (standard library and runtime)" "$(cd core && go env GOVERSION)" "$golicence"
	if [ "$golicence" != "$goroot" ] && [ -f "$goroot/PATENTS" ]; then
		printf -- '--- PATENTS of the Go programming language ---\n\n'
		cat "$goroot/PATENTS"
		printf '\n'
	fi
	(cd core && go mod edit -json | sed -n 's/.*"Path": "\(.*\)",*/\1/p' | sort -u) | while read -r mod; do
		[ "$mod" = "$(cd core && go list -m)" ] && continue
		dir=$(cd core && go list -m -f '{{.Dir}}' "$mod")
		[ -n "$dir" ] || { (cd core && go mod download "$mod"); dir=$(cd core && go list -m -f '{{.Dir}}' "$mod"); }
		[ -n "$dir" ] || fail "$mod is not in the module cache"
		ver=$(cd core && go list -m -f '{{.Version}}' "$mod")
		section "$mod" "$ver" "$dir"
	done
} > "$tmp"
mv "$tmp" "$out"
trap - EXIT
echo "make-notices: wrote $out"
