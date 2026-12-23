package oled

import (
	"image"
	"image/color"
	"strings"
	"testing"
	"time"
)

func TestPackUnpackSSD1306(t *testing.T) {
	b := New()
	b.Set(0, 0, true)     // page 0, col 0, bit 0 (0x01)
	b.Set(0, 7, true)     // page 0, col 0, bit 7 (0x80)
	b.Set(5, 8, true)     // page 1, col 5, bit 0 (0x01)
	b.Set(127, 39, true)  // page 4, col 127, bit 7 (0x80)

	packed := b.PackSSD1306()
	if packed[0] != 0x81 {
		t.Fatalf("packed[0] = 0x%02X, want 0x81", packed[0])
	}
	if packed[Width+5] != 0x01 {
		t.Fatalf("packed[128+5] = 0x%02X, want 0x01", packed[Width+5])
	}
	if packed[PackedSize-1] != 0x80 {
		t.Fatalf("packed[639] = 0x%02X, want 0x80", packed[PackedSize-1])
	}

	roundTrip, err := UnpackSSD1306(packed[:])
	if err != nil {
		t.Fatalf("UnpackSSD1306: %v", err)
	}
	if *roundTrip != *b {
		t.Fatalf("round-trip bitmap mismatch")
	}
}

func TestRenderBrailleDimensionsAndDots(t *testing.T) {
	b := New()
	// Fill entire top-left 2x4 cell -> U+28FF ('⣿')
	for y := 0; y < 4; y++ {
		for x := 0; x < 2; x++ {
			b.Set(x, y, true)
		}
	}
	// Single bottom-right pixel of second cell -> (3, 3) -> dot 8 (0x80) -> U+2880 ('⢀')
	b.Set(3, 3, true)

	out := b.RenderBraille()
	lines := strings.Split(out, "\n")
	if len(lines) != 10 {
		t.Fatalf("Braille lines = %d, want 10", len(lines))
	}
	runes := []rune(lines[0])
	if len(runes) != 64 {
		t.Fatalf("Braille cols = %d, want 64", len(runes))
	}
	if runes[0] != 0x28FF {
		t.Fatalf("cell 0 = U+%04X, want U+28FF", runes[0])
	}
	if runes[1] != 0x2880 {
		t.Fatalf("cell 1 = U+%04X, want U+2880", runes[1])
	}
	if runes[2] != 0x2800 {
		t.Fatalf("cell 2 = U+%04X, want U+2800", runes[2])
	}
}

func TestRenderTextAndPresets(t *testing.T) {
	txt := RenderText("GGEZ|APEX PRO", 0, false)
	if txt.PackSSD1306() == ([PackedSize]byte{}) {
		t.Fatalf("expected non-empty rendered text bitmap")
	}
	clk := Clock(time.Date(2026, 12, 23, 0, 5, 9, 0, time.UTC), false)
	if clk.PackSSD1306() == ([PackedSize]byte{}) {
		t.Fatalf("expected non-empty clock bitmap")
	}
	pat := TestPattern(false)
	if !pat.At(0, 0) || !pat.At(Width-1, Height-1) {
		t.Fatalf("expected test pattern border pixels lit")
	}
	hud := StatusHUD(HUDState{
		ActSummary: "0.4-1.8mm",
		RTEnabled:  true,
		RTSensMM:   0.2,
		RTScope:    "WASD",
		SOCDOn:     true,
		SOCDPairs:  "A+D",
	}, false)
	if hud.PackSSD1306() == ([PackedSize]byte{}) {
		t.Fatalf("expected non-empty StatusHUD bitmap")
	}
	// Top inverted header corner pixel must be lit.
	if !hud.At(0, 0) {
		t.Fatalf("expected StatusHUD top header bar lit")
	}
}

func TestFromImage(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 128, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 128; x++ {
			if x < 64 {
				img.Set(x, y, color.RGBA{255, 255, 255, 255})
			} else {
				img.Set(x, y, color.RGBA{0, 0, 0, 255})
			}
		}
	}
	b := FromImage(img, ImageOptions{Threshold: 128})
	if !b.At(10, 20) {
		t.Fatalf("expected left half lit")
	}
	if b.At(100, 20) {
		t.Fatalf("expected right half dark")
	}
}
