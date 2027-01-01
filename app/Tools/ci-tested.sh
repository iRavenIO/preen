#!/bin/sh
# Says whether exactly the files of a commit of main have already passed the 13 required jobs.
# Usage: ci-tested.sh <commit>       GH_REPO names the repository.
# It prints tested=true or tested=false, and the reason on stderr. It never fails: whatever cannot be told for sure,
# such as no answer from GitHub, is tested=false, and then the tests run.
set -u
commit=${1:-}
repo=${GH_REPO:-}

required='engine plain rest
engine plain executor
engine plain scanner
engine tagged rest
engine tagged executor
engine tagged scanner
engine race rest
engine race executor
engine race scanner
swift tests and notices
system extensions
scripts and source checks
go vet and gofmt'

say() { echo "ci-tested: $1" >&2; }
sha() { printf '%s\n' "$1" | grep -Eqx '[0-9a-f]{40}'; }

# green <workflow file> <query> <what stands before the name of a job>: prints the id of a run with all 13 jobs green.
# A run of a fork does not count. The reports of a run may still be going, so its jobs are looked at, not the run.
green() {
	runs=$(gh api "repos/$repo/actions/workflows/$1/runs?per_page=20&$2" \
		--jq ".workflow_runs[] | select(.head_repository.full_name == \"$repo\") | .id") || return 1
	for run in $runs; do
		names=$(gh api --paginate "repos/$repo/actions/runs/$run/jobs?per_page=100" \
			--jq '.jobs[] | select(.conclusion == "success") | .name') || return 1
		missing=$(printf '%s\n' "$required" | while IFS= read -r name; do
			printf '%s\n' "$names" | grep -Fqx -- "$3$name" || echo "$name"
		done)
		[ -n "$missing" ] || { echo "$run"; return 0; }
	done
	return 1
}

# The run of a pull request tests its last commit merged into main. That is the last commit itself when main had
# nothing new, so main as it was before the merge has to be a part of it, and its files have to be those of the commit.
by_pull_request() {
	line=$(gh api "repos/$repo/commits/$commit/pulls" --jq "[.[] | select(.merged_at != null and .base.ref == \"main\" and
		.base.repo.full_name == \"$repo\" and .head.repo.full_name == \"$repo\")][0] | select(. != null) | \"\(.number) \(.head.sha)\"") || return 1
	number=${line%% *}
	head=${line#* }
	sha "$head" || { say "the commit belongs to no pull request of this repository"; return 1; }
	count=$(gh api "repos/$repo/pulls/$number" --jq .commits) || return 1
	case "$count" in '' | *[!0-9]* | 0 | ???*) return 1 ;; esac
	before=$(gh api "repos/$repo/commits?sha=$commit&per_page=$((count + 1))" --jq ".[$count].sha") || return 1
	sha "$before" || return 1
	behind=$(gh api "repos/$repo/compare/$before...$head" --jq .behind_by) || return 1
	[ "$behind" = 0 ] || { say "main had moved on after the tests of pull request $number"; return 1; }
	files=$(gh api "repos/$repo/git/commits/$commit" --jq .tree.sha) || return 1
	tested=$(gh api "repos/$repo/git/commits/$head" --jq .tree.sha) || return 1
	sha "$files" && [ "$files" = "$tested" ] || { say "pull request $number tested other files"; return 1; }
	run=$(green ci.yml "event=pull_request&head_sha=$head" '') || { say "pull request $number has no green round"; return 1; }
	say "the same files passed in run $run of pull request $number"
}

by_main() {
	run=$(green main.yml "event=push&branch=main&head_sha=$commit" 'test / ') || return 1
	say "the commit passed on main in run $run"
}

if sha "$commit" && [ -n "$repo" ] && { by_main || by_pull_request; }; then
	echo tested=true
else
	say "the tests run"
	echo tested=false
fi
