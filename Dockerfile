# ---- Build stage: static Linux binary with embedded tzdata ----
FROM golang:1.26-alpine AS build
WORKDIR /src

ARG APP_VERSION=dev
ARG APP_COMMIT=none
ARG BUILD_DATE=unknown

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/

RUN set -eu; \
    case "${APP_VERSION}" in ''|*[!0-9A-Za-z._+-]*) echo "APP_VERSION contains unsupported characters" >&2; exit 1;; esac; \
    case "${APP_COMMIT}" in ''|*[!0-9A-Za-z._+-]*) echo "APP_COMMIT contains unsupported characters" >&2; exit 1;; esac; \
    case "${BUILD_DATE}" in ''|*[!0-9A-Za-z._:+-]*) echo "BUILD_DATE contains unsupported characters" >&2; exit 1;; esac; \
    LDFLAGS="-s -w -X greencloud-monitor/internal/version.Version=${APP_VERSION} -X greencloud-monitor/internal/version.Commit=${APP_COMMIT} -X greencloud-monitor/internal/version.BuildDate=${BUILD_DATE}"; \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -tags timetzdata -ldflags "${LDFLAGS}" -o /out/monitor ./cmd/monitor; \
    mkdir -p /out/data && chown 10001:10001 /out/data && chmod 0750 /out/data

# ---- Runtime stage: minimal scratch image (target <= 50 MB) ----
FROM scratch

ARG APP_VERSION=dev
ARG APP_COMMIT=none
ARG BUILD_DATE=unknown

LABEL org.opencontainers.image.title="greencloud-monitor" \
      org.opencontainers.image.description="Lightweight GreenCloud Budget KVM Sale stock monitor" \
      org.opencontainers.image.version="${APP_VERSION}" \
      org.opencontainers.image.revision="${APP_COMMIT}" \
      org.opencontainers.image.created="${BUILD_DATE}" \
      org.opencontainers.image.source="https://github.com/FelixWorkHub/greencloud-monitor"

COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build --chown=10001:10001 /out/data /data
COPY --from=build /out/monitor /monitor

USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/monitor"]
