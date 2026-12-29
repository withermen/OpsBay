# syntax=docker/dockerfile:1
#
# OpsBay multi-stage build.
#   stage 1 (golang)  -> static Go binary (CGO disabled)
#   stage 2 (node)    -> React frontend bundle in web/dist (skipped if no web/package.json)
#   stage 3 (runtime) -> minimal image with CA certs + binary + static assets

# ---------------------------------------------------------------------------
# Stage 1 — build the Go backend
# ---------------------------------------------------------------------------
FROM golang:1.23-alpine AS gobuild

WORKDIR /src

# Cache module downloads independently of source changes.
COPY go.mod go.sum* ./
RUN go mod download

COPY . .

ENV CGO_ENABLED=0 GOOS=linux
RUN go build -trimpath -ldflags '-s -w' -o /out/opsbay ./cmd/opsbay

# ---------------------------------------------------------------------------
# Stage 2 — build the React frontend (only when web/package.json exists)
# ---------------------------------------------------------------------------
FROM node:22-alpine AS webbuild

WORKDIR /src

# A placeholder dist keeps the COPY --from=webbuild below valid even when the
# repository has no frontend yet.
RUN mkdir -p /out/dist

COPY web/package.json web/package-lock.json* ./
RUN if [ -f package.json ]; then \
      if [ -f package-lock.json ]; then npm ci; else npm install --no-audit --no-fund; fi; \
    fi

COPY web/ ./
RUN if [ -f package.json ]; then \
      npm run build && rm -rf /out/dist && cp -R dist /out/dist; \
    fi

# ---------------------------------------------------------------------------
# Stage 3 — runtime
# ---------------------------------------------------------------------------
FROM alpine:3.20 AS runtime

RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -H -u 10001 opsbay

WORKDIR /app

COPY --from=gobuild /out/opsbay /usr/local/bin/opsbay
COPY --from=webbuild /out/dist /app/web/dist

ENV PORT=2082 \
    OPSBAY_DATA_DIR=/data

RUN mkdir -p /data && chown -R opsbay:opsbay /data /app

USER opsbay

EXPOSE 2082

ENTRYPOINT ["/usr/local/bin/opsbay"]
