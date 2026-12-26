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

FROM alpine:${ALPINE_VERSION} AS runtime
ARG VERSION=dev
LABEL org.opencontainers.image.title="Tonveil" \
	org.opencontainers.image.description="API-first radio streaming server" \
	org.opencontainers.image.version="${VERSION}" \
	org.opencontainers.image.url="https://github.com/Daries-info/tonveil-server" \
	org.opencontainers.image.documentation="https://github.com/Daries-info/tonveil-server/tree/main/docs" \
	org.opencontainers.image.licenses="LicenseRef-Tonveil"
RUN apk add --no-cache ca-certificates ffmpeg su-exec tzdata postgresql18-client \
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
