# Architecture and porting notes

## Why Go, and the only dependencies

The Cardputer Zero runs Linux, so unlike the ESP32-based Cardputer ADV there is
no Arduino framework: BLE, display and keyboard are ordinary Linux interfaces.
Go reaches all three with the standard library plus `golang.org/x/sys/unix`
(Bluetooth sockets, ioctls, mmap, termios) and `golang.org/x/term` (saving and
restoring the terminal). Both are pure Go from the Go project, so the result is
still one static, cgo-free binary that cross-compiles with
`GOOS=linux GOARCH=arm64`. The official CardputerZero SDK (M5Stack_Linux_Libs,
LVGL) is C/C++ and would need cgo, so it is not used. A few kernel constants
that x/sys/unix does not define (HCIDEVUP/DOWN, HCI_FILTER, EVIOCGRAB,
FBIOGET_*SCREENINFO) are declared next to the code that uses them.

| Concern | ESP32 / Flipper build | This build |
|---|---|---|
| BLE advertise | NimBLE / `furi_hal_bt_extra_beacon` | raw HCI commands over an `AF_BLUETOOTH` socket |
| BLE scan | NimBLE scan callback | HCI LE Set Scan Enable + LE Advertising Report events |
| Display | M5GFX sprite | RGB565 `Canvas` written to the mmap'd fbdev |
| Keyboard | M5Cardputer keyboard API | evdev `input_event` stream |
| Storage (CSV) | microSD (SPI) | ordinary files in `~/.config/DroidBeacon/logs` |

## Why raw HCI instead of BlueZ D-Bus

The usual route is BlueZ's D-Bus `LEAdvertisingManager1`, but there is no
D-Bus client in the Go standard library, and BlueZ's API constrains advertising
payloads (it builds the Flags and may rewrite data). Speaking HCI directly lets
the app send the exact 13-byte payload from the table, as the other ports do.
The cost is that it needs capabilities, and in the default exclusive mode it
takes the controller away from `bluetoothd`, so nothing else on the device can
use Bluetooth while the app runs (see SETUP.md section 5). A D-Bus backend could be added behind the same `Radio`
interface if raw HCI proves troublesome on the device.

## Radio sequence (internal/hci, internal/radio)

Advertise: disable, `LE Set Random Address` (static random; if refused the
broadcast fails rather than use the public address), `LE Set Advertising Parameters` (ADV_NONCONN_IND,
100-150 ms, channels 37-39), `LE Set Advertising Data` (the table payload
verbatim), `LE Set Advertise Enable`.

Scan: for active scans a fresh `LE Set Random Address` first (SCAN_REQs carry
it; passive scans send nothing), `LE Set Scan Parameters` (30 ms / 30 ms),
`LE Set Scan Enable` with duplicate filtering off; reports arrive as LE Meta events and are parsed by
`parseAdvReports` (covered by tests, including truncated input).

Channel: by default `hci.Open` powers the controller down and binds the HCI
user channel, so the app is the only sender and every Command Complete it reads
is its own (it then resets the controller and sets the event masks itself). If
that fails it falls back to the shared raw channel, which installs an
`HCI_FILTER` so only Command Complete/Status and LE Meta events are delivered
(without a filter the kernel delivers nothing). On the raw channel `Cmd` matches
completions by opcode only, so another sender's command with the same opcode
can be taken for ours.

## Threading

The UI is single-threaded. The other goroutines only push into channels: the
HCI reader (reports into a buffered channel, dropping when full), the key reader
(keys into a channel), and the hold-Esc timers in `input` (`time.AfterFunc`,
sending the exit warning, cancel and quit keys into the same key channel).
`App.Tick` drains the reports on the UI goroutine, so there are no locks around
UI state.

## Display

The logical canvas is always 320x170 landscape. `display.FB` rotates it onto the
framebuffer (auto 90 degrees when the fb is 170x320), packs pixels according to
the fb's reported format (RGB565 or 32-bit), and writes only rows that changed
since the last frame because each write becomes an SPI flush on this panel.
When the fb is already landscape RGB565 rows are copied directly; otherwise each
pixel is mapped (the Cardputer Zero's portrait panel takes this path). The frame
buffer is reused between frames.

The frame rate adapts (`App.FrameInterval`): about 30 fps while something moves
fast (the lightspeed jump, broadcast waves, the hold-to-exit bar) and 10 fps
otherwise, which cut idle CPU on the menu from about 22% to 3%. A key press
redraws at once, so input does not wait for the slow rate.

## Desktop emulator (internal/emu)

`-display web` serves a page that shows the canvas and sends keys back.
`emu.Server` implements both `display.Display` and `input.EventSource`:
`Present` PNG-encodes changed frames and pushes them over server-sent events,
and the page POSTs each `KeyboardEvent.code` with 0/1/2 (release, press,
repeat). The server maps these to Linux key codes, so `input.PumpEvents` handles
them exactly like evdev input. The page sends events one at a time, in order,
because a release that arrived before its press would break hold-to-exit.
Only net/http from the standard library is used, so the build is still cgo-free.
The Makefile's device build passes `-tags noemu`, which keeps net/http out of
the binary (it is otherwise about 2.4 times larger).

## Extending

- New beacons: add rows to `Beacons` in `internal/beacon/beacon.go`; tests check length and header.
- New radio backend: implement `radio.Radio` (see `radio.Sim` for the smallest example).
- Screenshots: `make shots` regenerates `docs/screenshots` and `make store-assets`
  the store screenshots in `assets/images`, both from the real renderer.

## Known gaps

- Tested on one device only (see README); other kernels, images and board revisions are unverified.
- The scanner is disabled by default (`-enable-scanner`) until it has been tested on real beacons.
- No extended-advertising scan, no GATT, no passive-to-active scan-response merging.
- The sheet's unobserved row `0A 04 04 02 A6 01` is intentionally absent.
- The default key map worked on the tested device; if yours differs, use `-probe-keys` and `-keymap`.
