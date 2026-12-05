# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM node:24-alpine AS frontend
WORKDIR /src/web
ENV COREPACK_ENABLE_DOWNLOAD_PROMPT=0
RUN corepack enable && corepack prepare pnpm@11.10.0 --activate
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS backend
ARG TARGETOS=linux
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY --from=frontend /src/internal/webassets/dist ./internal/webassets/dist
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /out/transcraft-server ./cmd/server

FROM alpine:3.21 AS final
RUN apk add --no-cache git ca-certificates tzdata wget \
  && addgroup -S transcraft \
  && adduser -S -G transcraft transcraft \
  && mkdir -p /app/configs /app/data/repos \
  && chown -R transcraft:transcraft /app

WORKDIR /app
COPY --from=backend /out/transcraft-server /app/transcraft-server
COPY configs/config.docker.yaml /app/configs/config.docker.yaml

USER transcraft
EXPOSE 8080

HEALTHCHECK --interval=15s --timeout=5s --start-period=15s --retries=5 \
  CMD wget -qO /dev/null http://127.0.0.1:8080/api/health || exit 1

ENTRYPOINT ["/app/transcraft-server", "-config", "/app/configs/config.docker.yaml"]
