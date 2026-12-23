package apex

import "testing"

func TestAnalogKeyCountAndLookup(t *testing.T) {
	if got := len(AnalogKeys); got != 68 {
		t.Fatalf("len(AnalogKeys) = %d, want 68", got)
	}
	if !IsAnalogKey(0x1A) { // W
		t.Fatalf("expected W (0x1A) to be analog")
	}
	if IsAnalogKey(0x29) { // Esc is mechanical on TKL Gen 3
		t.Fatalf("expected Esc (0x29) to be mechanical, not analog")
	}
	if IsAnalogKey(0x3A) { // F1 is mechanical
		t.Fatalf("expected F1 (0x3A) to be mechanical")
	}

	// Verify ascending sorted order with no duplicates.
	for i := 1; i < len(AnalogKeys); i++ {
		if AnalogKeys[i] <= AnalogKeys[i-1] {
			t.Fatalf("AnalogKeys not strictly sorted at index %d: 0x%02X <= 0x%02X", i, AnalogKeys[i], AnalogKeys[i-1])
		}
	}
}

func TestActuationCurveRoundTrip(t *testing.T) {
	for lvl := MinActuationLevel; lvl <= MaxActuationLevel; lvl++ {
		h, l := HLForLevel(lvl)
		got, ok := LevelFromHL(h, l)
		if !ok || got != lvl {
			t.Fatalf("level %d -> (h=%d,l=%d) -> (%d,%v)", lvl, h, l, got, ok)
		}
	}
	if _, ok := LevelFromHL(0xFF, 0xFF); ok {
		t.Fatalf("expected (0xFF,0xFF) to decode as disabled")
	}
	if _, ok := LevelFromHL(0x00, 0x00); ok {
		t.Fatalf("expected (0x00,0x00) to decode as disabled")
	}
	if LevelFromMM(0.4) != 4 || LevelFromMM(1.8) != 18 || LevelFromMM(4.0) != 40 {
		t.Fatalf("unexpected LevelFromMM conversions")
	}
}

func TestActuationReportsWireFormat(t *testing.T) {
	ft := newFakeTransport()
	kb, err := New(ft)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// Primary actuation: W = 0.4 mm (level 4 -> h=7, l=5), default = 1.8 mm (level 18 -> h=40, l=37)
	if err := kb.SetPrimaryActuation(map[byte]int{0x1A: 4}, 18); err != nil {
		t.Fatalf("SetPrimaryActuation: %v", err)
	}
	if len(ft.features) != 1 {
		t.Fatalf("features = %d, want 1", len(ft.features))
	}
	rep := ft.features[0]
	if rep[0] != 0x00 || rep[1] != 0x38 || rep[2] != 0x61 || rep[3] != 0x44 || rep[4] != 0x00 {
		t.Fatalf("bad primary header: %02X %02X %02X %02X %02X", rep[0], rep[1], rep[2], rep[3], rep[4])
	}
	// First analog key is 0x04 ('A') -> default level 18 (h=40, l=37)
	if rep[5] != 0x04 || rep[6] != 40 || rep[7] != 37 {
		t.Fatalf("first analog key = %02X (%d,%d), want 04 (40,37)", rep[5], rep[6], rep[7])
	}
	// Find W (0x1A) -> level 4 (h=7, l=5)
	foundW := false
	for i := 0; i < 68; i++ {
		off := 5 + i*3
		if rep[off] == 0x1A {
			foundW = true
			if rep[off+1] != 7 || rep[off+2] != 5 {
				t.Fatalf("W thresholds = (%d,%d), want (7,5)", rep[off+1], rep[off+2])
			}
		}
	}
	if !foundW {
		t.Fatalf("W (0x1A) not found in primary actuation frame")
	}

	// Second actuation: only W = 3.5 mm (level 35 -> h=189, l=180); others disabled (0xFF,0xFF)
	if err := kb.SetSecondActuation(map[byte]int{0x1A: 35}); err != nil {
		t.Fatalf("SetSecondActuation: %v", err)
	}
	rep2 := ft.features[1]
	if rep2[1] != 0x38 || rep2[2] != 0x61 || rep2[3] != 0x44 || rep2[4] != 0x02 {
		t.Fatalf("bad second actuation header")
	}
	if rep2[5] != 0x04 || rep2[6] != 0xFF || rep2[7] != 0xFF {
		t.Fatalf("expected A disabled (FF,FF), got (%02X,%02X)", rep2[6], rep2[7])
	}

	// Release mode (Rapid Trigger) + Sensitivity
	if err := kb.SetReleaseMode(map[byte]ReleaseMode{0x1A: ReleaseModeRapidTrigger}, ReleaseModeOff); err != nil {
		t.Fatalf("SetReleaseMode: %v", err)
	}
	rep3 := ft.features[2]
	if rep3[1] != 0x38 || rep3[2] != 0x62 || rep3[3] != 0x44 {
		t.Fatalf("bad release mode header")
	}

	if err := kb.SetRTSensitivity(map[byte]uint8{0x1A: 1}, 2); err != nil {
		t.Fatalf("SetRTSensitivity: %v", err)
	}
	rep4 := ft.features[3]
	if rep4[1] != 0x38 || rep4[2] != 0x65 || rep4[3] != 0x44 {
		t.Fatalf("bad RT sensitivity header")
	}
}

func TestRapidTapAndSlotLoad(t *testing.T) {
	ft := newFakeTransport()
	kb, err := New(ft)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	pairs := []RapidTapPair{
		{HID1: 0x04, HID2: 0x07, Mode: 0, ReportBoth: true},  // A + D
		{HID1: 0x1A, HID2: 0x16, Mode: 1, ReportBoth: false}, // W + S
	}
	if err := kb.SetRapidTapPairs(pairs); err != nil {
		t.Fatalf("SetRapidTapPairs: %v", err)
	}
	if err := kb.SetRapidTapEnable(true); err != nil {
		t.Fatalf("SetRapidTapEnable: %v", err)
	}
	if err := kb.LoadOnboardProfile(0); err != nil {
		t.Fatalf("LoadOnboardProfile: %v", err)
	}

	if len(ft.outputs) != 3 {
		t.Fatalf("outputs = %d, want 3", len(ft.outputs))
	}
	pOut := ft.outputs[0]
	if pOut[1] != 0x38 || pOut[2] != 0x67 || pOut[3] != 2 {
		t.Fatalf("bad Rapid Tap pairs header: %02X %02X %02X", pOut[1], pOut[2], pOut[3])
	}
	// Pair 0: index=0, hid1=0x04, hid2=0x07, mode=0|0x80=0x80, 0, 0
	if pOut[4] != 0 || pOut[5] != 0x04 || pOut[6] != 0x07 || pOut[7] != 0x80 {
		t.Fatalf("bad pair 0 bytes: %02X %02X %02X %02X", pOut[4], pOut[5], pOut[6], pOut[7])
	}
	// Enable: 0x38 0x66 0x01
	if ft.outputs[1][1] != 0x38 || ft.outputs[1][2] != 0x66 || ft.outputs[1][3] != 1 {
		t.Fatalf("bad Rapid Tap enable output")
	}
	// Load profile slot 0: 0xB2 0x00
	if ft.outputs[2][1] != 0xB2 || ft.outputs[2][2] != 0x00 {
		t.Fatalf("bad LoadOnboardProfile output")
	}
}
