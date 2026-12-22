# Droid Beacon: M5Stack Cardputer Zero (Go)

Port of the Flipper Zero / Cardputer ADV "Droid Beacon" app to the
**Cardputer Zero**, a Raspberry Pi CM0 Linux handheld. Written in Go with
the standard library plus `golang.org/x/sys` and `golang.org/x/term` (pure Go,
from the Go project): no cgo, one static binary.

It broadcasts the Galaxy's Edge location beacons (manufacturer ID `0x0183` plus
a 6-byte payload) as non-connectable BLE advertisements. It also has an
experimental BLE scanner for discovering new beacons, which is **off by
default** until it has been tested on real beacons (see below).

![menu](docs/screenshots/2-menu.png)
![broadcast](docs/screenshots/4-broadcast-on.png)

## Status

Tested on a real Cardputer Zero, installed from the `.deb` and run from the
stock launcher, with no problems observed:

- Broadcasting the location beacons triggers a real Droid Depot droid.
- Display (orientation, redraw), keyboard (default key map), the title screen
  and starfield jump, and the beacon, scan and detail screens all work.
- The package installs, appears in the launcher and runs as the desktop user.

Also covered off-device: `go vet`, `go test -race` (beacon table, HCI report
parsing, key mapping, the full UI flow against a fake radio, CSV output), and
cross-compilation for `linux/arm64` and `linux/arm`.

Not yet validated: the scanner. It is disabled by default and does nothing
(no scan commands, no log files) unless you start the app with
`-enable-scanner`. Controllers that are in extended-advertising mode may also
fail to see devices that only send extended advertisements (see
`docs/SETUP.md`, section 5). If something differs on your
board, `docs/SETUP.md` lists what to check and which flags fix each likely
problem.

## Quick start

On your build machine you only need Go 1.26+ and `ssh`/`scp` (no dpkg).
Put your device settings in `local.mk` once:

```
DEV_HOST = 192.168.1.50
DEV_USER = pi
EXEC_ARGS = -rotate 90      # optional flags baked into the launcher entry
```

Then:

```
make test        # optional
make install     # build the .deb, scp it, sudo dpkg -i, restart the launcher
```

Open **Droid Beacon** from the launcher on the device. `make deb` builds just
the package (`droid-beacon_<version>-<revision>_arm64.deb`). The version lives in
two places that must match: `var version` in `cmd/droid-beacon/main.go` (used for
the package, the splash screen and `-version`) and `"version"` in
`app-builder.json` (the store manifest); `make store-check` fails if they differ. The package installs the binary to `/usr/bin`, a launcher entry and
icon under `/usr/share/APPLaunch/`, and its post-install step grants the Bluetooth
capabilities (it needs `setcap` from `libcap2-bin` on the device).

Run it from the launcher rather than from SSH: the launcher keeps drawing to the
screen and reading keys, which is what makes a hand-started copy lose focus.

Try the UI without hardware in the desktop emulator:

```
make emu         # then open http://127.0.0.1:8320/
```

It shows the 320x170 screen in a browser page at an adjustable scale, with a
simulated radio and the scanner turned on. Your keyboard (or the on-page
buttons) drives it through the same key map as the device, so holding Esc to exit works too.
Use **Screenshot** on the page to save the current frame. Without a browser:

```
go run ./cmd/droid-beacon -display png -radio sim -input stdin     # keys in the terminal, frames in /tmp/droid-beacon/latest.png
```

## Controls

| Key | Action |
|---|---|
| Arrows (or `;` `.` `,` `/`) | Up / down / left / right |
| Any key | Title screen: start the jump (any key during it skips to the menu) |
| `1`-`9` | Jump to that beacon |
| Enter | Open beacon, start/stop broadcast, open capture detail |
| Backspace / Esc / `` ` `` | Back (stops broadcasting or scanning) |
| Hold Esc | After 1 s a "Hold ESC to Exit" bar appears; keep holding 2 s more to exit (any screen; also Backspace / `` ` ``). Let go early to cancel. `q` exits at once. |
| `s` | Open the scanner (from the beacon list; only with `-enable-scanner`) |
| `f` | Scanner filter: all / hide noise / Disney only |
| `a` | Scanner mode: passive / active |
| `c` | Clear captures |
| `b` | In capture detail: test-broadcast that payload (Disney `0x0183` only) |

If a key does not behave, run `./droid-beacon -probe-keys` and remap with
`-keymap up=103,down=108,back=14` (Linux KEY_* codes).

## Features

- Same 9-beacon table as the Flipper and Cardputer ADV builds.
- Per-beacon **Broadcasts** counter: counts how many times you started that
  beacon this session (the controller does not report individual advertising
  events, so this counts starts, matching the other ports).
- Title screen that waits for a key, then a white starfield "lightspeed" jump
  into the menu (any key skips the jump). The title screen shows the version
  (bottom right) and the Bluetooth mode in use (bottom left, e.g. `hci0 (exclusive)`).
- Menu and title bar styled after the Cardputer ADV build: starfield behind the
  list, pulsing beacon icon, numbered badges (a green dot marks beacons used this
  session) and key-hint chips.
- Satellite-dish animation on the broadcast screen, ported from the Cardputer
  ADV build: green waves radiate from the dish while broadcasting.
- **Scanner** (experimental, enable with `-enable-scanner`): de-duplicates by full payload (addresses rotate), tags each as
  `NEW!` (Disney `0x0183` payload not in the table), `KNOWN`, `DROID`
  (personality chip `03 04 44 81 ..`) or other, with RSSI, count and a detail view.
- **CSV log** of every received advertisement to
  `~/.config/DroidBeacon/logs/ble_scan_NNN.csv` (`ms,addr,addr_type,rssi,company,tag,payload_hex`).
  The log contains nearby devices' MAC addresses; treat it accordingly.
- Test-broadcast of a captured payload is limited to company `0x0183` and 2-24
  bytes of manufacturer data, so arbitrary captures cannot be replayed.

## Icon

The launcher icon is an original design (a copper dome bot with a visor and a
signal-broadcasting antenna). The 100 px version is embedded in the package;
`assets/icon/` has the 256, 100 and 80 px PNGs and `draw.py`, the script that
draws them. `make deb` packages `assets/icon/icon-100.png`. To use your own
artwork, replace that file or run `go run ./tools/mkdeb -icon your.png ...`
(without `-icon`, mkdeb falls back to its embedded copy, `tools/mkdeb/icon.png`).

## Publishing

`make store-check` builds the package and validates it, `app-builder.json`, the
icon and the screenshots against the CardputerZero Store guidelines. See
`docs/STORE.md` for the checklist and what is left to fill in.

This is an unofficial fan project, not affiliated with or endorsed by Disney or
Lucasfilm.

## Layout

```
cmd/droid-beacon/     entry point: flags, wiring, main loop, signals
internal/
  beacon/             beacon table, AD-structure parsing, tagging
  hci/                raw HCI socket client (golang.org/x/sys/unix)
  radio/              Radio interface; HCI radio, "unavailable" radio, simulator
  gfx/                RGB565 canvas, 5x7 font, palette
  display/            framebuffer (mmap, rotation, dirty rows) and PNG backends
  input/              evdev keyboard, key map, terminal fallback
  app/                state machine, screens, scan log, CSV logging, tests
tools/mkdeb/          builds the .deb in pure Go (embeds the launcher icon)
tools/storecheck/     validates the package against the store guidelines
assets/               icon and store screenshots
app-builder.json      store metadata
```

Dependencies only point downward: `app` uses `beacon`, `gfx`, `input` and
`radio`; `radio` uses `hci` and `beacon`; `display` uses `gfx`; `hci`, `beacon`,
`gfx` and `input` use nothing internal.

See `docs/ARCHITECTURE.md` for design notes and `docs/SETUP.md` for device setup
and troubleshooting.

## License

MIT. See `LICENSE`. Unofficial fan project; not affiliated with or endorsed by
Disney or Lucasfilm.
