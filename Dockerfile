# CongDoan-CFC — server image (Linux, static, no CGO)
#
#   docker build -t congdoan-cfc .
#   docker run -d --name congdoan -p 127.0.0.1:8080:8080 \
#     -v congdoan-data:/data -v /srv/so-thang:/ledgers:ro congdoan-cfc
#
# or simply:  docker compose up -d --build
#
# Multi-arch:  docker buildx build --platform linux/amd64,linux/arm64 -t congdoan-cfc .
#
# The result is a single static binary on distroless (no shell, no libc, no
# package manager) running as a non-root user.

# ---------- build stage ----------
FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS build

ARG TARGETOS=linux
ARG TARGETARCH=amd64

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w" -o /out/congdoan ./cmd/congdoan \
 && mkdir -p /out/data \
 && chmod 0555 /out/congdoan

# ---------- runtime stage ----------
FROM gcr.io/distroless/static-debian12:nonroot

LABEL org.opencontainers.image.title="CongDoan-CFC" \
      org.opencontainers.image.description="Quản lý thu chi & báo cáo tài chính công đoàn" \
      org.opencontainers.image.source="https://github.com/ngtrthanh/tccd" \
      org.opencontainers.image.licenses="MIT"

COPY --from=build --chown=nonroot:nonroot /out/congdoan /app/congdoan
COPY --from=build --chown=nonroot:nonroot /out/data /data

ENV TZ=Asia/Ho_Chi_Minh

USER nonroot:nonroot
WORKDIR /app

# /data: SQLite database, log, admin-password.txt   /ledgers: monthly .xlsx/.xls
VOLUME ["/data", "/ledgers"]
EXPOSE 8080

# the image has no shell/curl — the binary probes itself
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD ["/app/congdoan", "healthcheck", "-port", "8080"]

# bind on all interfaces *inside* the container; publish only on loopback unless
# you really mean to expose it (then enable the IP allowlist in Cài đặt).
ENTRYPOINT ["/app/congdoan", "serve", \
            "-bind", "0.0.0.0", \
            "-port", "8080", \
            "-data", "/data", \
            "-ledgers", "/ledgers", \
            "-no-browser"]
