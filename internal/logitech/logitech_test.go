package logitech

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/sourcekris/ggez/internal/hid"
)

type mockPacketIO struct {
	info        hid.DeviceInfo
	shortQueue  [][]byte
	longQueue   [][]byte
	onShort     func(req []byte) (shortResp, longResp []byte)
	onLong      func(req []byte) []byte
	longHistory [][]byte
}

func (m *mockPacketIO) Info() hid.DeviceInfo { return m.info }
func (m *mockPacketIO) HasShort() bool       { return m.onShort != nil }
func (m *mockPacketIO) Flush()               { m.shortQueue, m.longQueue = nil, nil }
func (m *mockPacketIO) Close() error         { return nil }

func (m *mockPacketIO) WriteShort(pkt []byte, _ time.Duration) error {
	if m.onShort != nil {
		sr, lr := m.onShort(pkt)
		if sr != nil {
			m.shortQueue = append(m.shortQueue, sr)
		}
		if lr != nil {
			m.longQueue = append(m.longQueue, lr)
		}
	}
	return nil
}

func (m *mockPacketIO) ReadShort(buf []byte, _ time.Duration) (int, error) {
	if len(m.shortQueue) == 0 {
		return 0, hid.ErrTimeout
	}
	p := m.shortQueue[0]
	m.shortQueue = m.shortQueue[1:]
	copy(buf, p)
	return len(p), nil
}

func (m *mockPacketIO) WriteLong(pkt []byte, _ time.Duration) error {
	cp := append([]byte(nil), pkt...)
	m.longHistory = append(m.longHistory, cp)
	if m.onLong != nil {
		if lr := m.onLong(pkt); lr != nil {
			m.longQueue = append(m.longQueue, lr)
		}
	}
	return nil
}

func (m *mockPacketIO) ReadLong(buf []byte, _ time.Duration) (int, error) {
	if len(m.longQueue) == 0 {
		return 0, hid.ErrTimeout
	}
	p := m.longQueue[0]
	m.longQueue = m.longQueue[1:]
	copy(buf, p)
	return len(p), nil
}

func buildM650Mock(t *testing.T) (*Device, *mockPacketIO) {
	t.Helper()
	var currentDPI uint16 = 1000
	friendly := "Logi M650 L B"
	remaps := map[uint16]uint16{}

	feats := []FeatureEntry{
		{Index: 1, ID: FeatFeatureSet, Version: 2},
		{Index: 2, ID: FeatDeviceFWVersion, Version: 4},
		{Index: 3, ID: FeatDeviceName, Version: 0},
		{Index: 4, ID: FeatFriendlyName, Version: 0},
		{Index: 5, ID: FeatUnifiedBattery, Version: 3},
		{Index: 6, ID: FeatReprogControlsV4, Version: 5},
		{Index: 7, ID: FeatAdjustableDPI, Version: 2},
	}

	ctrls := []ControlInfo{
		{CID: 0x0050, TID: 0x0038, Flags: 0x01, Group: 1, GroupMask: 0x00},
		{CID: 0x0051, TID: 0x0039, Flags: 0x01, Group: 1, GroupMask: 0x00},
		{CID: 0x0052, TID: 0x003A, Flags: 0x31, Group: 3, GroupMask: 0x07},
		{CID: 0x0053, TID: 0x003C, Flags: 0x31, Group: 2, GroupMask: 0x03},
		{CID: 0x0056, TID: 0x003E, Flags: 0x31, Group: 2, GroupMask: 0x03},
	}

	io := &mockPacketIO{
		info: hid.DeviceInfo{VendorID: VendorID, ProductID: PIDLogiBolt, UsagePage: HIDPPUsagePage, Usage: UsageLong, InputReportLen: 20, OutputReportLen: 20},
		onShort: func(req []byte) ([]byte, []byte) {
			if req[2] == 0x83 && req[3] == 0xB5 && req[4] == 0x52 {
				r := make([]byte, 20)
				r[0], r[1], r[2], r[3], r[4] = LongReportID, DeviceIdxRecvr, 0x83, 0xB5, 0x52
				binary.LittleEndian.PutUint16(r[6:8], 0xB032)
				return nil, r
			}
			if req[2] == 0x83 && req[3] == 0xB5 && req[4] == 0x62 {
				r := make([]byte, 20)
				r[0], r[1], r[2], r[3], r[4] = LongReportID, DeviceIdxRecvr, 0x83, 0xB5, 0x62
				r[6] = byte(len(friendly))
				copy(r[7:], friendly)
				return nil, r
			}
			return nil, nil
		},
		onLong: func(req []byte) []byte {
			resp := make([]byte, 20)
			resp[0], resp[1], resp[2], resp[3] = LongReportID, req[1], req[2], req[3]
			featIdx := req[2]
			fn := req[3] >> 4

			switch featIdx {
			case 0x00: // Root
				if fn == 0x01 {
					resp[4], resp[5], resp[6] = 4, 5, req[6]
				} else if fn == 0x00 {
					want := binary.BigEndian.Uint16(req[4:6])
					for _, f := range feats {
						if f.ID == want {
							resp[4] = f.Index
						}
					}
				}
			case 1: // IFeatureSet
				if fn == 0x00 {
					resp[4] = byte(len(feats))
				} else if fn == 0x01 {
					idx := int(req[4]) - 1
					if idx >= 0 && idx < len(feats) {
						binary.BigEndian.PutUint16(resp[4:6], feats[idx].ID)
						resp[6] = feats[idx].Flags
						resp[7] = feats[idx].Version
					}
				}
			case 2: // FW Version
				if fn == 0x00 {
					resp[4] = 1
					copy(resp[5:9], []byte{0x16, 0x5E, 0xD6, 0x6C})
				} else if fn == 0x01 {
					resp[4] = 0x00
					copy(resp[5:8], "RBM")
					resp[8], resp[9] = 0x16, 0x10
					binary.BigEndian.PutUint16(resp[10:12], 0x0014)
				}
			case 3: // Device Name
				full := "Signature M650 L For Business"
				if fn == 0x00 {
					resp[4] = byte(len(full))
				} else if fn == 0x01 {
					off := int(req[4])
					if off < len(full) {
						copy(resp[4:], full[off:])
					}
				} else if fn == 0x02 {
					resp[4] = 3
				}
			case 4: // Friendly Name
				switch fn {
				case 0x00:
					resp[4] = byte(len(friendly))
					resp[5] = 18
				case 0x01:
					off := int(req[4])
					resp[4] = byte(off)
					if off < len(friendly) {
						copy(resp[5:], friendly[off:])
					}
				case 0x03:
					off := int(req[4])
					if off == 0 {
						friendly = trimPrintable(req[5:])
					}
				case 0x04:
					friendly = "Logi M650 L B"
				}
			case 5: // Unified Battery
				if fn == 0x00 {
					resp[4], resp[5] = 0x0F, 0x02
				} else if fn == 0x01 {
					resp[4], resp[5], resp[6] = 90, 0x08, 0
				}
			case 6: // Reprog Controls V4
				switch fn {
				case 0x00:
					resp[4] = byte(len(ctrls))
				case 0x01:
					c := ctrls[req[4]]
					binary.BigEndian.PutUint16(resp[4:6], c.CID)
					binary.BigEndian.PutUint16(resp[6:8], c.TID)
					resp[8], resp[9], resp[10], resp[11], resp[12] = c.Flags, c.Pos, c.Group, c.GroupMask, c.Flags2
				case 0x02:
					cid := binary.BigEndian.Uint16(req[4:6])
					binary.BigEndian.PutUint16(resp[4:6], cid)
					binary.BigEndian.PutUint16(resp[7:9], remaps[cid])
				case 0x03:
					cid := binary.BigEndian.Uint16(req[4:6])
					target := binary.BigEndian.Uint16(req[7:9])
					if target == cid {
						delete(remaps, cid)
					} else if target != 0 {
						remaps[cid] = target
					}
				}
			case 7: // Adjustable DPI
				switch fn {
				case 0x01:
					resp[4] = 0
					binary.BigEndian.PutUint16(resp[5:7], 400)
					binary.BigEndian.PutUint16(resp[7:9], 0xE064) // step 100
					binary.BigEndian.PutUint16(resp[9:11], 4000)
				case 0x02:
					resp[4] = 0
					binary.BigEndian.PutUint16(resp[5:7], currentDPI)
					binary.BigEndian.PutUint16(resp[7:9], 1000)
				case 0x03:
					currentDPI = binary.BigEndian.Uint16(req[5:7])
				}
			}
			return resp
		},
	}

	spec, _ := LookupReceiver(PIDLogiBolt)
	ch := NewChannel(io, spec)
	ch.SetTimeout(100 * time.Millisecond)

	slots := ch.BoltPairedSlots()
	if len(slots) != 1 || slots[0].Slot != 2 || slots[0].WPID != 0xB032 {
		t.Fatalf("BoltPairedSlots() = %+v, want slot 2 WPID 0xB032", slots)
	}

	dev, err := OpenSlot(ch, 2, 0xB032)
	if err != nil {
		t.Fatalf("OpenSlot: %v", err)
	}
	return dev, io
}

func TestM650FullProtocolRoundTrip(t *testing.T) {
	dev, _ := buildM650Mock(t)
	defer dev.Close()

	snap, err := dev.QueryStatus()
	if err != nil {
		t.Fatalf("QueryStatus: %v", err)
	}
	if snap.ModelName != "Signature M650 L For Business" || snap.ShortName != "Signature M650 L" {
		t.Fatalf("unexpected model names: %q / %q", snap.ModelName, snap.ShortName)
	}
	if snap.Firmware != "RBM 16.10.0014" || snap.Battery.Percent != 90 || snap.Battery.Level != "Full" {
		t.Fatalf("unexpected fw/batt: fw=%q batt=%+v", snap.Firmware, snap.Battery)
	}
	if snap.DPICaps.Min != 400 || snap.DPICaps.Max != 4000 || snap.DPICaps.Step != 100 || snap.CurrentDPI != 1000 {
		t.Fatalf("unexpected DPI: caps=%+v cur=%d", snap.DPICaps, snap.CurrentDPI)
	}

	// Verify DPI clamping/snapping and SetDPI round-trip.
	if got := snap.DPICaps.ClampAndSnap(1560); got != 1600 {
		t.Fatalf("ClampAndSnap(1560) = %d, want 1600", got)
	}
	if err := dev.SetDPI(1600); err != nil {
		t.Fatalf("SetDPI(1600): %v", err)
	}
	if cur, _, err := dev.DPI(); err != nil || cur != 1600 {
		t.Fatalf("DPI() after set = %d, err=%v", cur, err)
	}

	// Verify hardware button remap (swap Back 0x0053 -> Forward 0x0056) and reset.
	if err := dev.RemapControl(0x0053, 0x0056); err != nil {
		t.Fatalf("RemapControl: %v", err)
	}
	ctrls, err := dev.Controls()
	if err != nil {
		t.Fatalf("Controls: %v", err)
	}
	if ctrls[3].RemapCID != 0x0056 || !ctrls[3].IsCustomRemapped() {
		t.Fatalf("expected Back remapped to 0x0056, got %+v", ctrls[3])
	}
	if err := dev.ResetControl(0x0053); err != nil {
		t.Fatalf("ResetControl: %v", err)
	}
	ctrls, _ = dev.Controls()
	if ctrls[3].IsCustomRemapped() {
		t.Fatalf("expected Back reset to default, got %+v", ctrls[3])
	}

	// Verify Friendly Name set & reset.
	if err := dev.SetFriendlyName("Desk M650L"); err != nil {
		t.Fatalf("SetFriendlyName: %v", err)
	}
	if fn, _, err := dev.FriendlyName(); err != nil || fn != "Desk M650L" {
		t.Fatalf("FriendlyName() = %q, err=%v", fn, err)
	}
	if err := dev.ResetFriendlyName(); err != nil {
		t.Fatalf("ResetFriendlyName: %v", err)
	}
	if fn, _, _ := dev.FriendlyName(); fn != "Logi M650 L B" {
		t.Fatalf("FriendlyName() after reset = %q", fn)
	}
}

func TestProbeReceiversPairsShortAndLong(t *testing.T) {
	links := ProbeReceivers([]hid.DeviceInfo{
		{VendorID: VendorID, ProductID: PIDLogiBolt, UsagePage: HIDPPUsagePage, Usage: UsageShort, InputReportLen: 7, OutputReportLen: 7, Path: `\\?\hid#vid_046d&pid_c548&mi_02&col01#a&2a985a21&0&0000#{4d1e55b2-f16f-11cf-88cb-001111000030}`},
		{VendorID: VendorID, ProductID: PIDLogiBolt, UsagePage: HIDPPUsagePage, Usage: UsageLong, InputReportLen: 20, OutputReportLen: 20, Path: `\\?\hid#vid_046d&pid_c548&mi_02&col02#a&2a985a21&0&0001#{4d1e55b2-f16f-11cf-88cb-001111000030}`},
	})
	if len(links) != 1 || links[0].ShortInfo == nil || !links[0].Spec.IsBolt {
		t.Fatalf("unexpected links: %+v", links)
	}
}
