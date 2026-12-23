package apex

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"time"

	"github.com/sourcekris/ggez/internal/oled"
)

const (
	ProfileSlotCount    = 5
	ProfileFSBase       = 0x80 // slots 0..4 => fs IDs 0x80..0x84
	ProfileChunkSize    = 500
	ProfileChunkCount   = 25 // 25 * 500 = 12,500 bytes read for a 12,324-byte image
	ProfileBodySize     = 12320
	ProfileImageSize    = 12324 // 12,320-byte body + 4-byte STM32 CRC-32 LE
	ExpectedSchema      = 3
	ExpectedDevSchema   = 8
	cmdReadProfileChunk = 0x83

	// Firmware requires a brief settling window between SetFeature(83 01 ...)
	// and GetFeature; reading immediately can zero the first 64 bytes.
	profileReadPacing = 10 * time.Millisecond
)

// Onboard profile byte offsets (schema 3 / device schema 8, firmware >= 1.19.0).
// Protocol reference: Apex Control (github.com/Rikearon/apex-control), CC BY 4.0.
const (
	offProfileSchema      = 0     // u32 LE == 3
	offProfileName        = 4     // 24 bytes ASCII zero-padded
	offOnboardLighting    = 28    // 48 bytes
	offFnHighlightMask    = 40    // 32 bytes
	offMetaKey            = 76    // u32 LE (factory 0xF0)
	offNormalMappings     = 80    // 100 slots x 5 bytes
	offMetaMappings       = 580   // 100 slots x 5 bytes
	offDeviceSchema       = 1080  // u32 LE == 8
	offPrimaryActH        = 1084  // 70 bytes
	offPrimaryActL        = 1154  // 70 bytes
	offZoneLevels         = 1224  // 3 x u32 LE
	offZoneSubscriptions  = 1236  // 70 bytes
	offSecondActH         = 1306  // 70 bytes
	offSecondActL         = 1376  // 70 bytes
	offReleaseMode        = 1446  // 70 bytes
	offRTSensitivity      = 1516  // 70 bytes
	offProtectionDuration = 1586  // u32 LE (factory 500 ms)
	offProtectionDistance = 1590  // 70 bytes (factory 20)
	offSecondMappings     = 1660  // 70 slots x 5 bytes
	offProfileOLED        = 2010  // 640 bytes SSD1306 page-major
	offRapidTap           = 2650  // 10 x 5-byte pairs + 1 enable byte at 2700
	offRapidTapEnable     = 2700  // 1 byte
	offMacroEvents        = 2704  // 9,600 bytes opaque
	offProfileGUID        = 12304 // 16 bytes
	offProfileCRC         = 12320 // u32 LE STM32 CRC-32 over 0..12320
)

// KeyBinding represents a 5-byte onboard key mapping entry (function + 4 codes).
type KeyBinding struct {
	Function byte
	Codes    [4]byte
}

// OnboardProfile holds a decoded 12,324-byte onboard flash profile alongside
// its exact raw bytes for bit-exact backup and read-modify-write safety.
type OnboardProfile struct {
	Slot                 uint8
	Raw                  [ProfileImageSize]byte
	Schema               uint32
	DeviceSchema         uint32
	Name                 string
	MetaToggleHID        byte
	PrimaryActuation     map[byte]int
	SecondActuation      map[byte]int
	ReleaseModes         map[byte]ReleaseMode
	RTSensitivity        map[byte]uint8
	ProtectionDurationMS uint32
	ProtectionDistance   map[byte]uint8
	OLEDPacked           [oled.PackedSize]byte
	RapidTapEnabled      bool
	RapidTapPairs        []RapidTapPair
	GUID                 [16]byte
	StoredCRC            uint32
	ComputedCRC          uint32

	NormalCustomCount int // keys remapped away from factory self-mapping
	MetaFnActionCount int // built-in 0x62 firmware Fn shortcuts preserved
	MetaCustomCount   int // non-empty, non-0x62 Fn layer bindings
	SecondBindCount   int // non-empty dual-actuation layer bindings
}

// ValidCRC reports whether the stored CRC-32 matches the computed STM32 CRC-32.
func (p *OnboardProfile) ValidCRC() bool {
	return p.StoredCRC == p.ComputedCRC
}

// Valid reports whether schemas and STM32 CRC-32 all match firmware >= 1.19.0 expectations.
func (p *OnboardProfile) Valid() bool {
	return p.Schema == ExpectedSchema && p.DeviceSchema == ExpectedDevSchema && p.ValidCRC()
}

// OLEDBitmap unpacks the stored 640-byte SSD1306 bitmap into a 128x40 Bitmap.
func (p *OnboardProfile) OLEDBitmap() *oled.Bitmap {
	bmp, err := oled.UnpackSSD1306(p.OLEDPacked[:])
	if err != nil {
		return oled.New()
	}
	return bmp
}

// ActuationSummary returns a concise string like "1.8mm" or "0.4-1.8mm".
func (p *OnboardProfile) ActuationSummary() string {
	minLvl, maxLvl := MaxActuationLevel, MinActuationLevel
	count := 0
	for _, code := range AnalogKeys {
		if lvl, ok := p.PrimaryActuation[code]; ok && lvl > 0 {
			if lvl < minLvl {
				minLvl = lvl
			}
			if lvl > maxLvl {
				maxLvl = lvl
			}
			count++
		}
	}
	if count == 0 {
		return "n/a"
	}
	if minLvl == maxLvl {
		return fmt.Sprintf("%.1fmm", MMFromLevel(minLvl))
	}
	return fmt.Sprintf("%.1f-%.1fmm", MMFromLevel(minLvl), MMFromLevel(maxLvl))
}

// RapidTriggerSummary returns a short human summary like "Off" or "0.2mm (4K)".
func (p *OnboardProfile) RapidTriggerSummary() string {
	rtCount := 0
	var firstSens uint8
	for _, code := range AnalogKeys {
		if p.ReleaseModes[code] == ReleaseModeRapidTrigger {
			rtCount++
			if firstSens == 0 {
				firstSens = p.RTSensitivity[code]
			}
		}
	}
	if rtCount == 0 {
		return "Off"
	}
	if firstSens == 0 {
		firstSens = DefaultRTSensitivity
	}
	scope := fmt.Sprintf("%dK", rtCount)
	if rtCount == len(AnalogKeys) {
		scope = "ALL"
	}
	return fmt.Sprintf("%.1fmm (%s)", float64(firstSens)/10.0, scope)
}

// RapidTapSummary returns a short human summary like "Off" or "A+D, W+S".
func (p *OnboardProfile) RapidTapSummary() string {
	if !p.RapidTapEnabled || len(p.RapidTapPairs) == 0 {
		return "Off"
	}
	parts := make([]string, 0, len(p.RapidTapPairs))
	for _, pair := range p.RapidTapPairs {
		s := KeyName(pair.HID1) + "+" + KeyName(pair.HID2)
		if pair.ReportBoth {
			s += "*"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, ", ")
}

// STM32CRC32 computes the STM32 hardware CRC-32 (polynomial 0x04C11DB7,
// init 0xFFFFFFFF, no reflection, no final XOR) fed 32-bit little-endian words.
// len(data) must be a multiple of 4 (12,320 bytes for a profile body).
func STM32CRC32(data []byte) uint32 {
	crc := uint32(0xFFFFFFFF)
	n := len(data) &^ 3
	for i := 0; i < n; i += 4 {
		word := binary.LittleEndian.Uint32(data[i : i+4])
		crc ^= word
		for bit := 0; bit < 32; bit++ {
			if (crc & 0x80000000) != 0 {
				crc = (crc << 1) ^ 0x04C11DB7
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// ParseOnboardProfile decodes a 12,324-byte onboard profile image.
// Even if the CRC or schema does not match, the partially decoded struct is
// returned alongside an error so callers can inspect diagnostics safely.
func ParseOnboardProfile(slot uint8, data []byte) (*OnboardProfile, error) {
	if len(data) != ProfileImageSize {
		return nil, fmt.Errorf("profile image length %d, want %d", len(data), ProfileImageSize)
	}

	p := &OnboardProfile{
		Slot:               slot,
		PrimaryActuation:   make(map[byte]int, len(AnalogKeys)),
		SecondActuation:    make(map[byte]int),
		ReleaseModes:       make(map[byte]ReleaseMode, len(AnalogKeys)),
		RTSensitivity:      make(map[byte]uint8, len(AnalogKeys)),
		ProtectionDistance: make(map[byte]uint8, len(AnalogKeys)),
	}
	copy(p.Raw[:], data)

	p.Schema = binary.LittleEndian.Uint32(data[offProfileSchema : offProfileSchema+4])
	p.DeviceSchema = binary.LittleEndian.Uint32(data[offDeviceSchema : offDeviceSchema+4])
	p.StoredCRC = binary.LittleEndian.Uint32(data[offProfileCRC : offProfileCRC+4])
	p.ComputedCRC = STM32CRC32(data[:ProfileBodySize])

	nameRaw := data[offProfileName : offProfileName+24]
	if idx := bytes.IndexByte(nameRaw, 0); idx >= 0 {
		nameRaw = nameRaw[:idx]
	}
	p.Name = strings.TrimSpace(string(nameRaw))
	p.MetaToggleHID = byte(binary.LittleEndian.Uint32(data[offMetaKey : offMetaKey+4]))
	p.ProtectionDurationMS = binary.LittleEndian.Uint32(data[offProtectionDuration : offProtectionDuration+4])

	// Decode 70 firmware analog slots via DeviceKeyIndexToHID.
	for i := 0; i < NumFirmwareAnalogSlots; i++ {
		hidCode := DeviceKeyIndexToHID[i]
		if hidCode == 0 {
			continue
		}
		if lvl, ok := LevelFromHL(data[offPrimaryActH+i], data[offPrimaryActL+i]); ok {
			p.PrimaryActuation[hidCode] = lvl
		}
		if lvl, ok := LevelFromHL(data[offSecondActH+i], data[offSecondActL+i]); ok {
			p.SecondActuation[hidCode] = lvl
		}
		p.ReleaseModes[hidCode] = ReleaseMode(data[offReleaseMode+i])
		p.RTSensitivity[hidCode] = data[offRTSensitivity+i]
		p.ProtectionDistance[hidCode] = data[offProtectionDistance+i]
	}

	// Count remaps and preserved firmware Fn actions across all 100 slots.
	for i, hidCode := range DeviceKeyIndexToHID {
		if hidCode == 0 {
			continue
		}
		// Normal layer: factory resting state is [0x51, hidCode, 0, 0, 0].
		nOff := offNormalMappings + i*5
		nFn, nK0 := data[nOff], data[nOff+1]
		if !isIgnoredMediaHID(hidCode) {
			if !(nFn == 0x51 && nK0 == hidCode && data[nOff+2] == 0 && data[nOff+3] == 0 && data[nOff+4] == 0) {
				p.NormalCustomCount++
			}
		}
		// Meta (Fn) layer: 0x62 = built-in firmware action; 0x00 or soft-unbound
		// (0x51 00 00 00 00 on untouched factory slots) = blank.
		if !isIgnoredMediaHID(hidCode) {
			mOff := offMetaMappings + i*5
			mFn := data[mOff]
			mSoftUnbound := mFn == FnKeyboard && data[mOff+1] == 0 && data[mOff+2] == 0 && data[mOff+3] == 0 && data[mOff+4] == 0
			switch {
			case mFn == 0x00 || mSoftUnbound:
			case mFn == 0x62:
				p.MetaFnActionCount++
			default:
				p.MetaCustomCount++
			}
		}
		// Second actuation bindings (first 70 slots only).
		if i < NumFirmwareAnalogSlots {
			sOff := offSecondMappings + i*5
			sFn := data[sOff]
			sSoftUnbound := sFn == FnKeyboard && data[sOff+1] == 0 && data[sOff+2] == 0 && data[sOff+3] == 0 && data[sOff+4] == 0
			if sFn != 0x00 && !sSoftUnbound {
				p.SecondBindCount++
			}
		}
	}

	copy(p.OLEDPacked[:], data[offProfileOLED:offProfileOLED+oled.PackedSize])

	// Rapid Tap / SOCD pairs (10 x 5-byte slots + enable byte at offset 2700).
	for slotIdx := 0; slotIdx < MaxRapidTapPairs; slotIdx++ {
		off := offRapidTap + slotIdx*5
		h1, h2 := data[off], data[off+1]
		if h1 == 0 || h2 == 0 {
			continue
		}
		flags := data[off+2]
		p.RapidTapPairs = append(p.RapidTapPairs, RapidTapPair{
			HID1:       h1,
			HID2:       h2,
			Mode:       flags & 0x7F,
			ReportBoth: (flags & 0x80) != 0,
		})
	}
	p.RapidTapEnabled = data[offRapidTapEnable] != 0 && len(p.RapidTapPairs) > 0

	copy(p.GUID[:], data[offProfileGUID:offProfileGUID+16])

	if p.Schema != ExpectedSchema {
		return p, fmt.Errorf("unexpected profile schema %d (want %d)", p.Schema, ExpectedSchema)
	}
	if p.DeviceSchema != ExpectedDevSchema {
		return p, fmt.Errorf("unexpected device schema %d (want %d)", p.DeviceSchema, ExpectedDevSchema)
	}
	if !p.ValidCRC() {
		return p, fmt.Errorf("STM32 CRC-32 mismatch: stored 0x%08X != computed 0x%08X", p.StoredCRC, p.ComputedCRC)
	}
	return p, nil
}

func isIgnoredMediaHID(code byte) bool {
	switch code {
	case 241, 245, 246, 247, 254, 255:
		return true
	default:
		return false
	}
}

// BuildProfileReadChunkRequest builds a 645-byte Feature report requesting a
// 500-byte chunk from onboard flash slot (0..4) at byte offset.
func BuildProfileReadChunkRequest(slot uint8, offset uint32) []byte {
	rep := make([]byte, FeatureReportSize)
	rep[0] = ReportID
	rep[1] = cmdReadProfileChunk
	rep[2] = 0x01
	rep[3] = byte(ProfileFSBase + slot)
	binary.LittleEndian.PutUint16(rep[4:6], ProfileChunkSize)
	binary.LittleEndian.PutUint32(rep[6:10], offset)
	return rep
}

// ReadOnboardProfile reads a complete 12,324-byte onboard profile from flash
// slot (0..4 = Config 1..5), verifies its schemas and STM32 CRC-32, and decodes it.
// This operation is 100% read-only.
func (k *Keyboard) ReadOnboardProfile(slot uint8) (*OnboardProfile, error) {
	if slot > MaxProfileSlot {
		return nil, fmt.Errorf("invalid profile slot %d (must be 0..%d)", slot, MaxProfileSlot)
	}

	k.mu.Lock()
	defer k.mu.Unlock()

	raw := make([]byte, ProfileChunkCount*ProfileChunkSize)
	reply := make([]byte, FeatureReportSize)

	for chunk := 0; chunk < ProfileChunkCount; chunk++ {
		offset := uint32(chunk * ProfileChunkSize)
		req := BuildProfileReadChunkRequest(slot, offset)

		var chunkErr error
		for attempt := 0; attempt < 3; attempt++ {
			if err := k.tr.SetFeature(req); err != nil {
				chunkErr = fmt.Errorf("slot %d chunk %d SetFeature: %w", slot, chunk, err)
				time.Sleep(profileReadPacing)
				continue
			}
			// Wait for firmware to populate the Feature read buffer.
			time.Sleep(profileReadPacing)

			clear(reply)
			reply[0] = ReportID
			if err := k.tr.GetFeature(reply); err != nil {
				chunkErr = fmt.Errorf("slot %d chunk %d GetFeature: %w", slot, chunk, err)
				continue
			}
			// Wire reply layout: [0x00 ReportID][0x83][err][500 chunk bytes...]
			if reply[1] != cmdReadProfileChunk {
				chunkErr = fmt.Errorf("slot %d chunk %d unexpected header 0x%02X", slot, chunk, reply[1])
				continue
			}
			// Note: firmware returns err=0x00 for chunks 0..23 and 0xFF on the final EOF-straddling chunk 24.
			if reply[2] != 0x00 && !(chunk == ProfileChunkCount-1 && reply[2] == 0xFF) {
				chunkErr = fmt.Errorf("slot %d chunk %d firmware error 0x%02X", slot, chunk, reply[2])
				continue
			}

			copy(raw[offset:offset+ProfileChunkSize], reply[3:3+ProfileChunkSize])
			chunkErr = nil
			break
		}
		if chunkErr != nil {
			return nil, chunkErr
		}
	}

	return ParseOnboardProfile(slot, raw[:ProfileImageSize])
}
