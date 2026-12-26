#!/bin/sh
# Puts together the files of the public repository (Daries-info/tonveil-server):
#
#   scripts/publish-files.sh TARGET
#
# Only what is listed here is copied, so no source code gets there by accident.
# TARGET may be a clone of the public repository; docs/ and api/ are replaced as
# a whole, so removed pages disappear there too.
set -eu

[ $# -eq 1 ] || { echo "usage: $0 TARGET" >&2; exit 2; }
target=$1
source=$(cd "$(dirname "$0")/.." && pwd)

mkdir -p "$target"
if [ -e "$target/go.mod" ]; then
	echo "$target holds source code; not a target for publishing" >&2
	exit 1
fi

rm -rf "$target/docs" "$target/api"
mkdir -p "$target/api"
for file in README.md LICENSE docker-compose.yml .env.example api/openapi.yaml api/openapi.de.yaml; do
	cp "$source/$file" "$target/$file"
done
cp -R "$source/docs" "$target/docs"
