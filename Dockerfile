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
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/server ./cmd/tonveil ./cmd/djclient

FROM alpine:${ALPINE_VERSION} AS runtime
RUN apk add --no-cache ca-certificates ffmpeg tzdata postgresql18-client \
	&& adduser -D -H -u 10001 tonveil \
	# The music is mounted to /media; /cache holds copies of titles on air and
	# is writable whatever user the app runs as.
	&& mkdir -p /media /cache /backup \
	&& chmod 0777 /cache
# tonveil and djclient can be copied to another machine with "docker compose cp".
COPY --from=build /out/ /usr/local/bin/
USER tonveil
ENTRYPOINT ["server"]
CMD ["serve"]
