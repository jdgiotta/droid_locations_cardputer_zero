# Droid Beacon for Cardputer Zero. Pure Go (stdlib + golang.org/x/sys, x/term), no cgo.
#
#   make install        build the .deb, copy it to the device, install it,
#                       and restart the launcher
#   make deb            just build the .deb
#   make test           vet + unit tests
#
# Put your device settings in local.mk (not tracked) so you never retype them.
# (Not USER/HOST: your shell already sets USER, which would override a default.)
#   DEV_HOST = 192.168.1.50
#   DEV_USER = pi
#   EXEC_ARGS = -rotate 90        # optional flags baked into the launcher entry
#   EXEC_ARGS = -enable-scanner   # e.g. to try the experimental scanner
#   RESTART = 0                   # do not restart the stock launcher (e.g. on Gh0st OS)
-include local.mk

DEV_HOST  ?= cardputer.local
DEV_USER  ?= pi
EXEC_ARGS ?=
RESTART   ?= 1
BIN       := droid-beacon
VERSION   := $(shell sed -n 's/^var version = "\(.*\)"/\1/p' cmd/droid-beacon/main.go)
REVISION  ?= 1
MAINTAINER ?= droid-beacon <noreply@localhost>
# Store guideline: packagename_version-revision_arm64.deb
DEB       := $(BIN)_$(VERSION)-$(REVISION)_arm64.deb

.PHONY: all arm64 deb install test shots store-assets store-check clean
all: deb

arm64:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o $(BIN) ./cmd/droid-beacon
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o $(BIN)-helper ./cmd/droid-beacon-helper

deb: arm64
	go run ./tools/mkdeb -bin $(BIN) -helper $(BIN)-helper -icon assets/icon/icon-100.png -version $(VERSION)-$(REVISION) -out $(DEB) -exec-args "$(EXEC_ARGS)" -maintainer "$(MAINTAINER)"

install: deb
	scp $(DEB) $(DEV_USER)@$(DEV_HOST):/tmp/$(DEB)
ifeq ($(strip $(RESTART)),0)
	ssh -t $(DEV_USER)@$(DEV_HOST) 'sudo dpkg -i /tmp/$(DEB)'
else
	ssh -t $(DEV_USER)@$(DEV_HOST) 'sudo dpkg -i /tmp/$(DEB) && { XDG_RUNTIME_DIR=/run/user/$$(id -u) systemctl --user restart APPLaunch.service || echo "Installed, but could not restart the launcher: restart it or reboot."; }'
endif

test:
	go vet ./... && go test ./...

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
	rm -f $(BIN) $(BIN)-helper $(BIN)_*.deb
