# ggez

A barebones, zero-bloat, open-source Go TUI & CLI controller for USB gaming peripherals on Windows 11.

No SteelSeries GG. No Razer Synapse. No Logi Options+. No background telemetry services. No admin privileges. No CGo or third-party native DLL blobs—pure Go (`CGO_ENABLED=0`) calling Windows' built-in `setupapi.dll`, `hid.dll`, and `kernel32.dll` directly from `System32`.

## Supported Peripherals

`ggez` uses a modular peripheral plugin registry (`internal/peripheral`) that auto-discovers all connected supported hardware at startup and lets you switch between them live in the TUI (`d` on Overview, `F9` or `Ctrl+N`/`Ctrl+P` from any page).

| Peripheral | USB VID:PID | Connection | Features |
| :--- | :---: | :--- | :--- |
| **SteelSeries Apex Pro TKL Gen 3** | `1038:1642` | USB Wired | Direct 86-LED RGB, 128×40 OLED & Status HUD, OmniPoint 3.0 Actuation (`0.1–4.0 mm`), Rapid Trigger, Rapid Tap (SOCD), Protection Mode, 3-Layer Key Remapping, Verified Onboard Flash Profiles & JSON Export, Live `0xFFC1` Hardware Events |
| **Razer DeathAdder V3 Pro** | `1532:00B3` / `00B7` / `00B6` | HyperPolling Dongle, HyperSpeed 2.4GHz, or Wired | Active DPI & 1–5 Onboard Stages (`100–30,000 DPI`, linked or X/Y split), Polling Rate (`125–8000 Hz`), Wireless Power Saving Sleep Timer (`1–15 min`), Low Power Mode Threshold (`5–100%`), Battery & Charging Telemetry, Dongle LED Mode, Normal & Hypershift Button Remapping |
| **Razer DeathAdder V3** | `1532:00B2` | USB Wired (8K) | Active DPI & 1–5 Onboard Stages (`100–30,000 DPI`, linked or X/Y split), Native `125–8000 Hz` USB HyperPolling, Normal & Hypershift Button Remapping |
| **Logitech Signature M650 L** *(+ HID++ 2.0+ base)* | `046D:C548` *(WPID `0xB032`)* | Logi Bolt Receiver *(Unifying/Lightspeed ready)* | Dynamic HID++ 2.0+ Feature Discovery, Adjustable DPI (`400–4000 DPI`, step 100), Unified Battery Telemetry, Hardware Button Remapping (`Middle` / `Back` / `Forward`), Persistent Friendly Name, Bolt Slot Diagnostics |
| **Razer Barracuda X (2022)** | `1532:0550` / `0552` | 2.4 GHz USB-C Dongle *(YS-Tech & Macronix)* | Live Battery % + Cell Voltage & Charging Cable State, Wireless Link & Signal (RSSI), Onboard EQ Presets (`Default` / `Game` / `Music` / `Movie` / `Custom`), Interactive 10-Band Custom EQ (`31 Hz–16 kHz`, `-5` to `+5`), Auto Standby Timer (`Never` / `5–60 min`), Do Not Disturb, Confirmed Remote Power-Off |

## TUI Screenshots

### Multi-Device Overview & Razer DeathAdder V3 / V3 Pro

| Multi-Device Overview (`d` / `F9` Device Switcher) | `F1` Sensitivity Settings & Onboard DPI Stages |
| :---: | :---: |
| ![Multi-Device Overview](docs/screenshots/tui-overview.png) | ![Razer F1 Sensitivity](docs/screenshots/tui-razer-sensitivity.png) |
| **`F2` Polling Rate (`8kHz`), Wireless Sleep & Low Power Mode** | **`F3` Buttons & Razer Hypershift Remapping** |
| ![Razer F2 Polling and Power](docs/screenshots/tui-razer-power.png) | ![Razer F3 Hypershift](docs/screenshots/tui-razer-hypershift.png) |

### SteelSeries Apex Pro TKL Gen 3

| `F1` RGB Settings | `F2` OLED Display & Live Status HUD (64×10 Braille) |
| :---: | :---: |
| ![Apex F1 RGB](docs/screenshots/tui-rgb.png) | ![Apex F2 OLED](docs/screenshots/tui-oled.png) |
| **`F3` Actuation, Rapid Trigger, Rapid Tap & Protection** | **`F4` Onboard Profiles, Backups & Verified Flash Save** |
| ![Apex F3 Actuation](docs/screenshots/tui-actuation.png) | ![Apex F4 Profiles](docs/screenshots/tui-profiles.png) |
| **`F5` 3-Layer Key Remapping (Normal / Fn / Dual)** | **`F6` Hardware Events & SteelSeries Key Reference** |
| ![Apex F5 Remap](docs/screenshots/tui-remap.png) | ![Apex F6 Events](docs/screenshots/tui-events.png) |

## Install / Build

Download the latest standalone Windows x64 zip from [GitHub Releases](https://github.com/sourcekris/ggez/releases), or build from source with Go 1.26+:

```powershell
go install github.com/sourcekris/ggez/cmd/ggez@latest

# Or clone and build locally:
$env:CGO_ENABLED='0'
go build -trimpath -ldflags="-s -w" -o ggez.exe ./cmd/ggez
```

## Usage

### Multi-Device TUI & Discovery

```powershell
# Launch the unified multi-device Bubble Tea TUI (keyboard + full mouse click/drag)
#   d / F9      switch between connected peripherals (or click sidebar/chips)
#   Tab / F1-F6 switch pages for the active peripheral (or click sidebar/sections)
#   h or ?      open contextual help on any page
#   Esc         return to Overview
.\ggez.exe

# Launch focused on a specific peripheral
.\ggez.exe tui --device mouse
.\ggez.exe tui --device logi
.\ggez.exe tui --device headset
.\ggez.exe tui --device apex

# List all registered peripheral modules and currently connected hardware
.\ggez.exe devices
```

### Razer Barracuda X (2022) Headset (`ggez headset` / `ggez barracuda` / `ggez audio`)

```powershell
# Show wireless link, firmware, battery %, cell voltage, signal RSSI, EQ & standby
.\ggez.exe headset info
.\ggez.exe headset battery

# Switch onboard EQ preset (default | game | music | movie | custom)
.\ggez.exe headset eq game
.\ggez.exe headset eq default

# Set 10-band custom EQ (-5..+5 for 31Hz, 63Hz, 125Hz, 250Hz, 500Hz, 1k, 2k, 4k, 8k, 16k)
.\ggez.exe headset eq custom 2 1 0 0 0 0 1 2 1 0
.\ggez.exe headset eq flat

# Auto standby idle power-off timer (never/0, 5, 15, 30, 45, 60 min)
.\ggez.exe headset standby 30
.\ggez.exe headset standby never

# Do Not Disturb (blocks incoming Bluetooth calls while using 2.4 GHz)
.\ggez.exe headset dnd on
.\ggez.exe headset dnd off

# Cleanly power off the headset over 2.4 GHz (explicit confirmation required)
.\ggez.exe headset poweroff --yes
```

### Logitech HID++ 2.0 / Signature M650 L (`ggez logi` / `ggez logitech` / `ggez m650`)

```powershell
# Show firmware, battery %, DPI range, friendly name & Logi Bolt slot
.\ggez.exe logi info

# Dump all dynamically discovered HID++ 2.0+ features on the connected device
.\ggez.exe logi features

# Sensor DPI (400-4000 DPI in 100 DPI steps on M650 L; volatile RAM)
.\ggez.exe logi dpi set 1600
.\ggez.exe logi dpi reset

# Native hardware button remapping (no background daemon needed)
.\ggez.exe logi button list
.\ggez.exe logi button set back forward
.\ggez.exe logi button reset all

# Persistent Bluetooth / Logi Bolt friendly name
.\ggez.exe logi name set "Desk M650L"
.\ggez.exe logi name reset
```

### Razer DeathAdder V3 / V3 Pro (`ggez mouse` / `ggez razer`)

When multiple Razer mice are attached, pass `--pid <hex>` (e.g. `--pid 00b2` or `--pid 00b3`) or `--mouse <name>` (e.g. `--mouse "v3 pro"`) to target a specific mouse.

```powershell
# Show firmware, battery, DPI stages, polling rate, sleep timer & low-power threshold
.\ggez.exe mouse info

# Active DPI & 1-5 onboard DPI stages (100-30000 DPI; supports XxY split)
.\ggez.exe mouse dpi set 1600
.\ggez.exe mouse dpi set 1600 1200
.\ggez.exe mouse stages set 400,800,1600,3200,6400 --active 3

# USB / HyperPolling rate (125, 250, 500, 1000, 2000, 4000, 8000 Hz)
.\ggez.exe mouse poll set 2000
.\ggez.exe mouse poll set 4000 --pid 00b2

# Wireless Power Saving sleep timer (1m-15m) & Low Power Mode threshold (5-100%)
.\ggez.exe mouse power get
.\ggez.exe mouse power sleep 5m
.\ggez.exe mouse power low-battery 25

# HyperPolling wireless dongle LED indicator (conn | battery | warn)
.\ggez.exe mouse dongle-led set battery

# Button remapping & Razer Hypershift (normal and hypershift layers)
.\ggez.exe mouse button list
.\ggez.exe mouse button set dpi hypershift
.\ggez.exe mouse button set forward vol-up --layer hypershift
.\ggez.exe mouse button set back ctrl+c --layer hypershift
.\ggez.exe mouse button set middle clutch:400
.\ggez.exe mouse button reset all --layer normal
```

### SteelSeries Apex Pro TKL Gen 3 (top-level or `ggez apex ...`)

```powershell
# Query device identity, firmware, layout, and region (read-only)
.\ggez.exe info

# Direct per-key RGB control (RAM-only; never touches onboard flash)
.\ggez.exe rgb solid red
.\ggez.exe rgb solid #00D7FF --brightness 85
.\ggez.exe rgb key w=green a=green s=green d=green --bg #200000
.\ggez.exe rgb clear

# Volatile 128x40 OLED Smart Display (RAM-only; zero flash wear)
.\ggez.exe oled banner --preview
.\ggez.exe oled hud --act 0.4-1.8 --rt on --sens 0.2 --rt-scope WASD --socd A+D --preview
.\ggez.exe oled text "GGEZ|WIN 11"
.\ggez.exe oled clock --live
.\ggez.exe oled image logo.png --dither
.\ggez.exe oled clear

# OmniPoint 3.0 actuation, Rapid Trigger, Rapid Tap / SOCD & onboard slots (RAM-only)
.\ggez.exe actuation set 0.4 --keys wasd --default 1.8
.\ggez.exe actuation dual 3.5 --keys w
.\ggez.exe rt set on --keys wasd --sens 0.2
.\ggez.exe socd set on --pairs a:d
.\ggez.exe slot 1

# Onboard flash profile inspection, backups & verified persistence (STM32 CRC-32 verified)
.\ggez.exe profile list
.\ggez.exe profile show 1 --oled
.\ggez.exe profile backup all
.\ggez.exe profile save 5 --name "FPS" --act 0.4 --keys wasd --rt on --sens 0.2 --socd on --pairs a:d --prot-ms 500 --prot-dist 20
.\ggez.exe profile restore 5 backups\slot-5-config-5-*.bin

# 3-layer key remapping (RAM-only; persist with `profile save` or F4 Profiles)
.\ggez.exe remap list --layer normal
.\ggez.exe remap list --layer fn
.\ggez.exe remap set caps esc
.\ggez.exe remap set caps ctrl+a
.\ggez.exe remap reset caps

# Declarative JSON profiles & live 0xFFC1 hardware event listener
.\ggez.exe config init fps -o fps.json
.\ggez.exe config export 1 -o slot1.json
.\ggez.exe config apply fps.json               # Live RAM only (zero flash writes)
.\ggez.exe config apply fps.json --flash 5     # Read-modify-write Slot 5 + auto-backup + verify
.\ggez.exe watch                               # Stream live 0xFFC1 hardware notifications
```

## Adding a Peripheral Module

Peripherals compile cleanly into the standalone `ggez.exe` binary via the module registry in `internal/peripheral`:

1. Add the native HID protocol driver under `internal/<vendor>/` using `internal/hid` (`Open`, `OpenReadOnly`, or `OpenFeatureOnly` for OS-claimed mouse/keyboard collections).
2. Create `internal/modules/<name>/` implementing `peripheral.Module`, `peripheral.Device`, and `peripheral.TUIModule`, and register it in `init()` via `peripheral.Register(...)`.
3. Add a single blank import in `internal/modules/all/all.go`. The new device automatically appears in `ggez devices`, CLI dispatch, the multi-device Overview, and the `F9` TUI device switcher.

## Protocol Attribution

- **SteelSeries Apex Pro TKL Gen 3 (`1038:1642`):** HID protocol specification in `internal/apex` adapted from [Apex Control (`docs/PROTOCOL.md`)](https://github.com/Rikearon/apex-control), licensed under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).
- **Razer DeathAdder V3 / V3 Pro (`1532:00B2`/`00B3`/`00B6`/`00B7`):** 90-byte HID Feature report protocol in `internal/razer` informed by [OpenRazer](https://github.com/openrazer/openrazer) and [freenapse](https://github.com/MatthewSaintBull/freenapse) (MIT), verified live against DeathAdder V3 Pro firmware `2.0` and DeathAdder V3 firmware `1.1`.
- **Logitech HID++ 2.0+ / Logi Bolt (`046D:C548`):** Self-describing HID++ 2.0+ feature discovery and controls in `internal/logitech` informed by Logitech's HID++ 2.0 documentation, [Solaar](https://github.com/pwr-Solaar/Solaar), and [libratbag](https://github.com/libratbag/libratbag), verified live against Signature M650 L For Business (WPID `0xB032`, HID++ `4.5`, firmware `RBM 16.10.0014`).
- **Razer Barracuda X (2022) (`1532:0550` / `0552`):** YS-Tech & Macronix USB-to-Airoha RACE/customer-data HID bridge framing in `internal/barracuda` informed by [mehdibouchami/razer-barracuda-x-battery](https://github.com/mehdibouchami/razer-barracuda-x-battery) (MIT), [nightdevx/barracuda-x-battery](https://github.com/nightdevx/barracuda-x-battery) (MIT), and [leag/razer-barracuda](https://github.com/leag/razer-barracuda) (MIT), verified live against Barracuda X (2022) `1532:0550` firmware `1.7.0.0`.
