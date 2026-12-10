# Multi-stage Dockerfile for self-hosting VisiCal (linux/amd64 and linux/arm64).
# The Odin WASM core (internal/core/visical_core.wasm) is embedded in the Go binary.

FROM --platform=$BUILDPLATFORM node:22-alpine AS web-build
WORKDIR /src
RUN corepack enable && corepack prepare pnpm@10 --activate
COPY package.json pnpm-workspace.yaml pnpm-lock.yaml ./
COPY packages/booking/package.json packages/booking/
COPY packages/calendar/package.json packages/calendar/
COPY web/package.json web/
COPY site/package.json site/
RUN pnpm install --frozen-lockfile --filter @visical/web... --filter @visioffice/calendar...
COPY packages/booking packages/booking
COPY packages/calendar packages/calendar
COPY web web
RUN pnpm build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS go-build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY api api
COPY cmd cmd
COPY internal internal
ARG TARGETOS=linux
ARG TARGETARCH=amd64
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w" -o /out/visical ./cmd/visical \
    && mkdir -p /out/data

FROM scratch
LABEL org.opencontainers.image.source="https://github.com/VisiOffice/visical" \
      org.opencontainers.image.description="Open-source Calendly-style booking engine & drag-to-paste email Slots picker" \
      org.opencontainers.image.licenses="AGPL-3.0-only"
COPY --from=go-build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=go-build /out/visical /visical
COPY --from=web-build /src/web/dist /srv/web
COPY --from=go-build --chown=65534:65534 /out/data /data
USER 65534:65534
EXPOSE 8080
ENV VISICAL_ADDR=:8080 \
    VISICAL_WEB_DIR=/srv/web \
    VISICAL_DB=/data/visical.db
VOLUME ["/data"]
ENTRYPOINT ["/visical", "serve"]
