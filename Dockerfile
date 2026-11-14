# syntax=docker/dockerfile:1

# ---- web: build the Vite+ frontend (platform-independent output) ----
FROM --platform=$BUILDPLATFORM node:lts-alpine AS web
WORKDIR /src
# No git hooks inside image builds (the `prepare` script would try to install them).
ENV VP_GIT_HOOKS=0
RUN npm install -g pnpm@12.18.0
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY web/package.json web/
RUN pnpm install --frozen-lockfile
COPY web/ web/
RUN pnpm --filter web build

# ---- server: cross-compile the Go binary with the frontend embedded ----
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS server
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY --from=web /src/internal/webui/dist/ internal/webui/dist/
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /ze-search ./cmd/ze-search \
 && mkdir /data

# ---- runtime ----
FROM gcr.io/distroless/static-debian12:nonroot
ARG VERSION=dev
LABEL org.opencontainers.image.title="ze-search" \
      org.opencontainers.image.description="Private, self-hosted search aggregator (SearXNG + bangs)" \
      org.opencontainers.image.source="https://github.com/IdioticRemi/ze-search" \
      org.opencontainers.image.version="${VERSION}"
COPY --from=server /ze-search /ze-search
# Named volumes inherit this ownership, so the nonroot user (65532) can write
# the database. Bind mounts must be chowned to 65532 on the host.
COPY --from=server --chown=65532:65532 /data /data
ENV ZE_LISTEN=:8080 \
    ZE_DATA_DIR=/data
VOLUME /data
EXPOSE 8080
USER nonroot:nonroot
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD ["/ze-search", "healthcheck"]
ENTRYPOINT ["/ze-search"]
