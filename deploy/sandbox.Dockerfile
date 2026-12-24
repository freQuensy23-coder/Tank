# syntax=docker/dockerfile:1.7
FROM python:3.13.13-bookworm
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl git postgresql-client nodejs npm bash ripgrep && rm -rf /var/lib/apt/lists/*

ENV PLAYWRIGHT_BROWSERS_PATH=/opt/playwright
RUN --mount=type=cache,id=tank-sandbox-pip,target=/root/.cache/pip,sharing=locked \
    python -m pip install playwright==1.64.0 \
    && python -m playwright install --with-deps chromium \
    && rm -rf /var/lib/apt/lists/*
RUN --mount=type=cache,id=tank-sandbox-pip,target=/root/.cache/pip,sharing=locked \
    python -m pip install pandas numpy scipy statsmodels duckdb 'psycopg[binary]' httpx websockets pyyaml

RUN useradd --uid 1000 --home-dir /home/user --create-home --shell /bin/bash user \
    && mkdir -p /workspace /mnt/session/outputs /home/user/.skills /home/user/.local/bin /home/user/.npm-global \
    && chown -R user:user /workspace /mnt/session /home/user \
    && chmod 0777 /workspace /mnt/session/outputs /home/user /home/user/.local /home/user/.local/bin /home/user/.npm-global
ENV NPM_CONFIG_PREFIX=/home/user/.npm-global \
    PATH=/home/user/.local/bin:/home/user/.npm-global/bin:$PATH
WORKDIR /workspace

COPY --chmod=0755 deploy/openma_browser/browser-worker.py /opt/tank/browser-worker.py
COPY --chmod=0755 deploy/openma_browser/prepare-font-cache.py /opt/tank/prepare-browser-font-cache.py
RUN python /opt/tank/prepare-browser-font-cache.py
