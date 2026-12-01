#!/usr/bin/env bash
# Usage: scripts/setup-clients.sh
# Runs `setup` against the real Gemini CLI and GitHub Copilot CLI, and `setup --print` against the Cursor CLI, in a
# node:22 container with the latest release of each, and a throwaway PostgreSQL on a Docker network of its own (no
# host port). No account is needed. Each client reads its entry back and lists the skills (the Cursor CLI has no
# command for skills); Gemini CLI and the Cursor CLI also start the server and connect to it, Copilot CLI only does
# in a signed-in session. A second run must leave the configuration and the skills unchanged.
set -euo pipefail
cd "$(dirname "$0")/.."

dir=$(mktemp -d)
net=pgdba-setup-clients-$$
trap 'docker rm -f "$net-pg" >/dev/null 2>&1 || true; docker network rm "$net" >/dev/null 2>&1 || true; rm -rf "$dir"' EXIT

GOOS=linux GOARCH=$(docker version -f '{{.Server.Arch}}') CGO_ENABLED=0 go build -o "$dir/postgres-steward-mcp" ./cmd/postgres-steward-mcp
docker build -q -t pgdba-setup-clients - >/dev/null <<'EOF'
FROM node:22
RUN npm i -g @google/gemini-cli @github/copilot && useradd -m u
USER u
WORKDIR /home/u
RUN curl -fsS https://cursor.com/install | bash
ENV PATH=/home/u/.local/bin:$PATH
EOF
docker network create "$net" >/dev/null
docker run -d --rm --name "$net-pg" --network "$net" --network-alias pg -e POSTGRES_PASSWORD=pw postgres:17 >/dev/null
for _ in $(seq 1 30); do
  docker exec "$net-pg" pg_isready -q -h localhost && break
  sleep 1
done

cat >"$dir/proof.sh" <<'EOF'
set -u
URI=postgres://postgres@pg:5432/postgres
SKILLS="pg-incident pg-index-audit pg-migration-review pg-slow-query"
fail() { echo "FAIL: $*"; exit 1; }
run() { echo "\$ $*"; "$@"; }
setup() { echo pw | run /mc/postgres-steward-mcp setup --yes --password-stdin "$@"; }
hashes() { sha1sum "$1"/*/SKILL.md "$1"/*/.postgres-steward-mcp; }
mkdir -p ~/work && cd ~/work
echo "gemini $(gemini --version), $(copilot --version | head -1), cursor-agent $(cursor-agent --version)"

echo "== Gemini CLI"
# gemini mcp add cuts an environment value at its "=": a URI with options goes in the arguments instead.
setup --client gemini "$URI?sslmode=disable" || fail "setup"
run cat ~/.gemini/settings.json
grep -q "\"$URI?sslmode=disable\"" ~/.gemini/settings.json || fail "the URI is not stored intact"
cp ~/.gemini/settings.json /tmp/conf; hashes ~/.gemini/skills >/tmp/skills
GEMINI_CLI_TRUST_WORKSPACE=true run gemini mcp list 2>&1 | tee /tmp/out
grep -q "postgres-steward: /mc/postgres-steward-mcp $URI?sslmode=disable .*Connected" /tmp/out || fail "gemini did not connect"
run gemini skills list 2>&1 | tee /tmp/out
for s in $SKILLS; do grep -q "^$s \[Enabled\]" /tmp/out || fail "gemini does not list $s"; done
setup --client gemini "$URI?sslmode=disable" >/dev/null || fail "second setup"
cmp /tmp/conf ~/.gemini/settings.json || fail "settings.json changed"
hashes ~/.gemini/skills | cmp /tmp/skills - || fail "skills changed"
echo "second run: settings.json and skills unchanged"
# With a password, an argument would show it in the process list: setup refuses.
run /mc/postgres-steward-mcp setup --yes --client gemini --inline "postgres://postgres:pw@pg:5432/postgres?sslmode=disable" 2>&1 | tee /tmp/out
grep -q "^error: .*--print" /tmp/out || fail "an inline password with = was registered"
grep "^error: " /tmp/out | grep -q ":pw@" && fail "the error shows the password"
cmp /tmp/conf ~/.gemini/settings.json || fail "settings.json changed"
echo "inline password: refused, settings.json unchanged"

echo "== Copilot CLI"
setup --client copilot "$URI?sslmode=disable" || fail "setup"
run cat ~/.copilot/mcp-config.json
cp ~/.copilot/mcp-config.json /tmp/conf; hashes ~/.copilot/skills >/tmp/skills
run copilot mcp get postgres-steward 2>&1 | tee /tmp/out
grep -q "Command: /mc/postgres-steward-mcp" /tmp/out || fail "copilot does not show the entry"
run copilot skill list 2>&1 | tee /tmp/out
for s in $SKILLS; do grep -q "^  $s - " /tmp/out || fail "copilot does not list $s"; done
setup --client copilot "$URI?sslmode=disable" >/dev/null || fail "second setup"
cmp /tmp/conf ~/.copilot/mcp-config.json || fail "mcp-config.json changed"
hashes ~/.copilot/skills | cmp /tmp/skills - || fail "skills changed"
echo "second run: mcp-config.json and skills unchanged"
run copilot mcp list

echo "== --print, pasted into the Cursor CLI configuration"
setup --print "$URI" | tee /tmp/out || fail "setup --print"
mkdir -p ~/.cursor && sed -n '/^{/,/^}/p' /tmp/out >~/.cursor/mcp.json
run cursor-agent mcp list 2>&1 | tee /tmp/out
grep -q "postgres-steward: ready" /tmp/out || fail "cursor-agent does not load the entry"
run cursor-agent mcp list-tools postgres-steward 2>&1 | tee /tmp/out
grep -q "execute_sql" /tmp/out || fail "cursor-agent did not list the tools"
echo "ok"
EOF
docker run --rm --network "$net" -v "$dir:/mc:ro" pgdba-setup-clients bash /mc/proof.sh
