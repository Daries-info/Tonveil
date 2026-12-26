# syntax=docker/dockerfile:1
ARG GO_VERSION=1.27
ARG ALPINE_VERSION=3.25
ARG AIR_VERSION=v1.68.0

# Development: the source is mounted, air rebuilds on changes.
FROM golang:${GO_VERSION}-alpine AS dev
ARG AIR_VERSION
RUN apk add --no-cache ffmpeg git tzdata postgresql18-client
RUN go install github.com/air-verse/air@${AIR_VERSION}
WORKDIR /src
CMD ["air", "-c", ".air.toml"]

# Tests: Debian base because "go test -race" needs cgo and a C compiler.
FROM golang:${GO_VERSION}-trixie AS test
# The backup tests need pg_dump of the version of the server, which Debian
# trixie does not have; it comes from the PostgreSQL packages.
RUN apt-get update \
	&& apt-get install -y --no-install-recommends ffmpeg ca-certificates curl \
	&& curl -fsSL https://www.postgresql.org/media/keys/ACCC4CF8.asc -o /usr/share/keyrings/pgdg.asc \
	&& echo "deb [signed-by=/usr/share/keyrings/pgdg.asc] https://apt.postgresql.org/pub/repos/apt trixie-pgdg main" \
		> /etc/apt/sources.list.d/pgdg.list \
	&& apt-get update \
	&& apt-get install -y --no-install-recommends postgresql-client-18 \
	&& rm -rf /var/lib/apt/lists/*
WORKDIR /src
# The audio simulations are too slow with the race detector and run without it.
CMD ["sh", "-c", "go test -race -p 1 ./... && go test ./pkg/stream/audio"]

FROM golang:${GO_VERSION}-alpine AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/ \
	./cmd/server ./cmd/tonveil ./cmd/djclient ./cmd/loadtest
# The license texts of Go and of every module that is part of the programs.
RUN mkdir -p /licenses/go && cp "$(go env GOROOT)/LICENSE" /licenses/go/ \
	&& go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Dir}}{{end}}{{end}}' ./cmd/... | sort -u \
	| while read -r module dir; do \
		mkdir -p "/licenses/$module"; \
		find "$dir" -maxdepth 1 -type f \( -iname 'license*' -o -iname 'licence*' -o -iname 'copying*' -o -iname 'notice*' \) \
			-exec cp {} "/licenses/$module/" \; ; \
		[ -n "$(ls "/licenses/$module")" ] || { echo "no license file in $module" >&2; exit 1; }; \
	done

# Stands in for libdvdcss in the image, see the source file.
FROM alpine:${ALPINE_VERSION} AS dvdcss
RUN apk add --no-cache gcc musl-dev
COPY scripts/dvdcss-stub.c /src/
RUN gcc -Os -s -Wall -Werror -shared -fPIC -Wl,-soname,libdvdcss.so.2 \
	-o /libdvdcss-stub.so /src/dvdcss-stub.c

# The programs and everything they need, without the license texts of Alpine.
# For local builds; the published image is "release".
FROM alpine:${ALPINE_VERSION} AS runtime
ARG VERSION=dev
LABEL org.opencontainers.image.title="Tonveil" \
	org.opencontainers.image.description="API-first radio streaming server" \
	org.opencontainers.image.version="${VERSION}" \
	org.opencontainers.image.source="https://github.com/Daries-info/Tonveil" \
	org.opencontainers.image.documentation="https://github.com/Daries-info/Tonveil/tree/main/docs" \
	org.opencontainers.image.licenses="LicenseRef-Tonveil"
COPY --from=dvdcss /libdvdcss-stub.so /tmp/
RUN apk add --no-cache ca-certificates ffmpeg su-exec tzdata postgresql18-client \
	# ffmpeg loads libdvdcss, which circumvents the copy protection of DVDs. It
	# is overwritten in the step that installs it, so that no layer holds it.
	&& test -e /usr/lib/libdvdcss.so.2 \
	&& cat /tmp/libdvdcss-stub.so >"$(readlink -f /usr/lib/libdvdcss.so.2)" \
	&& rm /tmp/libdvdcss-stub.so \
	# The loader of musl resolves every function at the start: one that the
	# substitute lacks fails here.
	&& ffmpeg -version >/dev/null && ffprobe -version >/dev/null \
	&& adduser -D -H -u 10001 tonveil \
	# The music is mounted to /media; /cache holds copies of titles on air and
	# is writable whatever user the app runs as.
	&& mkdir -p /media /cache /backup \
	&& chmod 0777 /cache
# tonveil, djclient and loadtest can be copied to another machine with
# "docker compose cp".
COPY --from=build /out/ /usr/local/bin/
COPY --from=build /licenses/ /usr/share/licenses/tonveil/
COPY LICENSE /usr/share/licenses/tonveil/LICENSE
COPY scripts/entrypoint.sh /usr/local/bin/entrypoint.sh
# Starts as root, prepares empty directories and runs the server as
# TONVEIL_UID.
ENTRYPOINT ["entrypoint.sh"]
CMD ["serve"]

# The license texts and the source code of the Alpine packages of "runtime".
# It downloads about half a gigabyte. A plain Alpine, as the tools installed
# here would otherwise end up in the list of packages.
FROM alpine:${ALPINE_VERSION} AS collect
ARG VERSION=dev
RUN apk add --no-cache abuild cargo curl git lzip spdx-licenses-text tar unzip xz zstd
COPY scripts/collect-licenses.sh scripts/dvdcss-stub.c /collect/
COPY --from=runtime /lib/apk/db/installed /collect/installed
RUN mkdir /out && /collect/collect-licenses.sh /collect/installed /out

# Only the source archive, published beside the image as X.Y.Z-sources.
FROM scratch AS sources
ARG VERSION=dev
LABEL org.opencontainers.image.title="Tonveil sources" \
	org.opencontainers.image.description="Source code of the software of others in the Tonveil image" \
	org.opencontainers.image.version="${VERSION}" \
	org.opencontainers.image.source="https://github.com/Daries-info/Tonveil"
COPY --from=collect /out/tonveil-sources.tar /

# The published image. Last, so that a build without --target makes it.
FROM runtime AS release
LABEL org.opencontainers.image.description="API-first radio streaming server. License texts: /usr/share/licenses; source code of the software of others: the GitHub release of this version, or the tag X.Y.Z-sources"
COPY --from=collect /out/licenses/ /usr/share/licenses/alpine/
