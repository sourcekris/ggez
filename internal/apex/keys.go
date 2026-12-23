package apex

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Color represents an 8-bit sRGB color.
type Color struct {
	R uint8
	G uint8
	B uint8
}

// Hex formats the color as #RRGGBB.
func (c Color) Hex() string {
	return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B)
}

// Scale returns the color scaled by brightness percentage [0..100].
func (c Color) Scale(pct int) Color {
	if pct <= 0 {
		return Color{}
	}
	if pct >= 100 {
		return c
	}
	return Color{
		R: uint8((int(c.R)*pct + 50) / 100),
		G: uint8((int(c.G)*pct + 50) / 100),
		B: uint8((int(c.B)*pct + 50) / 100),
	}
}

// NamedColors maps common color names to RGB values.
var NamedColors = map[string]Color{
	"red":     {255, 0, 0},
	"green":   {0, 255, 0},
	"blue":    {0, 0, 255},
	"cyan":    {0, 215, 255},
	"amber":   {255, 153, 0},
	"orange":  {255, 102, 0},
	"yellow":  {255, 230, 0},
	"purple":  {176, 0, 255},
	"magenta": {255, 0, 200},
	"pink":    {255, 64, 160},
	"white":   {255, 255, 255},
	"off":     {0, 0, 0},
	"black":   {0, 0, 0},
}

// ParseColor parses #RRGGBB, RRGGBB, or a named color (e.g., "red", "off").
func ParseColor(s string) (Color, error) {
	norm := strings.ToLower(strings.TrimSpace(s))
	if c, ok := NamedColors[norm]; ok {
		return c, nil
	}
	hex := strings.TrimPrefix(norm, "#")
	if len(hex) != 6 {
		return Color{}, fmt.Errorf("invalid color %q (expected #RRGGBB or color name)", s)
	}
	v, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return Color{}, fmt.Errorf("invalid hex color %q: %w", s, err)
	}
	return Color{
		R: uint8((v >> 16) & 0xFF),
		G: uint8((v >> 8) & 0xFF),
		B: uint8(v & 0xFF),
	}, nil
}

// AddressableLEDs lists all 86 addressable RGB LED HID usage codes on the
// wired SteelSeries Apex Pro TKL Gen 3 (1038:1642).
//
// Ranges: 0x04-0x45 (66), 0x49-0x52 (10), 0xE0-0xE7 (8), 0xF0 (SteelSeries),
// 0xFB (OLED media/play-pause button). 0x46-0x48 do not exist on this TKL board.
//
// Protocol reference: Apex Control (github.com/Rikearon/apex-control), CC BY 4.0.
var AddressableLEDs = buildAddressableLEDs()

func buildAddressableLEDs() []byte {
	leds := make([]byte, 0, 86)
	for code := byte(0x04); code <= 0x45; code++ {
		leds = append(leds, code)
	}
	for code := byte(0x49); code <= 0x52; code++ {
		leds = append(leds, code)
	}
	for code := byte(0xE0); code <= 0xE7; code++ {
		leds = append(leds, code)
	}
	leds = append(leds, 0xF0, 0xFB)
	return leds
}

// DeviceKeyIndexToHID is the 100-slot firmware key table on the wired Apex Pro
// TKL Gen 3 (1038:1642). Slots 0..69 are OmniPoint magnetic switches (68 active
// + 2 empty); slots 70..99 are mechanical switches and the 6 hard-wired media /
// OLED buttons (241, 245-247, 254, 255).
//
// Protocol reference: Apex Control (github.com/Rikearon/apex-control), CC BY 4.0.
var DeviceKeyIndexToHID = [100]byte{
	53, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 45, 46, 137,
	43, 20, 26, 8, 21, 23, 28, 24, 12, 18, 19, 47, 48, 49,
	57, 4, 22, 7, 9, 10, 11, 13, 14, 15, 51, 52, 50, 40,
	225, 100, 29, 27, 6, 25, 5, 17, 16, 54, 55, 56, 135, 229,
	224, 227, 226, 139, 44, 138, 136, 230, 231, 240, 228, 42, 0, 0,
	41, 58, 59, 60, 61, 62, 63, 64, 65, 66, 67, 68, 69, 73,
	74, 75, 76, 77, 78, 82, 80, 81, 79, 0, 245, 246, 247, 241,
	254, 255,
}

const NumFirmwareAnalogSlots = 70

// AnalogKeys lists all 68 OmniPoint Hall-effect HID usage codes in ascending order.
var AnalogKeys = buildAnalogKeys()

// MappableKeys lists all 91 user-rebindable HID usage codes in ascending order
// (every populated slot in DeviceKeyIndexToHID excluding the 6 hard-wired media/OLED buttons).
var MappableKeys = buildMappableKeys()

var analogKeySet = func() map[byte]bool {
	m := make(map[byte]bool, len(AnalogKeys))
	for _, code := range AnalogKeys {
		m[code] = true
	}
	return m
}()

var mappableKeySet = func() map[byte]bool {
	m := make(map[byte]bool, len(MappableKeys))
	for _, code := range MappableKeys {
		m[code] = true
	}
	return m
}()

func buildAnalogKeys() []byte {
	keys := make([]byte, 0, 68)
	for i := 0; i < NumFirmwareAnalogSlots; i++ {
		code := DeviceKeyIndexToHID[i]
		if code == 0 {
			continue
		}
		keys = append(keys, code)
	}
	slices.Sort(keys)
	return keys
}

func buildMappableKeys() []byte {
	keys := make([]byte, 0, 91)
	for _, code := range DeviceKeyIndexToHID {
		if code == 0 || isIgnoredMediaHID(code) {
			continue
		}
		keys = append(keys, code)
	}
	slices.Sort(keys)
	return keys
}

// IsAnalogKey reports whether hidCode is one of the 68 adjustable OmniPoint switches.
func IsAnalogKey(hidCode byte) bool {
	return analogKeySet[hidCode]
}

// IsMappableKey reports whether hidCode is one of the 91 rebindable keys.
func IsMappableKey(hidCode byte) bool {
	return mappableKeySet[hidCode]
}

// Common analog key groups for CLI & TUI shortcuts.
var (
	WASDKeys = []byte{0x1A, 0x04, 0x16, 0x07}                         // W, A, S, D
	FPSKeys  = []byte{0x1A, 0x04, 0x16, 0x07, 0x2C, 0xE1, 0xE0, 0x15} // W, A, S, D, Space, LShift, LCtrl, R
)

// ParseAnalogKeySpec parses "all", "wasd", "fps", or a comma-separated list of
// key names/HID codes (e.g. "w,a,s,d,space") and verifies every key is analog.
func ParseAnalogKeySpec(spec string) ([]byte, error) {
	norm := strings.ToLower(strings.TrimSpace(spec))
	switch norm {
	case "", "all":
		return slices.Clone(AnalogKeys), nil
	case "wasd":
		return slices.Clone(WASDKeys), nil
	case "fps":
		return slices.Clone(FPSKeys), nil
	}

	parts := strings.Split(norm, ",")
	seen := make(map[byte]bool, len(parts))
	out := make([]byte, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		code, err := ParseKeyHID(p)
		if err != nil {
			return nil, err
		}
		if !IsAnalogKey(code) {
			return nil, fmt.Errorf("key %q (0x%02X) is a fixed mechanical switch, not an OmniPoint analog key", p, code)
		}
		if !seen[code] {
			seen[code] = true
			out = append(out, code)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("empty key list %q", spec)
	}
	return out, nil
}

var keyNameToHID = map[string]byte{
	// Letters
	"a": 0x04, "b": 0x05, "c": 0x06, "d": 0x07, "e": 0x08, "f": 0x09,
	"g": 0x0A, "h": 0x0B, "i": 0x0C, "j": 0x0D, "k": 0x0E, "l": 0x0F,
	"m": 0x10, "n": 0x11, "o": 0x12, "p": 0x13, "q": 0x14, "r": 0x15,
	"s": 0x16, "t": 0x17, "u": 0x18, "v": 0x19, "w": 0x1A, "x": 0x1B,
	"y": 0x1C, "z": 0x1D,

	// Number row
	"1": 0x1E, "2": 0x1F, "3": 0x20, "4": 0x21, "5": 0x22,
	"6": 0x23, "7": 0x24, "8": 0x25, "9": 0x26, "0": 0x27,

	// Controls & punctuation
	"enter": 0x28, "return": 0x28,
	"esc": 0x29, "escape": 0x29,
	"backspace": 0x2A, "bksp": 0x2A, "bs": 0x2A,
	"tab": 0x2B,
	"space": 0x2C, "spc": 0x2C,
	"minus": 0x2D, "-": 0x2D,
	"equal": 0x2E, "equals": 0x2E, "=": 0x2E,
	"lbracket": 0x2F, "[": 0x2F,
	"rbracket": 0x30, "]": 0x30,
	"backslash": 0x31, `\`: 0x31,
	"iso_hash": 0x32,
	"semicolon": 0x33, ";": 0x33,
	"quote": 0x34, "'": 0x34,
	"grave": 0x35, "`": 0x35, "tilde": 0x35,
	"comma": 0x36, ",": 0x36,
	"period": 0x37, ".": 0x37, "dot": 0x37,
	"slash": 0x38, "/": 0x38,
	"caps": 0x39, "capslock": 0x39,

	// Function row
	"f1": 0x3A, "f2": 0x3B, "f3": 0x3C, "f4": 0x3D,
	"f5": 0x3E, "f6": 0x3F, "f7": 0x40, "f8": 0x41,
	"f9": 0x42, "f10": 0x43, "f11": 0x44, "f12": 0x45,

	// Nav cluster & arrows
	"ins": 0x49, "insert": 0x49,
	"home": 0x4A,
	"pgup": 0x4B, "pageup": 0x4B,
	"del": 0x4C, "delete": 0x4C,
	"end": 0x4D,
	"pgdn": 0x4E, "pagedown": 0x4E,
	"right": 0x4F,
	"left": 0x50,
	"down": 0x51,
	"up": 0x52,

	// Modifiers
	"lctrl": 0xE0, "ctrl": 0xE0,
	"lshift": 0xE1, "shift": 0xE1,
	"lalt": 0xE2, "alt": 0xE2,
	"lwin": 0xE3, "win": 0xE3, "lgui": 0xE3, "super": 0xE3,
	"rctrl": 0xE4,
	"rshift": 0xE5,
	"ralt": 0xE6, "altgr": 0xE6,
	"rwin": 0xE7, "rgui": 0xE7, "menu": 0xE7,

	// SteelSeries / OLED media button
	"ss": 0xF0, "fn": 0xF0, "meta": 0xF0, "steelseries": 0xF0,
	"media": 0xFB, "play": 0xFB, "oled_btn": 0xFB,
}

// ParseKeyHID resolves either a key name (e.g. "w", "esc", "f1", "space", "media")
// or a hex HID code (e.g. "0x1A") into its USB HID usage byte.
func ParseKeyHID(name string) (byte, error) {
	norm := strings.ToLower(strings.TrimSpace(name))
	if code, ok := keyNameToHID[norm]; ok {
		return code, nil
	}
	if strings.HasPrefix(norm, "0x") {
		v, err := strconv.ParseUint(norm[2:], 16, 8)
		if err == nil {
			return byte(v), nil
		}
	}
	return 0, fmt.Errorf("unknown key %q", name)
}

var hidToDisplayName = map[byte]string{
	0x04: "A", 0x05: "B", 0x06: "C", 0x07: "D", 0x08: "E", 0x09: "F",
	0x0A: "G", 0x0B: "H", 0x0C: "I", 0x0D: "J", 0x0E: "K", 0x0F: "L",
	0x10: "M", 0x11: "N", 0x12: "O", 0x13: "P", 0x14: "Q", 0x15: "R",
	0x16: "S", 0x17: "T", 0x18: "U", 0x19: "V", 0x1A: "W", 0x1B: "X",
	0x1C: "Y", 0x1D: "Z",
	0x1E: "1", 0x1F: "2", 0x20: "3", 0x21: "4", 0x22: "5",
	0x23: "6", 0x24: "7", 0x25: "8", 0x26: "9", 0x27: "0",
	0x28: "Enter", 0x29: "Esc", 0x2A: "Bksp", 0x2B: "Tab", 0x2C: "Space",
	0x2D: "-", 0x2E: "=", 0x2F: "[", 0x30: "]", 0x31: `\`, 0x32: "ISO#",
	0x33: ";", 0x34: "'", 0x35: "`", 0x36: ",", 0x37: ".", 0x38: "/", 0x39: "Caps",
	0x3A: "F1", 0x3B: "F2", 0x3C: "F3", 0x3D: "F4", 0x3E: "F5", 0x3F: "F6",
	0x40: "F7", 0x41: "F8", 0x42: "F9", 0x43: "F10", 0x44: "F11", 0x45: "F12",
	0x49: "Ins", 0x4A: "Home", 0x4B: "PgUp", 0x4C: "Del", 0x4D: "End", 0x4E: "PgDn",
	0x4F: "Right", 0x50: "Left", 0x51: "Down", 0x52: "Up",
	0x64: "ISO\\",
	0xE0: "LCtrl", 0xE1: "LShift", 0xE2: "LAlt", 0xE3: "LWin",
	0xE4: "RCtrl", 0xE5: "RShift", 0xE6: "RAlt", 0xE7: "RWin",
	0xF0: "SS/Fn", 0xFB: "Media",
}

// KeyName returns a concise human-readable label for a USB HID usage code.
func KeyName(code byte) string {
	if s, ok := hidToDisplayName[code]; ok {
		return s
	}
	return fmt.Sprintf("0x%02X", code)
}
