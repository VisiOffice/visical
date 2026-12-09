# Multi-stage Dockerfile for self-hosting VisiCal (x86_64 and ARM64).
# The Odin WASM core (internal/core/visical_core.wasm) is embedded in the Go binary.

FROM node:22-alpine AS web-build
WORKDIR /src
RUN corepack enable
COPY package.json pnpm-workspace.yaml pnpm-lock.yaml ./
COPY packages/booking/package.json packages/booking/
COPY web/package.json web/
RUN pnpm install --frozen-lockfile
COPY packages/booking packages/booking
COPY web web
RUN pnpm build

FROM golang:1.27-alpine AS go-build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY api api
COPY cmd cmd
COPY internal internal
ARG TARGETOS=linux
ARG TARGETARCH=amd64
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w" -o /out/visical ./cmd/visical

FROM scratch
COPY --from=go-build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=go-build /out/visical /visical
COPY --from=web-build /src/web/dist /srv/web
USER 65534:65534
EXPOSE 8080
ENV VISICAL_ADDR=:8080 \
    VISICAL_WEB_DIR=/srv/web \
    VISICAL_DB=/data/visical.db
VOLUME ["/data"]
ENTRYPOINT ["/visical", "serve"]
