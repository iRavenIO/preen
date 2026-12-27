#!/bin/sh
# The signing steps of the release workflow. It runs on a build server, not on a person's Mac.
# Usage: ci-sign.sh setup | release <version> | remove
#
# setup    makes a keychain for this job from two certificate files, APP_P12_BASE64 with
#          APP_P12_PASSWORD (Developer ID Application) and INSTALLER_P12_BASE64 with
#          INSTALLER_P12_PASSWORD (Developer ID Installer). Each must bring its identity of
#          TEAM_ID. It writes SIGN_ID and INSTALLER_ID to GITHUB_ENV. After a fault nothing is left.
# release  writes the notary key from NOTARY_P8 and runs release.sh with NOTARY_KEY_ID,
#          NOTARY_ISSUER and the profiles of app/Bundle/profiles.
# remove   removes the keychain and every file of the job. It is safe to run at any time.
#
# Everything is kept in $RUNNER_TEMP/preen-sign. No password is given as an argument: security
# reads its commands from standard input.
set -eu
umask 077
fail() { echo "ci-sign: $1" >&2; exit 1; }
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
[ -n "${RUNNER_TEMP:-}" ] || fail "RUNNER_TEMP is not set"
work=$RUNNER_TEMP/preen-sign
keychain=$work/preen.keychain-db

need() {
	for v in "$@"; do
		eval "[ -n \"\${$v:-}\" ]" || fail "$v is not set"
	done
}
# quoted prints one argument for a command line that security reads.
quoted() { printf '"%s"' "$(printf '%s' "$1" | sed 's/[\\"]/\\&/g')"; }
# secure LABEL LINE: one security command, given on standard input. Its output is dropped.
secure() { printf '%s\n' "$2" | security -i >/dev/null 2>&1 || fail "$1 failed"; }

# search_list prints the keychains of the list that was saved, one path per line.
search_list() { sed -e 's/^[[:space:]]*"//' -e 's/"[[:space:]]*$//' "$work/search.before"; }

# matches TYPE: hash and name of every identity of this type and team in the job's keychain.
matches() {
	list=$(security find-identity -v -p basic "$keychain") || fail "cannot list the identities"
	printf '%s\n' "$list" | T="$1" TEAM="$TEAM_ID" awk '
		{
			q = index($0, "\"")
			if (q == 0) next
			name = substr($0, q + 1); sub(/"[^"]*$/, "", name)
			end = "(" ENVIRON["TEAM"] ")"
			if (index(name, ENVIRON["T"] ": ") == 1 && substr(name, length(name) - length(end) + 1) == end) print $2 " " name
		}' | sort -u
}
# identity TYPE SECRET: the hash of the one identity of this type and team.
identity() {
	found=$(matches "$1")
	[ -n "$found" ] || fail "$2 holds no valid \"$1\" identity of the team"
	[ "$(printf '%s\n' "$found" | wc -l | tr -d ' ')" = 1 ] || fail "$2 holds more than one \"$1\" identity of the team"
	echo "::add-mask::${found#* }" >&2
	echo "${found%% *}"
}
# import_file SECRET BASE64 PASSWORD: imports one certificate file and removes it at once.
import_file() {
	p12=$work/certificate.p12
	printf '%s' "$2" | base64 -D >"$p12" 2>/dev/null || fail "$1 is not base64"
	chmod 600 "$p12"
	secure "import of $1" "import $(quoted "$p12") -k $(quoted "$keychain") -f pkcs12 -P $(quoted "$3") -T /usr/bin/codesign -T /usr/bin/productbuild -T /usr/bin/productsign"
	rm -f "$p12"
}
# take_away puts the keychain list back and removes the keychain and every file of the job.
take_away() {
	if [ -f "$work/search.before" ]; then
		line="list-keychains -d user -s"
		while IFS= read -r k; do
			[ -z "$k" ] || line="$line $(quoted "$k")"
		done <<LIST
$(search_list)
LIST
		printf '%s\n' "$line" | security -i >/dev/null 2>&1 || echo "ci-sign: the keychain list was not restored" >&2
	fi
	[ ! -e "$keychain" ] || security delete-keychain "$keychain" >/dev/null 2>&1 || true
	rm -rf "$work"
}

case "${1:-}" in
setup)
	need APP_P12_BASE64 APP_P12_PASSWORD INSTALLER_P12_BASE64 INSTALLER_P12_PASSWORD TEAM_ID GITHUB_ENV
	echo "$TEAM_ID" | grep -Eqx '[A-Z0-9]{10}' || fail "TEAM_ID is not a team id"
	for v in "$APP_P12_PASSWORD" "$INSTALLER_P12_PASSWORD"; do
		[ "$(printf '%s' "$v" | wc -l | tr -d ' ')" = 0 ] || fail "a certificate password has a line break"
	done
	[ ! -e "$work" ] || fail "an earlier keychain is still there: run ci-sign.sh remove"
	mkdir -p "$work"
	done=no
	trap '[ "$done" = yes ] || take_away' EXIT
	trap 'exit 130' INT
	trap 'exit 143' TERM
	password=$(openssl rand -hex 24)
	echo "::add-mask::$password"
	security list-keychains -d user >"$work/search.before" || fail "cannot read the keychain list"
	secure "create-keychain" "create-keychain -p $(quoted "$password") $(quoted "$keychain")"
	secure "set-keychain-settings" "set-keychain-settings -lut 21600 $(quoted "$keychain")"
	secure "unlock-keychain" "unlock-keychain -p $(quoted "$password") $(quoted "$keychain")"

	import_file APPLE_APPLICATION_P12_BASE64 "$APP_P12_BASE64" "$APP_P12_PASSWORD"
	app_id=$(identity "Developer ID Application" APPLE_APPLICATION_P12_BASE64)
	# Each file brings its own identity, so this one may not be there yet.
	early=$(matches "Developer ID Installer")
	[ -z "$early" ] || fail "APPLE_APPLICATION_P12_BASE64 holds a \"Developer ID Installer\" identity: it belongs in APPLE_INSTALLER_P12_BASE64"
	import_file APPLE_INSTALLER_P12_BASE64 "$INSTALLER_P12_BASE64" "$INSTALLER_P12_PASSWORD"
	installer_id=$(identity "Developer ID Installer" APPLE_INSTALLER_P12_BASE64)

	secure "set-key-partition-list" "set-key-partition-list -S apple-tool:,apple:,codesign: -s -k $(quoted "$password") $(quoted "$keychain")"
	line="list-keychains -d user -s $(quoted "$keychain")"
	while IFS= read -r k; do
		[ -z "$k" ] || line="$line $(quoted "$k")"
	done <<LIST
$(search_list)
LIST
	secure "list-keychains" "$line"
	printf 'SIGN_ID=%s\nINSTALLER_ID=%s\n' "$app_id" "$installer_id" >>"$GITHUB_ENV"
	done=yes
	echo "ci-sign: the keychain holds both identities"
	;;
release)
	[ $# -eq 2 ] || fail "usage: ci-sign.sh release <version>"
	need NOTARY_P8 NOTARY_KEY_ID NOTARY_ISSUER SIGN_ID INSTALLER_ID
	mkdir -p "$work"
	key=$work/notary.p8
	trap 'rm -f "$key"' EXIT
	trap 'exit 130' INT
	trap 'exit 143' TERM
	printf '%s\n' "$NOTARY_P8" >"$key"
	chmod 600 "$key"
	unset NOTARY_P8
	profiles=$root/app/Bundle/profiles
	# The files of a release are for everybody to read. APP_SDK is empty: Xcode picks the SDK.
	umask 022
	NOTARY_KEY=$key APP_PROFILE=$profiles/app.provisionprofile MONITOR_PROFILE=$profiles/monitor.provisionprofile \
		FILTER_PROFILE=$profiles/filter.provisionprofile APP_SDK="" "$here/release.sh" "$2"
	for f in "Preen-$2.dmg" "Preen-$2.dmg.sha256" "Preen-$2.pkg" "Preen-$2.pkg.sha256"; do
		[ -f "$root/build/$f" ] || fail "release.sh made no $f"
	done
	;;
remove)
	take_away
	;;
*) fail "usage: ci-sign.sh setup | release <version> | remove" ;;
esac
