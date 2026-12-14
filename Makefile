################################################################################
# Settings
################################################################################

.DEFAULT_GOAL := help

SHELL_LINT := linting/shell-lint.sh

.PHONY: help

help: ## List repository commands.
	@awk -f tools/help.awk $(firstword $(MAKEFILE_LIST))

################################################################################
# Go build
################################################################################

.PHONY: build build-check check

build: ## Build and check dots through dots/Makefile.
	$(MAKE) -C dots build

build-check: ## Blocked. Use dots/Makefile directly.
check: ## Blocked. Use dots/Makefile directly.
build-check check:
	$(error make $@ is blocked at root. Use dots/Makefile (make -C dots build))

################################################################################
# Shell linting and formatting
################################################################################

.PHONY: shell-lint shell-lint-staged
.PHONY: shell-fix shell-fix-dry shell-fix-staged
.PHONY: shell-fmt shell-fmt-check shell-fmt-staged

shell-lint: ## Scan shell files for style violations with ast-grep.
shell-lint-staged: ## Scan staged shell files for style violations.
shell-fix: ## Auto-fix shell style violations across the repository.
shell-fix-dry: ## Preview shell style auto-fixes without editing files.
shell-fix-staged: ## Auto-fix shell style violations in staged files.
shell-fmt: ## Format shell files with shfmt.
shell-fmt-check: ## Check shell formatting without editing files.
shell-fmt-staged: ## Format staged shell files with shfmt.

shell-lint shell-lint-staged shell-fix shell-fix-dry shell-fix-staged \
shell-fmt shell-fmt-check shell-fmt-staged:
	$(SHELL_LINT) $(@:shell-%=%)
