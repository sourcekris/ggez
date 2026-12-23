package apex

import (
	"encoding/binary"
	"testing"
)

func buildSyntheticProfileBytes(name string) []byte {
	buf := make([]byte, ProfileImageSize)
	binary.LittleEndian.PutUint32(buf[offProfileSchema:], ExpectedSchema)
	copy(buf[offProfileName:offProfileName+24], name)
	binary.LittleEndian.PutUint32(buf[offMetaKey:], 0xF0)
	binary.LittleEndian.PutUint32(buf[offDeviceSchema:], ExpectedDevSchema)

	// Default factory self-mappings on normal layer + 2 firmware Fn shortcuts.
	for i, hidCode := range DeviceKeyIndexToHID {
		if hidCode == 0 {
			continue
		}
		off := offNormalMappings + i*5
		buf[off] = 0x51
		buf[off+1] = hidCode
	}
	buf[offMetaMappings+70*5] = 0x62
	buf[offMetaMappings+71*5] = 0x62

	// Primary actuation: 1.8 mm everywhere, W (0x1A) = 0.4 mm with Rapid Trigger (0.2 mm).
	hDef, lDef := HLForLevel(18)
	hW, lW := HLForLevel(4)
	for i := 0; i < NumFirmwareAnalogSlots; i++ {
		code := DeviceKeyIndexToHID[i]
		if code == 0 {
			continue
		}
		if code == 0x1A {
			buf[offPrimaryActH+i] = hW
			buf[offPrimaryActL+i] = lW
			buf[offReleaseMode+i] = byte(ReleaseModeRapidTrigger)
			buf[offRTSensitivity+i] = 2
		} else {
			buf[offPrimaryActH+i] = hDef
			buf[offPrimaryActL+i] = lDef
			buf[offReleaseMode+i] = byte(ReleaseModeOff)
			buf[offRTSensitivity+i] = 2
		}
		buf[offSecondActH+i] = 0xFF
		buf[offSecondActL+i] = 0xFF
		buf[offProtectionDistance+i] = 20
	}
	binary.LittleEndian.PutUint32(buf[offProtectionDuration:], 500)

	// Rapid Tap: A + D enabled.
	buf[offRapidTap+0] = 0x04
	buf[offRapidTap+1] = 0x07
	buf[offRapidTap+2] = 0x80 // mode 0 + reportBoth
	buf[offRapidTapEnable] = 1

	// One lit OLED pixel at (0, 0).
	buf[offProfileOLED] = 0x01

	// Seal STM32 CRC-32.
	crc := STM32CRC32(buf[:ProfileBodySize])
	binary.LittleEndian.PutUint32(buf[offProfileCRC:], crc)
	return buf
}

func TestSTM32CRC32KnownVector(t *testing.T) {
	// Single zero 32-bit word against STM32 hardware CRC32 (init=0xFFFFFFFF, poly=0x04C11DB7):
	// Expected: 0xC704DD7B (standard MPEG-2 / STM32 CRC-32 of 0x00000000).
	got := STM32CRC32([]byte{0, 0, 0, 0})
	const want = uint32(0xC704DD7B)
	if got != want {
		t.Fatalf("STM32CRC32(0x00000000) = 0x%08X, want 0x%08X", got, want)
	}
}

func TestParseOnboardProfileAndCorruptDetection(t *testing.T) {
	raw := buildSyntheticProfileBytes("Config 1")
	p, err := ParseOnboardProfile(0, raw)
	if err != nil {
		t.Fatalf("ParseOnboardProfile: %v", err)
	}
	if !p.Valid() {
		t.Fatalf("expected valid profile")
	}
	if p.Name != "Config 1" || p.MetaToggleHID != 0xF0 {
		t.Fatalf("unexpected header: name=%q meta=0x%02X", p.Name, p.MetaToggleHID)
	}
	if p.PrimaryActuation[0x1A] != 4 || p.PrimaryActuation[0x04] != 18 {
		t.Fatalf("unexpected actuation: W=%d A=%d", p.PrimaryActuation[0x1A], p.PrimaryActuation[0x04])
	}
	if p.ReleaseModes[0x1A] != ReleaseModeRapidTrigger || p.ReleaseModes[0x04] != ReleaseModeOff {
		t.Fatalf("unexpected release modes")
	}
	if !p.RapidTapEnabled || len(p.RapidTapPairs) != 1 || !p.RapidTapPairs[0].ReportBoth {
		t.Fatalf("unexpected Rapid Tap decode: enabled=%v pairs=%+v", p.RapidTapEnabled, p.RapidTapPairs)
	}
	if p.ProtectionDurationMS != 500 || p.ProtectionDistance[0x1A] != 20 {
		t.Fatalf("unexpected protection decode")
	}
	if p.NormalCustomCount != 0 || p.MetaFnActionCount != 2 {
		t.Fatalf("unexpected binding counts: normalCustom=%d metaFn=%d", p.NormalCustomCount, p.MetaFnActionCount)
	}
	if !p.OLEDBitmap().At(0, 0) {
		t.Fatalf("expected OLED pixel (0,0) lit")
	}

	// Flip a single byte and confirm CRC mismatch is caught.
	raw[offProfileName] ^= 0x01
	if _, err := ParseOnboardProfile(0, raw); err == nil {
		t.Fatalf("expected CRC mismatch error on corrupted profile")
	}
}

type profileReadTransport struct {
	*fakeTransport
	slotBytes []byte
	lastReq   []byte
}

func (p *profileReadTransport) SetFeature(report []byte) error {
	p.lastReq = append([]byte(nil), report...)
	return p.fakeTransport.SetFeature(report)
}

func (p *profileReadTransport) GetFeature(report []byte) error {
	offset := int(binary.LittleEndian.Uint32(p.lastReq[6:10]))
	size := int(binary.LittleEndian.Uint16(p.lastReq[4:6]))
	report[0] = ReportID
	report[1] = cmdReadProfileChunk
	if offset+size > len(p.slotBytes) {
		report[2] = 0xFF // emulate real firmware EOF flag on chunk 24
	} else {
		report[2] = 0x00
	}
	for i := 0; i < size; i++ {
		if offset+i < len(p.slotBytes) {
			report[3+i] = p.slotBytes[offset+i]
		} else {
			report[3+i] = 0xFF
		}
	}
	return nil
}

func TestReadOnboardProfileChunkAssembly(t *testing.T) {
	raw := buildSyntheticProfileBytes("Gaming")
	tr := &profileReadTransport{
		fakeTransport: newFakeTransport(),
		slotBytes:     raw,
	}
	kb, err := New(tr)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	prof, err := kb.ReadOnboardProfile(2)
	if err != nil {
		t.Fatalf("ReadOnboardProfile(2): %v", err)
	}
	if prof.Name != "Gaming" || !prof.Valid() {
		t.Fatalf("unexpected profile: name=%q valid=%v", prof.Name, prof.Valid())
	}
	if len(tr.features) != ProfileChunkCount {
		t.Fatalf("feature requests = %d, want %d", len(tr.features), ProfileChunkCount)
	}
	// Verify fs ID = 0x80 + 2 = 0x82 on first chunk.
	if tr.features[0][3] != 0x82 {
		t.Fatalf("fs ID = 0x%02X, want 0x82", tr.features[0][3])
	}
}
