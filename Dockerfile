# syntax=docker/dockerfile:1

# ── Build stage ─────────────────────────────────────────────────
FROM golang:1.27.4-alpine3.23 AS builder

WORKDIR /src

# CGO build deps for github.com/mattn/go-sqlite3
RUN apk add --no-cache gcc musl-dev

# Copy module files first for better layer caching
COPY go.mod go.sum ./

# Download deps once and cache them
RUN go mod download

# Copy application source
COPY cmd/ cmd/
COPY internal/ internal/

# Build release binary
RUN CGO_ENABLED=1 GOOS=linux \
    go build -trimpath -ldflags="-s -w" -o /out/checklist ./cmd


# ── Runtime stage ───────────────────────────────────────────────
FROM alpine:3.23.8

WORKDIR /app

# The CGO driver embeds SQLite. Alpine provides musl for the binary.
RUN apk add --no-cache ca-certificates tzdata

# Copy binary and runtime assets
COPY --from=builder /out/checklist /app/checklist
COPY templates/ /app/templates/
COPY static/ /app/static/

# Create writable data directory
RUN mkdir -p /data

EXPOSE 8080

ENV DB_PATH=/data/checklist.db
ENV PORT=8080

CMD ["/app/checklist"]
