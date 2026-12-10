# syntax=docker/dockerfile:1
# Image sources are build args so a registry mirror can be used,
# e.g. --build-arg REGISTRY=mirror.gcr.io/
ARG REGISTRY=
ARG GO_VERSION=1.26
ARG NODE_VERSION=22
ARG RESTIC_VERSION=0.20.0
ARG RCLONE_VERSION=1.76.1
ARG ALPINE_VERSION=3.22

# The web app: typed against api/openapi.yaml, then built to static files.
FROM ${REGISTRY}library/node:${NODE_VERSION}-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm \
    --mount=type=secret,id=extra_ca,required=false \
    if [ -f /run/secrets/extra_ca ]; then export NODE_EXTRA_CA_CERTS=/run/secrets/extra_ca; fi; \
    npm ci --no-audit --no-fund
COPY api/openapi.yaml /src/api/openapi.yaml
COPY web/ ./
# Fails if src/api/schema.d.ts is out of date with the contract.
RUN npm run check:api && npm run build

FROM ${REGISTRY}library/golang:${GO_VERSION}-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
# Behind a TLS-intercepting proxy, pass its CA with --secret id=extra_ca,src=ca.crt
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=secret,id=extra_ca,required=false \
    if [ -f /run/secrets/extra_ca ]; then export SSL_CERT_FILE=/run/secrets/extra_ca; fi; \
    go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod \
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/wub-server ./cmd/wub-server
# The desktop agent, offered for download by the server (GET /v1/agent/downloads).
RUN --mount=type=cache,target=/go/pkg/mod \
    for t in windows/amd64 darwin/arm64 darwin/amd64 linux/amd64; do \
      os=${t%/*}; arch=${t#*/}; ext=; [ "$os" = windows ] && ext=.exe; \
      CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
        -o /out/agent/wub-agent-$os-$arch$ext ./cmd/wub-agent || exit 1; \
    done

# rclone copies cloud accounts (iCloud Photos and Drive, Google Drive…). The
# official build, pinned and checked against its published SHA256 sums.
FROM ${REGISTRY}library/alpine:${ALPINE_VERSION} AS rclone
ARG RCLONE_VERSION
ARG TARGETARCH
RUN --mount=type=secret,id=extra_ca,required=false \
    set -e; ca=; if [ -f /run/secrets/extra_ca ]; then ca="--cacert /run/secrets/extra_ca"; fi; \
    apk add --no-cache curl unzip >/dev/null; \
    zip=rclone-v${RCLONE_VERSION}-linux-${TARGETARCH:-amd64}.zip; \
    cd /tmp && curl -fsSL $ca -O https://downloads.rclone.org/v${RCLONE_VERSION}/$zip \
      && curl -fsSL $ca -o SHA256SUMS https://downloads.rclone.org/v${RCLONE_VERSION}/SHA256SUMS \
      && grep " $zip\$" SHA256SUMS | sha256sum -c - \
      && unzip -q $zip && install -m 0755 rclone-v${RCLONE_VERSION}-linux-*/rclone /usr/local/bin/rclone

# The official restic image is Alpine with ca-certificates; we pin the restic
# version we test restores with and add our server next to it.
FROM ${REGISTRY}restic/restic:${RESTIC_VERSION}
# adb finds paired Android phones on the home Wi-Fi (WUB_ANDROID_WIFI).
# ffmpeg (with ffprobe) and heif-convert draw the archive's thumbnails and previews.
RUN apk add --no-cache android-tools ffmpeg libheif-tools
RUN addgroup -S -g 10001 wub && adduser -S -u 10001 -G wub -h /data wub \
    && mkdir -p /data && chown wub:wub /data && chmod 700 /data
COPY --from=rclone /usr/local/bin/rclone /usr/local/bin/rclone
COPY --from=build /out/wub-server /usr/local/bin/wub-server
COPY --from=build /out/agent/ /usr/local/share/wub-agent/
RUN mkdir -p /library && chown wub:wub /library
USER wub
ENV WUB_DATA_DIR=/data WUB_LISTEN=:8080
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD ["wub-server", "healthcheck"]
ENTRYPOINT ["wub-server"]
CMD ["serve"]
