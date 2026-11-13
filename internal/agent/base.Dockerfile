# Base for every agent image. The agent's install lines are appended by touchstone.
FROM docker.io/library/node:22.23.5-bookworm-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates curl git procps python3 python-is-python3 \
 && rm -rf /var/lib/apt/lists/*
COPY --from=ghcr.io/astral-sh/uv:0.13.8 /uv /uvx /usr/local/bin/
RUN useradd --create-home --uid 1001 --shell /bin/bash agent \
 && mkdir /workspace && chown agent:agent /workspace
ENV npm_config_update_notifier=false DISABLE_AUTOUPDATER=1
WORKDIR /workspace
