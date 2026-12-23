# ggez

A barebones, zero-bloat, open-source Go TUI & CLI controller for the wired **SteelSeries Apex Pro TKL Gen 3** (`USB 1038:1642`) on Windows 11.

No SteelSeries GG. No background telemetry services. No admin privileges. No CGo or third-party native DLL blobs—talks directly to Windows' built-in `setupapi.dll`, `hid.dll`, and `kernel32.dll` (loaded strictly from `System32`).

## TUI Screenshots

| `F1` Direct RGB Sliders | `F2` Live 128×40 OLED + Status HUD (64×10 Braille) |
| :---: | :---: |
| ![F1 RGB Direct](docs/screenshots/tui-rgb.png) | ![F2 OLED Live Status HUD](docs/screenshots/tui-oled.png) |
| **`F3` OmniPoint 3.0 Actuation, Rapid Trigger & SOCD** | **`F4` Onboard Flash Inspector, Backups & Save** |
| ![F3 Actuation](docs/screenshots/tui-actuation.png) | ![F4 Profiles](docs/screenshots/tui-profiles.png) |
| **`F5` 3-Layer Key Remapping (`0x36`/`0xB6`)** | **`F6` Live `0xFFC1` Hardware Event Monitor** |
| ![F5 Remap](docs/screenshots/tui-remap.png) | ![F6 Events](docs/screenshots/tui-events.png) |

## Install / Build

Download the latest Windows x64 zip from [GitHub Releases](https://github.com/sourcekris/ggez/releases), or build from source with Go 1.26+:

```powershell
go install github.com/sourcekris/ggez/cmd/ggez@latest

# Or clone and build locally:
go build -o ggez.exe ./cmd/ggez
```

## Usage

```powershell
# Launch the interactive Bubble Tea TUI (Tab or F1-F4 switches RGB / OLED / Actuation / Profiles)
.\ggez.exe

# Query device identity, firmware, layout, and region (read-only)
.\ggez.exe info

# Direct per-key RGB control (RAM-only; never touches onboard flash)
.\ggez.exe rgb solid red
.\ggez.exe rgb solid #00D7FF --brightness 70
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

# 3-layer key remapping (RAM-only via 0x36/0xB6; persist with `profile save` or F4 Profiles)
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
.\ggez.exe watch                               # Stream live 0xFFC1 (MI_04) notifications
```

## Roadmap

- [x] **Phase 1:** Native Win32 HID transport, device diagnostics (`info`), direct 86-LED RGB (`solid`/`key`/`clear`), and interactive Bubble Tea RGB TUI
- [x] **Phase 2:** Volatile 128×40 OLED Smart Display (`1F 81` / `1F 82`), built-in 5×7 pixel font, PNG/JPEG/GIF dithering, 1 Hz live clock, live Actuation/RT/SOCD Status HUD, and 64×10 Braille preview
- [x] **Phase 3:** OmniPoint 3.0 per-key actuation (`0.1–4.0 mm`), dual actuation, Rapid Trigger & sensitivity, Rapid Tap / SOCD, onboard slot switching (`0xB2`), and interactive keymap TUI tab (RAM-only)
- [x] **Phase 4:** Read-only onboard flash profile reader (`83 01`), STM32 CRC-32 verifier, full field & stored-OLED decoder, `.bin` backup utility, and **`F4 Profiles`** TUI tab
- [x] **Phase 5:** 3-layer key remapping (`0x36`/`0xB6`/`0x3C`/`0x35`), Protection Mode, persistent OLED (`0x38 0x83`), **`F5 Remap`** TUI tab, and verified read-modify-write flash persistence (`0x02`/`0x03`/`0xB1` + auto-backup + byte-exact read-back verification)
- [x] **Phase 6:** Declarative JSON profile files (`config init`/`export`/`apply`, `e` in `F4 Profiles`) & read-only `0xFFC1` (`MI_04`) hardware event listener (`ggez watch` & **`F6 Events`** TUI tab)

## Protocol Attribution

The `1038:1642` HID protocol specification used by `internal/apex` is adapted from [Apex Control (`docs/PROTOCOL.md`)](https://github.com/Rikearon/apex-control), licensed under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).
