package apex

import (
	"testing"
	"time"

	"github.com/sourcekris/ggez/internal/hid"
	"github.com/sourcekris/ggez/internal/oled"
)

type fakeTransport struct {
	info        hid.DeviceInfo
	outputs     [][]byte
	features    [][]byte
	inputQueue  [][]byte
	flushed     int
	closed      bool
}

func newFakeTransport() *fakeTransport {
	return &fakeTransport{
		info: hid.DeviceInfo{
			VendorID:         VendorID,
			ProductID:        ProductID,
			VersionNumber:    0x0119,
			UsagePage:        ControlUsagePage,
			Usage:            ControlUsage,
			InputReportLen:   InputReportSize,
			OutputReportLen:  OutputReportSize,
			FeatureReportLen: FeatureReportSize,
		},
	}
}

func (f *fakeTransport) Info() hid.DeviceInfo { return f.info }
func (f *fakeTransport) FlushInput() error    { f.flushed++; return nil }
func (f *fakeTransport) Close() error         { f.closed = true; return nil }

func (f *fakeTransport) WriteOutput(report []byte, _ time.Duration) error {
	cp := append([]byte(nil), report...)
	f.outputs = append(f.outputs, cp)
	return nil
}

func (f *fakeTransport) ReadInput(buf []byte, _ time.Duration) (int, error) {
	if len(f.inputQueue) == 0 {
		return 0, hid.ErrTimeout
	}
	next := f.inputQueue[0]
	f.inputQueue = f.inputQueue[1:]
	copy(buf, next)
	return len(next), nil
}

func (f *fakeTransport) SetFeature(report []byte) error {
	cp := append([]byte(nil), report...)
	f.features = append(f.features, cp)
	return nil
}

func (f *fakeTransport) GetFeature(report []byte) error { return nil }

func makeInputReply(payload ...byte) []byte {
	rep := make([]byte, InputReportSize)
	rep[0] = ReportID
	copy(rep[1:], payload)
	return rep
}

func TestAddressableLEDCount(t *testing.T) {
	if got := len(AddressableLEDs); got != 86 {
		t.Fatalf("len(AddressableLEDs) = %d, want 86", got)
	}
	seen := make(map[byte]bool, len(AddressableLEDs))
	for _, code := range AddressableLEDs {
		if seen[code] {
			t.Fatalf("duplicate LED code 0x%02X", code)
		}
		seen[code] = true
	}
	if !seen[0xF0] || !seen[0xFB] {
		t.Fatalf("expected SteelSeries (0xF0) and Media (0xFB) LEDs in list")
	}
}

func TestParseColorAndScale(t *testing.T) {
	c, err := ParseColor("#ff00aa")
	if err != nil {
		t.Fatalf("ParseColor error: %v", err)
	}
	if c != (Color{255, 0, 170}) {
		t.Fatalf("got %+v, want {255 0 170}", c)
	}
	if got := c.Scale(50); got != (Color{128, 0, 85}) {
		t.Fatalf("Scale(50) = %+v, want {128 0 85}", got)
	}
	red, err := ParseColor("RED")
	if err != nil || red != (Color{255, 0, 0}) {
		t.Fatalf("ParseColor(RED) = %+v, %v", red, err)
	}
}

func TestQueryStatus(t *testing.T) {
	ft := newFakeTransport()
	ft.inputQueue = [][]byte{
		makeInputReply(0x90, 0x00, '1', '.', '1', '9', '.', '7', 0x00),
		makeInputReply(0xF2, 0x00, 0x00),
		makeInputReply(0xF5, 0x00, 0x01),
	}

	kb, err := New(ft)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	st, err := kb.QueryStatus()
	if err != nil {
		t.Fatalf("QueryStatus: %v", err)
	}
	if st.Firmware != "1.19.7" {
		t.Fatalf("Firmware = %q, want 1.19.7", st.Firmware)
	}
	if st.LayoutName != "US (ANSI)" {
		t.Fatalf("LayoutName = %q, want US (ANSI)", st.LayoutName)
	}
	if st.RegionName != "US" {
		t.Fatalf("RegionName = %q, want US", st.RegionName)
	}
	if len(ft.outputs) != 3 {
		t.Fatalf("expected 3 output queries, got %d", len(ft.outputs))
	}
	if ft.outputs[0][1] != 0x90 || ft.outputs[1][1] != 0xF2 || ft.outputs[2][1] != 0xF5 {
		t.Fatalf("unexpected query opcodes: %02X %02X %02X", ft.outputs[0][1], ft.outputs[1][1], ft.outputs[2][1])
	}
}

func TestDirectRGBAndClear(t *testing.T) {
	ft := newFakeTransport()
	kb, err := New(ft)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if err := kb.SetSolidColor(Color{255, 0, 0}); err != nil {
		t.Fatalf("SetSolidColor: %v", err)
	}
	if len(ft.outputs) != 1 || ft.outputs[0][0] != 0x00 || ft.outputs[0][1] != 0x4B {
		t.Fatalf("expected initial 0x4B output report, got %v", ft.outputs)
	}
	if len(ft.features) != 1 {
		t.Fatalf("expected 1 feature report, got %d", len(ft.features))
	}
	rep := ft.features[0]
	if len(rep) != FeatureReportSize {
		t.Fatalf("feature report len = %d, want %d", len(rep), FeatureReportSize)
	}
	if rep[0] != 0x00 || rep[1] != 0x40 || rep[2] != 86 {
		t.Fatalf("unexpected header: %02X %02X %02X", rep[0], rep[1], rep[2])
	}
	// First LED is 0x04 ('A') -> red
	if rep[3] != 0x04 || rep[4] != 255 || rep[5] != 0 || rep[6] != 0 {
		t.Fatalf("unexpected first LED entry: %02X %02X %02X %02X", rep[3], rep[4], rep[5], rep[6])
	}
	// Last LED (index 85) is 0xFB (media button) -> red
	lastPos := 3 + 85*4
	if rep[lastPos] != 0xFB || rep[lastPos+1] != 255 || rep[lastPos+2] != 0 || rep[lastPos+3] != 0 {
		t.Fatalf("unexpected last LED entry: %02X %02X %02X %02X",
			rep[lastPos], rep[lastPos+1], rep[lastPos+2], rep[lastPos+3])
	}

	// Second call should NOT resend 0x4B while already in direct mode.
	if err := kb.SetKeyColors(map[byte]Color{0x1A: {0, 255, 0}}, Color{0, 0, 255}); err != nil {
		t.Fatalf("SetKeyColors: %v", err)
	}
	if len(ft.outputs) != 1 {
		t.Fatalf("expected 0x4B to be sent once, outputs=%d", len(ft.outputs))
	}

	// Clear sends 0x41 and resets directActive.
	if err := kb.ClearLighting(); err != nil {
		t.Fatalf("ClearLighting: %v", err)
	}
	if len(ft.outputs) != 2 || ft.outputs[1][1] != 0x41 {
		t.Fatalf("expected 0x41 clear output report, got %02X", ft.outputs[1][1])
	}
}

func TestOLEDLiveAndClear(t *testing.T) {
	ft := newFakeTransport()
	kb, err := New(ft)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	bmp := oled.New()
	bmp.Set(0, 0, true)
	bmp.Set(127, 39, true)

	if err := kb.SetOLEDLive(bmp); err != nil {
		t.Fatalf("SetOLEDLive: %v", err)
	}
	if len(ft.features) != 1 {
		t.Fatalf("expected 1 feature report, got %d", len(ft.features))
	}
	rep := ft.features[0]
	if len(rep) != FeatureReportSize {
		t.Fatalf("len = %d, want %d", len(rep), FeatureReportSize)
	}
	if rep[0] != 0x00 || rep[1] != 0x1F || rep[2] != 0x81 {
		t.Fatalf("unexpected OLED header: %02X %02X %02X", rep[0], rep[1], rep[2])
	}
	if rep[3] != 0x01 {
		t.Fatalf("rep[3] = 0x%02X, want 0x01", rep[3])
	}
	if rep[3+oled.PackedSize-1] != 0x80 {
		t.Fatalf("last pixel byte = 0x%02X, want 0x80", rep[3+oled.PackedSize-1])
	}
	if rep[643] != 0x00 || rep[644] != 0x00 {
		t.Fatalf("expected zero trailing padding, got %02X %02X", rep[643], rep[644])
	}

	if err := kb.ClearOLED(); err != nil {
		t.Fatalf("ClearOLED: %v", err)
	}
	if len(ft.outputs) != 1 || ft.outputs[0][0] != 0x00 || ft.outputs[0][1] != 0x1F || ft.outputs[0][2] != 0x82 {
		t.Fatalf("unexpected OLED clear output report: %v", ft.outputs)
	}
}
