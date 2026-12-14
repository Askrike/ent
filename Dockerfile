FROM golang:1.27.5-bookworm AS go
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG RELEASE_PUBLIC_KEY=
RUN --mount=type=secret,id=ent_release_signing_key \
    make dist VERSION="$VERSION" RELEASE_PUBLIC_KEY="$RELEASE_PUBLIC_KEY" && \
    if [ -n "$RELEASE_PUBLIC_KEY" ]; then \
      ENT_RELEASE_SIGNING_KEY="$(cat /run/secrets/ent_release_signing_key)" make sign VERSION="$VERSION" RELEASE_PUBLIC_KEY="$RELEASE_PUBLIC_KEY"; \
    fi

FROM node:24.23.0-bookworm-slim AS web
RUN corepack enable
WORKDIR /app/web
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
COPY web/patches ./patches
RUN pnpm install --frozen-lockfile
COPY web/ ./

FROM node:24.23.0-bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tini libcap2-bin && rm -rf /var/lib/apt/lists/*
RUN groupadd --system --gid 10001 ent \
    && useradd --system --uid 10001 --gid ent --create-home --home-dir /home/ent --shell /usr/sbin/nologin ent \
    && mkdir -p /data \
    && chown ent:ent /data
WORKDIR /app
COPY --from=go /src/dist /app/dist
COPY --from=web /app/web /app/web
RUN ARCH="$(dpkg --print-architecture)" \
    && install -m 0755 "/app/dist/bat-linux-$ARCH" /usr/local/bin/bat \
    && ln -s bat /usr/local/bin/ent \
    && setcap cap_net_bind_service=+ep /usr/local/bin/bat
ENV BAT_DATA_DIR=/data \
    BAT_WEB_DIR=/app/web \
    BAT_DIST_DIR=/app/dist \
    BAT_ADDR=:8080
USER ent
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/usr/bin/tini", "--", "ent", "server"]
