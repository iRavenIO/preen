#!/bin/sh
# Checks that a provisioning profile lets one program of Preen claim one entitlement
# in a Developer ID build.
# Usage: check-profile.sh [--team] <profile> <bundle id> <entitlement key> [<value>]
# Without a value the profile must grant the key as true. With one the key must be a list that holds
# it. @TEAM@ in the value stands for the profile's own team, so a caller can name an app group.
# On success it prints nothing. With --team it prints the team id, for the Makefile.
# No message holds the team id or another value of the profile.
# It does not judge who signed the profile: macOS does that when the program starts.
set -eu
LC_ALL=C
export LC_ALL

want_team=no
if [ "${1:-}" = "--team" ]; then
	want_team=yes
	shift
fi
[ $# -eq 3 ] || [ $# -eq 4 ] || { echo "check-profile: usage: check-profile.sh [--team] <profile> <bundle id> <entitlement key> [<value>]" >&2; exit 2; }
profile=$1
bundle=$2
key=$3
value=${4:-}
fail() { echo "check-profile: the profile for $bundle: $1" >&2; exit 1; }
case "$key" in ""|*[!A-Za-z0-9.-]*) fail "bad entitlement key" ;; esac
[ $# -eq 3 ] || case "$value" in ""|*[!A-Za-z0-9@_.-]*) fail "bad entitlement value" ;; esac

tmp=$(mktemp -d "${TMPDIR:-/tmp}/preen-profile.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
plist=$tmp/profile.plist

[ -f "$profile" ] && [ -r "$profile" ] || fail "cannot be read"
security cms -D -i "$profile" -o "$plist" >/dev/null 2>&1 || fail "cannot be read: not a signed profile"
plutil -lint "$plist" >/dev/null 2>&1 || fail "cannot be read: it holds no property list"

pb() { /usr/libexec/PlistBuddy -c "Print $1" "$plist" 2>/dev/null; }
# The XML form keeps the type: the string "true" is not true.
pbx() { /usr/libexec/PlistBuddy -x -c "Print $1" "$plist" 2>/dev/null; }
is_true() { pbx "$1" | grep -qx '<true/>'; }
# Whether the list at $1 holds the string $2, compared whole. A lone string is not a list.
holds() {
	pbx "$1" | grep -qx '<array>' || pbx "$1" | grep -qx '<array/>' || return 1
	i=0
	while item=$(pbx "$1:$i"); do
		printf '%s\n' "$item" | grep -qxF -- "<string>$2</string>" && return 0
		i=$((i + 1))
	done
	return 1
}

team=$(pb ':TeamIdentifier:0') || fail "has no team"
case "$team" in
	[A-Z0-9][A-Z0-9][A-Z0-9][A-Z0-9][A-Z0-9][A-Z0-9][A-Z0-9][A-Z0-9][A-Z0-9][A-Z0-9]) ;;
	*) fail "its team id does not have the right form" ;;
esac
appid=$(pb ':Entitlements:com.apple.application-identifier') || fail "has no app id"
# A quoted pattern: a wildcard in the profile never matches.
[ "$appid" = "$team.$bundle" ] || fail "it is for another app id"
[ "$(pb ':Entitlements:com.apple.developer.team-identifier')" = "$team" ] || fail "its entitlements name another team or none"
if [ -z "$value" ]; then
	is_true ":Entitlements:$key" || fail "it does not grant $key"
else
	want=$(printf '%s\n' "$value" | sed "s/@TEAM@/$team/g")
	if ! holds ":Entitlements:$key" "$want"; then
		# For app groups alone, the profile may allow every group of its team, or name no group at all:
		# macOS needs no profile for a group that begins with the team of the signature. A keychain group must be
		# granted, by its name or as every group of the team.
		[ "$key" = com.apple.security.application-groups ] && [ "${want#"$team".}" != "$want" ] \
			&& { holds ":Entitlements:$key" "$team.*" || ! pbx ":Entitlements:$key" >/dev/null; } \
			|| { [ "$key" = keychain-access-groups ] && [ "${want#"$team".}" != "$want" ] && holds ":Entitlements:$key" "$team.*"; } || fail "it does not grant the value of $key that is claimed"
	fi
fi
end=$(pbx ':ExpirationDate' | sed -n 's|^<date>\(.*\)</date>$|\1|p')
case "$end" in
	[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9]Z) ;;
	*) fail "has no expiry date" ;;
esac
now=$(date -u +%Y-%m-%dT%H:%M:%SZ)
expr "x$end" \> "x$now" >/dev/null || fail "it has expired"
is_true ':ProvisionsAllDevices' || fail "it is not for Developer ID"

[ "$want_team" = no ] || printf '%s\n' "$team"
