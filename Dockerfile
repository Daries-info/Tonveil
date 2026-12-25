# syntax=docker/dockerfile:1
ARG GO_VERSION=1.27
ARG ALPINE_VERSION=3.25
ARG AIR_VERSION=v1.68.0

# Development: the source is mounted, air rebuilds on changes.
FROM golang:${GO_VERSION}-alpine AS dev
ARG AIR_VERSION
RUN apk add --no-cache ffmpeg git tzdata
RUN go install github.com/air-verse/air@${AIR_VERSION}
WORKDIR /src
CMD ["air", "-c", ".air.toml"]

# Tests: Debian base because "go test -race" needs cgo and a C compiler.
FROM golang:${GO_VERSION}-trixie AS test
RUN apt-get update \
	&& apt-get install -y --no-install-recommends ffmpeg \
	&& rm -rf /var/lib/apt/lists/*
WORKDIR /src
# The audio simulations are too slow with the race detector and run without it.
CMD ["sh", "-c", "go test -race -p 1 ./... && go test ./pkg/stream/audio"]

FROM golang:${GO_VERSION}-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server

FROM alpine:${ALPINE_VERSION} AS runtime
RUN apk add --no-cache ca-certificates ffmpeg tzdata \
	&& adduser -D -H -u 10001 tonveil \
	# The music is mounted to /media; /cache holds copies of titles on air and
	# is writable whatever user the app runs as.
	&& mkdir -p /media /cache \
	&& chmod 0777 /cache
COPY --from=build /out/server /usr/local/bin/server
USER tonveil
ENTRYPOINT ["server"]
CMD ["serve"]
