# syntax=docker/dockerfile:1

# ---- 管理台前端（真实 Web 入口，输出 ui-prototype/dist-app）----
FROM node:22-bookworm-slim AS web
WORKDIR /src/ui-prototype
COPY ui-prototype/package.json ui-prototype/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY ui-prototype/ ./
RUN npm run build:app

# ---- 服务端（纯 Go，无 CGO）----
FROM golang:1.24-bookworm AS server
WORKDIR /src/server
ENV CGO_ENABLED=0 GOOS=linux GOFLAGS=-mod=mod
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
RUN go build -trimpath -buildvcs=false -ldflags "-s -w" -o /out/autohub .

# ---- 运行时 ----
FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -g 10001 -S autohub \
    && adduser -u 10001 -S -G autohub -h /app autohub \
    && mkdir -p /app/web \
    && chown -R autohub:autohub /app

COPY --from=server /out/autohub /usr/local/bin/autohub
COPY --from=web /src/ui-prototype/dist-app /app/web

ENV AUTOHUB_WEB_DIR=/app/web \
    AUTOHUB_ADDR=:8080 \
    TZ=Asia/Shanghai

USER autohub
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8080/healthz || exit 1

ENTRYPOINT ["/usr/local/bin/autohub"]
