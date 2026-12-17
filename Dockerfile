# ---- Build stage: static Linux binary with embedded tzdata ----
FROM golang:1.26-alpine AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -tags timetzdata -ldflags='-s -w' -o /out/monitor ./cmd/monitor \
 && mkdir -p /out/data && chown 10001:10001 /out/data && chmod 0750 /out/data

# ---- Runtime stage: minimal scratch image (target <= 50 MB) ----
FROM scratch

COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build --chown=10001:10001 /out/data /data
COPY --from=build /out/monitor /monitor

USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/monitor"]
