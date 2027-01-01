BUILD_DIR = builds
BINARY_NAME = hermes
MODULE = github.com/soerenschneider/$(BINARY_NAME)
CHECKSUM_FILE = checksum.sha256
SIGNATURE_KEYFILE = ~/.signify/github.sec

# Pin the compiler to the toolchain declared in go.mod, strip local paths and VCS
# metadata, and clear the build ID. -s -w strip the symbol table and DWARF data,
# which stack traces do not need.
export GOTOOLCHAIN = $(shell awk '/^toolchain/ {print $$2}' go.mod)
# go-sqlite3 is a cgo package: without cgo it compiles to a stub that fails at runtime.
export CGO_ENABLED = 1
export GOFLAGS =
BUILD_FLAGS = -trimpath -buildvcs=false
LDFLAGS = -s -w -buildid= -X '$(MODULE)/internal.BuildVersion=$(VERSION)' -X '$(MODULE)/internal.CommitHash=$(COMMIT_HASH)'
GO_BUILD = go build $(BUILD_FLAGS) -ldflags="$(LDFLAGS)"

# Release binaries are linked statically, so they don't depend on the glibc version of
# the build host. netgo and osusergo avoid the cgo resolvers of the standard library,
# sqlite_omit_load_extension avoids dlopen, neither works in static binaries.
STATIC_TAGS = netgo,osusergo,sqlite_omit_load_extension
GO_BUILD_STATIC = go build $(BUILD_FLAGS) -tags $(STATIC_TAGS) -ldflags="$(LDFLAGS) -linkmode external -extldflags -static"

# cgo needs a C compiler per target, so release binaries are built natively for the host's
# architecture; the release workflow runs on an amd64 and an arm64 runner.
ARCH := $(shell go env GOARCH)
RELEASE_ARCH_amd64 = amd64
RELEASE_ARCH_arm64 = aarch64

# build is for development and links dynamically against the host's libc.
build: version-info
	$(GO_BUILD) -o $(BINARY_NAME) ./cmd

# compile builds a static binary without reading version info from git; the Dockerfile uses it.
# VERSION, COMMIT_HASH and OUTPUT must be passed.
compile:
	GOAMD64=v1 GOARM64=v8.0 $(GO_BUILD_STATIC) -o $(OUTPUT) ./cmd

# Static release binary for the host's architecture.
release-binary: check-tree version-info
	GOOS=linux GOAMD64=v1 GOARM64=v8.0 $(GO_BUILD_STATIC) -o $(BUILD_DIR)/$(BINARY_NAME)-linux-$(RELEASE_ARCH_$(ARCH)) ./cmd

docker-build: version-info
	docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT_HASH=$(COMMIT_HASH) -t $(BINARY_NAME) .

tests:
	go test ./... -race -covermode=atomic -coverprofile=coverage.out
	go tool cover -html=coverage.out -o=coverage.html
	go tool cover -func=coverage.out -o=coverage.out

check: fmt-check vet tests

vet:
	go vet ./...

fmt:
	gofmt -l -w .

fmt-check:
	@out=$$(gofmt -l .); \
	if [ -n "$$out" ]; then echo "Not gofmt'ed:"; echo "$$out"; false; fi

lint:
	golangci-lint run

# regenerates the REST server and client (oapi-codegen) and the queries (sqlc)
generate:
	go generate ./...

generate-check: generate
	git diff --exit-code -- internal/events/http pkg/api internal/queue/sqlite/generated

tidy:
	go mod tidy

clean:
	rm -rf ./$(BUILD_DIR) $(BINARY_NAME) coverage.out coverage.html

# The checksums list bare file names, so "sha256sum -c" works in the download directory.
checksums:
	cd $(BUILD_DIR) && LC_ALL=C sha256sum $(BINARY_NAME)-* > $(CHECKSUM_FILE)

# Starts each release binary in $(BUILD_DIR) and checks that it serves requests with its queue.
smoke-test:
	@for bin in $(BUILD_DIR)/$(BINARY_NAME)-linux-*; do ./contrib/smoke-test.sh "$$bin" || exit 1; done

# Signs keyless and writes $(CHECKSUM_FILE).sigstore.json. The signature is only
# trusted when made by the release workflow, so this only runs in CI.
sign:
	@if [ "$$CI" != "true" ]; then \
		echo "keyless signatures are only trusted from the release workflow"; false; \
	fi
	cosign sign-blob --yes --bundle $(BUILD_DIR)/$(CHECKSUM_FILE).sigstore.json $(BUILD_DIR)/$(CHECKSUM_FILE)

# Optional. Adds a signify signature to a published release: downloads its checksums,
# verifies the cosign signature made by the release workflow and signs the checksums.
# VERSION defaults to the latest tag, pass VERSION=vX.Y.Z for another release.
signed-release: version-info
	mkdir -p $(BUILD_DIR)
	gh release download "$(VERSION)" --pattern $(CHECKSUM_FILE) --pattern $(CHECKSUM_FILE).sigstore.json --dir $(BUILD_DIR) --clobber
	cosign verify-blob $(BUILD_DIR)/$(CHECKSUM_FILE) \
		--bundle $(BUILD_DIR)/$(CHECKSUM_FILE).sigstore.json \
		--certificate-identity "https://$(MODULE)/.github/workflows/release-please.yml@refs/heads/main" \
		--certificate-oidc-issuer "https://token.actions.githubusercontent.com"
	pass keys/signify/github | signify -S -s $(SIGNATURE_KEYFILE) -m $(BUILD_DIR)/$(CHECKSUM_FILE)
	gh release upload "$(VERSION)" $(BUILD_DIR)/$(CHECKSUM_FILE).sig --clobber

check-tree:
	@test -z "$$(git status --porcelain)" || { echo 'Dirty work tree'; false; }

version-info:
	$(eval VERSION ?= $(shell git describe --tags --abbrev=0 2>/dev/null || echo "dev"))
	$(eval COMMIT_HASH ?= $(shell git rev-parse HEAD 2>/dev/null || echo "unknown"))

# installs all hook types listed in default_install_hook_types
pre-commit-init:
	pre-commit install

# --freeze pins the hook repositories to commit hashes, which zizmor requires
pre-commit-update:
	pre-commit autoupdate --freeze

.PHONY: build compile release-binary docker-build tests check vet fmt fmt-check lint generate generate-check tidy clean checksums smoke-test sign signed-release check-tree version-info pre-commit-init pre-commit-update
