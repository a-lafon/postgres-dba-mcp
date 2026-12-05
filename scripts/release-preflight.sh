#!/usr/bin/env bash
# Usage: scripts/release-preflight.sh <ghcr image> <npm package>...
# Fails unless every npm package exists and the GHCR image can be read without credentials. The release
# workflow runs it before it publishes anything: under a new name npm has no package to hold a trusted
# publisher, and GHCR creates the image private, where the MCP Registry cannot read it. Both would fail the
# release after the GitHub release is out (CONTRIBUTING.md, "First release under a new name").
set -uo pipefail

image=${1#ghcr.io/}
shift
fail=0

for pkg in "$@"; do
  npm view "$pkg" name >/dev/null || { echo "npm: $pkg is missing (or npm is unreachable): publish it once by hand" >&2; fail=1; }
done

# An anonymous pull token and the tag list: GHCR gives neither for a private or missing package.
token=$(curl -fsS "https://ghcr.io/token?scope=repository:$image:pull" | jq -r '.token // empty')
curl -fsS -o /dev/null -H "Authorization: Bearer $token" "https://ghcr.io/v2/$image/tags/list" ||
  { echo "GHCR: ghcr.io/$image is private or missing: push one image and make the package public" >&2; fail=1; }

exit $fail
