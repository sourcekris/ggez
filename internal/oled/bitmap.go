// Package oled renders 128x40 1-bit monochrome graphics for the SteelSeries
// Apex Pro TKL Gen 3 OLED display and provides a 1:1 Unicode Braille preview.
package oled

import (
	"fmt"
	"strings"
	"time"
)

const (
	Width      = 128
	Height     = 40
	Pages      = Height / 8         // 5 vertical 8-pixel pages
	PackedSize = Width * Height / 8 // 640 bytes
)

// Bitmap is a 128x40 1-bit monochrome canvas (top-left origin, true = lit).
type Bitmap struct {
	px [Width * Height]bool
}

// New creates a blank (all off) 128x40 bitmap.
func New() *Bitmap {
	return &Bitmap{}
}

// At returns whether pixel (x, y) is lit. Out-of-bounds coordinates return false.
func (b *Bitmap) At(x, y int) bool {
	if x < 0 || x >= Width || y < 0 || y >= Height {
		return false
	}
	return b.px[y*Width+x]
}

// Set sets pixel (x, y) to on. Out-of-bounds coordinates are ignored.
func (b *Bitmap) Set(x, y int, on bool) {
	if x < 0 || x >= Width || y < 0 || y >= Height {
		return
	}
	b.px[y*Width+x] = on
}

// Clear turns every pixel off.
func (b *Bitmap) Clear() {
	clear(b.px[:])
}

// Invert flips every pixel on the canvas.
func (b *Bitmap) Invert() {
	for i := range b.px {
		b.px[i] = !b.px[i]
	}
}

// DrawHLine draws a horizontal line from (x, y) of length w.
func (b *Bitmap) DrawHLine(x, y, w int, on bool) {
	for dx := 0; dx < w; dx++ {
		b.Set(x+dx, y, on)
	}
}

// DrawVLine draws a vertical line from (x, y) of height h.
func (b *Bitmap) DrawVLine(x, y, h int, on bool) {
	for dy := 0; dy < h; dy++ {
		b.Set(x, y+dy, on)
	}
}

// DrawRect draws a 1-pixel rectangle outline.
func (b *Bitmap) DrawRect(x, y, w, h int, on bool) {
	if w <= 0 || h <= 0 {
		return
	}
	b.DrawHLine(x, y, w, on)
	b.DrawHLine(x, y+h-1, w, on)
	b.DrawVLine(x, y, h, on)
	b.DrawVLine(x+w-1, y, h, on)
}

// FillRect fills a solid rectangle.
func (b *Bitmap) FillRect(x, y, w, h int, on bool) {
	for dy := 0; dy < h; dy++ {
		for dx := 0; dx < w; dx++ {
			b.Set(x+dx, y+dy, on)
		}
	}
}

// PackSSD1306 encodes the bitmap into the 640-byte SSD1306 page-major layout
// expected by the Apex Pro TKL Gen 3 (1038:1642): 5 pages x 128 columns,
// where byte [page*128 + x] stores rows [page*8 .. page*8+7] with bit 0 at the top.
func (b *Bitmap) PackSSD1306() [PackedSize]byte {
	var out [PackedSize]byte
	for y := 0; y < Height; y++ {
		page := y / 8
		bit := byte(1 << (y % 8))
		rowBase := y * Width
		pageBase := page * Width
		for x := 0; x < Width; x++ {
			if b.px[rowBase+x] {
				out[pageBase+x] |= bit
			}
		}
	}
	return out
}

// UnpackSSD1306 decodes a 640-byte SSD1306 page-major buffer into a Bitmap.
func UnpackSSD1306(data []byte) (*Bitmap, error) {
	if len(data) != PackedSize {
		return nil, fmt.Errorf("oled: packed buffer size %d, want %d", len(data), PackedSize)
	}
	b := New()
	for page := 0; page < Pages; page++ {
		pageBase := page * Width
		for x := 0; x < Width; x++ {
			v := data[pageBase+x]
			if v == 0 {
				continue
			}
			for bit := 0; bit < 8; bit++ {
				if v&(1<<bit) != 0 {
					b.Set(x, page*8+bit, true)
				}
			}
		}
	}
	return b, nil
}

// RenderBraille renders the 128x40 bitmap 1:1 into a 64x10 Unicode Braille grid.
// Each character encodes a 2x4 pixel block (U+2800..U+28FF).
func (b *Bitmap) RenderBraille() string {
	// Unicode Braille dot bits for (dx, dy) in a 2x4 cell:
	//   (0,0)=0x01  (1,0)=0x08
	//   (0,1)=0x02  (1,1)=0x10
	//   (0,2)=0x04  (1,2)=0x20
	//   (0,3)=0x40  (1,3)=0x80
	var dotBits = [4][2]rune{
		{0x01, 0x08},
		{0x02, 0x10},
		{0x04, 0x20},
		{0x40, 0x80},
	}

	var sb strings.Builder
	sb.Grow((Width/2 + 1) * (Height / 4))
	for cy := 0; cy < Height; cy += 4 {
		if cy > 0 {
			sb.WriteByte('\n')
		}
		for cx := 0; cx < Width; cx += 2 {
			var mask rune
			for dy := 0; dy < 4; dy++ {
				if b.At(cx, cy+dy) {
					mask |= dotBits[dy][0]
				}
				if b.At(cx+1, cy+dy) {
					mask |= dotBits[dy][1]
				}
			}
			sb.WriteRune(0x2800 | mask)
		}
	}
	return sb.String()
}

// Banner renders the built-in ggez splash graphic.
func Banner(invert bool) *Bitmap {
	b := New()
	b.DrawRect(0, 0, Width, Height, true)
	b.DrawRect(2, 2, Width-4, Height-4, true)
	b.DrawTextCentered("GGEZ", 5, 2)
	b.DrawHLine(10, 22, Width-20, true)
	b.DrawTextCentered("APEX PRO TKL G3", 26, 1)
	if invert {
		b.Invert()
	}
	return b
}

// Clock renders a crisp 128x40 digital clock + date frame for t.
func Clock(t time.Time, invert bool) *Bitmap {
	b := New()
	b.DrawTextCentered(t.Format("15:04:05"), 4, 2)
	b.DrawHLine(8, 23, Width-16, true)
	b.DrawTextCentered(strings.ToUpper(t.Format("Mon 02 Jan 2006")), 28, 1)
	if invert {
		b.Invert()
	}
	return b
}

// TestPattern renders a border + corner markers + resolution label to verify
// pixel alignment and orientation directly on the hardware OLED.
func TestPattern(invert bool) *Bitmap {
	b := New()
	b.DrawRect(0, 0, Width, Height, true)
	// Top-left L marker
	b.FillRect(3, 3, 6, 2, true)
	b.FillRect(3, 3, 2, 6, true)
	// Bottom-right solid square
	b.FillRect(Width-9, Height-9, 6, 6, true)
	// Center text
	b.DrawTextCentered("GGEZ 128x40", 9, 1)
	b.DrawTextCentered("TL=L   BR=BOX", 23, 1)
	if invert {
		b.Invert()
	}
	return b
}

// HUDState describes the OmniPoint / Rapid Trigger / Rapid Tap status shown by StatusHUD.
type HUDState struct {
	ActSummary string  // e.g. "1.8mm" or "0.4-1.8mm"
	RTEnabled  bool    // true if Rapid Trigger is active on >= 1 key
	RTSensMM   float64 // sensitivity in mm (e.g. 0.2)
	RTScope    string  // e.g. "ALL", "WASD", "FPS", "4K"
	SOCDOn     bool    // true if Rapid Tap (SOCD) is enabled
	SOCDPairs  string  // e.g. "A+D" or "A+D W+S"
}

// StatusHUD renders a live 128x40 OmniPoint / Rapid Trigger / Rapid Tap (SOCD) dashboard.
func StatusHUD(st HUDState, invert bool) *Bitmap {
	b := New()

	// Top inverted header strip (rows 0..9): brand on left, actuation summary on right.
	b.FillRect(0, 0, Width, 10, true)
	b.DrawTextColor("GGEZ", 3, 2, 1, false)
	actText := st.ActSummary
	if actText == "" {
		actText = "1.8mm"
	}
	actLabel := "ACT " + actText
	actW := MeasureText(actLabel, 1)
	actX := Width - 3 - actW
	if actX < 32 {
		actX = 32
	}
	b.DrawTextColor(actLabel, actX, 2, 1, false)

	// Row 2 (rows 13..23): Rapid Trigger badge + sensitivity & scope.
	const rtBadgeX, rtBadgeY, rtBadgeW, badgeH = 2, 13, 18, 11
	if st.RTEnabled {
		b.FillRect(rtBadgeX, rtBadgeY, rtBadgeW, badgeH, true)
		b.DrawTextColor("RT", rtBadgeX+3, rtBadgeY+2, 1, false)
		scope := strings.TrimSpace(st.RTScope)
		if scope == "" {
			scope = "ALL"
		}
		info := fmt.Sprintf("ON %.1fmm %s", st.RTSensMM, scope)
		b.DrawText(info, rtBadgeX+rtBadgeW+4, rtBadgeY+2, 1)
	} else {
		b.DrawRect(rtBadgeX, rtBadgeY, rtBadgeW, badgeH, true)
		b.DrawText("RT", rtBadgeX+3, rtBadgeY+2, 1)
		b.DrawText("OFF", rtBadgeX+rtBadgeW+4, rtBadgeY+2, 1)
	}

	// Row 3 (rows 27..37): Rapid Tap / SOCD badge + pairs.
	const socdBadgeX, socdBadgeY, socdBadgeW = 2, 27, 30
	if st.SOCDOn {
		b.FillRect(socdBadgeX, socdBadgeY, socdBadgeW, badgeH, true)
		b.DrawTextColor("SOCD", socdBadgeX+3, socdBadgeY+2, 1, false)
		pairs := strings.TrimSpace(st.SOCDPairs)
		if pairs == "" {
			pairs = "ON"
		}
		b.DrawText("ON "+pairs, socdBadgeX+socdBadgeW+4, socdBadgeY+2, 1)
	} else {
		b.DrawRect(socdBadgeX, socdBadgeY, socdBadgeW, badgeH, true)
		b.DrawText("SOCD", socdBadgeX+3, socdBadgeY+2, 1)
		b.DrawText("OFF", socdBadgeX+socdBadgeW+4, socdBadgeY+2, 1)
	}

	if invert {
		b.Invert()
	}
	return b
}
