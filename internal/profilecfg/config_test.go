package profilecfg

import (
	"encoding/binary"
	"path/filepath"
	"testing"

	"github.com/sourcekris/ggez/internal/apex"
)

func makeValidBlankProfile(t *testing.T, name string) *apex.OnboardProfile {
	t.Helper()
	buf := make([]byte, apex.ProfileImageSize)
	binary.LittleEndian.PutUint32(buf[0:], apex.ExpectedSchema)
	copy(buf[4:28], name)
	binary.LittleEndian.PutUint32(buf[76:], 0xF0)
	binary.LittleEndian.PutUint32(buf[1080:], apex.ExpectedDevSchema)
	for i, code := range apex.DeviceKeyIndexToHID {
		if code == 0 {
			continue
		}
		buf[80+i*5] = apex.FnKeyboard
		buf[80+i*5+1] = code
	}
	h, l := apex.HLForLevel(20)
	for i := 0; i < apex.NumFirmwareAnalogSlots; i++ {
		if apex.DeviceKeyIndexToHID[i] == 0 {
			continue
		}
		buf[1084+i] = h
		buf[1154+i] = l
		buf[1306+i] = 0xFF
		buf[1376+i] = 0xFF
		buf[1516+i] = 2
		buf[1590+i] = 20
	}
	binary.LittleEndian.PutUint32(buf[1586:], 500)
	crc := apex.STM32CRC32(buf[:apex.ProfileBodySize])
	binary.LittleEndian.PutUint32(buf[apex.ProfileBodySize:], crc)

	p, err := apex.ParseOnboardProfile(4, buf)
	if err != nil {
		t.Fatalf("ParseOnboardProfile: %v", err)
	}
	return p
}

func TestTemplateSaveLoadPatchExportRoundTrip(t *testing.T) {
	tmpl, err := Template("fps")
	if err != nil {
		t.Fatalf("Template(fps): %v", err)
	}
	tmpl.Remaps = &RemapsConfig{
		Normal: map[string]string{"caps": "esc"},
	}

	tmpPath := filepath.Join(t.TempDir(), "fps.json")
	if err := SaveFile(tmpPath, tmpl); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}
	loaded, err := LoadFile(tmpPath)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}

	prof := makeValidBlankProfile(t, "Config 5")
	actions, err := PatchProfile(prof, loaded)
	if err != nil {
		t.Fatalf("PatchProfile: %v", err)
	}
	if len(actions) < 4 {
		t.Fatalf("expected >=4 patch actions, got %v", actions)
	}
	if err := prof.Seal(); err != nil {
		t.Fatalf("Seal: %v", err)
	}

	// Export back to JSON and verify key settings survived round-trip.
	exported := ExportFromProfile(prof)
	if exported.Name != "FPS Pro" {
		t.Fatalf("Name = %q, want FPS Pro", exported.Name)
	}
	if exported.Actuation.DefaultMM != 1.8 || exported.Actuation.PerKeyMM["w"] != 0.4 {
		t.Fatalf("unexpected actuation export: %+v", exported.Actuation)
	}
	if exported.RapidTrigger.DefaultOn || len(exported.RapidTrigger.PerKeyOn) != 4 {
		t.Fatalf("unexpected RT export: %+v", exported.RapidTrigger)
	}
	if !exported.RapidTap.Enabled || len(exported.RapidTap.Pairs) != 1 {
		t.Fatalf("unexpected RapidTap export: %+v", exported.RapidTap)
	}
	if exported.Remaps == nil || exported.Remaps.Normal["caps"] != "esc" {
		t.Fatalf("unexpected Remaps export: %+v", exported.Remaps)
	}
}
