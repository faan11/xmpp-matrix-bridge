FROM golang:1-alpine3.24 AS builder

# The bridge framework links SQLite through cgo.
RUN apk add --no-cache build-base ca-certificates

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
    go build -o /usr/bin/xmpp-matrix-bridge \
        -ldflags "-X main.Tag=${VERSION_TAG} -X main.Commit=${VERSION_COMMIT} -X main.BuildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
        ./cmd/xmpp-matrix-bridge

FROM alpine:3.24

ENV UID=1337 \
    GID=1337

RUN apk add --no-cache su-exec ca-certificates bash yq-go

COPY --from=builder /usr/bin/xmpp-matrix-bridge /usr/bin/xmpp-matrix-bridge
COPY ./docker-run.sh /docker-run.sh
COPY ./config.example.yaml /opt/xmpp-matrix-bridge/config.example.yaml
ENV BRIDGEV2=1
VOLUME /data
WORKDIR /data
EXPOSE 29345

CMD ["/docker-run.sh"]
