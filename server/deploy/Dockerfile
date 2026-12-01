# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.25-alpine AS build
ARG TARGETOS
ARG TARGETARCH
ARG SERVER_VERSION=""
ARG SERVER_REVISION=""
WORKDIR /src
COPY version.json ./
COPY account/ ./account/
COPY relay/ ./relay/
COPY server/ ./server/
RUN version="${SERVER_VERSION:-$(sed -n 's/^[[:space:]]*"version":[[:space:]]*"\([^"]*\)".*/\1/p' version.json)}" && test -n "$version" \
    && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go -C server build -mod=readonly -trimpath -buildvcs=false \
        -ldflags "-X main.version=$version -X main.revision=$SERVER_REVISION" -o /quietdesk-server ./cmd/quietdesk-server

FROM alpine:3.23
ARG SERVER_VERSION=""
ARG SERVER_REVISION=""
LABEL org.opencontainers.image.title="QuietDesk account server" \
      org.opencontainers.image.version="${SERVER_VERSION}" \
      org.opencontainers.image.revision="${SERVER_REVISION}"
RUN apk add --no-cache ca-certificates openssl \
    && addgroup -S -g 65532 quietdesk \
    && adduser -S -D -H -u 65532 -G quietdesk quietdesk \
    && mkdir -p /var/lib/quietdesk-server /var/lib/quietdesk-updater \
    && chown quietdesk:quietdesk /var/lib/quietdesk-server /var/lib/quietdesk-updater \
    && chmod 700 /var/lib/quietdesk-server \
    && chmod 2770 /var/lib/quietdesk-updater
COPY --from=build /quietdesk-server /usr/local/bin/quietdesk-server
COPY --chmod=755 server/deploy/provision.sh /usr/local/bin/provision-server
USER 65532:65532
EXPOSE 8443/tcp
HEALTHCHECK --interval=10s --timeout=5s --start-period=5s --retries=5 \
    CMD wget --no-check-certificate -q -T 3 -O /dev/null https://127.0.0.1:8443/healthz || exit 1
ENV QUIETDESK_SERVER_DATA_DIR=/var/lib/quietdesk-server \
    QUIETDESK_SERVER_MASTER_KEY_FILE=/var/lib/quietdesk-server/master.key
ENTRYPOINT ["/usr/local/bin/quietdesk-server"]
CMD ["serve", "--listen", "0.0.0.0:8443", "--tls-cert", "/var/lib/quietdesk-server/tls.pem", "--tls-key", "/var/lib/quietdesk-server/tls.pem"]
