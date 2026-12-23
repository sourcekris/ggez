package apex

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	cmdWriteMappings  byte = 0x36
	cmdReadMappings   byte = 0xB6
	cmdMetaToggle     byte = 0x35
	cmdMetaHighlight  byte = 0x3C
	mappingReadPacing      = 12 * time.Millisecond
)

// MappingLayer identifies one of the keyboard's three independent key-binding layers.
type MappingLayer byte

const (
	LayerNormal          MappingLayer = 0x00 // 91 keys (factory blank = self-mapping)
	LayerMeta            MappingLayer = 0x01 // 91 keys (Fn layer; preserves 9 stock 0x62 shortcuts)
	LayerSecondActuation MappingLayer = 0x02 // 68 analog keys (dual-actuation deep press)
)

func (l MappingLayer) String() string {
	switch l {
	case LayerNormal:
		return "Normal"
	case LayerMeta:
		return "Fn"
	case LayerSecondActuation:
		return "Dual Actuation"
	default:
		return fmt.Sprintf("Layer(0x%02X)", byte(l))
	}
}

// ParseMappingLayer parses "normal", "fn"/"meta", or "dual"/"second".
func ParseMappingLayer(s string) (MappingLayer, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "normal", "base", "0":
		return LayerNormal, nil
	case "fn", "meta", "1":
		return LayerMeta, nil
	case "dual", "second", "second-actuation", "2":
		return LayerSecondActuation, nil
	default:
		return 0, fmt.Errorf("unknown layer %q (expected normal, fn, or dual)", s)
	}
}

// HIDOrder returns the sorted HID codes addressed by layer.
func (l MappingLayer) HIDOrder() []byte {
	if l == LayerSecondActuation {
		return AnalogKeys
	}
	return MappableKeys
}

// BlankBinding returns the resting/unconfigured binding for hidCode on layer.
// On Normal layer, the hardware resting state is an explicit self-mapping
// (0x51 <hid> 00 00 00), NOT unbound (0x00).
func (l MappingLayer) BlankBinding(hidCode byte) Binding {
	if l == LayerNormal {
		return BindingKeyboard(hidCode)
	}
	return BindingUnbound()
}

// Binding function opcodes in 0x36 / 0xB6 and onboard flash profile slots.
const (
	FnUnbound        byte = 0x00
	FnMouseButton1   byte = 0x01
	FnMouseButton2   byte = 0x02
	FnMouseButton3   byte = 0x03
	FnMouseButton4   byte = 0x04
	FnMouseButton5   byte = 0x05
	FnMouseButton6   byte = 0x06
	FnMouseButton7   byte = 0x07
	FnMouseButton8   byte = 0x08
	FnCPI            byte = 0x30
	FnMouseWheelUp   byte = 0x31
	FnMouseWheelDown byte = 0x32
	FnMousePanLeft   byte = 0x33
	FnMousePanRight  byte = 0x34
	FnKeyboard       byte = 0x51
	FnConsumer       byte = 0x61
	FnFirmwareMeta   byte = 0x62 // built-in firmware Fn shortcut (preserve opaque!)
	FnMacro          byte = 0x71
	FnExternal       byte = 0x72
)

// Binding is a 5-byte key-mapping payload (function + 4 code bytes).
type Binding struct {
	Function byte
	Codes    [4]byte
}

// BindingUnbound returns the empty/unbound binding (function 0x00).
func BindingUnbound() Binding { return Binding{Function: FnUnbound} }

// BindingDisabled silences a key completely (KEYBOARD with zero usages).
func BindingDisabled() Binding { return Binding{Function: FnKeyboard} }

// BindingKeyboard emits up to 4 simultaneous HID usages (modifiers placed first).
func BindingKeyboard(usages ...byte) Binding {
	var mods, keys []byte
	seen := make(map[byte]bool, len(usages))
	for _, u := range usages {
		if u == 0 || seen[u] {
			continue
		}
		seen[u] = true
		if u >= 0xE0 && u <= 0xE7 {
			mods = append(mods, u)
		} else {
			keys = append(keys, u)
		}
	}
	// Preserve non-modifier keys first if total > 4 so chords never lose the primary key.
	if len(keys) > 4 {
		keys = keys[:4]
	}
	if maxMods := 4 - len(keys); len(mods) > maxMods {
		mods = mods[:maxMods]
	}
	b := Binding{Function: FnKeyboard}
	pos := 0
	for _, m := range mods {
		b.Codes[pos] = m
		pos++
	}
	for _, k := range keys {
		b.Codes[pos] = k
		pos++
	}
	return b
}

// BindingConsumer encodes a HID Consumer-page usage as little-endian uint16.
func BindingConsumer(usage uint16) Binding {
	b := Binding{Function: FnConsumer}
	binary.LittleEndian.PutUint16(b.Codes[:2], usage)
	return b
}

// BindingMouseButton encodes mouse button 1..8.
func BindingMouseButton(btn int) Binding {
	if btn < 1 {
		btn = 1
	}
	if btn > 8 {
		btn = 8
	}
	return Binding{Function: byte(btn)}
}

// IsUnbound reports function == 0x00.
func (b Binding) IsUnbound() bool { return b.Function == FnUnbound }

// IsDisabled reports KEYBOARD with zero usages.
func (b Binding) IsDisabled() bool {
	return b.Function == FnKeyboard && b.Codes == [4]byte{}
}

// IsBlankFor reports whether b is equivalent to the resting state of hidCode on layer.
// On Meta and Second-Actuation layers, untouched factory flash slots use 0x51 [0,0,0,0]
// ("soft-unbound") interchangeably with 0x00.
func (b Binding) IsBlankFor(layer MappingLayer, hidCode byte) bool {
	if b.IsUnbound() {
		return true
	}
	if layer == LayerNormal && b.Function == FnKeyboard {
		return b == BindingKeyboard(hidCode)
	}
	if (layer == LayerMeta || layer == LayerSecondActuation) && b.IsDisabled() {
		return true
	}
	return false
}

var consumerNames = map[uint16]string{
	0x00CD: "Play/Pause",
	0x00B5: "Next Track",
	0x00B6: "Prev Track",
	0x00B7: "Stop",
	0x00E2: "Mute",
	0x00E9: "Vol Up",
	0x00EA: "Vol Down",
	0x0192: "Calculator",
	0x0196: "Browser",
	0x0223: "Browser Home",
	0x0224: "Browser Back",
	0x0225: "Browser Fwd",
}

var consumerByAlias = map[string]uint16{
	"play":       0x00CD,
	"playpause":  0x00CD,
	"pause":      0x00CD,
	"next":       0x00B5,
	"prev":       0x00B6,
	"previous":   0x00B6,
	"stop":       0x00B7,
	"mute":       0x00E2,
	"volup":      0x00E9,
	"vol+":       0x00E9,
	"voldown":    0x00EA,
	"vol-":       0x00EA,
	"calc":       0x0192,
	"calculator": 0x0192,
	"browser":    0x0196,
	"home":       0x0223,
	"back":       0x0224,
	"forward":    0x0225,
}

// Summary formats a concise human-readable description of the binding.
func (b Binding) Summary() string {
	switch b.Function {
	case FnUnbound:
		return "Unbound"
	case FnKeyboard:
		var parts []string
		for _, u := range b.Codes {
			if u != 0 {
				parts = append(parts, KeyName(u))
			}
		}
		if len(parts) == 0 {
			return "Disabled"
		}
		return strings.Join(parts, " + ")
	case FnConsumer:
		usage := binary.LittleEndian.Uint16(b.Codes[:2])
		if name, ok := consumerNames[usage]; ok {
			return "Media: " + name
		}
		return fmt.Sprintf("Consumer 0x%04X", usage)
	case FnFirmwareMeta:
		return firmwareMetaName(b.Codes[0], b.Codes[1])
	case FnMacro:
		return fmt.Sprintf("Macro #%d", b.Codes[0])
	case FnExternal:
		return fmt.Sprintf("Host Action %d", binary.LittleEndian.Uint16(b.Codes[:2]))
	case FnMouseButton1:
		return "Mouse Left"
	case FnMouseButton2:
		return "Mouse Right"
	case FnMouseButton3:
		return "Mouse Middle"
	case FnMouseButton4, FnMouseButton5, FnMouseButton6, FnMouseButton7, FnMouseButton8:
		return fmt.Sprintf("Mouse Btn %d", b.Function)
	case FnMouseWheelUp:
		return "Mouse Wheel Up"
	case FnMouseWheelDown:
		return "Mouse Wheel Down"
	case FnMousePanLeft:
		return "Mouse Pan Left"
	case FnMousePanRight:
		return "Mouse Pan Right"
	default:
		return fmt.Sprintf("Fn 0x%02X (%02X %02X %02X %02X)", b.Function, b.Codes[0], b.Codes[1], b.Codes[2], b.Codes[3])
	}
}

func firmwareMetaName(id, page byte) string {
	switch {
	case id == 1 && page == 0:
		return "FW: Profile Switch"
	case id == 2 && page == 1:
		return "FW: Macro Record"
	case id == 3 && page == 1:
		return "FW: Brightness -"
	case id == 4 && page == 1:
		return "FW: Brightness +"
	case id == 5 && page == 0:
		return "FW: Win Lock"
	case id == 6 && page == 0:
		return "FW: Actuation -"
	case id == 7 && page == 0:
		return "FW: Actuation +"
	case id == 8 && page == 0:
		return "FW: Rapid Trigger"
	case id == 10 && page == 0:
		return "FW: Rapid Tap"
	case page != 0:
		return fmt.Sprintf("Firmware Fn %d.%d", page, id)
	default:
		return fmt.Sprintf("Firmware Fn %d", id)
	}
}

// ParseBindingSpec parses a user-friendly binding target such as:
//   - "esc", "ctrl+a", "ctrl+shift+esc", "alt+f4"
//   - "disabled" / "none" (key produces nothing)
//   - "unbound" / "default" (returns layer blank via caller)
//   - "media:play", "media:mute", "media:volup", "media:voldown", "media:next", "media:prev"
//   - "mouse:left", "mouse:right", "mouse:middle", "mouse:4", "mouse:wheelup", "mouse:wheeldown"
func ParseBindingSpec(spec string) (Binding, error) {
	norm := strings.ToLower(strings.TrimSpace(spec))
	switch norm {
	case "", "unbound":
		return BindingUnbound(), nil
	case "disabled", "disable", "none", "off":
		return BindingDisabled(), nil
	}

	if strings.HasPrefix(norm, "media:") || strings.HasPrefix(norm, "consumer:") {
		_, rhs, _ := strings.Cut(norm, ":")
		if u, ok := consumerByAlias[rhs]; ok {
			return BindingConsumer(u), nil
		}
		if strings.HasPrefix(rhs, "0x") {
			v, err := strconv.ParseUint(rhs[2:], 16, 16)
			if err == nil {
				return BindingConsumer(uint16(v)), nil
			}
		}
		return Binding{}, fmt.Errorf("unknown media action %q (try play, next, prev, mute, volup, voldown)", rhs)
	}

	if strings.HasPrefix(norm, "mouse:") {
		_, rhs, _ := strings.Cut(norm, ":")
		switch rhs {
		case "left", "1", "lmb":
			return BindingMouseButton(1), nil
		case "right", "2", "rmb":
			return BindingMouseButton(2), nil
		case "middle", "3", "mmb":
			return BindingMouseButton(3), nil
		case "4", "back":
			return BindingMouseButton(4), nil
		case "5", "forward":
			return BindingMouseButton(5), nil
		case "6", "7", "8":
			n, _ := strconv.Atoi(rhs)
			return BindingMouseButton(n), nil
		case "wheelup", "scrollup":
			return Binding{Function: FnMouseWheelUp}, nil
		case "wheeldown", "scrolldown":
			return Binding{Function: FnMouseWheelDown}, nil
		case "panleft":
			return Binding{Function: FnMousePanLeft}, nil
		case "panright":
			return Binding{Function: FnMousePanRight}, nil
		default:
			return Binding{}, fmt.Errorf("unknown mouse action %q (try left, right, middle, 4, 5, wheelup, wheeldown)", rhs)
		}
	}

	// Keyboard single key or '+'-separated chord (e.g. "ctrl+shift+esc").
	tokens := strings.Split(norm, "+")
	usages := make([]byte, 0, len(tokens))
	for _, tok := range tokens {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		code, err := ParseKeyHID(tok)
		if err != nil {
			return Binding{}, fmt.Errorf("invalid key %q in binding %q", tok, spec)
		}
		usages = append(usages, code)
	}
	if len(usages) == 0 {
		return Binding{}, fmt.Errorf("empty binding %q", spec)
	}
	return BindingKeyboard(usages...), nil
}

// BuildMetaHighlightMask builds the 32-byte Fn-bound key bitmask (command 0x3C
// and onboard profile offset 40). Bit (hid & 7) of byte (hid / 8).
func BuildMetaHighlightMask(metaBindings map[byte]Binding) [32]byte {
	var mask [32]byte
	for hidCode, b := range metaBindings {
		if b.IsUnbound() || b.IsDisabled() {
			continue
		}
		byteIdx := int(hidCode) / 8
		if byteIdx < len(mask) {
			mask[byteIdx] |= 1 << (hidCode & 7)
		}
	}
	return mask
}

// BuildReadMappingsRequest builds the 645-byte Feature request (0xB6) asking
// the keyboard for all keys in layer (<= 91 keys, always fits in 1 report).
func BuildReadMappingsRequest(layer MappingLayer) []byte {
	order := layer.HIDOrder()
	rep := make([]byte, FeatureReportSize)
	rep[0] = ReportID
	rep[1] = cmdReadMappings
	rep[2] = byte(layer)
	rep[3] = byte(len(order))

	off := 4
	for _, code := range order {
		rep[off] = code
		off += 6
	}
	return rep
}

// ParseReadMappingsReply parses a 645-byte Feature reply for 0xB6.
// Wire layout: [0x00 ReportID][0xB6][err][layer][count][ (hid, fn, kc0..kc3) x count ].
func ParseReadMappingsReply(reply []byte, layer MappingLayer, expectedCount int) (map[byte]Binding, error) {
	if len(reply) < 5 {
		return nil, fmt.Errorf("short 0xB6 reply (%d bytes)", len(reply))
	}
	if reply[1] != cmdReadMappings {
		return nil, fmt.Errorf("unexpected 0xB6 reply opcode 0x%02X", reply[1])
	}
	if reply[2] != 0x00 {
		return nil, fmt.Errorf("0xB6 returned firmware error 0x%02X", reply[2])
	}
	if reply[3] != byte(layer) {
		return nil, fmt.Errorf("0xB6 layer mismatch: got 0x%02X, want 0x%02X", reply[3], byte(layer))
	}
	count := int(reply[4])
	if count != expectedCount {
		return nil, fmt.Errorf("0xB6 count mismatch: got %d, want %d", count, expectedCount)
	}
	if len(reply) < 5+count*6 {
		return nil, fmt.Errorf("0xB6 reply truncated for %d blocks", count)
	}

	out := make(map[byte]Binding, count)
	for i := 0; i < count; i++ {
		off := 5 + i*6
		hidCode := reply[off]
		if hidCode == 0 {
			continue
		}
		var b Binding
		b.Function = reply[off+1]
		copy(b.Codes[:], reply[off+2:off+6])
		out[hidCode] = b
	}
	return out, nil
}

// BuildWriteMappingsReport builds the 645-byte Feature report (0x36) containing
// the complete key table for layer. Keys absent from bindings get layer.BlankBinding.
func BuildWriteMappingsReport(layer MappingLayer, bindings map[byte]Binding) []byte {
	order := layer.HIDOrder()
	rep := make([]byte, FeatureReportSize)
	rep[0] = ReportID
	rep[1] = cmdWriteMappings
	rep[2] = byte(layer)
	rep[3] = byte(len(order))

	off := 4
	for _, code := range order {
		b, ok := bindings[code]
		if !ok {
			b = layer.BlankBinding(code)
		}
		rep[off] = code
		rep[off+1] = b.Function
		copy(rep[off+2:off+6], b.Codes[:])
		off += 6
	}
	return rep
}

// ReadMappings reads the complete live RAM key bindings for layer via Feature 0xB6.
func (k *Keyboard) ReadMappings(layer MappingLayer) (map[byte]Binding, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	req := BuildReadMappingsRequest(layer)
	expected := len(layer.HIDOrder())
	reply := make([]byte, FeatureReportSize)

	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if err := k.tr.SetFeature(req); err != nil {
			lastErr = fmt.Errorf("0xB6 SetFeature: %w", err)
			time.Sleep(mappingReadPacing)
			continue
		}
		time.Sleep(mappingReadPacing)

		clear(reply)
		reply[0] = ReportID
		if err := k.tr.GetFeature(reply); err != nil {
			lastErr = fmt.Errorf("0xB6 GetFeature: %w", err)
			continue
		}
		parsed, err := ParseReadMappingsReply(reply, layer, expected)
		if err != nil {
			lastErr = err
			continue
		}
		return parsed, nil
	}
	return nil, lastErr
}

// WriteMappings writes a complete key-binding layer to keyboard RAM via Feature 0x36.
// For LayerMeta, it also updates the 32-byte Fn highlight mask via Output 0x3C.
func (k *Keyboard) WriteMappings(layer MappingLayer, bindings map[byte]Binding) error {
	k.mu.Lock()
	defer k.mu.Unlock()

	rep := BuildWriteMappingsReport(layer, bindings)
	if err := k.tr.SetFeature(rep); err != nil {
		return fmt.Errorf("write %s mappings (0x36): %w", layer, err)
	}
	if layer == LayerMeta {
		mask := BuildMetaHighlightMask(bindings)
		payload := make([]byte, 1+len(mask))
		payload[0] = cmdMetaHighlight
		copy(payload[1:], mask[:])
		if err := k.writeOutputLocked(payload); err != nil {
			return fmt.Errorf("write Fn highlight mask (0x3C): %w", err)
		}
	}
	return nil
}

// SetMetaToggleKey selects which physical key activates the Fn/Meta layer in RAM (0x35).
func (k *Keyboard) SetMetaToggleKey(hidCode byte) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.writeOutputLocked([]byte{cmdMetaToggle, hidCode}); err != nil {
		return fmt.Errorf("set Fn trigger key (0x35): %w", err)
	}
	return nil
}
