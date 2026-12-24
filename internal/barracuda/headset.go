package barracuda

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/sourcekris/ggez/internal/hid"
)

var (
	// ErrHeadsetOffline indicates the USB dongle is reachable, but the headset is
	// powered off, out of range, or currently in Bluetooth mode.
	ErrHeadsetOffline = errors.New("headset offline (powered off, out of range, or in Bluetooth mode)")

	// ErrDongleUnresponsive indicates the USB dongle's HID Interrupt OUT pipe
	// timed out (commonly cleared by unplugging and replugging the USB-C receiver).
	ErrDongleUnresponsive = errors.New("dongle HID pipe unresponsive — try unplugging and replugging the USB-C receiver")
)

const (
	writeTimeout    = 800 * time.Millisecond
	readTimeout     = 1200 * time.Millisecond
	ysTechRetries   = 5
	ysTechRetryWait = 50 * time.Millisecond
)

// DetectedDongle describes one attached Barracuda X (2022) 2.4 GHz receiver.
type DetectedDongle struct {
	Name      string
	ShortName string
	Bridge    BridgeKind
	HIDInfo   hid.DeviceInfo
}

// ProbeDongles filters a pre-enumerated HID slice for supported Barracuda X (2022)
// vendor control collections (UsagePage 0xFF00, 64-byte Input & Output reports).
// It performs zero I/O so device discovery never blocks.
func ProbeDongles(devs []hid.DeviceInfo) []DetectedDongle {
	seen := make(map[string]bool)
	var out []DetectedDongle
	for _, d := range devs {
		if d.VendorID != VendorID || d.UsagePage != VendorUsagePage {
			continue
		}
		if d.InputReportLen != ReportLen || d.OutputReportLen != ReportLen {
			continue
		}
		var bridge BridgeKind
		switch d.ProductID {
		case PIDYSTech:
			bridge = BridgeYSTech
		case PIDMacronix:
			bridge = BridgeMacronix
		default:
			continue
		}
		key := strings.ToLower(d.Path)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, DetectedDongle{
			Name:      "Razer Barracuda X (2022)",
			ShortName: "Barracuda X",
			Bridge:    bridge,
			HIDInfo:   d,
		})
	}
	return out
}

// StatusSnapshot holds a complete point-in-time readout of the headset over 2.4 GHz.
type StatusSnapshot struct {
	HID           hid.DeviceInfo
	Bridge        BridgeKind
	ModelName     string
	ShortName     string
	Firmware      string
	Linked        bool
	OfflineReason string

	BatteryPercent int // 0..100, or -1 if unknown
	BatteryExact   bool
	VoltageMV      uint16
	Charging       bool
	ChargingKnown  bool

	RSSI    int8 // signed signal indicator (e.g. -51), -128 when unavailable
	HasRSSI bool

	EQPreset   EQPreset
	CustomEQ   [EQBandCount]int8 // -5..+5 per band
	GamingMode bool              // Bluetooth-only setting (read-only over 2.4 GHz)
	DND        bool
	StandbyMin uint8 // 0 = Never, or 5/15/30/45/60
}

// Headset manages serialized HID communication with a Barracuda X (2022) dongle.
type Headset struct {
	mu           sync.Mutex
	tr           hid.Transport
	inGetter     hid.InputReportGetter
	bridge       BridgeKind
	macronixInit bool
	seq          byte
	stream       FrameStream
}

// Open opens a detected Barracuda X 2.4 GHz dongle for HID control.
func Open(det DetectedDongle) (*Headset, error) {
	dev, err := hid.Open(det.HIDInfo)
	if err != nil {
		return nil, fmt.Errorf("barracuda: open HID dongle: %w", err)
	}
	return NewWithTransport(dev, det.Bridge)
}

// NewWithTransport wraps an existing HID transport (primarily for unit tests).
func NewWithTransport(tr hid.Transport, bridge BridgeKind) (*Headset, error) {
	if tr == nil {
		return nil, fmt.Errorf("barracuda: nil transport")
	}
	var ig hid.InputReportGetter
	if g, ok := tr.(hid.InputReportGetter); ok {
		ig = g
	}
	if bridge == BridgeYSTech && ig == nil {
		return nil, fmt.Errorf("barracuda: YS-Tech bridge requires hid.InputReportGetter support")
	}
	return &Headset{
		tr:       tr,
		inGetter: ig,
		bridge:   bridge,
	}, nil
}

// Close releases the underlying HID handle.
func (h *Headset) Close() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.tr == nil {
		return nil
	}
	return h.tr.Close()
}

// Bridge returns the dongle bridge variant (YS-Tech or Macronix).
func (h *Headset) Bridge() BridgeKind { return h.bridge }

// Info returns the underlying HID descriptor metadata.
func (h *Headset) Info() hid.DeviceInfo { return h.tr.Info() }

// LinkStatus queries the dongle's local E3 wireless link status without entering
// remote mode. It returns fast (~8ms) even while the headset is powered off.
func (h *Headset) LinkStatus() (bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.queryLocalLinkLocked()
}

// QueryStatus reads a full live status snapshot from the headset in one remote-mode
// session. If the headset is powered off or out of range, it returns a populated
// offline snapshot (Linked=false) alongside nil error so callers can still render
// the dongle and retry later. Transport errors (e.g. wedged USB pipe) are returned
// in both OfflineReason and err.
func (h *Headset) QueryStatus() (StatusSnapshot, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	snap := StatusSnapshot{
		HID:            h.tr.Info(),
		Bridge:         h.bridge,
		ModelName:      "Razer Barracuda X (2022)",
		ShortName:      "Barracuda X",
		BatteryPercent: -1,
		RSSI:           -128,
		EQPreset:       EQDefault,
		StandbyMin:     15,
	}

	linked, err := h.queryLocalLinkLocked()
	if err != nil {
		snap.OfflineReason = err.Error()
		return snap, err
	}
	if !linked {
		snap.OfflineReason = ErrHeadsetOffline.Error()
		return snap, nil
	}

	err = h.withRemoteLocked(func() error {
		snap.Linked = true

		if ver, err := h.customerGetLocked(cmdVersion); err == nil && len(ver) >= 4 {
			snap.Firmware = fmt.Sprintf("%d.%d.%d.%d", ver[0], ver[1], ver[2], ver[3])
		}
		if batt, err := h.customerGetLocked(cmdBatteryPct); err == nil && len(batt) >= 1 && batt[0] <= 100 {
			snap.BatteryPercent = int(batt[0])
			snap.BatteryExact = true
		}
		if cable, err := h.customerGetLocked(cmdCableState); err == nil && len(cable) >= 1 && cable[0] <= 1 {
			snap.Charging = cable[0] == 1
			snap.ChargingKnown = true
		}
		if mv, err := h.otaGetVoltageLocked(); err == nil && mv >= 2500 && mv <= 4600 {
			snap.VoltageMV = mv
			if snap.BatteryPercent < 0 {
				snap.BatteryPercent = VoltageToPercent(mv)
			}
		}
		if rssi, ok, err := h.otaGetRSSILocked(); err == nil && ok {
			snap.RSSI = rssi
			snap.HasRSSI = true
		}
		if eq, err := h.customerGetLocked(cmdEQPreset); err == nil && len(eq) >= 1 && EQPreset(eq[0]).IsValid() {
			snap.EQPreset = EQPreset(eq[0])
		}
		if ceq, err := h.customerGetLocked(cmdCustomEQ); err == nil {
			if decoded, decErr := DecodeCustomEQ(ceq); decErr == nil {
				snap.CustomEQ = decoded
			}
		}
		if gm, err := h.customerGetLocked(cmdGamingMode); err == nil && len(gm) >= 1 {
			snap.GamingMode = gm[0] != 0
		}
		if dnd, err := h.customerGetLocked(cmdDND); err == nil && len(dnd) >= 1 {
			snap.DND = dnd[0] != 0
		}
		if st, err := h.customerGetLocked(cmdStandby); err == nil && len(st) >= 1 && IsValidStandby(st[0]) {
			snap.StandbyMin = st[0]
		}
		return nil
	})
	if err != nil {
		snap.Linked = false
		snap.OfflineReason = err.Error()
		if errors.Is(err, ErrHeadsetOffline) {
			return snap, nil
		}
		return snap, err
	}
	return snap, nil
}

// SetEQPreset switches the headset's onboard equalizer preset and verifies readback.
func (h *Headset) SetEQPreset(preset EQPreset) error {
	if !preset.IsValid() {
		return fmt.Errorf("barracuda: invalid EQ preset 0x%02X", byte(preset))
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.withRemoteLocked(func() error {
		return h.customerSetVerifyLocked(cmdEQPreset, []byte{byte(preset)})
	})
}

// SetCustomEQ writes all 10 custom EQ bands (-5..+5) and verifies readback.
// When selectCustom is true, it also activates the Custom EQ preset (0xFF) in the
// same remote-mode session so the change takes audible effect immediately.
func (h *Headset) SetCustomEQ(bands [EQBandCount]int8, selectCustom bool) error {
	raw, err := EncodeCustomEQ(bands)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.withRemoteLocked(func() error {
		if err := h.customerSetVerifyLocked(cmdCustomEQ, raw); err != nil {
			return err
		}
		if selectCustom {
			return h.customerSetVerifyLocked(cmdEQPreset, []byte{byte(EQCustom)})
		}
		return nil
	})
}

// SetStandby sets the idle auto-power-off timer (0=Never, 5, 15, 30, 45, 60 min)
// and verifies readback.
func (h *Headset) SetStandby(minutes uint8) error {
	if !IsValidStandby(minutes) {
		return fmt.Errorf("barracuda: invalid standby %d min (allowed: 0, 5, 15, 30, 45, 60)", minutes)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.withRemoteLocked(func() error {
		return h.customerSetVerifyLocked(cmdStandby, []byte{minutes})
	})
}

// SetDND enables or disables Do Not Disturb (blocks incoming Bluetooth calls while
// connected on 2.4 GHz) and verifies readback.
func (h *Headset) SetDND(enabled bool) error {
	var v byte
	if enabled {
		v = 1
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.withRemoteLocked(func() error {
		return h.customerSetVerifyLocked(cmdDND, []byte{v})
	})
}

// PowerOff sends the explicit Airoha MMI power-off command (family 0x07, 08 00 02)
// once after verifying a live wireless link, then restores local dongle routing.
func (h *Headset) PowerOff() error {
	h.mu.Lock()
	defer h.mu.Unlock()

	linked, err := h.queryLocalLinkLocked()
	if err != nil {
		return err
	}
	if !linked {
		return ErrHeadsetOffline
	}
	return h.withRemoteLocked(func() error {
		seq := h.nextSeqLocked()
		payload := BuildRACEPayload(groupMMI, seq, []byte{0x03, 0x08, 0x00, 0x02})
		// The headset powers off within ~70ms without sending a correlated family-7 ack,
		// so we only verify the bridge accepted the command and let cleanup restore E1 00.
		return h.sendCommandLocked(payload)
	})
}

// --- Low-level locked protocol helpers ---

func (h *Headset) nextSeqLocked() byte {
	h.seq = (h.seq % 127) + 1
	return h.seq
}

func (h *Headset) ensureReadyLocked() error {
	if h.bridge != BridgeMacronix || h.macronixInit {
		return nil
	}
	h.macronixInit = true
	var report [ReportLen]byte
	report[0] = ReportIDMacronix
	report[1] = opMacronixAppMode
	if err := h.tr.WriteOutput(report[:], writeTimeout); err != nil {
		if errors.Is(err, hid.ErrTimeout) {
			return ErrDongleUnresponsive
		}
		return err
	}
	// Best-effort wait for [01 40 01 01]; Macronix firmware also works without a reply.
	deadline := time.Now().Add(400 * time.Millisecond)
	buf := make([]byte, ReportLen)
	for time.Now().Before(deadline) {
		rem := time.Until(deadline)
		if rem < 20*time.Millisecond {
			rem = 20 * time.Millisecond
		}
		n, err := h.tr.ReadInput(buf, rem)
		if err != nil {
			break
		}
		if n >= 4 && buf[0] == ReportIDMacronix && buf[1] == opMacronixAppMode {
			break
		}
	}
	return nil
}

func (h *Headset) sendCommandLocked(payload []byte) error {
	if err := h.ensureReadyLocked(); err != nil {
		return err
	}
	if h.bridge == BridgeMacronix {
		frame, err := BuildMacronixReport(payload)
		if err != nil {
			return err
		}
		if err := h.tr.WriteOutput(frame[:], writeTimeout); err != nil {
			if errors.Is(err, hid.ErrTimeout) {
				return ErrDongleUnresponsive
			}
			return err
		}
		return nil
	}

	// YS-Tech bridge: CRC-16/XMODEM + GetInputReport flow-control handshake ('O' ok, 'F' busy).
	frame, err := BuildYSTechReport(payload)
	if err != nil {
		return err
	}
	ack := make([]byte, ReportLen)
	for attempt := 0; attempt < ysTechRetries; attempt++ {
		if attempt > 0 {
			time.Sleep(ysTechRetryWait)
		}
		if err := h.tr.WriteOutput(frame[:], writeTimeout); err != nil {
			if errors.Is(err, hid.ErrTimeout) {
				return ErrDongleUnresponsive
			}
			return err
		}
		clear(ack)
		ack[0] = ReportIDYSTech
		if err := h.inGetter.GetInputReport(ack); err != nil {
			return fmt.Errorf("barracuda: bridge ack: %w", err)
		}
		switch ack[1] {
		case 'O':
			return nil
		case 'F':
			continue // bridge busy, retry
		default:
			return fmt.Errorf("barracuda: bridge rejected command (status 0x%02X)", ack[1])
		}
	}
	return fmt.Errorf("barracuda: bridge remained busy after %d retries", ysTechRetries)
}

func (h *Headset) sendAndWaitLocked(group byte, body []byte, timeout time.Duration, match func(frame []byte, seq byte) bool) ([]byte, error) {
	seq := h.nextSeqLocked()
	payload := BuildRACEPayload(group, seq, body)
	if err := h.sendCommandLocked(payload); err != nil {
		return nil, err
	}

	deadline := time.Now().Add(timeout)
	buf := make([]byte, ReportLen)
	for time.Now().Before(deadline) {
		rem := time.Until(deadline)
		if rem < 20*time.Millisecond {
			rem = 20 * time.Millisecond
		}
		n, err := h.tr.ReadInput(buf, rem)
		if err != nil {
			if errors.Is(err, hid.ErrTimeout) {
				return nil, hid.ErrTimeout
			}
			return nil, err
		}
		chunk := ExtractChunk(buf[:n], h.bridge)
		for _, frame := range h.stream.Feed(chunk) {
			if len(frame) >= 12 && match(frame, seq) {
				return frame, nil
			}
		}
	}
	return nil, hid.ErrTimeout
}

func (h *Headset) queryLocalLinkLocked() (bool, error) {
	_ = h.tr.FlushInput()
	h.stream.Reset()

	frame, err := h.sendAndWaitLocked(groupLink, []byte{0x01, linkGetStatus}, readTimeout, func(f []byte, _ byte) bool {
		return f[2] == groupLink && len(f) >= 12 && f[10] == linkGetStatus
	})
	if err != nil {
		return false, err
	}
	return frame[11] == 1, nil
}

func (h *Headset) setRemoteRouteLocked(remote bool) error {
	var val byte
	if remote {
		val = 1
	}
	frame, err := h.sendAndWaitLocked(groupLink, []byte{0x02, linkSetRoute, val}, readTimeout, func(f []byte, seq byte) bool {
		return len(f) >= 13 && f[2] == groupAck && f[10] == groupLink && f[11] == (0x80|seq)
	})
	if err != nil {
		if errors.Is(err, hid.ErrTimeout) && remote {
			return ErrHeadsetOffline
		}
		return err
	}
	if frame[12] != 0x00 {
		if remote {
			return ErrHeadsetOffline
		}
		return fmt.Errorf("barracuda: restore local route failed (status 0x%02X)", frame[12])
	}
	return nil
}

func (h *Headset) withRemoteLocked(fn func() error) error {
	_ = h.tr.FlushInput()
	h.stream.Reset()

	if err := h.setRemoteRouteLocked(true); err != nil {
		return err
	}
	defer func() {
		_ = h.setRemoteRouteLocked(false)
	}()
	return fn()
}

func (h *Headset) customerGetLocked(cmd byte) ([]byte, error) {
	frame, err := h.sendAndWaitLocked(groupCustomerData, []byte{0x03, cmd, 0x00, 0x00}, readTimeout, func(f []byte, _ byte) bool {
		return len(f) >= 13 && f[2] == groupCustomerData && f[10] == cmd && f[11] == custOpReply
	})
	if err != nil {
		return nil, err
	}
	valLen := int(frame[12])
	if len(frame) < 13+valLen {
		return nil, fmt.Errorf("barracuda: short reply for 0x%02X (%d bytes)", cmd, len(frame))
	}
	out := make([]byte, valLen)
	copy(out, frame[13:13+valLen])
	return out, nil
}

func (h *Headset) customerSetVerifyLocked(cmd byte, values []byte) error {
	setCmd := cmd | 0x80
	body := make([]byte, 0, 4+len(values))
	body = append(body, byte(3+len(values)), setCmd, 0x00, byte(len(values)))
	body = append(body, values...)

	_, err := h.sendAndWaitLocked(groupCustomerData, body, readTimeout, func(f []byte, _ byte) bool {
		return len(f) >= 12 && f[2] == groupCustomerData && f[10] == setCmd
	})
	if err != nil {
		return fmt.Errorf("barracuda: write 0x%02X: %w", cmd, err)
	}

	got, err := h.customerGetLocked(cmd)
	if err != nil {
		return fmt.Errorf("barracuda: verify 0x%02X: %w", cmd, err)
	}
	if len(got) != len(values) {
		return fmt.Errorf("barracuda: verify 0x%02X length mismatch (got %d, want %d)", cmd, len(got), len(values))
	}
	for i := range values {
		if got[i] != values[i] {
			return fmt.Errorf("barracuda: headset did not apply setting 0x%02X (got %x, want %x)", cmd, got, values)
		}
	}
	return nil
}

func (h *Headset) otaGetVoltageLocked() (uint16, error) {
	frame, err := h.sendAndWaitLocked(groupOTA, []byte{0x01, 0x00, otaGetBattery}, readTimeout, func(f []byte, seq byte) bool {
		return len(f) >= 15 && f[2] == groupAck && f[10] == groupOTA && f[11] == (0x80|seq)
	})
	if err != nil {
		return 0, err
	}
	if frame[12] != 0x00 {
		return 0, fmt.Errorf("barracuda: voltage status 0x%02X", frame[12])
	}
	return binary.LittleEndian.Uint16(frame[13:15]), nil
}

func (h *Headset) otaGetRSSILocked() (int8, bool, error) {
	frame, err := h.sendAndWaitLocked(groupOTA, []byte{0x01, 0x00, otaGetRSSI}, readTimeout, func(f []byte, seq byte) bool {
		return len(f) >= 17 && f[2] == groupAck && f[10] == groupOTA && f[11] == (0x80|seq)
	})
	if err != nil {
		return -128, false, err
	}
	if frame[12] != 0x00 {
		return -128, false, nil
	}
	v := int8(frame[13])
	if v == -128 || v == 0 {
		return -128, false, nil
	}
	return v, true, nil
}
