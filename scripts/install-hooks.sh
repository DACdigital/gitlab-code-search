#!/usr/bin/env bash
# Install the harness git hooks (GIT-24). Run once after cloning: `make hooks`.
# Points git at the versioned .githooks/ directory, so hook updates arrive with `git pull`.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
chmod +x .githooks/*
git config core.hooksPath .githooks
echo "Hooks installed: core.hooksPath=.githooks (pre-commit: fast checks + staged secret scan; pre-push: make check)"
