package razer

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
)

// ButtonFunction is a 7-byte Razer onboard button action payload:
// [category, length, data0..data4].
type ButtonFunction [7]byte

// PhysicalButton describes one programmable button on a Razer mouse.
type PhysicalButton struct {
	Name    string
	Label   string
	Code    byte
	Default ButtonFunction
}

// DeathAdderV3ProButtons are the 8 physical programmable inputs verified on
// DeathAdder V3 Pro firmware 2.0.
var DeathAdderV3ProButtons = []PhysicalButton{
	{Name: "left", Label: "Left Click", Code: 0x01, Default: MouseButtonFn(0x01)},
	{Name: "right", Label: "Right Click", Code: 0x02, Default: MouseButtonFn(0x02)},
	{Name: "middle", Label: "Middle Click", Code: 0x03, Default: MouseButtonFn(0x03)},
	{Name: "back", Label: "Back (Side 4)", Code: 0x04, Default: MouseButtonFn(0x04)},
	{Name: "forward", Label: "Forward (Side 5)", Code: 0x05, Default: MouseButtonFn(0x05)},
	{Name: "scroll-up", Label: "Scroll Up", Code: 0x09, Default: MouseButtonFn(0x09)},
	{Name: "scroll-down", Label: "Scroll Down", Code: 0x0A, Default: MouseButtonFn(0x0A)},
	{Name: "dpi", Label: "DPI Button", Code: 0x60, Default: DPICycleFn()},
}

// FindButton looks up a physical button by name or alias.
func FindButton(name string) (PhysicalButton, bool) {
	q := strings.ToLower(strings.TrimSpace(name))
	switch q {
	case "lmb", "m1", "mouse1":
		q = "left"
	case "rmb", "m2", "mouse2":
		q = "right"
	case "mmb", "m3", "mouse3", "wheel":
		q = "middle"
	case "m4", "mouse4", "side1", "side4":
		q = "back"
	case "m5", "mouse5", "side2", "side5":
		q = "forward"
	case "wheel-up", "scrollup":
		q = "scroll-up"
	case "wheel-down", "scrolldown":
		q = "scroll-down"
	case "bottom", "dpi-btn":
		q = "dpi"
	}
	for _, b := range DeathAdderV3ProButtons {
		if b.Name == q {
			return b, true
		}
	}
	return PhysicalButton{}, false
}

// --- Function constructors ---

func DisabledFn() ButtonFunction {
	return ButtonFunction{0x00}
}

func MouseButtonFn(code byte) ButtonFunction {
	return ButtonFunction{0x01, 0x01, code}
}

func DoubleClickFn() ButtonFunction {
	return ButtonFunction{0x0B, 0x01, 0x01}
}

// HypershiftFn assigns a button as the Razer Hypershift modifier activator.
func HypershiftFn() ButtonFunction {
	return ButtonFunction{0x0C, 0x01, 0x01}
}

// KeyFn binds a keyboard key with optional USB HID modifier bitmask.
func KeyFn(mods, hidKey byte) ButtonFunction {
	return ButtonFunction{0x02, 0x02, mods, hidKey}
}

// ConsumerFn binds a USB HID Consumer Control usage (media/volume).
func ConsumerFn(usage uint16) ButtonFunction {
	var b [2]byte
	binary.BigEndian.PutUint16(b[:], usage)
	return ButtonFunction{0x0A, 0x02, b[0], b[1]}
}

func DPICycleUpFn() ButtonFunction   { return ButtonFunction{0x06, 0x01, 0x01} }
func DPICycleDownFn() ButtonFunction { return ButtonFunction{0x06, 0x01, 0x02} }
func DPICycleFn() ButtonFunction     { return ButtonFunction{0x06, 0x01, 0x06} }

func DPIStageFn(stage byte) ButtonFunction {
	if stage < 1 {
		stage = 1
	}
	if stage > 5 {
		stage = 5
	}
	return ButtonFunction{0x06, 0x02, 0x03, stage}
}

// SensitivityClutchFn temporarily switches to (x, y) DPI while held.
func SensitivityClutchFn(x, y uint16) ButtonFunction {
	var xb, yb [2]byte
	binary.BigEndian.PutUint16(xb[:], x)
	binary.BigEndian.PutUint16(yb[:], y)
	return ButtonFunction{0x06, 0x05, 0x05, xb[0], xb[1], yb[0], yb[1]}
}

// IsHypershift reports whether this function is the Hypershift activator.
func (f ButtonFunction) IsHypershift() bool {
	return f[0] == 0x0C
}

// Describe formats a ButtonFunction in concise human-readable form.
func (f ButtonFunction) Describe() string {
	switch f[0] {
	case 0x00:
		return "Disabled"
	case 0x01:
		return mouseClickLabel(f[2])
	case 0x02:
		return formatKeyCombo(f[2], f[3])
	case 0x03, 0x04, 0x05, 0x0F:
		id := binary.BigEndian.Uint16(f[2:4])
		return fmt.Sprintf("Macro #%d", id)
	case 0x06:
		switch f[2] {
		case 0x01:
			return "DPI Up"
		case 0x02:
			return "DPI Down"
		case 0x03:
			return fmt.Sprintf("DPI Stage %d", f[3])
		case 0x05:
			x := binary.BigEndian.Uint16(f[3:5])
			y := binary.BigEndian.Uint16(f[5:7])
			if x == y {
				return fmt.Sprintf("Clutch %d DPI", x)
			}
			return fmt.Sprintf("Clutch %dx%d", x, y)
		case 0x06:
			return "DPI Cycle"
		default:
			return fmt.Sprintf("DPI Action (%d)", f[2])
		}
	case 0x07:
		switch f[2] {
		case 0x01:
			return "Profile Next"
		case 0x02:
			return "Profile Prev"
		case 0x03:
			return fmt.Sprintf("Profile %d", f[3])
		case 0x04:
			return "Profile Cycle Up"
		case 0x05:
			return "Profile Cycle Down"
		default:
			return "Profile Switch"
		}
	case 0x09:
		switch f[2] {
		case 0x81:
			return "System Power"
		case 0x82:
			return "System Sleep"
		case 0x83:
			return "System Wake"
		default:
			return "System Key"
		}
	case 0x0A:
		u := binary.BigEndian.Uint16(f[2:4])
		return mediaUsageLabel(u)
	case 0x0B:
		return "Double Click"
	case 0x0C:
		return "Hypershift"
	case 0x0D:
		return "Turbo " + formatKeyCombo(f[2], f[3])
	case 0x0E:
		return "Turbo " + mouseClickLabel(f[2])
	default:
		return fmt.Sprintf("Custom (%02X %02X)", f[0], f[2])
	}
}

func mouseClickLabel(code byte) string {
	switch code {
	case 0x01:
		return "Left Click"
	case 0x02:
		return "Right Click"
	case 0x03:
		return "Middle Click"
	case 0x04:
		return "Back"
	case 0x05:
		return "Forward"
	case 0x09:
		return "Scroll Up"
	case 0x0A:
		return "Scroll Down"
	default:
		return fmt.Sprintf("Mouse %d", code)
	}
}

var mediaUsages = []struct {
	names []string
	label string
	usage uint16
}{
	{[]string{"play", "pause", "play-pause", "playpause"}, "Play/Pause", 0x00CD},
	{[]string{"next", "next-track"}, "Next Track", 0x00B5},
	{[]string{"prev", "previous", "prev-track"}, "Prev Track", 0x00B6},
	{[]string{"stop"}, "Stop", 0x00B7},
	{[]string{"mute"}, "Mute", 0x00E2},
	{[]string{"vol-up", "volup", "volume-up"}, "Volume Up", 0x00E9},
	{[]string{"vol-down", "voldown", "volume-down"}, "Volume Down", 0x00EA},
}

func mediaUsageLabel(usage uint16) string {
	for _, m := range mediaUsages {
		if m.usage == usage {
			return "Media: " + m.label
		}
	}
	return fmt.Sprintf("Media 0x%04X", usage)
}

// ParseButtonAction parses a user-supplied button action string such as:
//
//	"default", "off", "hypershift", "left", "right", "middle", "back", "forward",
//	"double-click", "dpi-cycle", "dpi-up", "dpi-down", "dpi-stage:3", "clutch:400",
//	"play", "vol-up", "vol-down", "mute", "next", "prev", "ctrl+c", "alt+tab", "f5"
func ParseButtonAction(expr string, def ButtonFunction) (ButtonFunction, error) {
	s := strings.ToLower(strings.TrimSpace(expr))
	if s == "" {
		return ButtonFunction{}, fmt.Errorf("empty action")
	}

	switch s {
	case "default", "reset":
		return def, nil
	case "off", "none", "disabled", "disable":
		return DisabledFn(), nil
	case "hypershift", "hs":
		return HypershiftFn(), nil
	case "left", "lmb":
		return MouseButtonFn(0x01), nil
	case "right", "rmb":
		return MouseButtonFn(0x02), nil
	case "middle", "mmb":
		return MouseButtonFn(0x03), nil
	case "back", "m4", "mouse4":
		return MouseButtonFn(0x04), nil
	case "forward", "m5", "mouse5":
		return MouseButtonFn(0x05), nil
	case "scroll-up", "scrollup":
		return MouseButtonFn(0x09), nil
	case "scroll-down", "scrolldown":
		return MouseButtonFn(0x0A), nil
	case "double-click", "doubleclick", "dblclick":
		return DoubleClickFn(), nil
	case "dpi", "dpi-cycle", "dpicycle":
		return DPICycleFn(), nil
	case "dpi-up", "dpiup":
		return DPICycleUpFn(), nil
	case "dpi-down", "dpidown":
		return DPICycleDownFn(), nil
	}

	if strings.HasPrefix(s, "dpi-stage:") || strings.HasPrefix(s, "stage:") {
		raw := s[strings.IndexByte(s, ':')+1:]
		n, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || n < 1 || n > 5 {
			return ButtonFunction{}, fmt.Errorf("dpi-stage must be 1..5, got %q", raw)
		}
		return DPIStageFn(byte(n)), nil
	}

	if strings.HasPrefix(s, "clutch:") || strings.HasPrefix(s, "clutch ") {
		raw := strings.TrimSpace(s[7:])
		n, err := strconv.Atoi(raw)
		if err != nil || n < int(DPIMin) || n > 30000 {
			return ButtonFunction{}, fmt.Errorf("clutch DPI must be %d..30000, got %q", DPIMin, raw)
		}
		return SensitivityClutchFn(uint16(n), uint16(n)), nil
	}

	mediaQ := strings.TrimPrefix(s, "media:")
	for _, m := range mediaUsages {
		for _, alias := range m.names {
			if mediaQ == alias {
				return ConsumerFn(m.usage), nil
			}
		}
	}

	// Keyboard key or chord (e.g. "ctrl+c", "alt+tab", "ctrl+shift+esc", "f5", "space")
	keyExpr := strings.TrimPrefix(s, "key:")
	mods, hidKey, ok := parseKeyCombo(keyExpr)
	if ok {
		return KeyFn(mods, hidKey), nil
	}

	return ButtonFunction{}, fmt.Errorf("unknown action %q (try: hypershift, left..forward, dpi-cycle, dpi-up, dpi-down, clutch:400, vol-up, play, ctrl+c, off, default)", expr)
}

var hidKeyNames = map[string]byte{
	"a": 0x04, "b": 0x05, "c": 0x06, "d": 0x07, "e": 0x08, "f": 0x09,
	"g": 0x0A, "h": 0x0B, "i": 0x0C, "j": 0x0D, "k": 0x0E, "l": 0x0F,
	"m": 0x10, "n": 0x11, "o": 0x12, "p": 0x13, "q": 0x14, "r": 0x15,
	"s": 0x16, "t": 0x17, "u": 0x18, "v": 0x19, "w": 0x1A, "x": 0x1B,
	"y": 0x1C, "z": 0x1D,
	"1": 0x1E, "2": 0x1F, "3": 0x20, "4": 0x21, "5": 0x22,
	"6": 0x23, "7": 0x24, "8": 0x25, "9": 0x26, "0": 0x27,
	"enter": 0x28, "return": 0x28, "esc": 0x29, "escape": 0x29,
	"backspace": 0x2A, "bs": 0x2A, "tab": 0x2B, "space": 0x2C,
	"-": 0x2D, "minus": 0x2D, "=": 0x2E, "equal": 0x2E,
	"[": 0x2F, "]": 0x30, "\\": 0x31, ";": 0x33, "'": 0x34, "`": 0x35,
	",": 0x36, ".": 0x37, "/": 0x38, "caps": 0x39,
	"f1": 0x3A, "f2": 0x3B, "f3": 0x3C, "f4": 0x3D, "f5": 0x3E, "f6": 0x3F,
	"f7": 0x40, "f8": 0x41, "f9": 0x42, "f10": 0x43, "f11": 0x44, "f12": 0x45,
	"prtsc": 0x46, "insert": 0x49, "home": 0x4A, "pgup": 0x4B,
	"del": 0x4C, "delete": 0x4C, "end": 0x4D, "pgdn": 0x4E,
	"right": 0x4F, "left": 0x50, "down": 0x51, "up": 0x52,
}

func parseKeyCombo(expr string) (mods byte, hidKey byte, ok bool) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(expr)), "+")
	if len(parts) == 0 {
		return 0, 0, false
	}
	for i, raw := range parts {
		p := strings.TrimSpace(raw)
		if p == "" {
			return 0, 0, false
		}
		isLast := i == len(parts)-1
		if !isLast {
			switch p {
			case "ctrl", "lctrl", "control":
				mods |= 0x01
			case "shift", "lshift":
				mods |= 0x02
			case "alt", "lalt":
				mods |= 0x04
			case "win", "meta", "super", "gui":
				mods |= 0x08
			case "rctrl":
				mods |= 0x10
			case "rshift":
				mods |= 0x20
			case "ralt":
				mods |= 0x40
			default:
				return 0, 0, false
			}
			continue
		}
		// Last token may be a standalone modifier or a regular HID key.
		code, found := hidKeyNames[p]
		if !found {
			switch p {
			case "ctrl", "lctrl":
				return mods | 0x01, 0, true
			case "shift", "lshift":
				return mods | 0x02, 0, true
			case "alt", "lalt":
				return mods | 0x04, 0, true
			case "win", "meta", "super":
				return mods | 0x08, 0, true
			}
			return 0, 0, false
		}
		hidKey = code
	}
	return mods, hidKey, true
}

func formatKeyCombo(mods, hidKey byte) string {
	var parts []string
	if mods&0x11 != 0 {
		parts = append(parts, "Ctrl")
	}
	if mods&0x22 != 0 {
		parts = append(parts, "Shift")
	}
	if mods&0x44 != 0 {
		parts = append(parts, "Alt")
	}
	if mods&0x88 != 0 {
		parts = append(parts, "Win")
	}
	if hidKey != 0 {
		parts = append(parts, hidKeyLabel(hidKey))
	}
	if len(parts) == 0 {
		return "Key"
	}
	return strings.Join(parts, "+")
}

func hidKeyLabel(code byte) string {
	switch {
	case code >= 0x04 && code <= 0x1D:
		return string(rune('A' + (code - 0x04)))
	case code >= 0x1E && code <= 0x26:
		return string(rune('1' + (code - 0x1E)))
	case code == 0x27:
		return "0"
	case code >= 0x3A && code <= 0x45:
		return fmt.Sprintf("F%d", code-0x3A+1)
	}
	switch code {
	case 0x28:
		return "Enter"
	case 0x29:
		return "Esc"
	case 0x2A:
		return "Backspace"
	case 0x2B:
		return "Tab"
	case 0x2C:
		return "Space"
	case 0x39:
		return "Caps"
	case 0x49:
		return "Ins"
	case 0x4A:
		return "Home"
	case 0x4B:
		return "PgUp"
	case 0x4C:
		return "Del"
	case 0x4D:
		return "End"
	case 0x4E:
		return "PgDn"
	case 0x4F:
		return "Right"
	case 0x50:
		return "Left"
	case 0x51:
		return "Down"
	case 0x52:
		return "Up"
	default:
		return fmt.Sprintf("Key(0x%02X)", code)
	}
}
