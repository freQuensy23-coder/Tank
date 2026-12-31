# syntax=docker/dockerfile:1.7
FROM --platform=$BUILDPLATFORM golang:1.25-bookworm AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-mod=readonly
COPY go.mod go.sum ./
RUN --mount=type=cache,id=tank-go-mod,target=/go/pkg/mod \
    go mod download
COPY internal/ ./internal/
COPY pkg/ ./pkg/
COPY cmd/ ./cmd/
ARG TARGETOS
ARG TARGETARCH
ARG GIT_SHA=dev
RUN --mount=type=cache,id=tank-go-mod,target=/go/pkg/mod \
    --mount=type=cache,id=tank-go-build-${TARGETOS}-${TARGETARCH},target=/root/.cache/go-build \
    GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags "-s -w -X github.com/freQuensy23-coder/Tank/internal/buildinfo.Commit=${GIT_SHA}" \
    -o /out/tank ./cmd/tank

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates librsvg2-bin && rm -rf /var/lib/apt/lists/*
RUN useradd --create-home --uid 1000 tank \
    && mkdir -p /data /codex-auth \
    && chown tank:tank /data /codex-auth
COPY --from=build /out/tank /usr/local/bin/tank
COPY config/ /app/config/
RUN chmod -R a+rX /app/config
WORKDIR /app
ARG GIT_SHA
ENV TANK_BUILD_SHA=${GIT_SHA} \
    TANK_CONFIG_DIR=/app/config \
    TANK_DATA_DIR=/data \
    TANK_CODEX_GATEWAY_HOST=0.0.0.0 \
    TANK_CODEX_GATEWAY_PORT=8790 \
    TANK_CODEX_AUTH_PATH=/codex-auth/auth.json \
    TANK_CLICKHOUSE_URL=http://tank@clickhouse:8123
USER tank
HEALTHCHECK --interval=15s --timeout=5s --retries=4 --start-period=120s CMD ["tank", "healthcheck"]
CMD ["tank", "serve"]
