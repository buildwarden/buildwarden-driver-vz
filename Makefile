# The vz driver's build, its signing, its checks and the driver contract's
# suite. Every program that is not the driver (warden, the Go relay, warden-io
# and driver-conformance) is built from buildwarden at the kit pin, the
# version go.mod requires, and never from a checkout. test and lint honour
# GOOS.

KIT := github.com/buildwarden/buildwarden
GOLANGCI_LINT ?= golangci-lint
UNAME_S := $(shell uname -s)
UNAME_M := $(shell uname -m)

.PHONY: build sign test lint driver-conformance tidy clean

# On an Apple Silicon Mac: dist/warden-driver-vz with cgo, signed with the
# virtualization entitlement; and from the pin, without cgo, dist/warden for
# the host and the relay and warden-io the driver finds beside itself.
# dist/warden finds the driver beside itself. It sets no version: the driver
# says dev. On any other host it builds nothing and says so.
ifeq ($(UNAME_S)/$(UNAME_M),Darwin/arm64)
build:
	@mkdir -p dist
	CGO_ENABLED=1 go build -o dist/warden-driver-vz ./cmd/warden-driver-vz
	@$(MAKE) sign
	CGO_ENABLED=0 go build -o dist/warden $(KIT)/cmd/warden
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -o dist/warden-relay-darwin-arm64 \
		$(KIT)/cmd/relay
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -o dist/warden-io-darwin-arm64 \
		$(KIT)/cmd/warden-io
else
build:
	@echo "warden-driver-vz builds only on an Apple Silicon Mac (cgo, Virtualization.framework); make test and make lint run on any host" >&2
	@exit 2
endif

# The vz driver is the one binary that needs cgo and the virtualization
# entitlement, so it is built on an Apple Silicon Mac only and signed there;
# warden itself is built without cgo and is not signed.
# Use CODESIGN_IDENTITY=- for ad-hoc signing (contributors without a Developer ID).
CODESIGN_IDENTITY ?= -

sign:
ifeq ($(UNAME_S),Darwin)
	@if codesign --force --sign "$(CODESIGN_IDENTITY)" --entitlements entitlements.plist dist/warden-driver-vz 2>/dev/null; then \
		echo "Signed warden-driver-vz with virtualization entitlement (identity: $(CODESIGN_IDENTITY))"; \
	else \
		echo "WARNING: codesign failed; VZ driver will not work without entitlement"; \
	fi
endif

# The tests include the driver contract's static tier, at the pin, against
# the driver built for the host (cmd/warden-driver-vz/static_test.go).
test:
	go test ./...

lint:
	@test -z "$$(gofmt -l cmd internal tools)" || \
		{ echo "gofmt: not formatted:"; gofmt -l cmd internal tools; exit 1; }
	go vet ./...
	$(GOLANGCI_LINT) run

# The driver contract's conformance suite at the pin, both tiers, against the
# driver binary DRIVER, its exit code passed on. The lifecycle tier runs real
# builds, so it needs a host the driver runs on (macos-vz, after make build,
# with an image prepared); DRIVER_CONFORMANCE_FLAGS are driver-conformance's
# flags for that host (--tier, --base-image, --skip, --case-deadline, ...).
# With none it is the qualification tier: every case for every guest OS the
# driver lists. --tier static runs the static tier alone.
DRIVER ?= dist/warden-driver-vz
driver-conformance:
	go tool driver-conformance --driver $(DRIVER) $(DRIVER_CONFORMANCE_FLAGS)

tidy:
	go mod tidy

clean:
	rm -rf dist
