# syntax=docker/dockerfile:1@sha256:572cebbc2b15e6f84c077742952674889cb63cd5e9b80abdffcbe587b6f19183

# Build SPA and Go stages on the builder architecture to cross-compile without emulation; the final stage runs the published image.

FROM --platform=$BUILDPLATFORM node:26-alpine@sha256:454d0b047f8c94058fee4e5c4c05c6ff84eb61989321c334cbb6f343f295a9eb AS web
WORKDIR /src/web
# Cache dependency downloads independently of source changes and retain npm downloads across lockfile updates.
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm \
    npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
WORKDIR /src
COPY go.mod go.sum ./
# Reuse module and build cache mounts in every Go step; mounts are not persisted in layers.
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download
# Copy only binary inputs so documentation and SPA source changes do not invalidate Go compilation.
COPY cmd/ cmd/
COPY internal/ internal/
COPY web/embed.go web/
# Embed only output from the web stage; .dockerignore excludes local dist files.
COPY --from=web /src/web/dist ./web/dist
ARG VERSION=dev
# task up and CI supply commit and RFC 3339 timestamp; omitted values stay absent from /api/health. Late use limits cache invalidation to compilation.
ARG COMMIT=
ARG BUILT_AT=
ARG TARGETOS
ARG TARGETARCH
# Keep CGO disabled; modernc.org/sqlite does not need it. With .git excluded, disable VCS probing and inject metadata through ldflags.
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -buildvcs=false \
    -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.builtAt=${BUILT_AT}" \
    -o /out/mdm ./cmd/mdm

# Include ffmpeg and ffprobe for startup checks.
FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc
RUN apk add --no-cache ffmpeg ca-certificates tzdata \
    && mkdir -p /media /data
COPY --from=build /out/mdm /usr/local/bin/mdm

ENV MDM_ADDR=":8080" \
    MDM_DATA_DIR="/data" \
    MDM_LOG_LEVEL="info"

EXPOSE 8080
VOLUME ["/data"]

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/api/health >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/mdm"]
