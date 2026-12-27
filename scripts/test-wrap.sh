#!/usr/bin/env bash
# Run one test or build command. Keep the full output in a log file and show only what matters.
#
# Usage: scripts/test-wrap.sh <command> [args...]
#   e.g. scripts/test-wrap.sh sh -c 'cd core && go test -count=1 ./fsx/'
#
# Output:
#   - the log file path and its line count
#   - every strict failure line (FAIL, panic, FAILED, XCTest failures), with its log line number
#   - when the command failed: every loose failure word line (error, failed, fatal), with its log line number
#   - when the command failed and no failure line matched: the first 40 lines of the log
#   - the last 40 lines of the log
# Exit code: the command's own exit code, unchanged. A failure is never reported as success.
set -u

if [ "$#" -eq 0 ]; then
  echo "usage: $0 <command> [args...]" >&2
  exit 2
fi

ROOT="$(git rev-parse --show-toplevel 2>/dev/null || pwd)"
LOG_DIR="${TEST_WRAP_LOG_DIR:-$ROOT/build/test-logs}"
mkdir -p "$LOG_DIR" || { echo "test-wrap: cannot create $LOG_DIR" >&2; exit 2; }
LOG="$LOG_DIR/$(date +%Y%m%d-%H%M%S)-$$.log"

"$@" >"$LOG" 2>&1
RC=$?

STRICT_RE='--- FAIL|^FAIL|^panic|panic:|FAILED|Test Case .* failed|Failing tests|XCTAssert|Fatal error'
LOOSE_RE='error|failed|fatal|exit status|Error'

LINES=$(wc -l <"$LOG" | tr -d ' ')
echo "== test-wrap: exit $RC, full log: $LOG ($LINES lines)"

STRICT=$(grep -nE -- "$STRICT_RE" "$LOG" | head -n 200)
if [ -n "$STRICT" ]; then
  echo "== strict failure lines (log line numbers):"
  echo "$STRICT"
  N=$(grep -cE -- "$STRICT_RE" "$LOG")
  [ "$N" -gt 200 ] && echo "... $((N - 200)) more strict failure lines in the log"
fi

if [ "$RC" -ne 0 ]; then
  LOOSE=$(grep -nE -- "$LOOSE_RE" "$LOG" | head -n 200)
  if [ -n "$LOOSE" ]; then
    echo "== loose failure lines (log line numbers):"
    echo "$LOOSE"
  fi
  if [ -z "$STRICT" ] && [ -z "$LOOSE" ]; then
    echo "== nothing matched the failure patterns; first 40 lines:"
    head -n 40 "$LOG"
  fi
fi

echo "== last 40 lines:"
tail -n 40 "$LOG"
exit "$RC"
