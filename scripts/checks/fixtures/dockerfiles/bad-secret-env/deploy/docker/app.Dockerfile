ARG BASE=alpine:3.24.4@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
FROM golang:1.27.4-alpine3.24@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa AS build
RUN echo build
FROM ${BASE}
ARG VERSION=dev
ENV APP_MODE=prod OAUTH_CLIENT_SECRET=changeme
COPY --from=build /out /app
USER 10001:10001
ENTRYPOINT ["/app"]
