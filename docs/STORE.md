# CardputerZero Store checklist

Based on "CardputerZero Application Development Guidelines" (PDF, saved
2026-12-22). `make store-check` tests everything marked "checked".

| Guideline | Status |
|---|---|
| Filename `package_version-revision_arm64.deb` | Met, checked. Bump `REVISION` for packaging-only changes |
| App name, package name, version, one-line summary | Met, checked. Name uniqueness can only be confirmed by the store |
| Icon: square PNG, 128-512 px, no rounded corners or border | Met, checked (`assets/images/icon.png`) |
| Launcher icon shows in APPLaunch | Met, checked: the `.desktop` entry's `Icon=share/images/droid-beacon.png` (relative to `/usr/share/APPLaunch/`) must name a file in the package, or the launcher shows its default logo |
| Screenshots: PNG, exactly 320x170 | Met, checked. Regenerate with `make store-assets` |
| 1-2 categories from the list | Met, checked ("Radio & Comms") |
| All seven permissions declared | Met, checked. See below |
| Author display name, SPDX license, share code | Met, checked (license: MIT, see `LICENSE`) |
| Source URL (optional, strongly recommended) | Met, checked (`https://github.com/jdgiotta/droid_locations_cardputer_zero`) |
| Must not run with root privileges | Met. See below |
| Per-app files in `$HOME/.config/YourApp/` | Met: `~/.config/DroidBeacon/` (scanner logs only; there is no config file) |
| System fonts, 12 px or larger (recommended) | **Partly met.** See below |
| Demo video for a first submission | **To record**; it goes in the submission's pull request |

The package name and share code cannot be changed after the first publish.

## Judgment calls

- **network: false.** The app uses Bluetooth advertising only and never opens an
  IP connection. The guidelines do not say whether Bluetooth counts.
- **additional_hardware: false.** The Bluetooth radio is built in. The app does
  need a droid to be useful, but nothing has to be attached to the device.
- **background_service: false.** Broadcasting stops when the app exits.
- **No root.** The app runs as the desktop user. The package's post-install step
  grants the binary `cap_net_raw` and `cap_net_admin`, because sending the exact
  beacon payload needs a raw Bluetooth socket. That is not root, but it is
  elevated access, so say in the submission.
- **Takes over Bluetooth while running.** By default the app takes exclusive
  control of the Bluetooth controller (HCI user channel), so other Bluetooth use
  on the device stops until the app exits; `bluetoothd` gets it back afterwards.
  Mention this in the submission too.
- **Fonts.** The app draws its own bitmap font: 14 px tall for lists and status,
  7 px for footers, hex and captions. The small size is below the recommended
  12 px. The guidelines word this as a recommendation, not a requirement.
