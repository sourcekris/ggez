package razer

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/sourcekris/ggez/internal/hid"
)

type mockTransport struct {
	info      hid.DeviceInfo
	lastReq   Report
	reqs      []Report
	responder func(req Report) Report
}

func (t *mockTransport) Info() hid.DeviceInfo                       { return t.info }
func (t *mockTransport) FlushInput() error                          { return nil }
func (t *mockTransport) WriteOutput([]byte, time.Duration) error    { return nil }
func (t *mockTransport) ReadInput([]byte, time.Duration) (int, error) { return 0, nil }
func (t *mockTransport) Close() error                               { return nil }

func (t *mockTransport) SetFeature(report []byte) error {
	r, err := ParseHIDBuffer(report)
	if err != nil {
		return err
	}
	t.lastReq = r
	t.reqs = append(t.reqs, r)
	return nil
}

func (t *mockTransport) GetFeature(report []byte) error {
	resp := t.responder(t.lastReq)
	buf := resp.ToHIDBuffer()
	copy(report, buf[:])
	return nil
}

func TestReportCRCAndRoundTrip(t *testing.T) {
	req := CmdSetDPI(1600, 800)
	buf := req.ToHIDBuffer()
	if buf[0] != 0x00 || buf[1] != StatusNew || buf[2] != TIDMouse {
		t.Fatalf("unexpected header: %x", buf[:9])
	}
	if buf[6] != 0x07 || buf[7] != 0x04 || buf[8] != 0x05 {
		t.Fatalf("unexpected size/class/id: %x", buf[6:9])
	}
	if buf[89] != CalculateCRC(buf[1:]) {
		t.Fatalf("CRC mismatch: got 0x%02X want 0x%02X", buf[89], CalculateCRC(buf[1:]))
	}
	back, err := ParseHIDBuffer(buf[:])
	if err != nil {
		t.Fatalf("ParseHIDBuffer: %v", err)
	}
	if back != req {
		t.Fatalf("round-trip mismatch:\ngot  %+v\nwant %+v", back, req)
	}
}

func TestDPIStagesEncoding(t *testing.T) {
	r := CmdSetDPIStages(2, []DPIPair{{400, 400}, {800, 800}, {1600, 1600}})
	if r.DataSize != 0x26 || r.CommandClass != 0x04 || r.CommandID != 0x06 {
		t.Fatalf("unexpected header: sz=0x%02X cls=0x%02X id=0x%02X", r.DataSize, r.CommandClass, r.CommandID)
	}
	a := r.Arguments
	if a[0] != VarStore || a[1] != 2 || a[2] != 3 {
		t.Fatalf("unexpected prefix: %x", a[:3])
	}
	// Stage 1: 1-based id=1, 400x400 (0x0190)
	if a[3] != 1 || binary.BigEndian.Uint16(a[4:6]) != 400 || binary.BigEndian.Uint16(a[6:8]) != 400 {
		t.Fatalf("stage 1 mismatch: %x", a[3:10])
	}
	// Stage 2: id=2, 800x800 (0x0320)
	if a[10] != 2 || binary.BigEndian.Uint16(a[11:13]) != 800 {
		t.Fatalf("stage 2 mismatch: %x", a[10:17])
	}
}

func TestPollingCodeRoundTrips(t *testing.T) {
	for _, hz := range []uint16{125, 250, 500, 1000, 2000, 4000, 8000} {
		code, ok := PollingCodeHyper(hz)
		if !ok {
			t.Fatalf("PollingCodeHyper(%d) failed", hz)
		}
		back, ok := PollingFromCodeHyper(code)
		if !ok || back != hz {
			t.Fatalf("PollingFromCodeHyper(0x%02X) = %d, %v (want %d)", code, back, ok, hz)
		}
	}
	for _, hz := range []uint16{125, 250, 500, 1000} {
		code, ok := PollingCodeClassic(hz)
		if !ok {
			t.Fatalf("PollingCodeClassic(%d) failed", hz)
		}
		back, ok := PollingFromCodeClassic(code)
		if !ok || back != hz {
			t.Fatalf("PollingFromCodeClassic(0x%02X) = %d, %v", code, back, ok)
		}
	}
}

func TestPercentScalingAndIdleClamping(t *testing.T) {
	if PercentToByte(100) != 255 || PercentToByte(0) != 0 {
		t.Fatalf("bad endpoints")
	}
	if ByteToPercent(0x4D) != 30 {
		t.Fatalf("ByteToPercent(0x4D) = %d, want 30", ByteToPercent(0x4D))
	}
	rLow := CmdSetIdleTime(10)
	if binary.BigEndian.Uint16(rLow.Arguments[0:2]) != 60 {
		t.Fatalf("idle min clamp failed")
	}
	rHigh := CmdSetIdleTime(3000)
	if binary.BigEndian.Uint16(rHigh.Arguments[0:2]) != 900 {
		t.Fatalf("idle max clamp failed")
	}
}

func TestButtonActionParserAndFormatter(t *testing.T) {
	def := MouseButtonFn(0x04)
	cases := []struct {
		expr string
		want string
	}{
		{"hypershift", "Hypershift"},
		{"off", "Disabled"},
		{"default", "Back"},
		{"dpi-cycle", "DPI Cycle"},
		{"dpi-up", "DPI Up"},
		{"dpi-down", "DPI Down"},
		{"dpi-stage:3", "DPI Stage 3"},
		{"clutch:400", "Clutch 400 DPI"},
		{"double-click", "Double Click"},
		{"vol-up", "Media: Volume Up"},
		{"play", "Media: Play/Pause"},
		{"ctrl+c", "Ctrl+C"},
		{"alt+tab", "Alt+Tab"},
		{"ctrl+shift+f5", "Ctrl+Shift+F5"},
	}
	for _, tc := range cases {
		fn, err := ParseButtonAction(tc.expr, def)
		if err != nil {
			t.Fatalf("ParseButtonAction(%q): %v", tc.expr, err)
		}
		if got := fn.Describe(); got != tc.want {
			t.Errorf("ParseButtonAction(%q).Describe() = %q, want %q", tc.expr, got, tc.want)
		}
	}
}

func TestMouseMockOperations(t *testing.T) {
	spec, _ := SpecForPID(PIDHyperPollingDongle)
	tr := &mockTransport{
		info: hid.DeviceInfo{VendorID: VendorID, ProductID: PIDHyperPollingDongle, FeatureReportLen: HIDBufLen},
		responder: func(req Report) Report {
			resp := req
			resp.Status = StatusSuccessful
			switch {
			case req.CommandClass == 0x00 && req.CommandID == 0x81:
				resp.Arguments[0], resp.Arguments[1] = 2, 0
			case req.CommandClass == 0x00 && req.CommandID == 0xBF:
				// Paired DeathAdder V3 Pro Wireless (0x00B7)
				copy(resp.Arguments[:], []byte{0x01, 0x01, 0x00, 0xB7})
			case req.CommandClass == 0x07 && req.CommandID == 0x80:
				resp.Arguments[1] = 0xFF
			case req.CommandClass == 0x07 && req.CommandID == 0x84:
				resp.Arguments[1] = 0x01
			case req.CommandClass == 0x07 && req.CommandID == 0x83:
				binary.BigEndian.PutUint16(resp.Arguments[0:2], 180)
			case req.CommandClass == 0x07 && req.CommandID == 0x81:
				resp.Arguments[0] = 0x4D
			case req.CommandClass == 0x00 && req.CommandID == 0xC0:
				resp.Arguments[1] = 0x02 // 4000 Hz
			case req.CommandClass == 0x04 && req.CommandID == 0x85:
				resp.Arguments[0] = VarStore
				binary.BigEndian.PutUint16(resp.Arguments[1:3], 1600)
				binary.BigEndian.PutUint16(resp.Arguments[3:5], 1600)
			case req.CommandClass == 0x04 && req.CommandID == 0x86:
				resp.Arguments[0], resp.Arguments[1], resp.Arguments[2] = VarStore, 2, 2
				resp.Arguments[3] = 1
				binary.BigEndian.PutUint16(resp.Arguments[4:6], 800)
				binary.BigEndian.PutUint16(resp.Arguments[6:8], 800)
				resp.Arguments[10] = 2
				binary.BigEndian.PutUint16(resp.Arguments[11:13], 1600)
				binary.BigEndian.PutUint16(resp.Arguments[13:15], 1600)
			case req.CommandClass == 0x02 && req.CommandID == 0x8C:
				fn := MouseButtonFn(req.Arguments[1])
				if req.Arguments[2] == 1 && req.Arguments[1] == 0x05 {
					fn = ConsumerFn(0x00E9)
				}
				copy(resp.Arguments[3:10], fn[:])
			}
			return resp
		},
	}

	m := NewWithTransport(tr, spec)
	m.SetWait(0)

	snap, err := m.QueryStatus()
	if err != nil {
		t.Fatalf("QueryStatus: %v", err)
	}
	if snap.ModelName != "Razer DeathAdder V3 Pro" || snap.Firmware != "2.0" {
		t.Fatalf("unexpected identity: %+v", snap)
	}
	if snap.Battery.Percent != 100 || !snap.Battery.Charging || snap.PollingHz != 4000 {
		t.Fatalf("unexpected telemetry: batt=%+v poll=%d", snap.Battery, snap.PollingHz)
	}
	if snap.IdleSeconds != 180 || snap.LowBattPct != 30 {
		t.Fatalf("unexpected power: idle=%d low=%d", snap.IdleSeconds, snap.LowBattPct)
	}

	// Verify HyperPolling SetPollingRate issues dual writes (arg0=0x00 then 0x01).
	tr.reqs = nil
	if err := m.SetPollingRate(8000); err != nil {
		t.Fatalf("SetPollingRate(8000): %v", err)
	}
	if len(tr.reqs) != 2 || tr.reqs[0].Arguments[0] != 0x00 || tr.reqs[1].Arguments[0] != 0x01 || tr.reqs[1].Arguments[1] != 0x01 {
		t.Fatalf("expected dual 8000Hz write, got %+v", tr.reqs)
	}

	// Verify Hypershift button read.
	fn, err := m.Button(0x05, true)
	if err != nil || fn.Describe() != "Media: Volume Up" {
		t.Fatalf("Hypershift Forward button = %q, err=%v", fn.Describe(), err)
	}
}

func TestDeathAdderV3WiredSpecAndGuards(t *testing.T) {
	spec, ok := SpecForPID(PIDDeathAdderV3Wired)
	if !ok {
		t.Fatalf("PIDDeathAdderV3Wired (0x00B2) missing from SupportedSpecs")
	}
	if spec.HasBattery || spec.Wireless || spec.Polling != PollingHyperPolling {
		t.Fatalf("unexpected wired V3 spec: %+v", spec)
	}
	m := NewWithTransport(&mockTransport{
		info: hid.DeviceInfo{VendorID: VendorID, ProductID: PIDDeathAdderV3Wired, FeatureReportLen: HIDBufLen},
		responder: func(req Report) Report {
			resp := req
			resp.Status = StatusSuccessful
			return resp
		},
	}, spec)
	m.SetWait(0)

	if err := m.SetIdleTime(180); err == nil {
		t.Fatalf("expected SetIdleTime to fail on wired-only mouse")
	}
	if err := m.SetLowBatteryThreshold(25); err == nil {
		t.Fatalf("expected SetLowBatteryThreshold to fail on wired-only mouse")
	}
	if err := m.SetPollingRate(8000); err != nil {
		t.Fatalf("expected 8000 Hz to succeed on wired DeathAdder V3: %v", err)
	}
}
