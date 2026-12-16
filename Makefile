VERSION ?= dev
export VERSION

.PHONY: build web test check e2e ui-e2e package smoke

build: web
	node scripts/build.mjs build

web:
	npm --prefix web ci --ignore-scripts --no-audit --no-fund
	npm --prefix web run build

test: web
	npm --prefix web test
	go test -mod=readonly ./...

check: build
	npm --prefix web test
	go vet -mod=readonly ./...
	go test -mod=readonly -race -count=1 ./...
	node scripts/smoke.mjs --local
	./scripts/install-smoke.sh

# Requires the tested OMP release on PATH. Set CATDORI_SSH_TEST=1
# for isolated loopback OpenSSH and CATDORI_OMP_TEST_SUPERKIT for Superkit.
e2e: build
	CATDORI_BINARY="$(CURDIR)/bin/catdori" CATDORI_OMP_TEST=1 go test -mod=readonly -p 1 -count=1 -timeout=25m -v ./internal/omp/... ./internal/worker/... ./tests/e2e/...

ui-e2e: build
	npm --prefix web run test:e2e
	npm --prefix web run test:hub

package:
	./scripts/package.sh

smoke:
	node scripts/smoke.mjs
