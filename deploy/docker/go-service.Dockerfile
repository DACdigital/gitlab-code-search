# Skeleton image for the Go services (GIT-6); GIT-16 hardens it for production.
# Build: docker build -f deploy/docker/go-service.Dockerfile --build-arg SERVICE=api .
ARG GO_IMAGE=golang:1.27.4-alpine3.24
ARG BASE_IMAGE=alpine:3.24

FROM ${GO_IMAGE} AS build
ARG SERVICE
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY internal ./internal
COPY ${SERVICE} ./${SERVICE}
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/service ./${SERVICE}

FROM ${BASE_IMAGE}
RUN addgroup -S -g 10001 app && adduser -S -u 10001 -G app app \
 && mkdir -p /data/index /data/sessions && chown -R app:app /data
COPY --from=build /out/service /usr/local/bin/service
USER app
ENTRYPOINT ["/usr/local/bin/service"]
