FROM golang:1.26-bookworm AS builder

WORKDIR /app

RUN apt-get update && apt-get install -y --no-install-recommends build-essential git && rm -rf /var/lib/apt/lists/*

COPY go.mod go.sum ./

ARG GOPROXY=https://proxy.golang.org,direct

RUN go mod download

COPY . .

ARG VERSION
ARG CLI_PROXY_IMAGE
ARG COMMIT=none
ARG BUILD_DATE=unknown

RUN CGO_ENABLED=1 GOOS=linux go build -buildvcs=false -ldflags="-s -w -X 'main.Version=${VERSION}' -X 'main.BuildImage=${CLI_PROXY_IMAGE}' -X 'main.Commit=${COMMIT}' -X 'main.BuildDate=${BUILD_DATE}'" -o ./CLIProxyAPI ./cmd/server/

# Keep matching accounting plugins outside the user-mounted plugin directory.
# Installation is explicit so an image update cannot replace an active library.
RUN set -eu; mkdir -p /app/bundled-plugins; \
    for plugin in glm-key-quota codex-key-quota deepseek-key-quota; do \
      (cd "/app/examples/plugin/${plugin}/go" && CGO_ENABLED=1 GOOS=linux go build -buildvcs=false -buildmode=c-shared -ldflags="-s -w" -o "/app/bundled-plugins/${plugin}.so" .); \
    done; \
    rm -f /app/bundled-plugins/*.h

FROM debian:bookworm

RUN apt-get update && apt-get install -y --no-install-recommends tzdata ca-certificates && rm -rf /var/lib/apt/lists/*

RUN mkdir /CLIProxyAPI

COPY --from=builder ./app/CLIProxyAPI /CLIProxyAPI/CLIProxyAPI

COPY --from=builder /app/bundled-plugins /CLIProxyAPI/bundled-plugins

COPY config.example.yaml /CLIProxyAPI/config.example.yaml

WORKDIR /CLIProxyAPI

EXPOSE 8317

ENV TZ=Asia/Shanghai

RUN cp /usr/share/zoneinfo/${TZ} /etc/localtime && echo "${TZ}" > /etc/timezone

CMD ["./CLIProxyAPI"]
