# syntax=docker/dockerfile:1

# --- Stage 1: Build React/Vite frontend ---
FROM node:24-slim AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# --- Stage 2: Build single static Go binary with embedded web/dist ---
FROM golang:1.27.5-bookworm AS go-builder
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY web/embed_disk.go web/embed_embed.go ./web/
COPY --from=web-builder /src/web/dist ./web/dist
RUN go build -tags embedweb -trimpath -ldflags="-s -w" -o /out/imposterinn ./cmd/server

# --- Stage 3: Minimal non-root runtime (Hugging Face Spaces uses uid 1000 and port 7860) ---
FROM debian:bookworm-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tzdata \
    && rm -rf /var/lib/apt/lists/* \
    && useradd -m -u 1000 appuser \
    && mkdir -p /app /data \
    && chown -R 1000:1000 /app /data

WORKDIR /app
COPY --from=go-builder /out/imposterinn /app/imposterinn
RUN chmod +x /app/imposterinn

USER 1000
ENV PORT=7860
ENV DB_PATH=/data/imposterinn.sqlite
ENV LOG_LEVEL=info
EXPOSE 7860

ENTRYPOINT ["/app/imposterinn", "-env", ""]
