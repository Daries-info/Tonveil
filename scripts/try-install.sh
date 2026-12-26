#!/usr/bin/env bash
# Installs a local image the way an operator does, from an empty folder that
# only holds the published files, and checks the result. The release workflow
# runs it before anything is published.
#
#   scripts/try-install.sh VERSION
#
# The image ghcr.io/daries-info/tonveil:VERSION has to exist locally. DB_PORT and
# API_PORT change the ports; CGROUP_PARENT puts the containers into a cgroup.
set -euo pipefail
version=${1:?usage: $0 VERSION}
source=$(cd "$(dirname "$0")/.." && pwd)
dir=$(mktemp -d)
project=tonveil-try
api_port=${API_PORT:-9443}

compose() { docker compose --project-directory "$dir" -p "$project" "$@"; }
cleanup() {
	status=$?
	[ "$status" = 0 ] || compose logs --tail 50 || true
	compose down -v >/dev/null 2>&1 || true
	# The folders belong to the user of the server.
	rm -rf "$dir" 2>/dev/null || sudo rm -rf "$dir"
}
trap cleanup EXIT
failed() {
	echo "FAILED: $1" >&2
	exit 1
}

"$source/scripts/publish-files.sh" "$dir"
cd "$dir"
(
	umask 077
	printf 'DB_PASSWORD=%s\nADMIN_API_KEY=%s\nTONVEIL_VERSION=%s\nDB_PORT=%s\nAPI_PORT=%s\n' \
		"$(openssl rand -hex 24)" "$(openssl rand -hex 32)" "$version" "${DB_PORT:-5432}" "$api_port" >.env
)
if [ -n "${CGROUP_PARENT:-}" ]; then
	printf 'services:\n  db:\n    cgroup_parent: %s\n  app:\n    cgroup_parent: %s\n' \
		"$CGROUP_PARENT" "$CGROUP_PARENT" >docker-compose.override.yml
fi

# Checks the running installation.
check() {
	curl -fsk "https://127.0.0.1:$api_port/api/v1/health" | grep -q '"ok"' || failed "the API does not answer"
	for folder in media media/music backup; do
		[ "$(stat -c %u:%g "$folder")" = 10001:10001 ] || failed "$folder does not belong to the server"
	done
	compose exec -T app ps -o user,args | grep -q '^tonveil .*server serve' || failed "the server does not run as tonveil"
	compose exec -T app tonveil version | grep -qx "tonveil $version" || failed "wrong version"
	! compose logs app | grep -E 'level=(WARN|ERROR)|\| tonveil:' || failed "warnings in the log"
}

compose up -d --wait
check
compose exec -T app server reset-admin | grep -q 'tv_' || failed "reset-admin"
compose restart app
compose up -d --wait
check
echo "Installation of $version works."
