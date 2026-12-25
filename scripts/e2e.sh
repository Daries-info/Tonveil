#!/usr/bin/env bash
# End-to-end check against a running server.
#
#   docker compose -f docker-compose.dev.yml up -d
#   scripts/e2e.sh
#
# Uses ADMIN_API_KEY from .env. Once the database holds an admin key, pass one:
#   API_KEY=tv_... scripts/e2e.sh
set -euo pipefail
cd "$(dirname "$0")/.."

setting() { sed -n "s/^$1=//p" .env 2>/dev/null | tail -1; }
port="$(setting API_PORT)"
base="${BASE_URL:-https://127.0.0.1:${port:-9443}/api/v1}"
key="${API_KEY:-$(setting ADMIN_API_KEY)}"
[ -n "$key" ] || { echo "no API key: set API_KEY or ADMIN_API_KEY in .env" >&2; exit 2; }

body="$(mktemp)"
trap 'rm -f "$body"' EXIT

# call METHOD PATH EXPECTED_STATUS [JSON]
# -k because the first certificate is self-signed. The key is passed through a
# file descriptor so it never shows up in the process list.
call() {
	local status
	status="$(curl -sk -o "$body" -w '%{http_code}' -X "$1" "$base$2" \
		-H @<(printf 'Authorization: Bearer %s\n' "$key") \
		${4:+-H 'Content-Type: application/json' --data "$4"})"
	if [ "$status" != "$3" ]; then
		echo "FAIL $1 $2: status $status, expected $3" >&2
		cat "$body" >&2
		exit 1
	fi
	echo "ok   $1 $2 -> $status"
}

field() { python3 -I -c 'import json,sys; print(json.load(open(sys.argv[1]))[sys.argv[2]])' "$body" "$1"; }

for _ in $(seq 1 120); do
	curl -sk --max-time 2 "$base/health" >/dev/null 2>&1 && break
	sleep 2
done

call GET /health 200
call GET /me 200
call POST /streams 201 '{"name":"e2e"}'
stream="$(field id)"
echo "     ports: dj $(field dj_port), listener $(field listener_port)"
call PATCH "/streams/$stream" 200 '{"name":"e2e renamed"}'
call POST /djs 201 "{\"username\":\"e2e-$$\",\"password\":\"e2e-password-$$\"}"
dj="$(field id)"
call PUT "/streams/$stream/djs/$dj" 204
call GET "/streams/$stream/djs" 200
call GET /audit 200
call DELETE "/djs/$dj" 204
call DELETE "/streams/$stream" 204
echo "all checks passed"
