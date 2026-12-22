# zoekt-webserver built from a pinned Go module version (ADR-1: upstream images are stale).
# The indexer (GIT-9) must link the same ZOEKT_VERSION so index format and server match
# (scripts/checks/zoekt_version.py). Hardened for production by GIT-16: pinned digests, uid 10001.
ARG GO_IMAGE=golang:1.27.5-alpine3.24@sha256:73ccbb50bd7aee45389a12248d61e76f144a841429551fd6208201b535b09868
ARG BASE_IMAGE=alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf

FROM ${GO_IMAGE} AS build
ARG ZOEKT_VERSION=v0.0.0-20261202210104-d3b208e5cdb0
RUN --mount=type=cache,target=/root/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOBIN=/out go install -trimpath -ldflags="-s -w" \
    github.com/sourcegraph/zoekt/cmd/zoekt-webserver@${ZOEKT_VERSION}

FROM ${BASE_IMAGE}
ARG VERSION=dev
LABEL org.opencontainers.image.title="gitlab-code-search-zoekt-webserver" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.source="https://github.com/DACdigital/gitlab-code-search"
RUN addgroup -S -g 10001 app && adduser -S -D -H -u 10001 -G app app \
 && mkdir -p /data/index/shards && chown -R 10001:10001 /data
COPY --from=build /out/zoekt-webserver /usr/local/bin/zoekt-webserver
USER 10001:10001
EXPOSE 6070
ENTRYPOINT ["/usr/local/bin/zoekt-webserver", "-index", "/data/index/shards", "-listen", ":6070", "-rpc", "-html=false"]
