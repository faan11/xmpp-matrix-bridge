# Multi-platform build (amd64, arm64, arm/v7). The builder always runs on the
# build machine's platform and cross-compiles with tonistiigi/xx: Go cross-compiles
# natively, and xx-clang builds the cgo part (SQLite) for $TARGETPLATFORM.
# Only the final stage's `apk add` runs emulated.
FROM --platform=$BUILDPLATFORM tonistiigi/xx:1.10.0 AS xx

FROM --platform=$BUILDPLATFORM golang:1-alpine3.24 AS builder

COPY --from=xx / /
RUN apk add --no-cache clang lld ca-certificates

ARG TARGETPLATFORM
# C library and headers of the target platform, for cgo.
RUN xx-apk add --no-cache musl-dev gcc

WORKDIR /build
ENV CGO_ENABLED=1 \
    GOEXPERIMENT=jsonv2 \
    GOTOOLCHAIN=local

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY cmd ./cmd
COPY pkg ./pkg
ARG VERSION_TAG=unknown
ARG VERSION_COMMIT=unknown
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    xx-go build -o /usr/bin/xmpp-matrix-bridge \
        -ldflags "-X main.Tag=${VERSION_TAG} -X main.Commit=${VERSION_COMMIT} -X main.BuildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
        ./cmd/xmpp-matrix-bridge && \
    xx-verify /usr/bin/xmpp-matrix-bridge

FROM alpine:3.24

ENV UID=1337 \
    GID=1337

# ca-certificates provides update-ca-certificates, which docker-run.sh runs at
# startup to trust extra CAs mounted in /usr/local/share/ca-certificates.
# mailcap provides /etc/mime.types, to recognize file types beyond the usual media formats.
RUN apk add --no-cache su-exec ca-certificates bash yq-go mailcap

COPY --from=builder /usr/bin/xmpp-matrix-bridge /usr/bin/xmpp-matrix-bridge
COPY ./docker-run.sh /docker-run.sh
COPY ./config.example.yaml /opt/xmpp-matrix-bridge/config.example.yaml
ENV BRIDGEV2=1
VOLUME /data
WORKDIR /data
EXPOSE 29345

CMD ["/docker-run.sh"]
