# syntax=docker/dockerfile:1
# Image sources are build args so a registry mirror can be used,
# e.g. --build-arg REGISTRY=mirror.gcr.io/
ARG REGISTRY=
ARG GO_VERSION=1.26
ARG RESTIC_VERSION=0.20.0

FROM ${REGISTRY}library/golang:${GO_VERSION}-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
# Behind a TLS-intercepting proxy, pass its CA with --secret id=extra_ca,src=ca.crt
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=secret,id=extra_ca,required=false \
    if [ -f /run/secrets/extra_ca ]; then export SSL_CERT_FILE=/run/secrets/extra_ca; fi; \
    go mod download
COPY . .
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod \
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/wub-server ./cmd/wub-server

# The official restic image is Alpine with ca-certificates; we pin the restic
# version we test restores with and add our server next to it.
FROM ${REGISTRY}restic/restic:${RESTIC_VERSION}
RUN addgroup -S -g 10001 wub && adduser -S -u 10001 -G wub -h /data wub \
    && mkdir -p /data && chown wub:wub /data && chmod 700 /data
COPY --from=build /out/wub-server /usr/local/bin/wub-server
USER wub
ENV WUB_DATA_DIR=/data WUB_LISTEN=:8080
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD ["wub-server", "healthcheck"]
ENTRYPOINT ["wub-server"]
CMD ["serve"]
