package apex

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"time"

	"github.com/sourcekris/ggez/internal/oled"
)

const (
	cmdEraseProfileSlot    byte = 0x02
	cmdWriteProfileChunk   byte = 0x03
	cmdValidateProfileSlot byte = 0xB1

	profileEraseTimeout  = 6 * time.Second
	profileEraseSettle   = 200 * time.Millisecond
	profileWritePacing   = 15 * time.Millisecond
	profileValidateWait  = 2 * time.Second
)

// SetName updates the profile's 24-byte null-padded ASCII name (offset 4).
func (p *OnboardProfile) SetName(name string) {
	clear(p.Raw[offProfileName : offProfileName+24])
	if len(name) > 23 {
		name = name[:23]
	}
	copy(p.Raw[offProfileName:offProfileName+23], name)
	p.Name = name
}

// SetMetaToggleHID updates the Fn trigger key HID code (offset 76, u32 LE).
func (p *OnboardProfile) SetMetaToggleHID(hidCode byte) {
	binary.LittleEndian.PutUint32(p.Raw[offMetaKey:offMetaKey+4], uint32(hidCode))
	p.MetaToggleHID = hidCode
}

// SetPrimaryActuation patches primary OmniPoint actuation thresholds (offsets 1084/1154)
// for every analog key present in levels. Keys absent from levels stay unchanged.
func (p *OnboardProfile) SetPrimaryActuation(levels map[byte]int) {
	if p.PrimaryActuation == nil {
		p.PrimaryActuation = make(map[byte]int, len(AnalogKeys))
	}
	for i := 0; i < NumFirmwareAnalogSlots; i++ {
		code := DeviceKeyIndexToHID[i]
		if code == 0 {
			continue
		}
		if lvl, ok := levels[code]; ok && lvl > 0 {
			clamped := ClampLevel(lvl)
			h, l := HLForLevel(clamped)
			p.Raw[offPrimaryActH+i] = h
			p.Raw[offPrimaryActL+i] = l
			p.PrimaryActuation[code] = clamped
		}
	}
}

// SetSecondActuation patches secondary (dual) actuation thresholds (offsets 1306/1376).
// Value <= 0 disables the second actuation point for that key (0xFF, 0xFF).
func (p *OnboardProfile) SetSecondActuation(levels map[byte]int) {
	if p.SecondActuation == nil {
		p.SecondActuation = make(map[byte]int)
	}
	for i := 0; i < NumFirmwareAnalogSlots; i++ {
		code := DeviceKeyIndexToHID[i]
		if code == 0 {
			continue
		}
		lvl, ok := levels[code]
		if !ok {
			continue
		}
		if lvl <= 0 {
			p.Raw[offSecondActH+i] = 0xFF
			p.Raw[offSecondActL+i] = 0xFF
			delete(p.SecondActuation, code)
		} else {
			clamped := ClampLevel(lvl)
			h, l := HLForLevel(clamped)
			p.Raw[offSecondActH+i] = h
			p.Raw[offSecondActL+i] = l
			p.SecondActuation[code] = clamped
		}
	}
}

// SetReleaseModes patches per-key Rapid Trigger / release mode (offset 1446).
func (p *OnboardProfile) SetReleaseModes(modes map[byte]ReleaseMode) {
	if p.ReleaseModes == nil {
		p.ReleaseModes = make(map[byte]ReleaseMode, len(AnalogKeys))
	}
	for i := 0; i < NumFirmwareAnalogSlots; i++ {
		code := DeviceKeyIndexToHID[i]
		if code == 0 {
			continue
		}
		if m, ok := modes[code]; ok {
			p.Raw[offReleaseMode+i] = byte(m)
			p.ReleaseModes[code] = m
		}
	}
}

// SetRTSensitivity patches per-key Rapid Trigger sensitivity in 0.1 mm units (offset 1516).
func (p *OnboardProfile) SetRTSensitivity(sens map[byte]uint8) {
	if p.RTSensitivity == nil {
		p.RTSensitivity = make(map[byte]uint8, len(AnalogKeys))
	}
	for i := 0; i < NumFirmwareAnalogSlots; i++ {
		code := DeviceKeyIndexToHID[i]
		if code == 0 {
			continue
		}
		if s, ok := sens[code]; ok && s > 0 {
			c := clampSens(s)
			p.Raw[offRTSensitivity+i] = c
			p.RTSensitivity[code] = c
		}
	}
}

// SetProtection updates Protection Mode duration (ms, offset 1586) and optional
// per-key protection distance values (offset 1590, 70 analog slots).
func (p *OnboardProfile) SetProtection(durationMS uint32, dist map[byte]uint8) {
	if durationMS > 0 {
		binary.LittleEndian.PutUint32(p.Raw[offProtectionDuration:offProtectionDuration+4], durationMS)
		p.ProtectionDurationMS = durationMS
	}
	if dist != nil {
		if p.ProtectionDistance == nil {
			p.ProtectionDistance = make(map[byte]uint8, len(AnalogKeys))
		}
		for i := 0; i < NumFirmwareAnalogSlots; i++ {
			code := DeviceKeyIndexToHID[i]
			if code == 0 {
				continue
			}
			if d, ok := dist[code]; ok {
				p.Raw[offProtectionDistance+i] = d
				p.ProtectionDistance[code] = d
			}
		}
	}
}

// SetRapidTap updates Rapid Tap / SOCD pairs (offset 2650) and master switch (offset 2700).
func (p *OnboardProfile) SetRapidTap(enabled bool, pairs []RapidTapPair) {
	if len(pairs) > MaxRapidTapPairs {
		pairs = pairs[:MaxRapidTapPairs]
	}
	for slot := 0; slot < MaxRapidTapPairs; slot++ {
		off := offRapidTap + slot*5
		if slot < len(pairs) {
			pair := pairs[slot]
			flags := pair.Mode & 0x7F
			if pair.ReportBoth {
				flags |= 0x80
			}
			p.Raw[off] = pair.HID1
			p.Raw[off+1] = pair.HID2
			p.Raw[off+2] = flags
		} else {
			p.Raw[off] = 0
			p.Raw[off+1] = 0
			p.Raw[off+2] = 0
		}
		p.Raw[off+3] = 0
		p.Raw[off+4] = 0
	}
	if enabled && len(pairs) > 0 {
		p.Raw[offRapidTapEnable] = 1
		p.RapidTapEnabled = true
	} else {
		p.Raw[offRapidTapEnable] = 0
		p.RapidTapEnabled = false
	}
	p.RapidTapPairs = append([]RapidTapPair(nil), pairs...)
}

// SetOLED patches the stored 640-byte SSD1306 onboard OLED bitmap (offset 2010).
func (p *OnboardProfile) SetOLED(bmp *oled.Bitmap) {
	if bmp == nil {
		bmp = oled.New()
	}
	packed := bmp.PackSSD1306()
	copy(p.Raw[offProfileOLED:offProfileOLED+oled.PackedSize], packed[:])
	p.OLEDPacked = packed
}

// ReadBindings extracts all key bindings for layer directly from the profile image.
func (p *OnboardProfile) ReadBindings(layer MappingLayer) map[byte]Binding {
	var base, slots int
	switch layer {
	case LayerNormal:
		base, slots = offNormalMappings, len(DeviceKeyIndexToHID)
	case LayerMeta:
		base, slots = offMetaMappings, len(DeviceKeyIndexToHID)
	case LayerSecondActuation:
		base, slots = offSecondMappings, NumFirmwareAnalogSlots
	default:
		return nil
	}

	out := make(map[byte]Binding, slots)
	for i := 0; i < slots; i++ {
		code := DeviceKeyIndexToHID[i]
		if code == 0 || isIgnoredMediaHID(code) {
			continue
		}
		off := base + i*5
		var b Binding
		b.Function = p.Raw[off]
		copy(b.Codes[:], p.Raw[off+1:off+5])
		out[code] = b
	}
	return out
}

// SetBindings patches user-rebindable key bindings for layer inside the flash
// image while strictly preserving empty slots and the 6 hard-wired media/OLED slots.
// When layer == LayerMeta, the 32-byte Fn-highlight mask at offset 40 is updated too.
func (p *OnboardProfile) SetBindings(layer MappingLayer, bindings map[byte]Binding) {
	var base, slots int
	switch layer {
	case LayerNormal:
		base, slots = offNormalMappings, len(DeviceKeyIndexToHID)
	case LayerMeta:
		base, slots = offMetaMappings, len(DeviceKeyIndexToHID)
	case LayerSecondActuation:
		base, slots = offSecondMappings, NumFirmwareAnalogSlots
	default:
		return
	}

	for i := 0; i < slots; i++ {
		code := DeviceKeyIndexToHID[i]
		if code == 0 || isIgnoredMediaHID(code) {
			continue
		}
		if b, ok := bindings[code]; ok {
			off := base + i*5
			p.Raw[off] = b.Function
			copy(p.Raw[off+1:off+5], b.Codes[:])
		}
	}

	if layer == LayerMeta {
		allMeta := p.ReadBindings(LayerMeta)
		mask := BuildMetaHighlightMask(allMeta)
		copy(p.Raw[offFnHighlightMask:offFnHighlightMask+32], mask[:])
	}
}

// Seal recomputes and writes the trailing STM32 CRC-32 (offset 12320) and
// verifies that the resulting image passes schema and CRC validation.
func (p *OnboardProfile) Seal() error {
	crc := STM32CRC32(p.Raw[:ProfileBodySize])
	binary.LittleEndian.PutUint32(p.Raw[offProfileCRC:offProfileCRC+4], crc)
	p.StoredCRC = crc
	p.ComputedCRC = crc

	verified, err := ParseOnboardProfile(p.Slot, p.Raw[:])
	if err != nil {
		return fmt.Errorf("profile failed post-seal validation: %w", err)
	}
	*p = *verified
	return nil
}

// BuildProfileWriteChunkReports constructs all 25 645-byte Feature reports
// (0x03 0x01 <fs> <500 u16 LE> <offset u32 LE> <500 bytes>), padding bytes
// past 12,324 with 0xFF.
func BuildProfileWriteChunkReports(slot uint8, raw [ProfileImageSize]byte) [][]byte {
	padded := make([]byte, ProfileChunkCount*ProfileChunkSize)
	copy(padded, raw[:])
	for i := ProfileImageSize; i < len(padded); i++ {
		padded[i] = 0xFF
	}

	reports := make([][]byte, ProfileChunkCount)
	fs := byte(ProfileFSBase + slot)
	for chunk := 0; chunk < ProfileChunkCount; chunk++ {
		offset := uint32(chunk * ProfileChunkSize)
		rep := make([]byte, FeatureReportSize)
		rep[0] = ReportID
		rep[1] = cmdWriteProfileChunk
		rep[2] = 0x01
		rep[3] = fs
		binary.LittleEndian.PutUint16(rep[4:6], ProfileChunkSize)
		binary.LittleEndian.PutUint32(rep[6:10], offset)
		copy(rep[10:10+ProfileChunkSize], padded[offset:offset+ProfileChunkSize])
		reports[chunk] = rep
	}
	return reports
}

// WriteOnboardProfile safely flashes a validated 12,324-byte onboard profile
// image to slot (0..4 = Config 1..5):
//  1. Seals STM32 CRC-32 and validates schemas/size (refuses invalid images).
//  2. Erases the slot via Output 0x02 0x01 <fs> and waits for completion ACK.
//  3. Streams 25 x 500-byte chunks via Feature 0x03 0x01 with 15 ms pacing.
//  4. Requests firmware CRC validation via Output 0xB1 <slot>.
//  5. When verify=true, reads back all 25 chunks and compares byte-for-byte.
func (k *Keyboard) WriteOnboardProfile(slot uint8, prof *OnboardProfile, verify bool) error {
	if slot > MaxProfileSlot {
		return fmt.Errorf("invalid profile slot %d (must be 0..%d)", slot, MaxProfileSlot)
	}
	if prof == nil {
		return fmt.Errorf("nil profile")
	}

	// Copy and seal/validate before touching hardware flash.
	sealed := *prof
	sealed.Slot = slot
	if err := sealed.Seal(); err != nil {
		return err
	}

	fs := byte(ProfileFSBase + slot)
	chunks := BuildProfileWriteChunkReports(slot, sealed.Raw)

	// Perform erase + chunk stream + B1 validation under the transport lock.
	if err := k.flashWriteLocked(slot, fs, chunks); err != nil {
		return err
	}

	if verify {
		readBack, err := k.ReadOnboardProfile(slot)
		if err != nil {
			return fmt.Errorf("post-write read-back failed on slot %d: %w", slot+1, err)
		}
		if !bytes.Equal(readBack.Raw[:], sealed.Raw[:]) {
			return fmt.Errorf("post-write verify failed on slot %d: read-back differs from written bytes (stored CRC 0x%08X vs wrote 0x%08X)",
				slot+1, readBack.StoredCRC, sealed.StoredCRC)
		}
	}

	*prof = sealed
	return nil
}

func (k *Keyboard) flashWriteLocked(slot, fs byte, chunks [][]byte) error {
	k.mu.Lock()
	defer k.mu.Unlock()

	// Step 1: Erase flash entry and wait for erase completion Input reply.
	if _, err := k.queryLockedTimeout([]byte{cmdEraseProfileSlot, 0x01, fs}, profileEraseTimeout, func(p []byte) bool {
		return len(p) >= 1 && p[0] == cmdEraseProfileSlot
	}); err != nil {
		return fmt.Errorf("flash erase slot %d (0x02 0x01 0x%02X): %w", slot+1, fs, err)
	}
	time.Sleep(profileEraseSettle)

	// Step 2: Stream 25 x 500-byte chunks paced 15 ms apart.
	for i, rep := range chunks {
		if err := k.tr.SetFeature(rep); err != nil {
			return fmt.Errorf("flash write slot %d chunk %d/%d: %w", slot+1, i+1, len(chunks), err)
		}
		time.Sleep(profileWritePacing)
	}

	// Step 3: Firmware CRC validation (best-effort ACK; full read-back is authoritative).
	_, _ = k.queryLockedTimeout([]byte{cmdValidateProfileSlot, slot}, profileValidateWait, func(p []byte) bool {
		return len(p) >= 1 && p[0] == cmdValidateProfileSlot
	})
	return nil
}

func (k *Keyboard) queryLockedTimeout(payload []byte, timeout time.Duration, match func([]byte) bool) ([]byte, error) {
	_ = k.tr.FlushInput()
	if err := k.writeOutputLocked(payload); err != nil {
		return nil, err
	}

	buf := make([]byte, InputReportSize)
	deadline := time.Now().Add(timeout)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, fmt.Errorf("timeout waiting for reply to 0x%02X", payload[0])
		}
		n, err := k.tr.ReadInput(buf, remaining)
		if err != nil {
			return nil, err
		}
		if n < 2 {
			continue
		}
		reply := make([]byte, n-1)
		copy(reply, buf[1:n])
		if match(reply) {
			return reply, nil
		}
	}
}
