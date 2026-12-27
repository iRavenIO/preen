#!/bin/sh
# Starts the app made by make-demo.sh with a home of its own.
# Usage: run-demo.sh <app> <state> <light|dark> [page]
#   <state>  full, empty, slow, failed, long or no-account
#   [page]   the id of a screen, for example overview, applications, memory, network
set -eu
usage() { echo "usage: run-demo.sh <app> <full|empty|slow|failed|long|no-account> <light|dark> [page]" >&2; exit 2; }
[ $# -ge 3 ] && [ $# -le 4 ] || usage
case $2 in full|empty|slow|failed|long|no-account) ;; *) usage ;; esac
case $3 in light|dark) ;; *) usage ;; esac
[ -f "$1/Contents/Resources/made-by-make-demo" ] || { echo "$1 was not made by make-demo.sh" >&2; exit 1; }
app=$(cd "$1" && pwd -P)
echo "$2" > "$app/Contents/Helpers/state"
codesign --force -s - "$app/Contents/Helpers/state"
codesign --force -s - "$app"
# The path without links: the app compares the paths of pictures with where they really are.
home=$(cd "$(mktemp -d /tmp/preen-look-home.XXXXXX)" && pwd -P)
set -- "$3" "${4:-overview}"
open -n -g --env "CFFIXED_USER_HOME=$home" --env "HOME=$home" "$app" \
    --args -setupDone YES -loginLaunchOffered YES -appearance "$1" -lastScreen "$2"
echo "home: $home"
echo "log:  $home/demo.log"
