# Reverse proxy: the only public entry point (ADR-4), Caddy on :8080 as uid 10001 (GIT-16).
# Routing lives in deploy/compose/Caddyfile and is baked into the image (no secrets in it).
ARG CADDY_IMAGE=caddy:2.11.9-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0

FROM ${CADDY_IMAGE}
ARG VERSION=dev
LABEL org.opencontainers.image.title="gitlab-code-search-proxy" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.source="https://github.com/DACdigital/gitlab-code-search"
ENV XDG_CONFIG_HOME=/tmp/caddy/config XDG_DATA_HOME=/tmp/caddy/data
RUN addgroup -S -g 10001 app && adduser -S -D -H -u 10001 -G app app
COPY deploy/compose/Caddyfile /etc/caddy/Caddyfile
USER 10001:10001
EXPOSE 8080
CMD ["caddy", "run", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"]
