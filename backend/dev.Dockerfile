# Development image for the Go backend: Go toolchain, libvips headers and sqlc.
# Built by scripts/go-dev.sh and by CI, so tests run in the same environment everywhere.
FROM golang:1.27.5-trixie

RUN apt-get update \
    && apt-get install -y --no-install-recommends libvips-dev \
    && rm -rf /var/lib/apt/lists/*

# sqlc generates the typed query code (internal/db); pinned to a released version
RUN GOBIN=/usr/local/bin go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1 \
    && go clean -cache -modcache

# Cache folder for the named volume scripts/go-dev.sh mounts; writable for whichever user the container runs as
# (a new volume takes over this folder's permissions)
RUN mkdir -m 1777 /go-cache
