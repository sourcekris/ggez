// Package barracuda implements native USB HID control for the Razer Barracuda X
// (2022) wireless gaming headset over its 2.4 GHz USB-C receiver (both YS-Tech
// 1532:0550 and Macronix 1532:0552 bridge variants).
//
// The dongle bridges 64-byte vendor HID reports (UsagePage 0xFF00) to the
// headset's Airoha MCU using RACE/PA frames ("PA" 50 41 out, "PI" 50 49 back).
// Each remote conversation temporarily switches the dongle's diagnostic route
// to the headset (family 0x0E, E1 01), executes customer-data (family 0x08) or
// OTA telemetry (family 0x06) queries, and always restores local routing (E1 00).
package barracuda

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
)

const (
	VendorID        uint16 = 0x1532
	PIDYSTech       uint16 = 0x0550 // Barracuda X (2022) YS-Tech bridge
	PIDMacronix     uint16 = 0x0552 // Barracuda X (2022) Macronix bridge
	VendorUsagePage uint16 = 0xFF00

	ReportLen = 64

	ReportIDMacronix byte = 0x01
	ReportIDYSTech   byte = 0x02

	// Bridge outer opcodes.
	opMacronixAppMode byte = 0x40
	opTunnel          byte = 0x80

	// Airoha RACE/PA message groups.
	groupAck          byte = 0x01
	groupOTA          byte = 0x06
	groupMMI          byte = 0x07
	groupCustomerData byte = 0x08
	groupLink         byte = 0x0E

	// Airoha link/route selectors (group 0x0E).
	linkGetRoute  byte = 0xE0
	linkSetRoute  byte = 0xE1
	linkGetStatus byte = 0xE3

	// Airoha OTA telemetry selectors (group 0x06).
	otaGetBattery byte = 0x31
	otaGetRSSI    byte = 0x32

	// Airoha customer-data GET selectors (group 0x08); SET = GET | 0x80.
	cmdVersion    byte = 0x02
	cmdEQPreset   byte = 0x13
	cmdGamingMode byte = 0x14
	cmdCustomEQ   byte = 0x15
	cmdLinkEvent  byte = 0x20
	cmdBatteryPct byte = 0x21
	cmdDND        byte = 0x27
	cmdCableState byte = 0x2A
	cmdStandby    byte = 0x2C

	// Customer-data operation types inside replies/events.
	custOpReply byte = 0x01
	custOpEvent byte = 0x02

	// EQ custom band bounds (wire 0..10 where 5 = flat 0 dB).
	EQBandCount = 10
	EQMinGain   = -5
	EQMaxGain   = 5
	EQFlatRaw   = 5
)

// BridgeKind identifies which USB-to-Airoha bridge chip is inside the dongle.
type BridgeKind uint8

const (
	BridgeYSTech BridgeKind = iota + 1
	BridgeMacronix
)

// Name returns a human-readable bridge label.
func (b BridgeKind) Name() string {
	switch b {
	case BridgeYSTech:
		return "YS-Tech"
	case BridgeMacronix:
		return "Macronix"
	default:
		return "Unknown"
	}
}

// ReportID returns the vendor collection HID report ID for this bridge.
func (b BridgeKind) ReportID() byte {
	if b == BridgeMacronix {
		return ReportIDMacronix
	}
	return ReportIDYSTech
}

// EQPreset identifies one of the Barracuda X's onboard equalizer presets.
type EQPreset byte

const (
	EQDefault EQPreset = 0x00
	EQGame    EQPreset = 0x07
	EQMusic   EQPreset = 0x08
	EQMovie   EQPreset = 0x09
	EQCustom  EQPreset = 0xFF
)

// AllEQPresets lists every valid equalizer preset in UI display order.
var AllEQPresets = []EQPreset{
	EQDefault,
	EQGame,
	EQMusic,
	EQMovie,
	EQCustom,
}

// String returns the human-readable name of an EQ preset.
func (p EQPreset) String() string {
	switch p {
	case EQDefault:
		return "Default"
	case EQGame:
		return "Game"
	case EQMusic:
		return "Music"
	case EQMovie:
		return "Movie"
	case EQCustom:
		return "Custom"
	default:
		return fmt.Sprintf("Unknown (0x%02X)", byte(p))
	}
}

// IsValid reports whether p is a valid Barracuda X EQ preset ID.
func (p EQPreset) IsValid() bool {
	switch p {
	case EQDefault, EQGame, EQMusic, EQMovie, EQCustom:
		return true
	default:
		return false
	}
}

// ParseEQPreset parses a preset name (e.g. "default", "game", "music", "movie", "custom").
func ParseEQPreset(s string) (EQPreset, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "default", "flat", "balanced":
		return EQDefault, true
	case "game", "gaming":
		return EQGame, true
	case "music":
		return EQMusic, true
	case "movie", "movies", "cinema":
		return EQMovie, true
	case "custom":
		return EQCustom, true
	default:
		return 0, false
	}
}

// EQBandLabels are the 10 center frequencies of the Barracuda X graphic EQ (Hz).
var EQBandLabels = [EQBandCount]string{
	"31", "63", "125", "250", "500", "1k", "2k", "4k", "8k", "16k",
}

// ValidStandbyMinutes lists every auto-standby timeout accepted by the headset (0 = Never).
var ValidStandbyMinutes = []uint8{0, 5, 15, 30, 45, 60}

// IsValidStandby reports whether min is one of the headset's accepted standby durations.
func IsValidStandby(min uint8) bool {
	for _, v := range ValidStandbyMinutes {
		if v == min {
			return true
		}
	}
	return false
}

// FormatStandby returns a concise label such as "Never" or "15 min".
func FormatStandby(min uint8) string {
	if min == 0 {
		return "Never"
	}
	return fmt.Sprintf("%d min", min)
}

// CRC16XMODEM computes CRC-16/XMODEM (polynomial 0x1021, init 0x0000).
func CRC16XMODEM(data []byte) uint16 {
	var crc uint16
	for _, b := range data {
		crc ^= uint16(b) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = (crc << 1) ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// BuildRACEPayload encodes an Airoha RACE/PA command: 50 41 <group> <seq> <body...>.
func BuildRACEPayload(group, seq byte, body []byte) []byte {
	out := make([]byte, 4+len(body))
	out[0] = 0x50
	out[1] = 0x41
	out[2] = group
	out[3] = seq
	copy(out[4:], body)
	return out
}

// BuildYSTechReport wraps an Airoha payload in a 64-byte YS-Tech HID output report:
// [0x02, 0x80, len, crcLo, crcHi, payload..., 0x00...].
// The CRC-16/XMODEM is computed over all 64 bytes with bytes [3..4] zeroed.
func BuildYSTechReport(payload []byte) ([ReportLen]byte, error) {
	var frame [ReportLen]byte
	if len(payload) == 0 || len(payload) > ReportLen-5 {
		return frame, fmt.Errorf("barracuda: YS-Tech payload length %d out of range [1..%d]", len(payload), ReportLen-5)
	}
	frame[0] = ReportIDYSTech
	frame[1] = opTunnel
	frame[2] = byte(len(payload))
	copy(frame[5:], payload)
	crc := CRC16XMODEM(frame[:])
	binary.LittleEndian.PutUint16(frame[3:5], crc)
	return frame, nil
}

// BuildMacronixReport wraps an Airoha payload in a 64-byte Macronix HID output report:
// [0x01, 0x80, len, payload..., 0x00...].
func BuildMacronixReport(payload []byte) ([ReportLen]byte, error) {
	var frame [ReportLen]byte
	if len(payload) == 0 || len(payload) > ReportLen-3 {
		return frame, fmt.Errorf("barracuda: Macronix payload length %d out of range [1..%d]", len(payload), ReportLen-3)
	}
	frame[0] = ReportIDMacronix
	frame[1] = opTunnel
	frame[2] = byte(len(payload))
	copy(frame[3:], payload)
	return frame, nil
}

// ExtractChunk returns the tunneled Airoha stream bytes carried by one HID input report.
// Returns nil for non-matching reports (such as consumer media keys).
func ExtractChunk(report []byte, bridge BridgeKind) []byte {
	switch bridge {
	case BridgeYSTech:
		if len(report) < 2 || report[0] != ReportIDYSTech {
			return nil
		}
		n := int(report[1])
		if n > len(report)-2 {
			n = len(report) - 2
		}
		if n <= 0 {
			return nil
		}
		return report[2 : 2+n]
	case BridgeMacronix:
		if len(report) < 3 || report[0] != ReportIDMacronix || report[1] != opTunnel {
			return nil
		}
		n := int(report[2])
		if n > len(report)-3 {
			n = len(report) - 3
		}
		if n <= 0 {
			return nil
		}
		return report[3 : 3+n]
	default:
		return nil
	}
}

// FrameStream reassembles Airoha "PI" (50 49) frames across one or more HID input reports.
// A single report may carry several back-to-back frames, and a single frame may span
// multiple reports (especially on Macronix bridges).
type FrameStream struct {
	buf []byte
}

// Reset discards any buffered partial bytes.
func (s *FrameStream) Reset() {
	s.buf = s.buf[:0]
}

// Feed appends stream bytes and returns every complete 50 49 frame found.
func (s *FrameStream) Feed(chunk []byte) [][]byte {
	if len(chunk) == 0 {
		return nil
	}
	s.buf = append(s.buf, chunk...)
	var out [][]byte
	for {
		idx := bytes.Index(s.buf, []byte{0x50, 0x49})
		if idx < 0 {
			// Retain a trailing 0x50 in case the 50 49 header was split across reports.
			if len(s.buf) > 0 && s.buf[len(s.buf)-1] == 0x50 {
				s.buf = append(s.buf[:0], 0x50)
			} else {
				s.buf = s.buf[:0]
			}
			return out
		}
		if idx > 0 {
			s.buf = append(s.buf[:0], s.buf[idx:]...)
		}
		if len(s.buf) < 10 {
			return out
		}
		payloadLen := int(binary.LittleEndian.Uint16(s.buf[8:10]))
		if payloadLen > 1024 {
			// Resynchronize past a spurious 50 49 pair.
			s.buf = append(s.buf[:0], s.buf[2:]...)
			continue
		}
		total := 10 + payloadLen
		if len(s.buf) < total {
			return out
		}
		frame := make([]byte, total)
		copy(frame, s.buf[:total])
		out = append(out, frame)
		s.buf = append(s.buf[:0], s.buf[total:]...)
	}
}

// UnsolicitedEvent represents a headset-initiated push notification (family 0x08 op 0x02
// or family 0x0E E3 link transition).
type UnsolicitedEvent struct {
	Kind  string // "link", "battery", "cable"
	Value int
}

// ParseUnsolicitedEvent extracts a known unsolicited event from a PI frame, if any.
func ParseUnsolicitedEvent(frame []byte) (UnsolicitedEvent, bool) {
	if len(frame) < 12 || frame[0] != 0x50 || frame[1] != 0x49 {
		return UnsolicitedEvent{}, false
	}
	if frame[2] == groupCustomerData && len(frame) >= 14 && frame[11] == custOpEvent && frame[12] == 0x01 {
		param, val := frame[10], frame[13]
		switch param {
		case cmdLinkEvent:
			if val <= 1 {
				return UnsolicitedEvent{Kind: "link", Value: int(val)}, true
			}
		case cmdBatteryPct:
			if val <= 100 {
				return UnsolicitedEvent{Kind: "battery", Value: int(val)}, true
			}
		case cmdCableState:
			if val <= 1 {
				return UnsolicitedEvent{Kind: "cable", Value: int(val)}, true
			}
		}
	}
	if frame[2] == groupLink && len(frame) >= 12 && frame[10] == linkGetStatus && frame[11] <= 1 {
		return UnsolicitedEvent{Kind: "link", Value: int(frame[11])}, true
	}
	return UnsolicitedEvent{}, false
}

// liIonCurve maps 0%, 10%, ..., 100% battery charge to resting Li-ion millivolts,
// used only as a fallback when direct percentage telemetry (0x21) is unavailable.
var liIonCurve = [...]int{3300, 3680, 3750, 3790, 3830, 3870, 3910, 3960, 4020, 4080, 4150}

// VoltageToPercent estimates battery percentage (0..100) from resting cell millivolts.
func VoltageToPercent(mv uint16) int {
	v := int(mv)
	if v <= liIonCurve[0] {
		return 0
	}
	for i := 1; i < len(liIonCurve); i++ {
		if v < liIonCurve[i] {
			return (i-1)*10 + (v-liIonCurve[i-1])*10/(liIonCurve[i]-liIonCurve[i-1])
		}
	}
	return 100
}

// ValidateCustomEQ checks that all 10 gain bands are within [EQMinGain, EQMaxGain] (-5..+5).
func ValidateCustomEQ(bands [EQBandCount]int8) error {
	for i, g := range bands {
		if g < EQMinGain || g > EQMaxGain {
			return fmt.Errorf("barracuda: EQ band %d (%s Hz) value %d out of range [%d..+%d]",
				i+1, EQBandLabels[i], g, EQMinGain, EQMaxGain)
		}
	}
	return nil
}

// EncodeCustomEQ converts user gain steps (-5..+5) to wire bytes (0..10, 5 = flat).
func EncodeCustomEQ(bands [EQBandCount]int8) ([]byte, error) {
	if err := ValidateCustomEQ(bands); err != nil {
		return nil, err
	}
	raw := make([]byte, EQBandCount)
	for i, g := range bands {
		raw[i] = byte(int(g) + EQFlatRaw)
	}
	return raw, nil
}

// DecodeCustomEQ converts 10 wire bytes (0..10) to signed gain steps (-5..+5).
func DecodeCustomEQ(raw []byte) ([EQBandCount]int8, error) {
	var out [EQBandCount]int8
	if len(raw) < EQBandCount {
		return out, fmt.Errorf("barracuda: custom EQ length %d < %d", len(raw), EQBandCount)
	}
	for i := 0; i < EQBandCount; i++ {
		if raw[i] > 10 {
			return out, fmt.Errorf("barracuda: custom EQ wire byte[%d]=%d > 10", i, raw[i])
		}
		out[i] = int8(int(raw[i]) - EQFlatRaw)
	}
	return out, nil
}
