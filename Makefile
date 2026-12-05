# Entry points. Harness checks: GIT-24 (knowledge/procedures/adding-a-check.md).
# Product targets: GIT-6 (docs/architecture.md, ADR-8). Toolchains missing on the host run in
# pinned Docker images, so `make build test lint` works with only Docker + Node installed.
.PHONY: check check-ci check-fast test-checks hooks build build-go build-web images image-sizes helm-check test test-web lint fmt up down logs ps e2e e2e-stable clean

GO_IMAGE    := golang:1.27.4-alpine3.24
NODE_IMAGE  := node:24.23.0-alpine3.25
CADDY_IMAGE := caddy:2.11.9-alpine
SERVICES    := indexer api mcp

# Use a local toolchain if there is one, otherwise a container (cache in .cache/, gitignored).
DOCKER_RUN = docker run --rm -u $$(id -u):$$(id -g) -v "$(CURDIR)":/src -w /src \
	-e HOME=/tmp -e GOCACHE=/src/.cache/go/build -e GOMODCACHE=/src/.cache/go/mod -e GOFLAGS=-buildvcs=false
GO    ?= $(if $(shell command -v go 2>/dev/null),go,$(DOCKER_RUN) $(GO_IMAGE) go)
GOFMT ?= $(if $(shell command -v gofmt 2>/dev/null),gofmt,$(DOCKER_RUN) $(GO_IMAGE) gofmt)
NODE  ?= $(if $(shell command -v node 2>/dev/null),node,$(DOCKER_RUN) $(NODE_IMAGE) node)

ENV_FILE := $(if $(wildcard .env),.env,.env.example)
COMPOSE  := docker compose --env-file $(ENV_FILE) -f deploy/compose/docker-compose.yml
# Image names/tags (docs/deploy.md): $IMAGE_REGISTRY/<service>:$IMAGE_TAG, from the env file;
# an environment variable wins, e.g. `IMAGE_TAG=1.0.0 make images`.

## Every harness check plus the fixture self-test. Must be green before every push, MR and QA review.
check:
	@bash scripts/check.sh

## `make check` inside the CI image (Alpine/BusyBox userland). Run it after changing scripts/checks/.
check-ci:
	@docker run --rm -v "$(CURDIR):/src:ro" --entrypoint sh zricethezav/gitleaks:v8.30.1 -c \
	  'apk add --no-cache bash make python3 git >/dev/null && cp -a /src /w && cd /w && git config --global --add safe.directory "*" && make check'

## Fast checks only (what pre-commit runs, without the staged secret scan).
check-fast:
	@bash scripts/check.sh --fast

## Prove every check still fails on its known-bad fixtures.
test-checks:
	@bash scripts/test-checks.sh

## Install the git hooks (run once after cloning).
hooks:
	@bash scripts/install-hooks.sh

## Build Go binaries (bin/) and the static web app and landing page (web/dist, landing/dist).
build: build-go build-web

build-go:
	@mkdir -p bin .cache
	@for s in $(SERVICES); do echo "go build ./$$s -> bin/$$s"; \
	  CGO_ENABLED=0 $(GO) build -trimpath -o bin/$$s ./$$s || exit 1; done

build-web:
	@$(NODE) landing/build.mjs
	@$(NODE) web/build.mjs

## Build every production image (GIT-16): zoekt-webserver, indexer, api, mcp, web, landing, proxy.
## Tags: $IMAGE_REGISTRY/<service>:$IMAGE_TAG (defaults gitlab-code-search/<service>:dev).
images:
	$(COMPOSE) build
	@$(MAKE) --no-print-directory image-sizes

image-sizes:
	@for i in $$($(COMPOSE) config --images | sort -u); do \
	  docker image ls --format '{{.Repository}}:{{.Tag}}  {{.Size}}' "$$i"; done

## Helm chart (GIT-17): helm lint --strict, helm template, kubeconform -strict, caddy validate, required values.
## No cluster needed; helm/kubeconform run in pinned images if not installed.
helm-check:
	@bash tools/verify-helm.sh

## Unit tests (Go, then the web app's component tests).
test: test-web
	@mkdir -p .cache
	$(GO) test ./...

test-web:
	@$(NODE) web/test.mjs

## Static checks: gofmt, go vet, compose file, Caddyfiles.
lint:
	@mkdir -p .cache
	@out="$$($(GOFMT) -l indexer api mcp internal)"; if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi; echo "gofmt: ok"
	$(GO) vet ./...
	@$(COMPOSE) config -q && echo "compose config: ok"
	@for f in deploy/compose/Caddyfile deploy/docker/caddy/*.Caddyfile; do \
	  docker run --rm -v "$(CURDIR)/$$f":/etc/caddy/Caddyfile:ro $(CADDY_IMAGE) \
	    caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile >/dev/null 2>&1 \
	    && echo "caddy validate $$f: ok" || { echo "caddy validate $$f: FAILED"; exit 1; }; done

## Format Go code in place.
fmt:
	$(GOFMT) -w indexer api mcp internal

## Build the images and start the stack (proxy on HTTP_BIND:HTTP_PORT, default 127.0.0.1:8080).
up:
	$(COMPOSE) up -d --build --wait

down:
	$(COMPOSE) down

logs:
	$(COMPOSE) logs -f --tail=100

ps:
	$(COMPOSE) ps

## End-to-end tests against the running stack (GIT-18): route smoke test, then the Playwright suite.
## Report in e2e/report/. Usage: make e2e ENV_FILE=<stack env file> [E2E_ARGS="tests/03-permissions.spec.ts"]
e2e:
	@ENV_FILE=$(ENV_FILE) bash e2e/run.sh

## The QA gate before approving (GIT-18): the whole suite with every test run E2E_REPEAT (3) times.
E2E_REPEAT ?= 3
e2e-stable:
	@ENV_FILE=$(ENV_FILE) E2E_REPEAT=$(E2E_REPEAT) bash e2e/run.sh

clean:
	rm -rf bin web/dist landing/dist
