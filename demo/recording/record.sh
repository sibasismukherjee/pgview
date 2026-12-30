#!/usr/bin/env bash
# Records assets/demo.gif from demo.tape, with pgview built from the working
# tree and a fresh demo database. Works on macOS, Linux, and Windows (Git Bash
# or Cygwin). Only a container runtime is needed.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")"
export MSYS_NO_PATHCONV=1   # Git Bash must not rewrite container paths

case "$(uname -s)" in
  MINGW*|MSYS*|CYGWIN*) RUNTIMES="docker.exe podman.exe" ;;
  *)                    RUNTIMES="docker podman" ;;
esac
RUNTIME=""
for r in $RUNTIMES; do
  if command -v "$r" >/dev/null 2>&1; then RUNTIME="$r"; break; fi
done
[ -n "$RUNTIME" ] || { echo "No container runtime found. Install Docker or Podman." >&2; exit 1; }

compose() { "$RUNTIME" compose -p pgview-recording "$@"; }
cleanup() {
  "$RUNTIME" rm -f pgview-recorder >/dev/null 2>&1 || true
  compose down -v >/dev/null 2>&1 || true
}
trap cleanup EXIT
cleanup

echo "→ building pgview and the recorder..."
compose build -q recorder
echo "→ recording, this takes about two minutes..."
compose run --name pgview-recorder recorder
"$RUNTIME" cp pgview-recorder:/vhs/demo.gif ../../assets/demo.gif
echo "✓ wrote assets/demo.gif"
