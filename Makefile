# Harness entry points (GIT-24). See knowledge/procedures/adding-a-check.md.
.PHONY: check check-fast test-checks hooks

## Every harness check plus the fixture self-test. Must be green before every push, MR and QA review.
check:
	@bash scripts/check.sh

## Fast checks only (what pre-commit runs, without the staged secret scan).
check-fast:
	@bash scripts/check.sh --fast

## Prove every check still fails on its known-bad fixtures.
test-checks:
	@bash scripts/test-checks.sh

## Install the git hooks (run once after cloning).
hooks:
	@bash scripts/install-hooks.sh
