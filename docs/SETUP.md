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
`sudo setcap cap_net_raw,cap_net_admin+eip ./droid-beacon` (not needed if the `.deb` is installed: the app then uses its helper). Prefer the launcher:
a hand-started copy competes with it for the screen and keys.
Or build on the device: `sudo apt install golang` (Go 1.26+ needed; if apt's is
older, install from go.dev) then `go build -o droid-beacon ./cmd/droid-beacon`

## 2. Check the three hardware interfaces

| Interface | Check | If it fails |
|---|---|---|
| Display | `ls -l /dev/fb*` | Pass `-fb /dev/fbN`. The app uses `$LV_LINUX_FBDEV_DEVICE`, then `/dev/fb_lcd`. |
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
Re-run `setcap` after every rebuild or copy. The `.deb` does not need it: its
helper service has the capabilities. Never `setcap` the installed
`/usr/bin/droid-beacon` on Gh0st OS: the sandbox may then refuse to start it. Do not
run the app as root: the store does not accept apps that need it.

## 4. Display orientation

The panel is natively 170x320 (portrait). The app detects that and rotates the
320x170 UI by 90 degrees. If the picture is upside down or sideways, force it:
`-rotate 0|90|180|270`. If the screen shows stale rows or tearing, the first
frame writes every row and later frames write only changed rows; report it if
you see otherwise.

If a launcher or shell holds the framebuffer or the keyboard, stop it or run this
app from the launcher that gives apps the screen.

## 5. Bluetooth: helper, exclusive and shared channel

The installed app broadcasts through `droid-beacon-helper`, on the shared
channel, so other Bluetooth devices can stay connected. If it fails, check
`systemctl status droid-beacon-helper.socket` and
`journalctl -u droid-beacon-helper`. "Bluetooth is off" means rfkill: turn it on in
Settings.

The rest of this section is about direct access: `-radio hci`, or automatically
when the helper is not installed, or with `-enable-scanner`, `-hci` or
`-hci-channel`. It needs the capabilities from section 3.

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
`make install`. Then press `s` at the beacon list. The helper cannot scan, so the binary needs the
capabilities from section 3 (stock firmware only), and the controller must not be busy advertising.

## 6. Sanity run without hardware

```
go run ./cmd/droid-beacon -display png -radio sim -input stdin -enable-scanner
```
Frames go to `/tmp/droid-beacon/latest.png`. `k`/`j` or arrows move, Enter
selects, `s` scans simulated traffic (needs `-enable-scanner`), Esc backs out,
`q` quits. (A terminal sends no key releases, so hold-Esc-to-exit and its warning
bar only work on the device keyboard.)
