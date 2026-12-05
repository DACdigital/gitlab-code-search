# zoekt-webserver built from a pinned Go module version (ADR-1: upstream images are stale).
# The indexer (GIT-9) must link the same ZOEKT_VERSION so index format and server match.
ARG GO_IMAGE=golang:1.27.4-alpine3.24
ARG BASE_IMAGE=alpine:3.24

FROM ${GO_IMAGE} AS build
ARG ZOEKT_VERSION=v0.0.0-20261202210104-d3b208e5cdb0
RUN CGO_ENABLED=0 GOBIN=/out go install -trimpath -ldflags="-s -w" \
    github.com/sourcegraph/zoekt/cmd/zoekt-webserver@${ZOEKT_VERSION}

FROM ${BASE_IMAGE}
RUN addgroup -S -g 10001 app && adduser -S -u 10001 -G app app \
 && mkdir -p /data/index/shards && chown -R app:app /data
COPY --from=build /out/zoekt-webserver /usr/local/bin/zoekt-webserver
USER app
EXPOSE 6070
ENTRYPOINT ["/usr/local/bin/zoekt-webserver", "-index", "/data/index/shards", "-listen", ":6070", "-rpc"]
