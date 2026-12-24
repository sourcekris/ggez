package logitech

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sourcekris/ggez/internal/hid"
)

// Standard Logitech HID++ 2.0+ feature UUIDs.
const (
	FeatRoot             uint16 = 0x0000
	FeatFeatureSet       uint16 = 0x0001
	FeatDeviceFWVersion  uint16 = 0x0003
	FeatDeviceName       uint16 = 0x0005
	FeatFriendlyName     uint16 = 0x0007
	FeatUnifiedBattery   uint16 = 0x1004
	FeatChangeHost       uint16 = 0x1814
	FeatHostsInfo        uint16 = 0x1815
	FeatReprogControlsV4 uint16 = 0x1B04
	FeatSmartShift       uint16 = 0x2110
	FeatSmartShiftEnh    uint16 = 0x2111
	FeatHiResWheel       uint16 = 0x2121
	FeatLowResWheel      uint16 = 0x2130
	FeatAdjustableDPI    uint16 = 0x2201
	FeatReportRate       uint16 = 0x8060
	FeatOnboardProfiles  uint16 = 0x8100
)

// FeatureEntry records one dynamically discovered HID++ 2.0 feature on a device.
type FeatureEntry struct {
	Index   byte
	ID      uint16
	Version byte
	Flags   byte
}

// FeatureName returns a concise readable name for well-known HID++ 2.0 features.
func FeatureName(id uint16) string {
	switch id {
	case FeatRoot:
		return "Root"
	case FeatFeatureSet:
		return "Feature Set"
	case FeatDeviceFWVersion:
		return "Firmware Info"
	case FeatDeviceName:
		return "Device Name"
	case FeatFriendlyName:
		return "Friendly Name"
	case FeatUnifiedBattery:
		return "Unified Battery"
	case FeatChangeHost:
		return "Change Host"
	case FeatHostsInfo:
		return "Hosts Info"
	case FeatReprogControlsV4:
		return "Reprogrammable Controls"
	case FeatSmartShift:
		return "SmartShift"
	case FeatSmartShiftEnh:
		return "SmartShift Enhanced"
	case FeatHiResWheel:
		return "Hi-Res Scroll Wheel"
	case FeatLowResWheel:
		return "Low-Res Scroll Wheel"
	case FeatAdjustableDPI:
		return "Adjustable DPI"
	case FeatReportRate:
		return "Report Rate"
	case FeatOnboardProfiles:
		return "Onboard Profiles"
	default:
		return fmt.Sprintf("Feature 0x%04X", id)
	}
}

// BatteryStatus holds live Unified Battery (0x1004) telemetry.
type BatteryStatus struct {
	Supported    bool
	Percent      int
	Level        string // Full, Good, Low, Critical
	Charging     bool
	Rechargeable bool
	StatusText   string
}

// DPICaps describes the supported DPI range or discrete values from 0x2201.
type DPICaps struct {
	Supported bool
	Min       uint16
	Max       uint16
	Step      uint16   // >0 when continuous min..max step; 0 when discrete list
	Values    []uint16 // populated when discrete list
}

// ClampAndSnap constrains dpi to the sensor's supported values.
func (c DPICaps) ClampAndSnap(dpi uint16) uint16 {
	if !c.Supported {
		return dpi
	}
	if len(c.Values) > 0 {
		best := c.Values[0]
		bestDiff := absDiffU16(dpi, best)
		for _, v := range c.Values[1:] {
			if d := absDiffU16(dpi, v); d < bestDiff {
				best = v
				bestDiff = d
			}
		}
		return best
	}
	if dpi < c.Min {
		return c.Min
	}
	if dpi > c.Max {
		return c.Max
	}
	if c.Step > 1 {
		offset := (dpi - c.Min + c.Step/2) / c.Step
		snapped := c.Min + offset*c.Step
		if snapped > c.Max {
			snapped = c.Max
		}
		return snapped
	}
	return dpi
}

// NextStep returns the next higher or lower valid DPI value (dir = +1 or -1).
func (c DPICaps) NextStep(cur uint16, dir int) uint16 {
	if !c.Supported {
		return cur
	}
	if len(c.Values) > 0 {
		idx := 0
		bestDiff := absDiffU16(cur, c.Values[0])
		for i, v := range c.Values {
			if d := absDiffU16(cur, v); d < bestDiff {
				bestDiff = d
				idx = i
			}
		}
		next := idx + dir
		if next < 0 {
			next = 0
		}
		if next >= len(c.Values) {
			next = len(c.Values) - 1
		}
		return c.Values[next]
	}
	step := c.Step
	if step == 0 {
		step = 100
	}
	target := int(cur) + dir*int(step)
	if target < int(c.Min) {
		target = int(c.Min)
	}
	if target > int(c.Max) {
		target = int(c.Max)
	}
	return c.ClampAndSnap(uint16(target))
}

func absDiffU16(a, b uint16) uint16 {
	if a >= b {
		return a - b
	}
	return b - a
}

// ControlInfo represents one physical/virtual control reported by 0x1B04.
type ControlInfo struct {
	CID       uint16
	TID       uint16
	Flags     byte
	Flags2    byte
	Pos       byte
	Group     byte
	GroupMask byte
	CurFlags  byte
	RemapCID  uint16 // 0x0000 or equal to CID means factory default
}

// IsMouseButton reports whether this control is a physical mouse button.
func (c ControlInfo) IsMouseButton() bool { return c.Flags&0x01 != 0 }

// IsRemappable reports whether hardware-native CID remapping is supported.
func (c ControlInfo) IsRemappable() bool { return c.Flags&0x10 != 0 && c.GroupMask != 0 }

// IsDivertable reports whether the button can emit host-diverted HID++ events.
func (c ControlInfo) IsDivertable() bool { return c.Flags&0x20 != 0 }

// IsVirtual reports a virtual / non-physical gesture or switch control.
func (c ControlInfo) IsVirtual() bool { return c.Flags&0x80 != 0 }

// EffectiveCID returns the currently active CID (defaulting to its own CID).
func (c ControlInfo) EffectiveCID() uint16 {
	if c.RemapCID != 0 {
		return c.RemapCID
	}
	return c.CID
}

// IsCustomRemapped reports whether the control is mapped away from its default.
func (c ControlInfo) IsCustomRemapped() bool {
	return c.RemapCID != 0 && c.RemapCID != c.CID
}

// AllowedTargets filters all controls to the valid hardware remap targets
// permitted by this control's GroupMask.
func (c ControlInfo) AllowedTargets(all []ControlInfo) []ControlInfo {
	if !c.IsRemappable() {
		return nil
	}
	var out []ControlInfo
	for _, cand := range all {
		if cand.Group >= 1 && cand.Group <= 8 && (c.GroupMask&(1<<(cand.Group-1))) != 0 {
			out = append(out, cand)
		}
	}
	return out
}

// CIDName returns a human-readable label for common Logitech HID++ Control IDs.
func CIDName(cid uint16) string {
	switch cid {
	case 0x0050:
		return "Left Click"
	case 0x0051:
		return "Right Click"
	case 0x0052:
		return "Middle Click"
	case 0x0053:
		return "Back (Side 4)"
	case 0x0056:
		return "Forward (Side 5)"
	case 0x005B:
		return "Left Scroll"
	case 0x005D:
		return "Right Scroll"
	case 0x00C3:
		return "Gesture Button"
	case 0x00C4:
		return "SmartShift Toggle"
	case 0x00D7:
		return "Switch / Gesture"
	case 0x00FD:
		return "DPI Switch"
	default:
		return fmt.Sprintf("Button 0x%04X", cid)
	}
}

// CIDShortKey returns a concise CLI token for a CID.
func CIDShortKey(cid uint16) string {
	switch cid {
	case 0x0050:
		return "left"
	case 0x0051:
		return "right"
	case 0x0052:
		return "middle"
	case 0x0053:
		return "back"
	case 0x0056:
		return "forward"
	case 0x00C3:
		return "gesture"
	case 0x00C4:
		return "smartshift"
	case 0x00D7:
		return "switch"
	case 0x00FD:
		return "dpi"
	default:
		return fmt.Sprintf("0x%04x", cid)
	}
}

// ParseCID resolves a button name or hex CID (e.g. "back", "middle", "0x0053").
func ParseCID(name string) (uint16, bool) {
	q := strings.ToLower(strings.TrimSpace(name))
	switch q {
	case "left", "lmb", "m1":
		return 0x0050, true
	case "right", "rmb", "m2":
		return 0x0051, true
	case "middle", "mmb", "m3", "wheel":
		return 0x0052, true
	case "back", "m4", "mouse4", "side4":
		return 0x0053, true
	case "forward", "m5", "mouse5", "side5":
		return 0x0056, true
	case "gesture":
		return 0x00C3, true
	case "smartshift":
		return 0x00C4, true
	case "switch":
		return 0x00D7, true
	case "dpi":
		return 0x00FD, true
	}
	if strings.HasPrefix(q, "0x") {
		var v uint16
		if _, err := fmt.Sscanf(q[2:], "%x", &v); err == nil && v != 0 {
			return v, true
		}
	}
	return 0, false
}

// HiResWheelStatus holds 0x2121 Hi-Res Scroll Wheel settings (MX / Lift / etc.).
type HiResWheelStatus struct {
	Supported  bool
	Multiplier byte
	HiRes      bool
	Invert     bool
	Target     bool
}

// StatusSnapshot aggregates all discovered capabilities and live state of an
// HID++ 2.0 Logitech peripheral.
type StatusSnapshot struct {
	HID             hid.DeviceInfo
	ReceiverName    string
	Slot            byte
	WPID            uint16
	ProtoMajor      byte
	ProtoMinor      byte
	ModelName       string
	ShortName       string
	FriendlyName    string
	FriendlyMaxLen  int
	CanFriendlyName bool
	Firmware        string
	UnitID          string
	DeviceType      byte // 3 = mouse, 0 = keyboard
	FeatureCount    int
	Battery         BatteryStatus
	DPICaps         DPICaps
	CurrentDPI      uint16
	DefaultDPI      uint16
	Controls        []ControlInfo
	HiResWheel      HiResWheelStatus
	ReportRateMs    byte // 0 if 0x8060 unsupported
	ReportRatesMs   []byte
	NumHosts        int
}

// Device represents one live HID++ 2.0+ Logitech peripheral on a Channel.
type Device struct {
	ch         *Channel
	slot       byte
	wpid       uint16
	protoMajor byte
	protoMinor byte
	features   map[uint16]FeatureEntry
	featOrder  []FeatureEntry
}

// OpenSlot connects to a specific HID++ 2.0 slot on ch, negotiates protocol
// version, and enumerates its complete IFeatureSet table.
func OpenSlot(ch *Channel, slot byte, wpid uint16) (*Device, error) {
	ch.Retain()
	d := &Device{
		ch:       ch,
		slot:     slot,
		wpid:     wpid,
		features: make(map[uint16]FeatureEntry),
	}
	if err := d.discoverFeatures(); err != nil {
		_ = ch.Close()
		return nil, err
	}
	return d, nil
}

// Close releases this device's reference to the underlying HID++ channel.
func (d *Device) Close() error {
	if d.ch == nil {
		return nil
	}
	return d.ch.Close()
}

func (d *Device) Slot() byte                        { return d.slot }
func (d *Device) WPID() uint16                      { return d.wpid }
func (d *Device) ProtocolVersion() (byte, byte)     { return d.protoMajor, d.protoMinor }
func (d *Device) Features() []FeatureEntry          { return slices.Clone(d.featOrder) }
func (d *Device) HasFeature(id uint16) bool         { _, ok := d.features[id]; return ok }
func (d *Device) Feature(id uint16) (FeatureEntry, bool) { f, ok := d.features[id]; return f, ok }

func (d *Device) discoverFeatures() error {
	// IRoot (0x0000) fn 1: GetProtocolVersion (ping=0x5A)
	res, err := d.ch.Request(d.slot, 0x00, 0x01, 0x00, 0x00, 0x5A)
	if err != nil {
		return fmt.Errorf("hid++ ping slot %d: %w", d.slot, err)
	}
	d.protoMajor, d.protoMinor = res[0], res[1]

	// IRoot fn 0: GetFeature(0x0001 IFeatureSet)
	fsResp, err := d.ch.Request(d.slot, 0x00, 0x00, 0x00, 0x01)
	if err != nil {
		return fmt.Errorf("hid++ lookup IFeatureSet: %w", err)
	}
	fsIdx := fsResp[0]
	if fsIdx == 0 {
		return errors.New("hid++ device does not expose IFeatureSet (0x0001)")
	}

	// IFeatureSet fn 0: GetCount
	cntResp, err := d.ch.Request(d.slot, fsIdx, 0x00)
	if err != nil {
		return fmt.Errorf("hid++ IFeatureSet.GetCount: %w", err)
	}
	count := cntResp[0]

	d.features = make(map[uint16]FeatureEntry, count)
	d.featOrder = make([]FeatureEntry, 0, count)
	for i := byte(1); i <= count; i++ {
		fr, err := d.ch.Request(d.slot, fsIdx, 0x01, i)
		if err != nil {
			continue
		}
		entry := FeatureEntry{
			Index:   i,
			ID:      binary.BigEndian.Uint16(fr[0:2]),
			Flags:   fr[2],
			Version: fr[3],
		}
		d.features[entry.ID] = entry
		d.featOrder = append(d.featOrder, entry)
	}
	return nil
}

// --- Identity (0x0005, 0x0007, 0x0003) ---

func (d *Device) DeviceName() (string, byte, error) {
	f, ok := d.Feature(FeatDeviceName)
	if !ok {
		return "", 3, errors.New("feature 0x0005 unsupported")
	}
	lResp, err := d.ch.Request(d.slot, f.Index, 0x00)
	if err != nil {
		return "", 3, err
	}
	nLen := int(lResp[0])
	var raw []byte
	for off := 0; off < nLen; off += 16 {
		cResp, err := d.ch.Request(d.slot, f.Index, 0x01, byte(off))
		if err != nil {
			return "", 3, err
		}
		raw = append(raw, cResp...)
	}
	if len(raw) > nLen {
		raw = raw[:nLen]
	}
	devType := byte(3)
	if tResp, err := d.ch.Request(d.slot, f.Index, 0x02); err == nil {
		devType = tResp[0]
	}
	return trimPrintable(raw), devType, nil
}

func (d *Device) FriendlyName() (string, int, error) {
	f, ok := d.Feature(FeatFriendlyName)
	if !ok {
		return "", 0, errors.New("feature 0x0007 unsupported")
	}
	lResp, err := d.ch.Request(d.slot, f.Index, 0x00)
	if err != nil {
		return "", 0, err
	}
	curLen := int(lResp[0])
	maxLen := int(lResp[1])
	var raw []byte
	for off := 0; off < curLen; off += 15 {
		cResp, err := d.ch.Request(d.slot, f.Index, 0x01, byte(off))
		if err != nil {
			return "", maxLen, err
		}
		raw = append(raw, cResp[1:16]...)
	}
	if len(raw) > curLen {
		raw = raw[:curLen]
	}
	return trimPrintable(raw), maxLen, nil
}

// SetFriendlyName updates the device's persistent Bluetooth/Bolt friendly name (0x0007).
func (d *Device) SetFriendlyName(name string) error {
	f, ok := d.Feature(FeatFriendlyName)
	if !ok {
		return errors.New("friendly name (0x0007) not supported on this device")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("friendly name cannot be empty")
	}
	_, maxLen, err := d.FriendlyName()
	if err != nil {
		maxLen = 18
	}
	if maxLen > 0 && len(name) > maxLen {
		name = name[:maxLen]
	}
	// Write 15-byte chunks (fn 3: [offset, bytes...], NUL-terminated at end).
	data := append([]byte(name), 0x00)
	for off := 0; off < len(data); off += 15 {
		end := off + 15
		if end > len(data) {
			end = len(data)
		}
		params := make([]byte, 1+(end-off))
		params[0] = byte(off)
		copy(params[1:], data[off:end])
		if _, err := d.ch.Request(d.slot, f.Index, 0x03, params...); err != nil {
			return err
		}
	}
	return nil
}

// ResetFriendlyName restores the factory friendly name via 0x0007 fn 4.
func (d *Device) ResetFriendlyName() error {
	f, ok := d.Feature(FeatFriendlyName)
	if !ok {
		return errors.New("friendly name (0x0007) not supported on this device")
	}
	_, err := d.ch.Request(d.slot, f.Index, 0x04)
	return err
}

func (d *Device) FirmwareInfo() (fw string, unitID string, err error) {
	f, ok := d.Feature(FeatDeviceFWVersion)
	if !ok {
		return "", "", errors.New("feature 0x0003 unsupported")
	}
	r, err := d.ch.Request(d.slot, f.Index, 0x00)
	if err != nil {
		return "", "", err
	}
	entities := r[0]
	unitID = fmt.Sprintf("%02x%02x%02x%02x", r[1], r[2], r[3], r[4])
	var fallbackFW string
	for e := byte(0); e < entities; e++ {
		er, err := d.ch.Request(d.slot, f.Index, 0x01, e)
		if err != nil {
			continue
		}
		entType := er[0] & 0x0F
		prefix := trimPrintable(er[1:4])
		build := binary.BigEndian.Uint16(er[6:8])
		verStr := fmt.Sprintf("%02x.%02x.%04x", er[4], er[5], build)
		if prefix != "" {
			verStr = prefix + " " + verStr
		}
		if entType == 0 { // Main application firmware
			return verStr, unitID, nil
		}
		if fallbackFW == "" && (er[4] != 0 || er[5] != 0) {
			fallbackFW = verStr
		}
	}
	return fallbackFW, unitID, nil
}

// --- Unified Battery (0x1004) ---

func (d *Device) Battery() (BatteryStatus, error) {
	f, ok := d.Feature(FeatUnifiedBattery)
	if !ok {
		return BatteryStatus{}, nil
	}
	capR, err := d.ch.Request(d.slot, f.Index, 0x00)
	if err != nil {
		return BatteryStatus{}, err
	}
	stR, err := d.ch.Request(d.slot, f.Index, 0x01)
	if err != nil {
		return BatteryStatus{}, err
	}
	pct := int(stR[0])
	lvlMask := stR[1]
	chgCode := stR[2]

	lvl := "Unknown"
	switch {
	case lvlMask&0x08 != 0:
		lvl = "Full"
	case lvlMask&0x04 != 0:
		lvl = "Good"
	case lvlMask&0x02 != 0:
		lvl = "Low"
	case lvlMask&0x01 != 0:
		lvl = "Critical"
	}

	statusText := "Discharging"
	charging := false
	switch chgCode {
	case 0:
		statusText = "Discharging"
	case 1:
		statusText = "Charging"
		charging = true
	case 2:
		statusText = "Almost Full"
		charging = true
	case 3:
		statusText = "Full"
	case 4:
		statusText = "Slow Charge"
		charging = true
	}

	return BatteryStatus{
		Supported:    true,
		Percent:      pct,
		Level:        lvl,
		Charging:     charging,
		Rechargeable: capR[1]&0x01 != 0,
		StatusText:   statusText,
	}, nil
}

// --- Adjustable DPI (0x2201) ---

func (d *Device) DPICapabilities() (DPICaps, error) {
	f, ok := d.Feature(FeatAdjustableDPI)
	if !ok {
		return DPICaps{}, nil
	}
	listR, err := d.ch.Request(d.slot, f.Index, 0x01, 0x00)
	if err != nil {
		return DPICaps{}, err
	}
	// Parse up to 7 big-endian u16 entries starting at listR[1].
	var entries []uint16
	for off := 1; off+1 < len(listR); off += 2 {
		v := binary.BigEndian.Uint16(listR[off : off+2])
		if v == 0 {
			break
		}
		entries = append(entries, v)
	}
	if len(entries) >= 3 && entries[1] > 0xE000 {
		return DPICaps{
			Supported: true,
			Min:       entries[0],
			Step:      entries[1] - 0xE000,
			Max:       entries[2],
		}, nil
	}
	if len(entries) > 0 {
		return DPICaps{
			Supported: true,
			Min:       entries[0],
			Max:       entries[len(entries)-1],
			Values:    entries,
		}, nil
	}
	return DPICaps{Supported: true, Min: 400, Max: 4000, Step: 100}, nil
}

func (d *Device) DPI() (current, def uint16, err error) {
	f, ok := d.Feature(FeatAdjustableDPI)
	if !ok {
		return 0, 0, errors.New("adjustable DPI (0x2201) not supported")
	}
	r, err := d.ch.Request(d.slot, f.Index, 0x02, 0x00)
	if err != nil {
		return 0, 0, err
	}
	return binary.BigEndian.Uint16(r[1:3]), binary.BigEndian.Uint16(r[3:5]), nil
}

func (d *Device) SetDPI(dpi uint16) error {
	f, ok := d.Feature(FeatAdjustableDPI)
	if !ok {
		return errors.New("adjustable DPI (0x2201) not supported")
	}
	var b [2]byte
	binary.BigEndian.PutUint16(b[:], dpi)
	_, err := d.ch.Request(d.slot, f.Index, 0x03, 0x00, b[0], b[1])
	return err
}

// --- Reprogrammable Controls V4 (0x1B04) ---

func (d *Device) Controls() ([]ControlInfo, error) {
	f, ok := d.Feature(FeatReprogControlsV4)
	if !ok {
		return nil, nil
	}
	cntR, err := d.ch.Request(d.slot, f.Index, 0x00)
	if err != nil {
		return nil, err
	}
	count := int(cntR[0])
	out := make([]ControlInfo, 0, count)
	for i := 0; i < count; i++ {
		ir, err := d.ch.Request(d.slot, f.Index, 0x01, byte(i))
		if err != nil {
			continue
		}
		cid := binary.BigEndian.Uint16(ir[0:2])
		ctrl := ControlInfo{
			CID:       cid,
			TID:       binary.BigEndian.Uint16(ir[2:4]),
			Flags:     ir[4],
			Pos:       ir[5],
			Group:     ir[6],
			GroupMask: ir[7],
			Flags2:    ir[8],
		}
		if mr, err := d.ch.Request(d.slot, f.Index, 0x02, ir[0], ir[1]); err == nil {
			ctrl.CurFlags = mr[2]
			ctrl.RemapCID = binary.BigEndian.Uint16(mr[3:5])
		}
		out = append(out, ctrl)
	}
	return out, nil
}

// RemapControl sets hardware-native CID remapping via 0x1B04 fn 3.
// Pass targetCID == cid to reset the control back to its factory function.
func (d *Device) RemapControl(cid, targetCID uint16) error {
	f, ok := d.Feature(FeatReprogControlsV4)
	if !ok {
		return errors.New("reprogrammable controls (0x1B04) not supported")
	}
	var cBuf, tBuf [2]byte
	binary.BigEndian.PutUint16(cBuf[:], cid)
	binary.BigEndian.PutUint16(tBuf[:], targetCID)
	// flags=0x02 (dvalid=1, divert=0) ensures native hardware reporting is active.
	_, err := d.ch.Request(d.slot, f.Index, 0x03, cBuf[0], cBuf[1], 0x02, tBuf[0], tBuf[1])
	return err
}

// ResetControl restores a control back to its factory function.
func (d *Device) ResetControl(cid uint16) error {
	return d.RemapControl(cid, cid)
}

// --- Future-ready HID++ 2.0 Features (0x2121 HiRes Wheel, 0x8060 Report Rate) ---

func (d *Device) HiResWheel() (HiResWheelStatus, error) {
	f, ok := d.Feature(FeatHiResWheel)
	if !ok {
		return HiResWheelStatus{}, nil
	}
	capR, err := d.ch.Request(d.slot, f.Index, 0x00)
	if err != nil {
		return HiResWheelStatus{}, err
	}
	modeR, err := d.ch.Request(d.slot, f.Index, 0x01)
	if err != nil {
		return HiResWheelStatus{}, err
	}
	return HiResWheelStatus{
		Supported:  true,
		Multiplier: capR[0],
		Target:     modeR[0]&0x01 != 0,
		HiRes:      modeR[0]&0x02 != 0,
		Invert:     modeR[0]&0x04 != 0,
	}, nil
}

func (d *Device) SetHiResWheel(hires, invert bool) error {
	f, ok := d.Feature(FeatHiResWheel)
	if !ok {
		return errors.New("hi-res wheel (0x2121) not supported on this device")
	}
	var flags byte
	if hires {
		flags |= 0x02
	}
	if invert {
		flags |= 0x04
	}
	_, err := d.ch.Request(d.slot, f.Index, 0x02, flags)
	return err
}

func (d *Device) ReportRate() (curMs byte, supportedMs []byte, err error) {
	f, ok := d.Feature(FeatReportRate)
	if !ok {
		return 0, nil, nil
	}
	listR, err := d.ch.Request(d.slot, f.Index, 0x00)
	if err != nil {
		return 0, nil, err
	}
	mask := listR[0]
	for ms := byte(1); ms <= 8; ms++ {
		if mask&(1<<(ms-1)) != 0 {
			supportedMs = append(supportedMs, ms)
		}
	}
	curR, err := d.ch.Request(d.slot, f.Index, 0x01)
	if err != nil {
		return 0, supportedMs, err
	}
	return curR[0], supportedMs, nil
}

func (d *Device) SetReportRate(ms byte) error {
	f, ok := d.Feature(FeatReportRate)
	if !ok {
		return errors.New("report rate (0x8060) not supported on this device")
	}
	_, err := d.ch.Request(d.slot, f.Index, 0x02, ms)
	return err
}

// --- Full Live Status Snapshot ---

func (d *Device) QueryStatus() (StatusSnapshot, error) {
	snap := StatusSnapshot{
		HID:          d.ch.Info(),
		ReceiverName: d.ch.Spec().Name,
		Slot:         d.slot,
		WPID:         d.wpid,
		ProtoMajor:   d.protoMajor,
		ProtoMinor:   d.protoMinor,
		FeatureCount: len(d.featOrder),
		DeviceType:   3,
	}

	if name, devType, err := d.DeviceName(); err == nil && name != "" {
		snap.ModelName = name
		snap.ShortName = shortenModelName(name)
		snap.DeviceType = devType
	} else {
		snap.ModelName = fmt.Sprintf("Logitech HID++ Device (Slot %d)", d.slot)
		snap.ShortName = snap.ModelName
	}

	if fn, maxLen, err := d.FriendlyName(); err == nil {
		snap.FriendlyName = fn
		snap.FriendlyMaxLen = maxLen
		snap.CanFriendlyName = true
	}

	if fw, unitID, err := d.FirmwareInfo(); err == nil {
		snap.Firmware = fw
		snap.UnitID = unitID
	}

	if batt, err := d.Battery(); err == nil {
		snap.Battery = batt
	}

	if caps, err := d.DPICapabilities(); err == nil && caps.Supported {
		snap.DPICaps = caps
		if cur, def, err := d.DPI(); err == nil {
			snap.CurrentDPI = cur
			snap.DefaultDPI = def
		}
	}

	if ctrls, err := d.Controls(); err == nil {
		snap.Controls = ctrls
	}

	if wheel, err := d.HiResWheel(); err == nil && wheel.Supported {
		snap.HiResWheel = wheel
	}

	if ms, rates, err := d.ReportRate(); err == nil && len(rates) > 0 {
		snap.ReportRateMs = ms
		snap.ReportRatesMs = rates
	}

	if f, ok := d.Feature(FeatHostsInfo); ok {
		if hr, err := d.ch.Request(d.slot, f.Index, 0x00); err == nil {
			snap.NumHosts = int(hr[2])
		}
	}

	return snap, nil
}

func shortenModelName(full string) string {
	s := strings.TrimSpace(full)
	s = strings.TrimSuffix(s, " For Business")
	s = strings.TrimSuffix(s, " for Business")
	s = strings.TrimPrefix(s, "Logitech ")
	if len(s) > 21 {
		s = strings.TrimPrefix(s, "Signature ")
	}
	return strings.TrimSpace(s)
}
