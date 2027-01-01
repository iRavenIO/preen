#!/bin/sh
# Tests ci-notes.sh, ci-sign.sh, ci-publish.sh, ci-tested.sh and ci-go-test.sh in a made-up tree. security, gh,
# go and release.sh are stand-ins: no keychain is touched and GitHub is not called.
# Usage: ci-test.sh
# CI_SCRIPTS names another folder to take the scripts from, to see the test fail on a changed copy.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
src=${CI_SCRIPTS:-$here}
tmp=$(mktemp -d "${TMPDIR:-/tmp}/preen-ci-test.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
repo=$tmp/repo
bin=$tmp/bin
state=$tmp/state
mkdir -p "$repo/app/Tools" "$repo/core" "$bin" "$state"
for s in ci-notes.sh ci-sign.sh ci-publish.sh ci-tested.sh ci-go-test.sh; do cp "$src/$s" "$repo/app/Tools/"; done
printf '# Changelog\n\n## 1.2.3\n\n- New.\n\n## 1.2.2\n\n- Old.\n\n## 1.2.1\n\n## 1.2.0\n\n- x\n' >"$repo/CHANGELOG.md"

cat >"$bin/security" <<'S'
#!/bin/sh
echo "security $*" >>"$STATE/calls"
case "$1" in
	-i)
		IFS= read -r line
		echo "$line" >>"$STATE/stdin"
		case "$line" in
			import*)
				# The made-up file says which identities it brings.
				n=$(grep -c '^import' "$STATE/stdin")
				[ "${IMPORT_FAILS:-0}" != "$n" ] || exit 1
				file=${line#import \"}
				file=${file%%\"*}
				cat "$file" >>"$STATE/identities" ;;
			create-keychain*) : >"$RUNNER_TEMP/preen-sign/preen.keychain-db" ;;
		esac ;;
	list-keychains) echo '    "/made up/login.keychain-db"' ;;
	find-identity) cat "$STATE/identities" ;;
esac
S
cat >"$bin/gh" <<'S'
#!/bin/sh
echo "gh $*" >>"$STATE/calls"
case "$1 $2" in
	"api --paginate") [ -z "${LIST_FAILS:-}" ] || exit 1; cat "$STATE/releases" ;;
	"release create") ;;
	"release upload") shift 3; mkdir -p "$STATE/up"; cp "$@" "$STATE/up/" ;;
	"release download")
		mkdir -p "$5"; cp "$STATE/up/"* "$5/"
		[ -z "${CORRUPT:-}" ] || echo x >>"$5/${CORRUPT}" ;;
esac
S
cat >"$bin/go" <<'S'
#!/bin/sh
case "$1 $2" in
	"list -m") echo m ;;
	"list -tags") printf 'm/a|%s/a|fmt\nm/b|%s/b|sync\nm/c|%s/c|fmt\nm/executor|%s/a|sync\nm/scanner|%s/a|fmt\n' "$STATE" "$STATE" "$STATE" "$STATE" "$STATE" ;;
	test*)
		echo "go $*" >>"$STATE/calls"
		# A made-up output in goout stands for what go test says; else every package ran its tests.
		if [ -f "$STATE/goout" ]; then
			cat "$STATE/goout"
			exit "$(cat "$STATE/gostatus")"
		fi
		for a; do case "$a" in m/*) printf 'ok  \t%s\t0.1s\n' "$a" ;; esac; done ;;
esac
S
cat >"$repo/app/Tools/release.sh" <<'S'
#!/bin/sh
echo "release $* key=$(cat "$NOTARY_KEY") mode=$(stat -f %Lp "$NOTARY_KEY") p8=${NOTARY_P8:-unset} sdk=${APP_SDK-unset}" >>"$STATE/calls"
[ -z "${RELEASE_FAILS:-}" ] || exit 1
mkdir -p "$(dirname "$0")/../../build"
for e in dmg dmg.sha256 pkg pkg.sha256; do : >"$(dirname "$0")/../../build/Preen-$1.$e"; done
S
chmod 755 "$bin"/* "$repo/app/Tools/release.sh"

failed=0
bad() { echo "FAIL $1"; failed=1; }
run() { # run <VAR=value...> -- <script> <args...>
	vars=""
	while [ "$1" != -- ]; do vars="$vars $1"; shift; done
	shift
	s=$1; shift
	# shellcheck disable=SC2086
	env -i PATH="$bin:/usr/bin:/bin" STATE="$state" TMPDIR="$tmp" RUNNER_TEMP="$tmp/runner" $vars /bin/sh "$repo/app/Tools/$s" "$@" >"$tmp/out" 2>&1
}
no_call() { if grep -q -- "$1" "$state/calls"; then bad "$2"; fi; }

# ci-notes.sh
run -- ci-notes.sh 1.2.3 || bad "notes"
grep -q New "$tmp/out" || bad "notes: text"
if grep -q Old "$tmp/out"; then bad "notes: holds the next section"; fi
for v in v1.2.3 1.2 1.2.3-rc1 9.9.9 1.2.1 data-1; do
	if run -- ci-notes.sh "$v"; then bad "notes: accepted $v"; fi
done
if run -- ci-notes.sh '1.2.3
x'; then bad "notes: accepted a tag of two lines"; fi

# ci-sign.sh
team=TEAM000000
# A made-up certificate file is the lines that find-identity will list after its import.
application="  1) AAAA \"Developer ID Application: Made Up ($team)\""
installer="  2) BBBB \"Developer ID Installer: Made Up ($team)\""
other='  3) CCCC "Developer ID Application: Other (OTHER00000)"'
b64() { printf '%s\n' "$@" | base64 | tr -d '\n'; }
reset() {
	rm -rf "$tmp/runner" "$repo/build"
	: >"$state/calls"; : >"$state/stdin"; : >"$state/env"
	echo "$other" >"$state/identities"
}
# setup <application file> <installer file> <VAR=value...>
setup() {
	a=$1 i=$2; shift 2
	run APP_P12_BASE64="$a" APP_P12_PASSWORD='pw"SECRET' INSTALLER_P12_BASE64="$i" INSTALLER_P12_PASSWORD=pwSECRET2 \
		TEAM_ID="$team" GITHUB_ENV="$state/env" "$@" -- ci-sign.sh setup
}
# nothing_left <label>: no file, no keychain, the list as before, nothing handed on.
nothing_left() {
	[ ! -e "$tmp/runner/preen-sign" ] || bad "$1: files stay"
	[ ! -s "$state/env" ] || bad "$1: identities were handed on"
}
# The values hold no space, so they can pass through run.
app_p12=$(b64 "$application")
inst_p12=$(b64 "$installer")

reset; setup "$app_p12" "$inst_p12" || bad "sign: setup"
[ "$(cat "$state/env")" = "SIGN_ID=AAAA
INSTALLER_ID=BBBB" ] || bad "sign: identities"
no_call SECRET "sign: a password is in an argument list"
grep -qF -- '-P "pw\"SECRET"' "$state/stdin" || bad "sign: the password is not quoted"
grep -qF -- '-P "pwSECRET2"' "$state/stdin" || bad "sign: the installer file does not get its password"
[ "$(grep -c '^import ' "$state/stdin")" = 2 ] || bad "sign: not two imports"
grep -q '^set-key-partition-list ' "$state/stdin" || bad "sign: no partition list"
grep -q '^list-keychains -d user -s ".*preen.keychain-db" "/made up/login.keychain-db"$' "$state/stdin" || bad "sign: search list"
[ ! -e "$tmp/runner/preen-sign/certificate.p12" ] || bad "sign: a p12 stays"

: >"$state/stdin"; run -- ci-sign.sh remove || bad "sign: remove"
grep -qx 'list-keychains -d user -s "/made up/login.keychain-db"' "$state/stdin" || bad "sign: the search list is not restored"
grep -q '^security delete-keychain ' "$state/calls" || bad "sign: the keychain is not deleted"
[ ! -e "$tmp/runner/preen-sign" ] || bad "sign: files stay"
run -- ci-sign.sh remove || bad "sign: remove twice"

reset; if setup "$app_p12" ""; then bad "sign: one certificate file missing"; fi
grep -q "INSTALLER_P12_BASE64 is not set" "$tmp/out" || bad "sign: the missing value is not named"
[ ! -s "$state/stdin" ] || bad "sign: a keychain was made without both files"

reset; if setup "$inst_p12" "$app_p12"; then bad "sign: the two files swapped"; fi
grep -q 'APPLE_APPLICATION_P12_BASE64 holds no valid "Developer ID Application"' "$tmp/out" || bad "sign: swapped: no clear message"
nothing_left "sign: swapped"

reset; if setup "$app_p12" "$app_p12"; then bad "sign: an application certificate as the installer one"; fi
grep -q 'APPLE_INSTALLER_P12_BASE64 holds no valid "Developer ID Installer"' "$tmp/out" || bad "sign: wrong second file: no clear message"
nothing_left "sign: wrong second file"

reset; if setup "$(b64 "$application" "$installer")" "$inst_p12"; then bad "sign: both identities in the first file"; fi
nothing_left "sign: both identities in the first file"

reset; if setup "$app_p12" "$inst_p12" IMPORT_FAILS=2; then bad "sign: a failed second import passed"; fi
nothing_left "sign: second import failed"
grep -q '^security delete-keychain ' "$state/calls" || bad "sign: second import failed: the keychain stays"
grep -qx 'list-keychains -d user -s "/made up/login.keychain-db"' "$state/stdin" || bad "sign: second import failed: the list is not restored"

reset; if setup "$app_p12" "$inst_p12" IMPORT_FAILS=1; then bad "sign: a failed first import passed"; fi
nothing_left "sign: first import failed"

reset; if setup "$(b64 "$other")" "$inst_p12"; then bad "sign: an identity of another team accepted"; fi
nothing_left "sign: another team"
reset; if setup "$(b64 "$application" "  4) DDDD \"Developer ID Application: Second ($team)\"")" "$inst_p12"; then bad "sign: two identities accepted"; fi
nothing_left "sign: two identities"

rel() { run NOTARY_P8=KEYTEXT NOTARY_KEY_ID=k NOTARY_ISSUER=i SIGN_ID=AAAA INSTALLER_ID=BBBB "$@" -- ci-sign.sh release 1.2.3; }
reset; rel || bad "sign: release"
grep -qx "release 1.2.3 key=KEYTEXT mode=600 p8=unset sdk=" "$state/calls" || bad "sign: release.sh was not run as expected"
[ ! -e "$tmp/runner/preen-sign/notary.p8" ] || bad "sign: the notary key stays"
reset; if rel RELEASE_FAILS=1; then bad "sign: a failed release passed"; fi
[ ! -e "$tmp/runner/preen-sign/notary.p8" ] || bad "sign: the notary key stays after a fault"

# ci-publish.sh
files=$tmp/files
pub() {
	rm -rf "$state/up"; : >"$state/calls"
	run GH_REPO=o/r GH_TOKEN=x "$@" -- ci-publish.sh 1.2.3 "$files"
}
made() {
	rm -rf "$files"; mkdir -p "$files"
	for e in pkg dmg; do
		echo "$e" >"$files/Preen-1.2.3.$e"
		(cd "$files" && shasum -a 256 "Preen-1.2.3.$e" >"Preen-1.2.3.$e.sha256")
	done
	echo 1.2.2 >"$state/releases"
}
made; pub || bad "publish"
grep -q '^gh release create 1.2.3 --draft --verify-tag ' "$state/calls" || bad "publish: not a draft first"
[ "$(grep -n 'release download' "$state/calls" | cut -d: -f1)" -lt "$(grep -n 'draft=false' "$state/calls" | cut -d: -f1)" ] || bad "publish: public before the check"
no_call 'release delete' "publish: deleted a good release"
[ "$(cat "$state/up/SHA256SUMS")" = "$(cd "$files" && shasum -a 256 Preen-1.2.3.pkg Preen-1.2.3.dmg)" ] || bad "publish: SHA256SUMS"
grep -Eqx '[0-9a-f]{64}  Preen-1.2.3.pkg' "$state/up/SHA256SUMS" || bad "publish: SHA256SUMS holds no plain name"
[ "$(find "$state/up" -type f | wc -l | tr -d ' ')" = 5 ] || bad "publish: not five files"
made; echo "0000  Preen-1.2.3.pkg" >"$files/SHA256SUMS"; if pub; then bad "publish: a wrong SHA256SUMS passed"; fi
no_call 'release create' "publish: made a release with a wrong SHA256SUMS"
made; if pub CORRUPT=SHA256SUMS; then bad "publish: a changed SHA256SUMS passed"; fi
no_call 'draft=false' "publish: a changed SHA256SUMS was made public"
made; if pub CORRUPT=Preen-1.2.3.dmg; then bad "publish: a changed download passed"; fi
no_call 'draft=false' "publish: a changed download was made public"
grep -q '^gh release delete 1.2.3 --yes' "$state/calls" || bad "publish: the draft stays"
made; echo 1.2.3 >>"$state/releases"; if pub; then bad "publish: overwrote a release"; fi
no_call 'release create\|release upload\|release delete\|release edit' "publish: touched a release that exists"
made; if pub LIST_FAILS=1; then bad "publish: went on without the list"; fi
no_call 'release create' "publish: made a release without the list"
made; echo changed >>"$files/Preen-1.2.3.pkg"; if pub; then bad "publish: a wrong checksum passed"; fi
no_call 'release create' "publish: made a release with a wrong checksum"
made; rm "$files/Preen-1.2.3.dmg"; if pub; then bad "publish: a missing file passed"; fi

# ci-go-test.sh
# shellcheck disable=SC2016 # the stand-in expands them
printf '#!/bin/sh\necho "safe-test $1 $2" >>"$STATE/calls"\nexec "$@"\n' >"$repo/app/Tools/safe-test.sh"
chmod 755 "$repo/app/Tools/safe-test.sh"
for p in a b c; do mkdir -p "$state/$p"; echo "package $p" >"$state/$p/$p.go"; done
printf 'package c\nfunc f() {\n\tgo func() {}()\n}\n' >"$state/c/c.go"
gotest() { : >"$state/calls"; run -- ci-go-test.sh "$@"; }
gotest plain rest || bad "go: plain rest failed"
grep -qx 'safe-test go test' "$state/calls" || bad "go: the tests do not run under safe-test.sh"
grep -q ' m/a m/b m/c$' "$state/calls" || bad "go: plain rest"
gotest tagged scanner || bad "go: tagged scanner failed"
grep -q -- '-tags preentest m/scanner$' "$state/calls" || bad "go: tagged scanner"
gotest race rest || bad "go: race rest failed"
grep -q -- '-tags preentest -race m/b m/c$' "$state/calls" || bad "go: race rest"
# go_says <status> <line...>: the next go test prints the lines and ends with the status.
go_says() {
	echo "$1" >"$state/gostatus"; shift
	printf '%b\n' "$@" >"$state/goout"
}
go_says 0 'ok  \tm/scanner\t0.1s [no tests to run]' 'ok  \tm/executor\t0.1s [no tests to run]'
for m in 'tagged scanner' 'race executor'; do
	# shellcheck disable=SC2086
	if gotest $m; then bad "go: $m: a part without a test that ran passed"; fi
	grep -qx "ci-go-test: no test ran in: $m" "$tmp/out" || bad "go: $m: the part is not named"
done
grep -qF '[no tests to run]' "$tmp/out" || bad "go: the output of go test is not shown"
go_says 0 '?   \tm/scanner\t[no test files]'
if gotest tagged scanner; then bad "go: a part without test files passed"; fi
gotest plain scanner || bad "go: a plain part without test files failed"
go_says 0 '?   \tm/a\t[no test files]' 'ok  \tm/b\t0.1s [no tests to run]' 'ok  \tm/c\t0.1s'
gotest tagged rest || bad "go: a part with one package that ran its tests failed"
go_says 3 'FAIL\tm/executor\t0.1s'
status=0; gotest race executor || status=$?
[ "$status" = 3 ] || bad "go: the status of go test is lost"
grep -q FAIL "$tmp/out" || bad "go: the output of a failed go test is not shown"
rm "$state/goout" "$state/gostatus"
if gotest race nothing; then bad "go: an unknown part passed"; fi
if gotest speed all; then bad "go: speed without a test that measures passed"; fi
mkdir -p "$repo/core/x/y"
printf 'package y\n\nfunc TestA(t *testing.T) {\n\tt.Log(1)\n}\n\nfunc TestB(t *testing.T) {\n\tspeedtest.Slow(t, "x")\n}\n' >"$repo/core/x/y/y_test.go"
gotest speed all || bad "go: speed failed"
grep -q -- '-run ^(TestB)\$ ./x/y$' "$state/calls" || bad "go: speed runs other tests"
if gotest speed rest; then bad "go: a part of speed passed"; fi

# ci-tested.sh. GitHub's answers are files named after the question; a question without one is not answered.
hub=$tmp/hub
mkdir "$tmp/bin2"
cat >"$tmp/bin2/gh" <<'S'
#!/bin/sh
url='' expr=''
while [ $# -gt 0 ]; do
	case "$1" in
		--jq) expr=$2; shift ;;
		repos/o/r/*) url=${1#repos/o/r/} ;;
	esac
	shift
done
file=$HUB/$(printf %s "$url" | tr -c 'A-Za-z0-9\n' _)
[ -f "$file" ] || { echo "gh: no answer to $url" >&2; exit 1; }
exec /usr/bin/jq -r "$expr" "$file"
S
chmod 755 "$tmp/bin2/gh"
id() { printf "%040d" "$1"; }
commit=$(id 1) head=$(id 2) before=$(id 3)
says() { printf '%s\n' "$2" >"$hub/$(printf %s "$1" | tr -c 'A-Za-z0-9\n' _)"; }
jobs_of() { # <run> <before the names> <name that is not green>
	sed -n "/^required='/,/'\$/p" "$repo/app/Tools/ci-tested.sh" | sed "s/^required='//; s/'\$//" | while IFS= read -r n; do
		c=success; [ "$n" != "$3" ] || c=${BROKEN:-failure}
		printf '{"name":"%s%s","conclusion":"%s"}\n' "$2" "$n" "$c"
	done | /usr/bin/jq -s '{jobs: (. + [{name: "window tests (a report)", conclusion: null}])}' >"$tmp/jobs"
	says "actions/runs/$1/jobs?per_page=100" "$(cat "$tmp/jobs")"
}
main_runs="actions/workflows/main.yml/runs?per_page=20&event=push&branch=main&head_sha=$commit"
pull_runs="actions/workflows/ci.yml/runs?per_page=20&event=pull_request&head_sha=$head"
pull() { printf '[{"number":7,"merged_at":%s,"base":{"ref":"%s","repo":{"full_name":"o/r"}},"head":{"sha":"%s","repo":{"full_name":"%s"}}}]' "$1" "$2" "$head" "$3"; }
runs_of() { printf '{"workflow_runs":[{"id":%s,"head_repository":{"full_name":"%s"}}]}' "$1" "$2"; }
all_good() { # a pull request of two commits with a green round; main tested nothing
	rm -rf "$hub"; mkdir "$hub"
	says "$main_runs" '{"workflow_runs":[]}'
	says "commits/$commit/pulls" "$(pull '"2027-01-01"' main o/r)"
	says "pulls/7" '{"commits":2}'
	says "commits?sha=$commit&per_page=3" "[{\"sha\":\"$commit\"},{\"sha\":\"$(id 4)\"},{\"sha\":\"$before\"}]"
	says "compare/$before...$head" '{"behind_by":0}'
	says "git/commits/$commit" "{\"tree\":{\"sha\":\"$(id 9)\"}}"
	says "git/commits/$head" "{\"tree\":{\"sha\":\"$(id 9)\"}}"
	says "$pull_runs" "$(runs_of 70 o/r)"
	jobs_of 70 '' ''
}
tested() { # <true or false> <label> [commit]
	got=$(env -i PATH="$tmp/bin2:/usr/bin:/bin" HUB="$hub" GH_REPO=o/r /bin/sh "$repo/app/Tools/ci-tested.sh" "${3-$commit}" 2>"$tmp/out") ||
		bad "tested: $2: it failed"
	[ "$got" = "tested=$1" ] || bad "tested: $2: $got"
}
all_good; tested true "the pull request tested these files"
for n in 'go vet and gofmt' 'engine race rest' 'scripts and source checks'; do
	all_good; jobs_of 70 '' "$n"; tested false "$n is red"
	BROKEN=skipped; jobs_of 70 '' "$n"; BROKEN=''; tested false "$n was left out"
done
all_good; jobs_of 70 'test / ' ''; tested false "the jobs have other names"
all_good; says "$pull_runs" "$(runs_of 70 someone/r)"; tested false "the round is one of a fork"
all_good; says "$pull_runs" '{"workflow_runs":[]}'; tested false "no round"
all_good; says "commits/$commit/pulls" '[]'; tested false "no pull request"
all_good; says "commits/$commit/pulls" "$(pull null main o/r)"; tested false "not merged"
all_good; says "commits/$commit/pulls" "$(pull '"2027-01-01"' other o/r)"; tested false "merged somewhere else"
all_good; says "commits/$commit/pulls" "$(pull '"2027-01-01"' main someone/r)"; tested false "a pull request from a fork"
all_good; says "compare/$before...$head" '{"behind_by":1}'; tested false "main had moved on"
all_good; says "git/commits/$head" "{\"tree\":{\"sha\":\"$(id 8)\"}}"; tested false "other files"
all_good; tested false "no whole commit id" "${commit%?}"
all_good; tested false "no commit" ''
# Every question that gets no answer, or not the one that was expected.
for f in "$hub"/*; do
	case "$f" in *main_yml*) continue ;; esac
	name=${f##*/}
	all_good; rm "$hub/$name"; tested false "no answer to $name"
	all_good; echo '{}' >"$hub/$name"; tested false "an empty answer to $name"
	all_good; echo 'busy' >"$hub/$name"; tested false "no JSON in $name"
done
# A round on main counts as well, and only a green one.
all_good; rm "$hub/$(printf %s "$pull_runs" | tr -c 'A-Za-z0-9\n' _)"
says "$main_runs" "$(runs_of 80 o/r)"; jobs_of 80 'test / ' ''; tested true "main tested the commit"
jobs_of 80 'test / ' 'system extensions'; tested false "main was red"

[ "$failed" = 0 ] || { tail -n 10 "$tmp/out"; exit 1; }
echo "ci-test: ok"
