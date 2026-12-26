#!/bin/sh
# Collects the license texts and the source code of every Alpine package in the
# image. It runs in the "collect" stage of the Dockerfile, on a plain Alpine
# with abuild, cargo, curl, git, GNU tar and spdx-licenses-text.
#
# Usage: collect-licenses.sh INSTALLED OUT [PACKAGE...]
#
#   INSTALLED  /lib/apk/db/installed of the finished image
#   OUT        receives licenses/ (goes into the image) and
#              tonveil-sources.tar (published with the release)
#   PACKAGE    only these source packages, to try out changes
#
# VERSION names the Tonveil version the archive belongs to. Anything that
# cannot be collected is an error: an incomplete archive must not be published.
set -eu
set -o pipefail

[ $# -ge 2 ] || { echo "usage: $0 INSTALLED OUT [PACKAGE...]" >&2; exit 2; }
installed=$1
out=$2
shift 2
only="$*"

version=${VERSION:-dev}
mirror=${DISTFILES_MIRROR:-https://distfiles.alpinelinux.org/distfiles/v3.25}
gitlab=https://gitlab.alpinelinux.org/alpine/aports/-/archive
github=https://github.com/alpinelinux/aports
spdx=/usr/share/spdx/text
here=$(cd "$(dirname "$0")" && pwd)
# Names of files that hold license texts, as paths inside a source archive.
pattern='(^|/)(copying|licen[cs]e|notice|copyright)[^/]*$|(^|/)LICENSES/[^/]+$'

# Replaced in the image by scripts/dvdcss-stub.c, so nothing of it is shipped.
replaced=libdvdcss
# Their recipes allow network access for the tests only.
net_for_tests="busybox postgresql18 postgresql19"
# Source packages with no license file of their own, and why that is right.
# Their license identifiers are still listed, with the standard texts.
without_license_file() {
	case $1 in
	alpine-base) echo "empty package that only depends on others; it has no sources" ;;
	alpine-baselayout) echo "configuration files and scripts of Alpine Linux, all in the recipe and its sources" ;;
	alpine-keys) echo "public keys of Alpine Linux, the recipe holds all of them" ;;
	postgresql-common) echo "scripts that are part of the recipe itself" ;;
	*) return 1 ;;
	esac
}

# Libraries that Alpine Linux links into a package and that are not in the image
# as packages of their own. Taken from the recipes of the same commit.
built_in() {
	case $1 in
	busybox | util-linux) echo "skalibs utmps" ;;
	esac
}

tree=$out/tonveil-$version-sources
work=$(mktemp -d)
gitlab_down=
mkdir -p "$tree/aports" "$tree/distfiles" "$tree/licenses/spdx" "$tree/tonveil"
: >"$work/errors"

fail() {
	echo "ERROR: $*" | tee -a "$work/errors" >&2
}

# One line for each source package: origin, version, commit of its recipe.
awk '
	/^P:/ { p = substr($0, 3) }
	/^V:/ { v = substr($0, 3) }
	/^o:/ { o = substr($0, 3) }
	/^L:/ { l = substr($0, 3) }
	/^c:/ { c = substr($0, 3) }
	/^$/ && p != "" { print p "|" v "|" o "|" c "|" l; p = v = o = c = l = "" }
' "$installed" | sort >"$work/packages"
[ -s "$work/packages" ] || { echo "no packages in $installed" >&2; exit 1; }
awk -F'|' '{ print $3 "|" $2 "|" $4 }' "$work/packages" | sort -u >"$work/origins"
if [ -n "$only" ]; then
	for name in $only; do
		grep "^$name|" "$work/origins" >>"$work/selected" ||
			{ echo "no source package $name in $installed" >&2; exit 1; }
	done
	mv "$work/selected" "$work/origins"
fi

# download URL FILE: prints the HTTP status, 404 included; fails after retries.
download() {
	for try in 1 2 3 4 5; do
		status=$(curl -sSL --max-time 600 -o "$2" -w '%{http_code}' "$1") || status=000
		case $status in
		200 | 404) echo "$status"; return 0 ;;
		esac
		echo "download failed ($status), attempt $try: $1" >&2
		sleep $((try * 10))
	done
	return 1
}

# recipe_from_mirror ORIGIN COMMIT DIR: the fallback if GitLab does not answer.
recipe_from_mirror() {
	[ -d "$work/aports.git" ] || git init -q --bare "$work/aports.git"
	git -C "$work/aports.git" remote get-url origin >/dev/null 2>&1 ||
		git -C "$work/aports.git" remote add origin "$github"
	git -C "$work/aports.git" fetch -q --depth 1 --filter=tree:0 origin "$2" || return 1
	for repo in main community; do
		git -C "$work/aports.git" cat-file -e "$2:$repo/$1/APKBUILD" 2>/dev/null || continue
		git -C "$work/aports.git" archive "$2" "$repo/$1" | tar -x -C "$3" --strip-components=2
		return
	done
	return 1
}

# recipe ORIGIN COMMIT DIR: the build recipe with its patches.
recipe() {
	for repo in main community; do
		[ -z "$gitlab_down" ] || break
		# Not asked again once it failed: the retries take minutes.
		status=$(download "$gitlab/$2/aports-$2.tar.gz?path=$repo/$1" "$work/recipe.tar.gz") ||
			{ gitlab_down=1; break; }
		[ "$status" = 200 ] || continue
		tar -xzf "$work/recipe.tar.gz" -C "$3" --strip-components=3
		return
	done
	recipe_from_mirror "$@"
}

# variable NAME DIR: the value of a variable of the recipe, on one line.
variable() {
	(
		cd "$2"
		set +eu
		unset source options makedepends
		. ./APKBUILD >/dev/null 2>&1
		eval "echo \$$1" | tr -s '\n\t ' ' '
	)
}

has_word() {
	case " $2 " in
	*" $1 "*) return 0 ;;
	esac
	return 1
}

# licenses_of ARCHIVE DIR: extracts only the license files.
licenses_of() {
	case $1 in
	*.tar | *.tar.* | *.tgz | *.tbz2 | *.txz)
		tar -tf "$1" >"$work/contents" || return 1
		grep -iE "$pattern" "$work/contents" | grep -v '/$' >"$work/matches" || return 0
		mkdir -p "$2"
		tar -xf "$1" -C "$2" --no-wildcards -T "$work/matches"
		;;
	*.zip)
		unzip -Z1 "$1" >"$work/contents" || return 1
		grep -iE "$pattern" "$work/contents" | grep -v '/$' >"$work/matches" || return 0
		mkdir -p "$2"
		while read -r member; do
			unzip -qo "$1" "$member" -d "$2"
		done <"$work/matches"
		;;
	esac
}

# headers_of ARCHIVE DIR: some projects state their copyright only at the top of
# their source files. Those comments are gathered into one file, each one once.
headers_of() {
	unpacked=$(mktemp -d "$work/headers.XXXXXX")
	tar -xf "$1" -C "$unpacked" || return 1
	find "$unpacked" -type f -name '*.[ch]' | sort | xargs awk '
		FNR == 1 { inside = 0 }
		!inside && FNR > 60 { nextfile }
		!inside && /\/\*/ { inside = 1; block = "" }
		inside {
			block = block $0 "\n"
			if (/\*\//) {
				inside = 0
				if (tolower(block) ~ /copyright/ && !(block in seen)) { seen[block] = 1; print block }
			}
		}
	' >"$work/headers.txt" || return 1
	[ ! -s "$work/headers.txt" ] || cp "$work/headers.txt" "$2/SOURCE-FILE-HEADERS.txt"
}

# crates ORIGIN ARCHIVE MANIFEST_DIR DIR: the Rust crates that are linked into
# the library, as the lock file of the release pins them.
crates() {
	rm -rf "$work/rust"
	mkdir -p "$work/rust"
	tar -xf "$2" -C "$work/rust" --strip-components=1 || return 1
	(cd "$work/rust/$3" && cargo vendor --quiet --locked "$work/rust/vendor" >/dev/null) || return 1
	tar -cJf "$4/crates.tar.xz" -C "$work/rust" vendor || return 1
	for crate in "$work/rust/vendor"/*/; do
		name=$(basename "$crate")
		target=$tree/licenses/$1/crates/$name
		mkdir -p "$target"
		find "$crate" -maxdepth 1 -type f \( -iname 'copying*' -o -iname 'licen[cs]e*' \
			-o -iname 'notice*' -o -iname 'copyright*' \) -exec cp {} "$target/" \;
		# Without a license file, the manifest names the authors and license.
		[ -n "$(ls -A "$target")" ] || cp "$crate/Cargo.toml" "$target/"
	done
	rm -rf "$work/rust"
}

collect() {
	origin=$1 pkgver=$2 commit=$3
	name=$origin-$pkgver
	dir=$tree/aports/$name
	dist=$tree/distfiles/$name
	texts=$tree/licenses/$origin
	echo "== $name"
	mkdir -p "$dir" "$dist" "$texts"
	recipe "$origin" "$commit" "$dir" && [ -f "$dir/APKBUILD" ] ||
		{ fail "$name: recipe of commit $commit not found"; return 0; }

	sources=$(variable source "$dir")
	options=$(variable options "$dir")
	builddeps=$(variable makedepends "$dir")

	if [ -n "$(echo $sources)" ]; then
		ok=
		for try in 1 2 3; do
			if (cd "$dir" && SRCDEST=$dist DISTFILES_MIRROR=$mirror abuild -F verify) \
				>"$work/abuild.log" 2>&1; then
				ok=1
				break
			fi
			sleep $((try * 10))
		done
		rm -rf "$dir/src"
		if [ -z "$ok" ]; then
			tail -n 15 "$work/abuild.log" >&2
			fail "$name: sources not downloaded or checksum wrong"
			return 0
		fi
	elif ! without_license_file "$origin" >/dev/null; then
		fail "$name: the recipe names no sources"
	fi

	# A static library ends up inside the package. Its sources are only there if
	# it is a package of the image too, or listed in built_in.
	for word in $builddeps; do
		case $word in
		*-static)
			lib=${word%-static}
			lib=${lib%-libs}
			awk -F'|' -v o="$lib" '$3 == o { found = 1 } END { exit !found }' "$work/packages" ||
				has_word "$lib" "$(built_in "$origin")" ||
				fail "$name: links $word, whose sources are not collected"
			;;
		esac
	done

	# Recipes that download more than their sources while they are built.
	handled=
	case $origin in
	rav1e) crates "$origin" "$dist/$origin"-*.tar.gz . "$dist" || fail "$name: crates"; handled=1 ;;
	libdovi) crates "$origin" "$dist/$origin"-*.tar.gz dolby_vision "$dist" || fail "$name: crates"; handled=1 ;;
	esac
	if [ -z "$handled" ]; then
		for tool in cargo cargo-c rust go npm; do
			has_word "$tool" "$builddeps" && fail "$name: built with $tool, its dependencies are not collected"
		done
		if has_word net "$options" && ! has_word "$origin" "$net_for_tests"; then
			fail "$name: the build downloads more than its sources"
		fi
	fi

	for file in "$dist"/* "$dir"/*; do
		case $file in
		*/crates.tar.xz) ;;
		*) [ ! -f "$file" ] || licenses_of "$file" "$texts" || fail "$name: cannot read $(basename "$file")" ;;
		esac
	done
	find "$dir" -maxdepth 1 -type f | grep -iE "$pattern" | while read -r file; do
		cp "$file" "$texts/"
	done || true
	find "$texts" -type l ! -exec test -e {} \; -delete
	case $origin in
	ca-certificates | libdrm) headers_of "$dist"/*.tar.* "$texts" || fail "$name: cannot read the file headers" ;;
	esac

	# The standard texts of the licenses the packages of this origin declare.
	ids=$(awk -F'|' -v o="$origin" '$3 == o { print $5 }' "$work/packages" |
		tr ' ()' '\n\n\n' | grep -vxE 'AND|OR|WITH|' | sort -u) || ids=
	missing=
	for id in $ids; do
		text=$spdx/${id%+}.txt
		if [ -f "$text" ]; then
			cp "$text" "$tree/licenses/spdx/"
		else
			missing="$missing $id"
		fi
	done

	if [ -z "$(find "$texts" -type f -print -quit)" ]; then
		if ! without_license_file "$origin" >/dev/null; then
			fail "$name: no license file found (declared: $(echo $ids))"
		elif [ -n "$missing" ]; then
			fail "$name: no standard text for$missing"
		fi
		rmdir "$texts" 2>/dev/null || true
	fi
}

while IFS='|' read -r origin pkgver commit; do
	[ "$origin" != "$replaced" ] || continue
	collect "$origin" "$pkgver" "$commit" </dev/null
	# collect changes $origin.
	package=$origin
	for lib in $(built_in "$package"); do
		collect "$lib" "in-$package" "$commit" </dev/null
	done
done <"$work/origins"

# ffmpeg is built with --enable-version3, which makes it GPL version 3.
cp "$spdx/GPL-3.0-or-later.txt" "$tree/licenses/spdx/"
cp "$here/dvdcss-stub.c" "$tree/tonveil/"
awk -F'|' '{ print $1, $2, $4 }' "$work/packages" >"$tree/packages.txt"

{
	cat <<-EOF
		Software of others in the image of Tonveil $version

		The container image contains the programs and libraries listed below. They
		are unchanged packages of Alpine Linux, under their own licenses; the
		license of Tonveil does not limit them. The license texts are in the
		folders next to this file, the standard texts in spdx/. The license texts
		of the Go modules of Tonveil are in /usr/share/licenses/tonveil.

		ffmpeg is distributed under the GNU General Public License, version 3 or
		later (spdx/GPL-3.0-or-later.txt).

		One library is not the package of Alpine Linux: libdvdcss is replaced by
		an empty library that cannot decrypt anything. Its source is
		tonveil/dvdcss-stub.c in the source archive.

		Source code: the source of exactly these packages, with the recipes and
		patches Alpine Linux built them from, is published with the image:
		  https://github.com/Daries-info/Tonveil/releases/tag/v$version
		  (tonveil-$version-sources.tar)
		  ghcr.io/daries-info/tonveil:$version-sources

		Packages without a license file of their own:
	EOF
	while IFS='|' read -r origin pkgver commit; do
		reason=$(without_license_file "$origin") && echo "  $origin: $reason"
	done <"$work/origins" || true
	echo
	echo "Libraries built into some of these packages, with license and source:"
	while IFS='|' read -r origin pkgver commit; do
		[ -z "$(built_in "$origin")" ] || echo "  in $origin: $(built_in "$origin")"
	done <"$work/origins"
	printf '\n%-32s %-18s %-40s %s\n' PACKAGE VERSION "COMMIT OF THE RECIPE (aports)" LICENSE
	while IFS='|' read -r name pkgver origin commit license; do
		[ "$origin" != "$replaced" ] || continue
		if [ -n "$only" ] && ! has_word "$origin" "$only"; then continue; fi
		printf '%-32s %-18s %-40s %s\n' "$name" "$pkgver" "$commit" "$license"
	done <"$work/packages"
} >"$tree/licenses/NOTICE"

if [ -s "$work/errors" ]; then
	echo >&2
	echo "$(wc -l <"$work/errors") problem(s):" >&2
	cat "$work/errors" >&2
	exit 1
fi

cp -a "$tree/licenses" "$out/licenses"
tar -cf "$out/tonveil-sources.tar" -C "$out" "tonveil-$version-sources"
rm -rf "$tree" "$work"
du -sh "$out/licenses" "$out/tonveil-sources.tar"
