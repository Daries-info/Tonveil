#!/usr/bin/env bash
# Installs a local image the way an operator does, from an empty folder that
# only holds the compose file, checks the result, backs it up and restores it,
# and updates an installation made with the compose file of the first release.
# The workflows run it for pull requests and before anything is published.
#
#   scripts/try-install.sh VERSION
#
# The image ghcr.io/daries-info/tonveil:VERSION has to exist locally, and the Git
# tag of the first release in the repository. DB_PORT and API_PORT change the
# ports; CGROUP_PARENT puts the containers into a cgroup.
set -euo pipefail
version=${1:?usage: $0 VERSION}
source=$(cd "$(dirname "$0")/.." && pwd)
dir=$(mktemp -d)
project=tonveil-try
api_port=${API_PORT:-9443}
first=0.9.0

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

cp "$source/docker-compose.yml" "$dir/"
cd "$dir"
(
	umask 077
	printf 'DB_PASSWORD=%s\nADMIN_API_KEY=%s\nTONVEIL_VERSION=%s\nDB_PORT=%s\nAPI_PORT=%s\n' \
		"$(openssl rand -hex 24)" "$(openssl rand -hex 32)" "$version" "${DB_PORT:-5432}" "$api_port" >.env
)
# Puts every service of the compose file into the cgroup.
override() {
	[ -n "${CGROUP_PARENT:-}" ] || return 0
	local service
	{
		echo 'services:'
		for service in $(docker compose --project-directory "$dir" -f docker-compose.yml config --services); do
			printf '  %s:\n    cgroup_parent: %s\n' "$service" "$CGROUP_PARENT"
		done
	} >docker-compose.override.yml
}
override

# Checks the running installation.
check() {
	curl -fsk "https://127.0.0.1:$api_port/api/v1/health" | grep -q '"ok"' || failed "the API does not answer"
	for folder in media media/music backup; do
		[ "$(stat -c %u:%g "$folder")" = 10001:10001 ] || failed "$folder does not belong to the server"
	done
	compose exec -T app ps -o user,args | grep -q '^tonveil .*server serve' || failed "the server does not run as tonveil"
	compose exec -T app tonveil version | grep -qx "tonveil $version" || failed "wrong version"
	! compose logs app | grep -E 'level=(WARN|ERROR)|\| tonveil:' || failed "warnings in the log"
	[ "$(sql "SELECT rolsuper FROM pg_roles WHERE rolname = 'tonveil_app'")" = f ] ||
		failed "the database role of the server is a superuser"
	[ "$(sql "SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tableowner <> 'tonveil_app'")" = 0 ] ||
		failed "tables do not belong to the server's role"
}
sql() { compose exec -T db psql -U tonveil -d tonveil -Atc "$1"; }
# The command line tool inside the container, with the key of reset-admin.
tool() {
	local fingerprint
	fingerprint=$(compose logs app | sed -n 's/.*fingerprint_sha256=\([0-9a-f]*\).*/\1/p' | tail -1)
	compose exec -T -e TONVEIL_URL="https://127.0.0.1:$api_port" -e TONVEIL_FINGERPRINT="$fingerprint" \
		-e TONVEIL_API_KEY="$key" app tonveil "$@"
}

compose up -d --wait
check
key=$(compose exec -T app server reset-admin | grep -o 'tv_[^[:space:]]*') || failed "reset-admin"
compose restart app
compose up -d --wait
check
curl -fsk -H @- "https://127.0.0.1:$api_port/api/v1/me" <<<"Authorization: Bearer $key" |
	grep -q "\"server_version\":\"$version\"" || failed "GET /me does not tell the version"

echo 'try-install passphrase' >passphrase
compose exec -T app sh -c 'cat >/tmp/passphrase' <passphrase
tool backup set --target folder --path try --passphrase-file /tmp/passphrase >/dev/null || failed "backup set"
tool backup run --wait || failed "backup run"
compose stop app
compose run --rm -T -v "$dir/passphrase:/passphrase:ro" app restore -from try -force \
	-passphrase-file /passphrase </dev/null | grep -q '^Done' || failed "restore"
compose up -d --wait
check
echo "Installation of $version works."

# The compose file of the first release runs the server as the database
# superuser. The image under test stands in for the old one, which is not needed
# then: the database is laid out the same way.
compose down -v
git -C "$source" show "v$first:docker-compose.yml" >docker-compose.yml
override
compose up -d --wait
cp "$source/docker-compose.yml" .
override
compose up -d --wait
check
echo "Update from the compose file of $first to $version works."
