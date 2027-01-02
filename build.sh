#!/bin/sh
# Builds grokwork: the web app first, then the program that holds it. go build
# alone takes whatever build of the web app is on disk, however old it is.
#
#   ./build.sh            writes ./grokwork
#   ./build.sh -o PATH    writes PATH; all arguments go to go build
set -eu
cd "$(dirname "$0")"
(cd webapp && bun install --frozen-lockfile && bun run build)
[ $# -gt 0 ] || set -- -o grokwork
exec go build "$@" .
