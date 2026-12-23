package apex

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"

	"github.com/sourcekris/ggez/internal/oled"
)

func TestMappableKeyCountAndBindingSpecs(t *testing.T) {
	if got := len(MappableKeys); got != 91 {
		t.Fatalf("len(MappableKeys) = %d, want 91", got)
	}
	for _, code := range MappableKeys {
		if isIgnoredMediaHID(code) {
			t.Fatalf("ignored media HID 0x%02X must not be in MappableKeys", code)
		}
	}

	b, err := ParseBindingSpec("ctrl+shift+esc")
	if err != nil {
		t.Fatalf("ParseBindingSpec: %v", err)
	}
	if b.Function != FnKeyboard || b.Codes != [4]byte{0xE0, 0xE1, 0x29, 0x00} {
		t.Fatalf("unexpected chord encoding: %+v", b)
	}
	if b.Summary() != "LCtrl + LShift + Esc" {
		t.Fatalf("unexpected summary %q", b.Summary())
	}

	media, err := ParseBindingSpec("media:play")
	if err != nil || media.Function != FnConsumer || binary.LittleEndian.Uint16(media.Codes[:2]) != 0x00CD {
		t.Fatalf("unexpected media binding: %+v, err=%v", media, err)
	}

	mouse, err := ParseBindingSpec("mouse:right")
	if err != nil || mouse.Function != FnMouseButton2 {
		t.Fatalf("unexpected mouse binding: %+v, err=%v", mouse, err)
	}

	dis, err := ParseBindingSpec("disabled")
	if err != nil || !dis.IsDisabled() {
		t.Fatalf("expected disabled binding, got %+v, err=%v", dis, err)
	}
}

func TestMappingsWriteAndReadWireFormat(t *testing.T) {
	ft := newFakeTransport()
	kb, err := New(ft)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// Write Normal layer remapping Caps Lock (0x39) -> Esc (0x29).
	if err := kb.WriteMappings(LayerNormal, map[byte]Binding{0x39: BindingKeyboard(0x29)}); err != nil {
		t.Fatalf("WriteMappings(Normal): %v", err)
	}
	if len(ft.features) != 1 {
		t.Fatalf("expected 1 feature report, got %d", len(ft.features))
	}
	rep := ft.features[0]
	if rep[0] != 0x00 || rep[1] != 0x36 || rep[2] != 0x00 || rep[3] != 91 {
		t.Fatalf("unexpected 0x36 header: %02X %02X %02X %02X", rep[0], rep[1], rep[2], rep[3])
	}
	foundA, foundCaps := false, false
	for i := 0; i < 91; i++ {
		off := 4 + i*6
		switch rep[off] {
		case 0x04:
			foundA = true
			if rep[off+1] != FnKeyboard || rep[off+2] != 0x04 {
				t.Fatalf("A not self-mapped: %02X %02X", rep[off+1], rep[off+2])
			}
		case 0x39:
			foundCaps = true
			if rep[off+1] != FnKeyboard || rep[off+2] != 0x29 {
				t.Fatalf("Caps not remapped to Esc: %02X %02X", rep[off+1], rep[off+2])
			}
		}
	}
	if !foundA || !foundCaps {
		t.Fatalf("missing A (%v) or Caps (%v) in 0x36 report", foundA, foundCaps)
	}

	// Write Meta layer -> must also emit 0x3C 32-byte highlight mask Output report.
	if err := kb.WriteMappings(LayerMeta, map[byte]Binding{0x04: BindingConsumer(0x00CD)}); err != nil {
		t.Fatalf("WriteMappings(Meta): %v", err)
	}
	if len(ft.outputs) != 1 || ft.outputs[0][1] != cmdMetaHighlight {
		t.Fatalf("expected 0x3C highlight output report, got %v", ft.outputs)
	}
	if ft.outputs[0][2]&(1<<4) == 0 {
		t.Fatalf("expected bit 4 set in 0x3C highlight mask, got 0x%02X", ft.outputs[0][2])
	}

	// Persistent OLED 0x38 0x83 0x00
	if err := kb.SetOLEDPersist(oled.Banner(false)); err != nil {
		t.Fatalf("SetOLEDPersist: %v", err)
	}
	oledRep := ft.features[len(ft.features)-1]
	if oledRep[1] != 0x38 || oledRep[2] != 0x83 || oledRep[3] != 0x00 {
		t.Fatalf("bad persistent OLED header: %02X %02X %02X", oledRep[1], oledRep[2], oledRep[3])
	}
}

type simFlashTransport struct {
	*fakeTransport
	storage   [ProfileChunkCount * ProfileChunkSize]byte
	lastReq   []byte
	erases    int
	writes    int
	validates int
}

func (s *simFlashTransport) WriteOutput(report []byte, timeout time.Duration) error {
	if err := s.fakeTransport.WriteOutput(report, timeout); err != nil {
		return err
	}
	switch report[1] {
	case cmdEraseProfileSlot:
		s.erases++
		for i := range s.storage {
			s.storage[i] = 0xFF
		}
		s.inputQueue = append(s.inputQueue, makeInputReply(cmdEraseProfileSlot, 0x00))
	case cmdValidateProfileSlot:
		s.validates++
		s.inputQueue = append(s.inputQueue, makeInputReply(cmdValidateProfileSlot, 0x00))
	}
	return nil
}

func (s *simFlashTransport) SetFeature(report []byte) error {
	s.lastReq = append([]byte(nil), report...)
	if report[1] == cmdWriteProfileChunk {
		s.writes++
		size := int(binary.LittleEndian.Uint16(report[4:6]))
		offset := int(binary.LittleEndian.Uint32(report[6:10]))
		copy(s.storage[offset:offset+size], report[10:10+size])
	}
	return s.fakeTransport.SetFeature(report)
}

func (s *simFlashTransport) GetFeature(report []byte) error {
	if len(s.lastReq) >= 10 && s.lastReq[1] == cmdReadProfileChunk {
		size := int(binary.LittleEndian.Uint16(s.lastReq[4:6]))
		offset := int(binary.LittleEndian.Uint32(s.lastReq[6:10]))
		report[0] = ReportID
		report[1] = cmdReadProfileChunk
		if offset+size > ProfileImageSize {
			report[2] = 0xFF
		} else {
			report[2] = 0x00
		}
		copy(report[3:3+size], s.storage[offset:offset+size])
	}
	return nil
}

func TestFlashWriteRoundTripVerify(t *testing.T) {
	baseRaw := buildSyntheticProfileBytes("Config 5")
	prof, err := ParseOnboardProfile(4, baseRaw)
	if err != nil {
		t.Fatalf("ParseOnboardProfile: %v", err)
	}

	prof.SetName("FPS Pro")
	prof.SetPrimaryActuation(map[byte]int{0x1A: 3})
	prof.SetReleaseModes(map[byte]ReleaseMode{0x1A: ReleaseModeRapidTrigger})
	prof.SetRTSensitivity(map[byte]uint8{0x1A: 1})
	prof.SetProtection(350, map[byte]uint8{0x1A: 15})
	prof.SetRapidTap(true, []RapidTapPair{{HID1: 0x04, HID2: 0x07}})
	prof.SetOLED(oled.Banner(false))
	prof.SetBindings(LayerNormal, map[byte]Binding{0x39: BindingKeyboard(0x29)})
	if err := prof.Seal(); err != nil {
		t.Fatalf("Seal: %v", err)
	}

	if prof.MetaFnActionCount != 2 {
		t.Fatalf("stock 0x62 Fn shortcuts were altered: got %d, want 2", prof.MetaFnActionCount)
	}
	if prof.Name != "FPS Pro" || prof.PrimaryActuation[0x1A] != 3 || prof.ProtectionDurationMS != 350 {
		t.Fatalf("patched fields did not survive Seal()")
	}
	normal := prof.ReadBindings(LayerNormal)
	if normal[0x39] != BindingKeyboard(0x29) {
		t.Fatalf("Caps->Esc normal remap not stored in flash image: %+v", normal[0x39])
	}

	tr := &simFlashTransport{fakeTransport: newFakeTransport()}
	kb, err := New(tr)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if err := kb.WriteOnboardProfile(4, prof, true); err != nil {
		t.Fatalf("WriteOnboardProfile: %v", err)
	}
	if tr.erases != 1 || tr.writes != ProfileChunkCount || tr.validates != 1 {
		t.Fatalf("unexpected flash ops: erases=%d writes=%d validates=%d", tr.erases, tr.writes, tr.validates)
	}
	if !bytes.Equal(tr.storage[:ProfileImageSize], prof.Raw[:]) {
		t.Fatalf("simulated flash storage does not match written profile bytes")
	}
}
