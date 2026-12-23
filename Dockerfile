# syntax=docker/dockerfile:1.7
FROM ghcr.io/astral-sh/uv:0.11.7 AS uv
FROM python:3.13.13-slim-bookworm AS runtime-base
COPY --from=uv /uv /usr/local/bin/uv
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl git tini librsvg2-bin && rm -rf /var/lib/apt/lists/*
WORKDIR /app
ENV UV_PROJECT_ENVIRONMENT=/opt/tank/venv \
    UV_LINK_MODE=copy \
    PATH=/opt/tank/venv/bin:$PATH \
    PYTHONUNBUFFERED=1

FROM runtime-base AS dependencies
COPY pyproject.toml uv.lock ./
RUN --mount=type=cache,id=tank-uv,target=/root/.cache/uv \
    uv sync --frozen --no-dev --no-install-project

FROM runtime-base AS runtime
COPY --from=dependencies /opt/tank/venv /opt/tank/venv
COPY pyproject.toml uv.lock ./
RUN useradd --create-home --uid 1000 tank \
    && mkdir -p /data/replay/evidence /codex-auth \
    && chown -R tank:tank /data /codex-auth
COPY src ./src
RUN --mount=type=cache,id=tank-uv,target=/root/.cache/uv \
    uv sync --frozen --no-dev
COPY config /app/config
ARG GIT_SHA
ENV TANK_BUILD_SHA=${GIT_SHA} \
    TANK_CONFIG_DIR=/app/config \
    TANK_DATA_DIR=/data \
    TANK_OPENMA_URL=http://openma:8787 \
    TANK_CODEX_GATEWAY_HOST=0.0.0.0 \
    TANK_CODEX_GATEWAY_PORT=8790 \
    TANK_CODEX_AUTH_PATH=/codex-auth/auth.json \
    TANK_CLICKHOUSE_URL=http://tank@clickhouse:8123
USER tank
ENTRYPOINT ["/usr/bin/tini", "--"]
CMD ["tank", "serve"]
