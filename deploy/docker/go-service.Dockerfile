# Go services: indexer, api, mcp (GIT-16). One Dockerfile, the service is a build arg.
# Build all images: `make images` (tags in docs/deploy.md). Single image:
#   docker build -f deploy/docker/go-service.Dockerfile --build-arg SERVICE=api .
# Base images are pinned by tag and digest (checked by scripts/checks/dockerfiles.py).
# Runtime: static binary on Alpine (busybox wget for the compose/Helm healthchecks), uid 10001.
# The indexer also gets the git binary (partial clones, indexer/fetch.go).
# No configuration or secret is baked in: everything comes from the environment (ADR-7).
ARG GO_IMAGE=golang:1.27.4-alpine3.24@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280
ARG BASE_IMAGE=alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf

FROM ${GO_IMAGE} AS build
ARG SERVICE
ENV CGO_ENABLED=0 GOFLAGS=-buildvcs=false
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/root/go/pkg/mod go mod download
COPY internal ./internal
COPY ${SERVICE} ./${SERVICE}
RUN --mount=type=cache,target=/root/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    test -n "${SERVICE}" && go build -trimpath -ldflags="-s -w" -o /out/service ./${SERVICE}

FROM ${BASE_IMAGE}
ARG SERVICE
ARG VERSION=dev
LABEL org.opencontainers.image.title="gitlab-code-search-${SERVICE}" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.source="https://github.com/DACdigital/gitlab-code-search"
RUN if [ "${SERVICE}" = indexer ]; then apk add --no-cache git; fi \
 && addgroup -S -g 10001 app && adduser -S -D -H -u 10001 -G app app \
 && mkdir -p /data/index/shards /data/sessions && chown -R 10001:10001 /data
COPY --from=build /out/service /usr/local/bin/service
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/service"]
