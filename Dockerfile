FROM node:26-bookworm-slim AS frontend
WORKDIR /app/web
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates git \
    && rm -rf /var/lib/apt/lists/* \
    && git config --global --add url."https://github.com/".insteadOf "git@github.com:" \
    && git config --global --add url."https://github.com/".insteadOf "ssh://git@github.com/" \
    && npm install -g pnpm@10.0.0
COPY web/package.json web/pnpm-lock.yaml ./
RUN GIT_SSH_COMMAND=false pnpm install --frozen-lockfile
COPY web/ ./
ARG BUILD_TIME=development
ENV ECHOCAST_BUILD_TIME=$BUILD_TIME
RUN pnpm exec tsc --noEmit && pnpm run build

FROM golang:1.26.3-bookworm AS backend
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend /app/web/dist ./web/dist
ARG VERSION=1.0.0
ARG BUILD_TIME=development
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-X echocast/internal/buildinfo.Version=${VERSION} -X echocast/internal/buildinfo.BuildTime=${BUILD_TIME}" \
    -o /out/echocast ./cmd/echocast

FROM debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl ffmpeg \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --gid 10001 echocast \
    && useradd --uid 10001 --gid 10001 --home-dir /data --no-create-home echocast \
    && install -d -o echocast -g echocast -m 0700 /data /recordings
COPY --from=backend /out/echocast /usr/local/bin/echocast
USER 10001:10001
VOLUME ["/data", "/recordings"]
EXPOSE 17321
HEALTHCHECK --interval=20s --timeout=4s --start-period=10s CMD ["curl","-fsS","http://127.0.0.1:17321/api/v1/health"]
ENTRYPOINT ["/usr/local/bin/echocast"]
CMD ["--data-dir","/data","--host","0.0.0.0","--port","17321","--no-browser","--no-auto-exit"]
