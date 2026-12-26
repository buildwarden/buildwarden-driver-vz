# The vz driver's build, its signing, its checks and the driver contract's
# suite. Every program that is not the driver (warden, warden-io and
# driver-conformance) is built from buildwarden at the kit pin, the version
# go.mod requires, and never from a checkout. The relay is not built: a build
# runs a buildwarden-relay release. test and lint honour GOOS.

KIT := github.com/buildwarden/buildwarden
UNAME_S := $(shell uname -s)
UNAME_M := $(shell uname -m)

.PHONY: build sign test lint driver-conformance build-link relay-vm-size relay-vm-reset tidy clean

# On an Apple Silicon Mac: dist/warden-driver-vz with cgo, signed with the
# virtualization entitlement; and from the pin, without cgo, dist/warden for
# the host and the warden-io image prepare finds beside the driver.
# dist/warden finds the driver beside itself. It sets no version: the driver
# says dev. On any other host it builds nothing and says so.
ifeq ($(UNAME_S)/$(UNAME_M),Darwin/arm64)
build:
	@mkdir -p dist
	CGO_ENABLED=1 go build -o dist/warden-driver-vz ./cmd/warden-driver-vz
	@$(MAKE) sign
	CGO_ENABLED=0 go build -o dist/warden $(KIT)/cmd/warden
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
	golangci-lint run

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

# The build link's native proof (DRV-83; docs/guide.md, "The build link"):
# dist/build-link and the probe it runs in each build's macOS guest, then the
# cases, with dist/warden and the driver make build put there, as the user
# builds run as (no sudo). BUILD_LINK_OUT is the evidence directory (default
# a new build-link-<UTC time>-<random> in $TMPDIR, which it names). It exits
# 0 when every case ran and none failed, 1 when one failed, 2 when none
# failed but one did not run.
ifeq ($(UNAME_S)/$(UNAME_M),Darwin/arm64)
build-link:
	@mkdir -p dist
	CGO_ENABLED=0 go build -o dist/build-link ./tools/build-link
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -o dist/build-link-probe \
		./tools/build-link/probe
	dist/build-link $(if $(BUILD_LINK_OUT),-out $(BUILD_LINK_OUT))
else
build-link:
	@echo "build-link runs only on an Apple Silicon Mac (vz builds); make test and make lint run on any host" >&2
	@exit 2
endif

# For macos-vz's case 12 (AGENTS.md): in dist/relay-vm-size/release, a copy of
# the relay release in the directory RELAY whose arm64 VM only prints its
# kernel's log, which states the VM's memory and CPUs, and powers off. For its
# case 8, relay-vm-reset makes one in dist/relay-vm-reset/release whose VM
# only resets itself.
relay-vm-reset: RESET := -ldflags "-X main.reset=yes"
relay-vm-size relay-vm-reset:
	@test -f "$(RELAY)/linux-vm_arm64_initramfs" || \
		{ echo "make $@ needs RELAY=<a directory with a relay release>" >&2; exit 2; }
	rm -rf dist/$@
	mkdir -p dist/$@/root dist/$@/release
	cp "$(RELAY)"/* dist/$@/release/
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build $(RESET) -o dist/$@/root/init \
		./tools/relay-vm-size
	cd dist/$@/root && echo init | cpio -o -H newc \
		> ../release/linux-vm_arm64_initramfs

tidy:
	go mod tidy

clean:
	rm -rf dist
