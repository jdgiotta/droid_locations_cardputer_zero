# Setup and troubleshooting (Cardputer Zero)

This app was written from public descriptions of the board (Raspberry Pi CM0,
ST7789V 320x170 LCD exposed through the kernel DRM/fbdev layer, TCA8418
keyboard on evdev, Wi-Fi/Bluetooth on the CM0) and then confirmed on one
Cardputer Zero running the stock launcher. Other images, kernels or board
revisions may differ, so if something does not work, go through the checks
below in order.

One real-device finding is worth knowing: on newer kernels (6.8 and later) the
HCI socket filter must be passed at its full size, which the app now does. An
older build failed at start-up with "set HCI filter: invalid argument".

## 1. Build and copy

```
make install        # uses DEV_HOST/DEV_USER from local.mk; see README
```
For a manual run without the launcher: `make arm64`, scp `droid-beacon`, then
`sudo setcap cap_net_raw,cap_net_admin+eip ./droid-beacon`. Prefer the launcher:
a hand-started copy competes with it for the screen and keys.
Or build on the device: `sudo apt install golang` (Go 1.26+ needed; if apt's is
older, install from go.dev) then `go build -o droid-beacon ./cmd/droid-beacon`

## 2. Check the three hardware interfaces

| Interface | Check | If it fails |
|---|---|---|
| Display | `ls -l /dev/fb*` ; `fbset -fb /dev/fb0 -i` (if installed) | Pass `-fb /dev/fbN`. The app prefers `/dev/fb_lcd`, `/dev/fb1`, then `/dev/fb0`. |
| Keyboard | `ls /dev/input/by-path/` ; `cat /sys/class/input/event*/device/name` | Pass `-kbd /dev/input/eventN`. |
| Bluetooth | `hciconfig -a` or `bluetoothctl list` shows `hci0` | Pass `-hci N`; check `rfkill list` and that Bluetooth is not blocked. |

Run `./droid-beacon -probe-keys` and press keys to see Linux key codes. Remap
with `-keymap name=code,...` (names: up down left right enter back quit scan
filter active clear test). The Cardputer Zero's arrow keys may live on a
function layer; if the arrows do not register, map whatever codes you get.

## 3. Permissions

The app needs: read the framebuffer (group `video`), read the keyboard (group
`input`), and open a raw HCI socket (`CAP_NET_RAW` + `CAP_NET_ADMIN`).

```
sudo usermod -aG video,input $USER        # log out and in again
sudo setcap cap_net_raw,cap_net_admin+eip ./droid-beacon
```
Re-run `setcap` after every rebuild or copy. The `.deb` does this for you. Do not
run the app as root: the store does not accept apps that need it.

## 4. Display orientation

The panel is natively 170x320 (portrait). The app detects that and rotates the
320x170 UI by 90 degrees. If the picture is upside down or sideways, force it:
`-rotate 0|90|180|270`. If the screen shows stale rows or tearing, the first
frame writes every row and later frames write only changed rows; report it if
you see otherwise.

If a launcher or shell holds the framebuffer or grabs the keyboard
(`EVIOCGRAB`), stop it or run this app from the launcher that gives apps the
screen. Do not use `-grab` unless you want to hide keys from everything else.

## 5. Bluetooth: exclusive vs shared channel

By default (`-hci-channel auto`) the app takes the controller for itself: it
powers hci0 down and binds the HCI user channel. While the app runs, the kernel
and `bluetoothd` cannot use Bluetooth, so nothing else can interfere with
broadcasting or scanning. When the app exits the controller is handed back and
`bluetoothd` powers it up again (BlueZ `AutoEnable`, on by default). If it
stays off, run `bluetoothctl power on`.

If the exclusive channel cannot be opened, the app falls back to the shared raw
channel and prints a warning. The bottom-left corner of the title screen shows
which one is in use: `hci0 (exclusive)` or `hci0 (shared)`. In shared mode, `bluetoothd` and the
kernel's own scanning can interfere. Symptoms: `status 0x0C (command
disallowed)`, or "Listening..." with nothing arriving, because a completion for
another sender's command can be mistaken for the app's.

Force a mode with `-hci-channel user` (exclusive only, no fallback) or
`-hci-channel raw` (shared only, leaves `bluetoothd` alone).

Notes:
- Most controllers cannot advertise and scan at the same time, so the app runs
  only one at a time and stops the other.
- The app stops advertising on Back, Quit, SIGINT and SIGTERM. In exclusive
  mode the kernel also powers the controller down when the app dies, which
  stops it. In shared mode, advertising continues after a SIGKILL until you run
  `sudo hciconfig hci0 down && sudo hciconfig hci0 up`.
- Scanning uses legacy advertising reports. Extended-advertising-only devices
  will not appear on a controller limited to Bluetooth 4.2.
- Verify broadcasts from a phone with a BLE scanner app (look for manufacturer
  ID `0x0183`), or with `sudo hcitool lescan` on another machine.

## Scanner (experimental)

The scanner is off by default. To try it, run `./droid-beacon -enable-scanner`,
or for the launcher entry set `EXEC_ARGS = -enable-scanner` in `local.mk` and run
`make install`. Then press `s` at the beacon list. It needs the same Bluetooth
permissions as broadcasting, and the controller must not be busy advertising.

## 6. Sanity run without hardware

The desktop emulator (`make emu`) runs the app with a simulated radio and
serves the screen at `http://127.0.0.1:8320/` (change with `-web-addr`). Browser
key presses and releases are sent to the app as Linux key codes, so they go
through the device key map, any `-keymap` overrides and hold-Esc-to-exit. If the
browser window loses focus, every held key is released. The emulator is
left out of the device build (`-tags noemu`), so it adds nothing to the `.deb`.

Without a browser, frames can be written to a PNG and keys read from the terminal:

```
go run ./cmd/droid-beacon -display png -radio sim -input stdin -enable-scanner
```
Frames go to `/tmp/droid-beacon/latest.png`. `k`/`j` or arrows move, Enter
selects, `s` scans simulated traffic (needs `-enable-scanner`), Esc backs out,
`q` quits. (A terminal sends no key releases, so hold-Esc-to-exit and its warning
bar only work on the device keyboard.)
