FROM golang:1.27 AS go
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN make dist VERSION=$VERSION

FROM node:24-bookworm-slim AS web
RUN corepack enable
WORKDIR /app/web
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
COPY web/patches ./patches
RUN pnpm install --frozen-lockfile
COPY web/ ./

FROM node:24-bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tini && rm -rf /var/lib/apt/lists/*
WORKDIR /app
COPY --from=go /src/dist /app/dist
COPY --from=web /app/web /app/web
RUN ARCH="$(dpkg --print-architecture)" && install -m 0755 "/app/dist/bat-linux-$ARCH" /usr/local/bin/bat && ln -s bat /usr/local/bin/ent
ENV BAT_DATA_DIR=/data \
    BAT_WEB_DIR=/app/web \
    BAT_DIST_DIR=/app/dist \
    BAT_ADDR=:8080
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/usr/bin/tini", "--", "ent", "server"]
