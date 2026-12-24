package barracuda

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/sourcekris/ggez/internal/hid"
)

func TestCRC16XMODEMAndFraming(t *testing.T) {
	// Standard XMODEM check value.
	if got := CRC16XMODEM([]byte("123456789")); got != 0x31C3 {
		t.Fatalf("CRC16XMODEM(123456789) = 0x%04X, want 0x31C3", got)
	}

	// Exact verified live frame for YS-Tech remote mode ON (seq=1):
	// 02 80 07 33 3E 50 41 0E 01 02 E1 01
	payload := BuildRACEPayload(groupLink, 1, []byte{0x02, linkSetRoute, 0x01})
	rep, err := BuildYSTechReport(payload)
	if err != nil {
		t.Fatalf("BuildYSTechReport: %v", err)
	}
	wantPrefix, _ := hex.DecodeString("028007333e50410e0102e101")
	if !bytes.Equal(rep[:len(wantPrefix)], wantPrefix) {
		t.Fatalf("YS-Tech frame prefix = %x, want %x", rep[:len(wantPrefix)], wantPrefix)
	}

	// Macronix frame: 01 80 07 50 41 0E 01 02 E1 01
	mRep, err := BuildMacronixReport(payload)
	if err != nil {
		t.Fatalf("BuildMacronixReport: %v", err)
	}
	wantMPrefix, _ := hex.DecodeString("01800750410e0102e101")
	if !bytes.Equal(mRep[:len(wantMPrefix)], wantMPrefix) {
		t.Fatalf("Macronix frame prefix = %x, want %x", mRep[:len(wantMPrefix)], wantMPrefix)
	}
}

func TestFrameStreamReassemblyAndEvents(t *testing.T) {
	// Back-to-back ack + battery reply in a single YS-Tech report.
	ack, _ := hex.DecodeString("504901c05931290103000e8400")
	reply, _ := hex.DecodeString("504908fab8ce1701040021010126")
	rep := append([]byte{ReportIDYSTech, byte(len(ack) + len(reply))}, ack...)
	rep = append(rep, reply...)

	var fs FrameStream
	frames := fs.Feed(ExtractChunk(rep, BridgeYSTech))
	if len(frames) != 2 {
		t.Fatalf("got %d frames, want 2", len(frames))
	}
	if !bytes.Equal(frames[0], ack) || !bytes.Equal(frames[1], reply) {
		t.Fatalf("reassembled frames mismatch")
	}
	if _, ok := ParseUnsolicitedEvent(reply); ok {
		t.Fatalf("op=01 reply must not be treated as unsolicited event")
	}

	// Split Macronix unsolicited link frame across two reports + media key ignored.
	linkFrame, _ := hex.DecodeString("504908f70d326900040020020101")
	r1 := append([]byte{ReportIDMacronix, opTunnel, 6}, linkFrame[:6]...)
	r2 := append([]byte{ReportIDMacronix, opTunnel, 8}, linkFrame[6:]...)
	media := []byte{0x02, 0x00, 0x02, 0x00, 0x00}

	fs.Reset()
	if got := fs.Feed(ExtractChunk(r1, BridgeMacronix)); len(got) != 0 {
		t.Fatalf("expected 0 complete frames after partial chunk, got %d", len(got))
	}
	if got := fs.Feed(ExtractChunk(media, BridgeMacronix)); len(got) != 0 {
		t.Fatalf("media report should be ignored")
	}
	got := fs.Feed(ExtractChunk(r2, BridgeMacronix))
	if len(got) != 1 || !bytes.Equal(got[0], linkFrame) {
		t.Fatalf("failed to reassemble split Macronix frame")
	}
	ev, ok := ParseUnsolicitedEvent(got[0])
	if !ok || ev.Kind != "link" || ev.Value != 1 {
		t.Fatalf("ParseUnsolicitedEvent = %+v (%v), want link=1", ev, ok)
	}
}

func TestProbeDongles(t *testing.T) {
	devs := []hid.DeviceInfo{
		{Path: `\\?\hid#vid_1532&pid_0550&col01`, VendorID: VendorID, ProductID: PIDYSTech, UsagePage: 0x000C, InputReportLen: 3, OutputReportLen: 0},
		{Path: `\\?\hid#vid_1532&pid_0550&col02`, VendorID: VendorID, ProductID: PIDYSTech, UsagePage: 0xFF00, InputReportLen: 64, OutputReportLen: 64},
		{Path: `\\?\hid#vid_1532&pid_0552&col02`, VendorID: VendorID, ProductID: PIDMacronix, UsagePage: 0xFF00, InputReportLen: 64, OutputReportLen: 64},
		{Path: `\\?\hid#vid_1532&pid_00b3&col02`, VendorID: VendorID, ProductID: 0x00B3, UsagePage: 0xFF00, InputReportLen: 64, OutputReportLen: 64},
	}
	found := ProbeDongles(devs)
	if len(found) != 2 {
		t.Fatalf("ProbeDongles found %d, want 2", len(found))
	}
	if found[0].Bridge != BridgeYSTech || found[1].Bridge != BridgeMacronix {
		t.Fatalf("unexpected bridges: %+v", found)
	}
}

// mockDongle simulates a live Barracuda X (2022) YS-Tech or Macronix receiver.
type mockDongle struct {
	bridge      BridgeKind
	linked      bool
	remote      bool
	busyFirst   bool
	wedgeWrites bool
	powerOffs   int

	firmware   [4]byte
	battery    byte
	voltageMV  uint16
	cable      byte
	rssi       int8
	eqPreset   EQPreset
	customEQ   [EQBandCount]byte
	gamingMode byte
	dnd        byte
	standby    byte

	inQueue [][]byte
	lastAck byte
}

func newMockDongle(bridge BridgeKind) *mockDongle {
	return &mockDongle{
		bridge:    bridge,
		linked:    true,
		busyFirst: bridge == BridgeYSTech, // simulate initial 'F' retry seen on real 0550
		firmware:  [4]byte{1, 7, 0, 0},
		battery:   56,
		voltageMV: 3870,
		cable:     0,
		rssi:      -51,
		eqPreset:  EQDefault,
		customEQ:  [EQBandCount]byte{5, 5, 5, 5, 5, 5, 5, 5, 5, 5},
		standby:   15,
	}
}

func (m *mockDongle) Info() hid.DeviceInfo {
	pid := PIDYSTech
	if m.bridge == BridgeMacronix {
		pid = PIDMacronix
	}
	return hid.DeviceInfo{
		VendorID:        VendorID,
		ProductID:       pid,
		UsagePage:       VendorUsagePage,
		InputReportLen:  ReportLen,
		OutputReportLen: ReportLen,
	}
}

func (m *mockDongle) FlushInput() error          { m.inQueue = nil; return nil }
func (m *mockDongle) SetFeature([]byte) error    { return nil }
func (m *mockDongle) GetFeature([]byte) error    { return nil }
func (m *mockDongle) Close() error               { return nil }
func (m *mockDongle) GetInputReport(r []byte) error {
	r[0] = ReportIDYSTech
	r[1] = m.lastAck
	return nil
}

func (m *mockDongle) enqueuePI(group byte, payload []byte) {
	frame := make([]byte, 10+len(payload))
	frame[0] = 0x50
	frame[1] = 0x49
	frame[2] = group
	binary.LittleEndian.PutUint16(frame[8:10], uint16(len(payload)))
	copy(frame[10:], payload)

	rep := make([]byte, ReportLen)
	if m.bridge == BridgeYSTech {
		rep[0] = ReportIDYSTech
		rep[1] = byte(len(frame))
		copy(rep[2:], frame)
	} else {
		rep[0] = ReportIDMacronix
		rep[1] = opTunnel
		rep[2] = byte(len(frame))
		copy(rep[3:], frame)
	}
	m.inQueue = append(m.inQueue, rep)
}

func (m *mockDongle) WriteOutput(report []byte, _ time.Duration) error {
	if m.wedgeWrites {
		return hid.ErrTimeout
	}
	var payload []byte
	if m.bridge == BridgeYSTech {
		if report[0] != ReportIDYSTech || report[1] != opTunnel {
			m.lastAck = 'E'
			return nil
		}
		// Verify CRC-16/XMODEM over 64-byte frame with [3..4] zeroed.
		check := make([]byte, ReportLen)
		copy(check, report)
		wantCRC := binary.LittleEndian.Uint16(report[3:5])
		check[3], check[4] = 0, 0
		if CRC16XMODEM(check) != wantCRC {
			m.lastAck = 'C'
			return nil
		}
		if m.busyFirst {
			m.busyFirst = false
			m.lastAck = 'F'
			return nil
		}
		m.lastAck = 'O'
		payload = report[5 : 5+report[2]]
	} else {
		if report[0] == ReportIDMacronix && report[1] == opMacronixAppMode {
			rep := make([]byte, ReportLen)
			rep[0], rep[1], rep[2], rep[3] = ReportIDMacronix, opMacronixAppMode, 0x01, 0x01
			m.inQueue = append(m.inQueue, rep)
			return nil
		}
		payload = report[3 : 3+report[2]]
	}

	if len(payload) < 5 || payload[0] != 0x50 || payload[1] != 0x41 {
		return nil
	}
	group, seq := payload[2], payload[3]
	body := payload[4:]

	switch group {
	case groupLink:
		if len(body) >= 2 && body[1] == linkGetStatus {
			var v byte
			if m.linked {
				v = 1
			}
			m.enqueuePI(groupLink, []byte{linkGetStatus, v})
		} else if len(body) >= 3 && body[1] == linkSetRoute {
			wantRemote := body[2] == 1
			status := byte(0x00)
			if wantRemote && !m.linked {
				status = 0x01
			} else {
				m.remote = wantRemote
			}
			m.enqueuePI(groupAck, []byte{groupLink, 0x80 | seq, status})
		}

	case groupOTA:
		if !m.remote || len(body) < 3 {
			return nil
		}
		switch body[2] {
		case otaGetBattery:
			resp := []byte{groupOTA, 0x80 | seq, 0x00, byte(m.voltageMV), byte(m.voltageMV >> 8), 0, 0}
			m.enqueuePI(groupAck, resp)
		case otaGetRSSI:
			resp := []byte{groupOTA, 0x80 | seq, 0x00, byte(m.rssi), byte(m.rssi), 0x80, 0x80}
			m.enqueuePI(groupAck, resp)
		}

	case groupMMI:
		if m.remote && len(body) >= 4 && body[1] == 0x08 && body[2] == 0x00 && body[3] == 0x02 {
			m.powerOffs++
			m.linked = false
		}

	case groupCustomerData:
		if !m.remote || len(body) < 4 {
			return nil
		}
		cmd := body[1]
		if cmd&0x80 == 0 {
			// GET
			var val []byte
			switch cmd {
			case cmdVersion:
				val = m.firmware[:]
			case cmdBatteryPct:
				val = []byte{m.battery}
			case cmdCableState:
				val = []byte{m.cable}
			case cmdEQPreset:
				val = []byte{byte(m.eqPreset)}
			case cmdCustomEQ:
				val = m.customEQ[:]
			case cmdGamingMode:
				val = []byte{m.gamingMode}
			case cmdDND:
				val = []byte{m.dnd}
			case cmdStandby:
				val = []byte{m.standby}
			}
			if val != nil {
				resp := append([]byte{cmd, custOpReply, byte(len(val))}, val...)
				m.enqueuePI(groupCustomerData, resp)
			}
		} else {
			// SET
			base := cmd & 0x7F
			vLen := int(body[3])
			vals := body[4 : 4+vLen]
			switch base {
			case cmdEQPreset:
				m.eqPreset = EQPreset(vals[0])
			case cmdCustomEQ:
				copy(m.customEQ[:], vals)
			case cmdDND:
				m.dnd = vals[0]
			case cmdStandby:
				m.standby = vals[0]
			}
			m.enqueuePI(groupCustomerData, []byte{cmd, custOpReply, 0x01, 0x00})
		}
	}
	return nil
}

func (m *mockDongle) ReadInput(buf []byte, _ time.Duration) (int, error) {
	if len(m.inQueue) == 0 {
		return 0, hid.ErrTimeout
	}
	rep := m.inQueue[0]
	m.inQueue = m.inQueue[1:]
	copy(buf, rep)
	return len(rep), nil
}

func TestHeadsetRoundTripBothBridges(t *testing.T) {
	for _, bridge := range []BridgeKind{BridgeYSTech, BridgeMacronix} {
		t.Run(bridge.Name(), func(t *testing.T) {
			mock := newMockDongle(bridge)
			hs, err := NewWithTransport(mock, bridge)
			if err != nil {
				t.Fatalf("NewWithTransport: %v", err)
			}
			defer hs.Close()

			snap, err := hs.QueryStatus()
			if err != nil {
				t.Fatalf("QueryStatus: %v", err)
			}
			if !snap.Linked || snap.Firmware != "1.7.0.0" || snap.BatteryPercent != 56 || snap.VoltageMV != 3870 || snap.RSSI != -51 || snap.StandbyMin != 15 {
				t.Fatalf("unexpected initial snapshot: %+v", snap)
			}
			if mock.remote {
				t.Fatalf("expected local route restored after QueryStatus")
			}

			// Set EQ Preset, Custom EQ, Standby, DND.
			if err := hs.SetEQPreset(EQGame); err != nil {
				t.Fatalf("SetEQPreset: %v", err)
			}
			bands := [EQBandCount]int8{3, 2, 1, 0, -1, -1, 0, 1, 2, 3}
			if err := hs.SetCustomEQ(bands, true); err != nil {
				t.Fatalf("SetCustomEQ: %v", err)
			}
			if err := hs.SetStandby(30); err != nil {
				t.Fatalf("SetStandby: %v", err)
			}
			if err := hs.SetDND(true); err != nil {
				t.Fatalf("SetDND: %v", err)
			}

			snap2, err := hs.QueryStatus()
			if err != nil {
				t.Fatalf("QueryStatus after writes: %v", err)
			}
			if snap2.EQPreset != EQCustom || snap2.CustomEQ != bands || snap2.StandbyMin != 30 || !snap2.DND {
				t.Fatalf("snapshot after writes mismatch: %+v", snap2)
			}

			// PowerOff.
			if err := hs.PowerOff(); err != nil {
				t.Fatalf("PowerOff: %v", err)
			}
			if mock.powerOffs != 1 || mock.remote {
				t.Fatalf("powerOffs=%d remote=%v, want 1/false", mock.powerOffs, mock.remote)
			}

			// Now offline -> QueryStatus returns Linked=false with nil error.
			offSnap, err := hs.QueryStatus()
			if err != nil {
				t.Fatalf("offline QueryStatus returned error: %v", err)
			}
			if offSnap.Linked {
				t.Fatalf("expected Linked=false when headset is powered off")
			}
		})
	}
}

func TestWedgedDongleReturnsFriendlyError(t *testing.T) {
	mock := newMockDongle(BridgeYSTech)
	mock.wedgeWrites = true
	hs, err := NewWithTransport(mock, BridgeYSTech)
	if err != nil {
		t.Fatalf("NewWithTransport: %v", err)
	}
	_, err = hs.QueryStatus()
	if !errors.Is(err, ErrDongleUnresponsive) {
		t.Fatalf("got err=%v, want ErrDongleUnresponsive", err)
	}
}
