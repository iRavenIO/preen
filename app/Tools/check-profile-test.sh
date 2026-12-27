#!/bin/sh
# Proves that check-profile.sh refuses what it should. The profiles are signed with a
# throwaway certificate that stays in a temporary folder; no keychain is touched.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/preen-profile-test.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

/usr/bin/openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj "/CN=Preen test" \
	-keyout "$tmp/key.pem" -out "$tmp/cert.pem" >/dev/null 2>&1

team=TESTTEAM01
bundle=dev.koushamad.preen.monitor
key=com.apple.developer.endpoint-security.client

# make <name> <team> <app id> <entitlement xml> <expiry> <all devices xml>
make() {
	cat > "$tmp/$1.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>TeamIdentifier</key><array><string>$2</string></array>
<key>ExpirationDate</key><date>$5</date>
$6
<key>Entitlements</key><dict>
<key>com.apple.application-identifier</key><string>$3</string>
<key>com.apple.developer.team-identifier</key><string>$2</string>
$4
</dict>
</dict></plist>
PLIST
	/usr/bin/openssl smime -sign -binary -nodetach -outform der -signer "$tmp/cert.pem" -inkey "$tmp/key.pem" \
		-in "$tmp/$1.plist" -out "$tmp/$1.provisionprofile"
}
yes="<key>$key</key><true/>"
all="<key>ProvisionsAllDevices</key><true/>"
later=2099-01-01T00:00:00Z

make good $team $team.$bundle "$yes" $later "$all"
make other-app $team $team.dev.koushamad.preen "$yes" $later "$all"
make longer-app $team $team.$bundle.more "$yes" $later "$all"
make wildcard $team "$team.*" "$yes" $later "$all"
make other-prefix $team OTHERTEAM1.$bundle "$yes" $later "$all"
make no-entitlement $team $team.$bundle "" $later "$all"
make false-entitlement $team $team.$bundle "<key>$key</key><false/>" $later "$all"
make text-entitlement $team $team.$bundle "<key>$key</key><string>true</string>" $later "$all"
make expired $team $team.$bundle "$yes" 2020-01-01T00:00:00Z "$all"
make no-devices $team $team.$bundle "$yes" $later ""
make false-devices $team $team.$bundle "$yes" $later "<key>ProvisionsAllDevices</key><false/>"
make short-team SHORT SHORT.$bundle "$yes" $later "$all"
make lower-team testteam01 testteam01.$bundle "$yes" $later "$all"

# A value in a list: the network filter's entitlement and the app group.
ne=com.apple.developer.networking.networkextension
value=content-filter-provider-systemextension
groups=com.apple.security.application-groups
group=@TEAM@.dev.koushamad.preen
list() { # key strings...
	printf '<key>%s</key><array>' "$1"
	shift
	for s in "$@"; do printf '<string>%s</string>' "$s"; done
	printf '</array>'
}
id=$team.$bundle
make ne-good $team $id "$(list $ne other-value $value)" $later "$all"
make ne-development $team $id "$(list $ne content-filter-provider)" $later "$all"
make ne-longer $team $id "$(list $ne $value-more)" $later "$all"
make ne-empty $team $id "$(list $ne)" $later "$all"
make ne-wildcard-value $team $id "$(list $ne '*')" $later "$all"
make ne-text $team $id "<key>$ne</key><string>$value</string>" $later "$all"
make ne-true $team $id "<key>$ne</key><true/>" $later "$all"
make ne-wildcard-app $team "$team.*" "$(list $ne $value)" $later "$all"
make ne-expired $team $id "$(list $ne $value)" 2020-01-01T00:00:00Z "$all"
make ne-other-team OTHERTEAM1 $id "$(list $ne $value)" $later "$all"
make group-good $team $id "$(list $groups $team.dev.koushamad.preen)" $later "$all"
make group-team-wildcard $team $id "$(list $groups "$team.*")" $later "$all"
make group-other $team $id "$(list $groups $team.dev.koushamad.other)" $later "$all"
make group-other-team $team $id "$(list $groups OTHERTEAM1.dev.koushamad.preen)" $later "$all"
make group-other-wildcard $team $id "$(list $groups 'OTHERTEAM1.*')" $later "$all"
make group-any $team $id "$(list $groups '*')" $later "$all"
keys=keychain-access-groups
make keys-good $team $id "$(list $keys $team.dev.koushamad.preen)" $later "$all"
make keys-team-wildcard $team $id "$(list $keys "$team.*")" $later "$all"
make keys-other $team $id "$(list $keys $team.dev.koushamad.other)" $later "$all"
make keys-other-wildcard $team $id "$(list $keys 'OTHERTEAM1.*')" $later "$all"
make keys-any $team $id "$(list $keys '*')" $later "$all"
make group-expired $team $id "$(list $groups $team.dev.koushamad.preen)" 2020-01-01T00:00:00Z "$all"
echo "not a profile" > "$tmp/garbage.provisionprofile"
cp "$tmp/good.plist" "$tmp/unsigned.provisionprofile"

cases=0
failed=0
# run <name> <expected status> <expected text of the message, or nothing> [--team]
run() {
	cases=$((cases + 1))
	rc=0
	"$here/check-profile.sh" ${4:-} "$tmp/$1.provisionprofile" $bundle $key >"$tmp/out" 2>"$tmp/err" || rc=$?
	ok=yes
	[ "$rc" -eq "$2" ] || ok=no
	if [ "$2" -ne 0 ]; then
		grep -qF -- "$3" "$tmp/err" || ok=no
		[ ! -s "$tmp/out" ] || ok=no
	fi
	# Nothing of the profile is in a message.
	if grep -Eiq "$team|testteam|OTHERTEAM|SHORT|2020-|2099-" "$tmp/err"; then ok=no; fi
	if [ "$ok" = no ]; then
		echo "FAIL: $1 (status $rc): $(cat "$tmp/err")" >&2
		failed=$((failed + 1))
	fi
}

run good 0 ""
[ ! -s "$tmp/out" ] && [ ! -s "$tmp/err" ] || { echo "FAIL: good: it printed something" >&2; failed=$((failed + 1)); }
run good 0 "" --team
[ "$(cat "$tmp/out")" = "$team" ] || { echo "FAIL: --team did not print the team alone" >&2; failed=$((failed + 1)); }
run missing 1 "cannot be read"
run garbage 1 "cannot be read"
run unsigned 1 "cannot be read"
run other-app 1 "another app id"
run longer-app 1 "another app id"
run wildcard 1 "another app id"
run other-prefix 1 "another app id"
run no-entitlement 1 "does not grant"
run false-entitlement 1 "does not grant"
run text-entitlement 1 "does not grant"
run expired 1 "has expired"
run no-devices 1 "not for Developer ID"
run false-devices 1 "not for Developer ID"
run short-team 1 "right form"
run lower-team 1 "right form"
run expired 1 "has expired" --team

# runv <name> <key> <value> <expected status> <expected text>
runv() {
	cases=$((cases + 1))
	rc=0
	"$here/check-profile.sh" "$tmp/$1.provisionprofile" $bundle "$2" "$3" >"$tmp/out" 2>"$tmp/err" || rc=$?
	ok=yes
	[ "$rc" -eq "$4" ] && [ ! -s "$tmp/out" ] || ok=no
	if [ "$4" -ne 0 ]; then grep -qF -- "$5" "$tmp/err" || ok=no; else [ ! -s "$tmp/err" ] || ok=no; fi
	if grep -Eiq "$team|OTHERTEAM|2020-|2099-" "$tmp/err"; then ok=no; fi
	if [ "$ok" = no ]; then
		echo "FAIL: $1 with a value (status $rc): $(cat "$tmp/err")" >&2
		failed=$((failed + 1))
	fi
}
runv ne-good $ne $value 0 ""
for p in ne-development ne-longer ne-empty ne-wildcard-value ne-text ne-true no-entitlement; do
	runv $p $ne $value 1 "does not grant"
done
runv ne-wildcard-app $ne $value 1 "another app id"
runv ne-expired $ne $value 1 "has expired"
runv ne-other-team $ne $value 1 "another app id"
runv group-good $groups $group 0 ""
runv group-team-wildcard $groups $group 0 ""
# A profile that names no group: enough for a group of its own team, for no other.
runv no-entitlement $groups $group 0 ""
runv no-entitlement $groups OTHERTEAM1.dev.koushamad.preen 1 "does not grant"
for p in group-other group-other-team group-other-wildcard group-any; do
	runv $p $groups $group 1 "does not grant"
done
runv keys-good $keys $group 0 ""
runv keys-team-wildcard $keys $group 0 ""
runv keys-team-wildcard $keys OTHERTEAM1.dev.koushamad.preen 1 "does not grant"
# Unlike an app group, a keychain group has to be named by the profile.
for p in no-entitlement keys-other keys-other-wildcard keys-any; do
	runv $p $keys $group 1 "does not grant"
done
runv group-expired $groups $group 1 "has expired"
# A list is not the boolean a key without a value must be.
run ne-good 1 "does not grant"

want_cases=46
[ "$cases" -eq "$want_cases" ] || { echo "check-profile-test: ran $cases cases, expected $want_cases" >&2; exit 1; }
[ "$failed" -eq 0 ] || { echo "check-profile-test: $failed failed" >&2; exit 1; }
echo "check-profile-test: ok ($cases cases)"
