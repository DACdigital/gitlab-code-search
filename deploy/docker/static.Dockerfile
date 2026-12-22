# Static sites: the web app (/app, GIT-14) and the landing page (/, GIT-15), served by Caddy on
# :8080 as uid 10001 (GIT-16). SITE=web or SITE=landing; the proxy image routes to both.
#   docker build -f deploy/docker/static.Dockerfile --build-arg SITE=web .
# Build-time values only (no secrets): VERSION (landing footer), PROJECT_URL (landing links).
ARG NODE_IMAGE=node:24.23.0-alpine3.25@sha256:c20202e30389495313c0525dea9595a486ff2b09dda6bdf40bf95706e2498a54
ARG CADDY_IMAGE=caddy:2.11.9-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0

FROM ${NODE_IMAGE} AS build
ARG SITE
ARG VERSION=dev
ARG PROJECT_URL=
ENV PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1 VERSION=${VERSION} PROJECT_URL=${PROJECT_URL}
WORKDIR /src
COPY web/package.json web/package-lock.json ./web/
RUN --mount=type=cache,target=/root/.npm \
    if [ "${SITE}" = web ]; then cd web && npm ci --no-audit --no-fund; fi
COPY shared ./shared
# The builds check index.html against the CSP in the image's Caddyfile (shared/csp.mjs).
COPY deploy/docker/caddy ./deploy/docker/caddy
COPY web ./web
COPY landing ./landing
RUN case "${SITE}" in web|landing) node ${SITE}/build.mjs ;; *) echo "SITE must be web or landing" >&2; exit 1 ;; esac \
 && mkdir -p /out && cp -a ${SITE}/dist/. /out/

FROM ${CADDY_IMAGE}
ARG SITE
ARG VERSION=dev
LABEL org.opencontainers.image.title="gitlab-code-search-${SITE}" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.source="https://github.com/DACdigital/gitlab-code-search"
# Caddy keeps its (unused) autosave/state under /tmp so the root filesystem can be read-only.
ENV XDG_CONFIG_HOME=/tmp/caddy/config XDG_DATA_HOME=/tmp/caddy/data
RUN addgroup -S -g 10001 app && adduser -S -D -H -u 10001 -G app app
COPY deploy/docker/caddy/${SITE}.Caddyfile /etc/caddy/Caddyfile
COPY --from=build /out /srv
USER 10001:10001
EXPOSE 8080
CMD ["caddy", "run", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"]
