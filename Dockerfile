# syntax=docker/dockerfile:1

# ---- web: build the Vite+ frontend ----
FROM node:lts-alpine AS web
WORKDIR /src
# No git hooks inside image builds (the `prepare` script would try to install them).
ENV VP_GIT_HOOKS=0
RUN npm install -g pnpm@12.18.0
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY web/package.json web/
RUN pnpm install --frozen-lockfile
COPY web/ web/
RUN pnpm --filter web build

# ---- server: build the Go binary with the frontend embedded ----
FROM golang:1.27-alpine AS server
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY --from=web /src/internal/webui/dist/ internal/webui/dist/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /ze-search ./cmd/ze-search \
 && mkdir /data

# ---- runtime ----
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=server /ze-search /ze-search
# Named volumes inherit this ownership, so the nonroot user can write the DB.
COPY --from=server --chown=65532:65532 /data /data
ENV ZE_LISTEN=:8080 \
    ZE_DATA_DIR=/data
VOLUME /data
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/ze-search"]
