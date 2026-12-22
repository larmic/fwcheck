VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

# how `make run` gets root: go run builds as you and starts the program with $(SUDO). Only the
# variables fwcheck run reads are passed on (never the API key). Set SUDO= when you are root already.
# Outside a checkout fwcheck reads them from /etc/fwcheck/fwcheck.env itself (fwcheck config).
SUDO ?= sudo --preserve-env=FWCHECK_CONFIG,FWCHECK_NETNS_PREFIX,FWCHECK_INTERNET_HOST,FWCHECK_RUN_TIMEOUT,FWCHECK_RUN_PARALLEL,FWCHECK_MQTT_URL,FWCHECK_MQTT_USERNAME,FWCHECK_MQTT_PASSWORD,FWCHECK_MQTT_TOPIC
RUN_EXEC = $(if $(SUDO),-exec "$(SUDO)")

# minimum total test coverage in percent, enforced by `make coverage` (and CI)
MIN_COVERAGE ?= 80

.DEFAULT_GOAL := help
.PHONY: help go-build-binary go-build-dist go-build-packages check tidy-check go-test coverage integration lint vuln export draft validate validate-draft plan plan-draft netns netns-draft run run-draft fwcheck-help release pre-release site-install site-dev site-build site-gates

help: ## Outputs this help screen
	@grep -E '(^[a-zA-Z0-9_-]+:.*?##.*$$)|(^##)' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}{printf "\033[32m%-30s\033[0m %s\n", $$1, $$2}' | sed -e 's/\[32m##/[33m/'

## —— Build 🏗️———————————————————————————————————————————————————————————————————————————————————————————————————
go-build-binary: ## Builds binary ./bin/fwcheck for the local machine
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o ./bin/fwcheck .

go-build-dist: ## Builds the release binaries (linux amd64, arm64, armv7) and checksums.txt into ./dist
	rm -rf dist
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/fwcheck-linux-amd64 .
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/fwcheck-linux-arm64 .
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/fwcheck-linux-armv7 .
	cd dist && shasum -a 256 fwcheck-* > checksums.txt

# nfpm builds the packages; run with go run, so it is no dependency of fwcheck
# renovate: datasource=go depName=github.com/goreleaser/nfpm/v2
NFPM_VERSION ?= v2.49.2
# the package version must be semver: a version tag as it is, anything else (a commit) as 0.0.0-dev.g<it>
PKG_VERSION ?= $(if $(shell echo '$(VERSION)' | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$$'),$(VERSION),0.0.0-dev.g$(VERSION))

go-build-packages: go-build-dist ## Builds the release binaries plus a .deb and an .rpm per architecture into ./dist
	for arch in amd64 arm64 armv7; do \
	  nfpm_arch=$$arch; [ $$arch = armv7 ] && nfpm_arch=arm7; \
	  mkdir -p dist/package && cp dist/fwcheck-linux-$$arch dist/package/fwcheck || exit 1; \
	  for format in deb rpm; do \
	    FWCHECK_ARCH=$$nfpm_arch FWCHECK_VERSION='$(PKG_VERSION)' \
	      go run github.com/goreleaser/nfpm/v2/cmd/nfpm@$(NFPM_VERSION) package \
	      --config packaging/nfpm.yaml --packager $$format --target dist/fwcheck-linux-$$arch.$$format || exit 1; \
	  done; \
	done
	rm -rf dist/package
	cd dist && shasum -a 256 fwcheck-* > checksums.txt

## —— Release 🚀————————————————————————————————————————————————————————————————————————————————————————————————
release: ## Suggests the next version (vX.Y.Z), asks, then tags main and pushes the tag; CI creates the release
	@sh scripts/release.sh release

pre-release: ## Suggests the next release candidate (vX.Y.Z-rc.N), asks, then tags and pushes it; CI creates a pre-release
	@sh scripts/release.sh pre-release

## —— Quality 👀——————————————————————————————————————————————————————————————————————————————————————————————————
check: tidy-check lint coverage ## Runs all checks that CI runs (run before every commit)

tidy-check: ## Fails if go.mod/go.sum are not tidy
	go mod tidy -diff

go-test: ## Runs tests (with race detector)
	go test -race -shuffle=on ./...

coverage: ## Runs tests and fails if total coverage is below $(MIN_COVERAGE)%
	go test -race -shuffle=on -coverprofile=coverage.out ./...
	@go tool cover -func=coverage.out | awk -v min=$(MIN_COVERAGE) '/^total:/ { sub("%", "", $$3); \
		if ($$3 + 0 < min) { printf "coverage %.1f%% is below %d%%\n", $$3, min; exit 1 } \
		printf "coverage %.1f%% (min %d%%)\n", $$3, min }'

integration: ## Tests fwcheck run against real network namespaces in a privileged container (needs Docker)
	@# only files git tracks or would track go to Docker: never .env, export/ or fwcheck.yaml
	git ls-files --cached --others --exclude-standard -z | tar --null -T - -cf - | \
		docker build -q -t fwcheck-integration -f internal/run/testdata/integration.Dockerfile - >/dev/null
	docker run --rm --privileged fwcheck-integration; status=$$?; docker rmi -f fwcheck-integration >/dev/null; exit $$status

lint: ## Runs golangci-lint (https://golangci-lint.run/welcome/install/)
	golangci-lint run

vuln: ## Checks for known vulnerabilities
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...

## —— Run application 🏃🏽————————————————————————————————————————————————————————————————————————————————————————
export: ## Runs fwcheck export locally with the FWCHECK_* variables from .env (if present) or your shell
	set -a; if [ -f .env ]; then . ./.env; fi; set +a; go run -ldflags "$(LDFLAGS)" . export

draft: ## Runs fwcheck draft on the newest snapshot (writes fwcheck.draft.yaml into the snapshot directory)
	set -a; if [ -f .env ]; then . ./.env; fi; set +a; go run -ldflags "$(LDFLAGS)" . draft

validate: ## Runs fwcheck validate on ./fwcheck.yaml
	go run -ldflags "$(LDFLAGS)" . validate

validate-draft: ## Drafts from the newest snapshot and validates that draft where it is (nothing is copied)
	@set -a; if [ -f .env ]; then . ./.env; fi; set +a; \
	draft=$$(go run -ldflags "$(LDFLAGS)" . draft) && \
	go run -ldflags "$(LDFLAGS)" . validate "$$draft"

fwcheck-help: ## Shows the help of fwcheck itself, or of one command with CMD=<command> (e.g. CMD=plan)
	@go run -ldflags "$(LDFLAGS)" . help $(CMD)

plan: ## Runs fwcheck plan on ./fwcheck.yaml (shows the tests it results in)
	go run -ldflags "$(LDFLAGS)" . plan

plan-draft: ## Drafts from the newest snapshot and shows the tests that draft results in
	@set -a; if [ -f .env ]; then . ./.env; fi; set +a; \
	draft=$$(go run -ldflags "$(LDFLAGS)" . draft) && \
	go run -ldflags "$(LDFLAGS)" . plan "$$draft"

netns: ## Writes install-netns.sh for ./fwcheck.yaml and the newest snapshot (on the checker; review it, then run it as root)
	go run -ldflags "$(LDFLAGS)" . netns

netns-draft: ## Drafts from the newest snapshot and writes install-netns.sh for the networks of that draft
	@set -a; if [ -f .env ]; then . ./.env; fi; set +a; \
	draft=$$(go run -ldflags "$(LDFLAGS)" . draft) && \
	go run -ldflags "$(LDFLAGS)" . netns "$$draft"

run: ## Runs every test of ./fwcheck.yaml once as root via sudo (Linux, namespaces set up)
	set -a; if [ -f .env ]; then . ./.env; fi; set +a; go run $(RUN_EXEC) -ldflags "$(LDFLAGS)" . run

run-draft: ## Drafts from the newest snapshot and runs every test of that draft once as root via sudo
	@set -a; if [ -f .env ]; then . ./.env; fi; set +a; \
	draft=$$(go run -ldflags "$(LDFLAGS)" . draft) && \
	go run $(RUN_EXEC) -ldflags "$(LDFLAGS)" . run "$$draft"

## —— Guide (site/) 📖———————————————————————————————————————————————————————————————————————————————————————————
site-install: ## Installs the guide's dependencies (npm ci) and the Chromium of its browser test
	cd site && npm ci && npx playwright install chromium

site-dev: ## Serves the guide on http://localhost:4321 while you edit it
	cd site && npm run dev

site-build: ## Builds the guide into site/dist
	cd site && npm run build

site-gates: ## Runs every gate of the guide, as its CI job does (format, lint, types, tests, build, verify, browser)
	cd site && npm run gates
