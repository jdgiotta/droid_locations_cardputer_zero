# Droid Beacon for Cardputer Zero. Pure Go (stdlib + golang.org/x/sys, x/term), no cgo.
# The device build uses -tags noemu to leave the desktop emulator out.
#
#   make install        build the .deb, copy it to the device, install it,
#                       and restart the launcher
#   make deb            just build the .deb
#   make test           vet + unit tests
#   make emu            run the UI in a browser on this machine (simulated radio)
#
# Put your device settings in local.mk (not tracked) so you never retype them.
# (Not USER/HOST: your shell already sets USER, which would override a default.)
#   DEV_HOST = 192.168.1.50
#   DEV_USER = pi
#   EXEC_ARGS = -rotate 90        # optional flags baked into the launcher entry
#   EXEC_ARGS = -enable-scanner   # e.g. to try the experimental scanner
-include local.mk

DEV_HOST  ?= cardputer.local
DEV_USER  ?= pi
EXEC_ARGS ?=
BIN       := droid-beacon
VERSION   := $(shell sed -n 's/^var version = "\(.*\)"/\1/p' cmd/droid-beacon/main.go)
REVISION  ?= 1
MAINTAINER ?= droid-beacon <noreply@localhost>
# Store guideline: packagename_version-revision_arm64.deb
DEB       := $(BIN)_$(VERSION)-$(REVISION)_arm64.deb

.PHONY: all arm64 deb install test emu shots store-assets store-check clean
all: deb

arm64:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -tags noemu -ldflags "-s -w" -o $(BIN) ./cmd/droid-beacon

deb: arm64
	go run ./tools/mkdeb -bin $(BIN) -icon assets/icon/icon-100.png -version $(VERSION)-$(REVISION) -out $(DEB) -exec-args "$(EXEC_ARGS)" -maintainer "$(MAINTAINER)"

install: deb
	scp $(DEB) $(DEV_USER)@$(DEV_HOST):/tmp/$(DEB)
	ssh -t $(DEV_USER)@$(DEV_HOST) 'sudo dpkg -i /tmp/$(DEB) && { XDG_RUNTIME_DIR=/run/user/$$(id -u) systemctl --user restart APPLaunch.service || echo "Installed, but could not restart the launcher: restart it or reboot."; }'

test:
	go vet ./... && go test ./...

# Desktop emulator: open the printed URL (default http://127.0.0.1:8320/).
# Pass extra flags with EMU_ARGS, e.g. EMU_ARGS=-no-splash.
EMU_ARGS ?=
emu:
	go run ./cmd/droid-beacon -display web -radio sim -enable-scanner $(EMU_ARGS)

# Regenerate docs/screenshots from the test renderer.
shots:
	SHOTS=$(CURDIR)/docs/screenshots go test -count=1 -run TestScreenshots ./internal/app

# Regenerate the store screenshots (exactly 320x170) from the real renderer.
store-assets:
	STORE_SHOTS=$(CURDIR)/assets/images go test -count=1 -run TestStoreScreenshots ./internal/app

# Build the .deb and validate it, app-builder.json, the icon and the
# screenshots against the CardputerZero Store guidelines (see docs/STORE.md).
store-check: deb
	go run ./tools/storecheck -manifest app-builder.json -deb $(DEB)

clean:
	rm -f $(BIN) $(BIN)_*.deb
