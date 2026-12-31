# The vz driver's build, its signing, its checks and the driver contract's
# suite. Every program that is not the driver (warden, warden-io and
# driver-conformance) is built from buildwarden at the kit pin, the version
# go.mod requires, and never from a checkout. The relay is not built: a build
# runs a buildwarden-relay release. test and lint honour GOOS.

KIT := github.com/buildwarden/buildwarden
UNAME_S := $(shell uname -s)
UNAME_M := $(shell uname -m)

.PHONY: build assets sign test-assets test lint driver-conformance build-link relay-vm-size relay-vm-reset tidy clean

# The driver's one guest file, where it embeds it from; it is not tracked.
GUESTFILES := internal/vz/guestfiles

# On an Apple Silicon Mac: dist/warden-driver-vz with cgo, one file with its
# guest files inside, signed with the virtualization entitlement; and from the
# pin, without cgo, dist/warden for the host, which finds the driver beside
# itself. VERSION is the driver's version, which a release gives
# (docs/releasing.md); unset, the driver says dev. -trimpath leaves the
# builder's paths out of the driver. On any other host it builds nothing and
# says so.
# MACOS is the oldest macOS the driver is for, which the file states. Without
# it clang states the builder's own, a later one, and takes any newer call of
# Apple's without a warning. It goes in cgo's flags, which Go's build cache
# knows, as it does not know MACOSX_DEPLOYMENT_TARGET; -O2 -g is Go's default.
MACOS := 13.0
VERSION ?=
VERSION_FLAGS := $(if $(VERSION),-ldflags "-X \
	github.com/buildwarden/buildwarden-driver-vz/internal/vz.Version=$(VERSION)")
ifeq ($(UNAME_S)/$(UNAME_M),Darwin/arm64)
build: assets
	@mkdir -p dist
	CGO_ENABLED=1 \
		CGO_CFLAGS="$${CGO_CFLAGS:--O2 -g} -mmacosx-version-min=$(MACOS)" \
		CGO_LDFLAGS="$${CGO_LDFLAGS:--O2 -g} -mmacosx-version-min=$(MACOS)" \
		go build -tags guestfiles -trimpath $(VERSION_FLAGS) \
		-o dist/warden-driver-vz ./cmd/warden-driver-vz
	@$(MAKE) sign
	CGO_ENABLED=0 go build -o dist/warden $(KIT)/cmd/warden
else
build:
	@echo "warden-driver-vz builds only on an Apple Silicon Mac (cgo, Virtualization.framework); make test and make lint run on any host" >&2
	@exit 2
endif

# warden-io for the macOS guest, from the pin, which image prepare installs.
# Any host can make it. The old file goes first, so that none outlives a make
# that failed and the driver's build then stops on it.
assets:
	rm -f $(GUESTFILES)/warden-io-darwin
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" \
		-o $(GUESTFILES)/warden-io-darwin $(KIT)/cmd/warden-io

# What the driver embeds, checked in a test build that embeds it, after make
# assets or make build; an Apple Silicon Mac also runs it. make test needs no
# guest file.
test-assets:
	go test -tags guestfiles ./$(GUESTFILES)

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

# For macos-vz's case "The relay VM's size" (AGENTS.md): in
# dist/relay-vm-size/release, a copy of the relay release in the directory RELAY
# whose arm64 VM only prints its kernel's log, which states the VM's memory and
# CPUs, and powers off. For its case "The relay's release", relay-vm-reset makes
# one in dist/relay-vm-reset/release whose VM only resets itself. The cases are
# named by title, as their numbers change when one is added or removed.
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
	rm -f $(GUESTFILES)/warden-io-darwin
