#!/usr/bin/env bash
# Fails unless a source archive belongs to exactly the packages of an image. The
# release workflow runs it before anything is published.
#
#   scripts/check-sources.sh IMAGE ARCHIVE VERSION
set -euo pipefail
image=${1:?usage: $0 IMAGE ARCHIVE VERSION}
archive=${2:?usage: $0 IMAGE ARCHIVE VERSION}
version=${3:?usage: $0 IMAGE ARCHIVE VERSION}

# Name, version and recipe commit of each package, as in packages.txt.
shipped=$(docker run --rm --entrypoint cat "$image" /lib/apk/db/installed |
	awk '/^P:/{p=substr($0,3)} /^V:/{v=substr($0,3)} /^c:/{c=substr($0,3)}
		/^$/ && p!=""{print p, v, c; p=v=c=""}' | LC_ALL=C sort)
listed=$(tar -xOf "$archive" "tonveil-$version-sources/packages.txt" | LC_ALL=C sort)
[ -n "$shipped" ] || { echo "no packages found in $image" >&2; exit 1; }
diff <(printf '%s\n' "$shipped") <(printf '%s\n' "$listed") ||
	{ echo "$archive does not belong to $image" >&2; exit 1; }
echo "The sources belong to the $(wc -l <<<"$shipped") packages of $image."
