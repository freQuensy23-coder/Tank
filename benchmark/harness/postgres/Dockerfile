FROM postgres:16-bookworm

RUN apt-get update -qq && apt-get install -y -qq --no-install-recommends libfaketime >/dev/null && rm -rf /var/lib/apt/lists/*
