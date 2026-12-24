package razer

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sourcekris/ggez/internal/hid"
)

// ErrStatus wraps a non-success status byte returned by the mouse firmware.
type ErrStatus struct {
	Code byte
}

func (e ErrStatus) Error() string {
	return fmt.Sprintf("razer: device status 0x%02X (%s)", e.Code, StatusName(e.Code))
}

// BatteryStatus holds live wireless battery telemetry.
type BatteryStatus struct {
	Percent  int
	Charging bool
	Wired    bool
}

// DPIStages holds the onboard DPI stage list (1..5 stages) and 1-based active index.
type DPIStages struct {
	Active int
	Stages []DPIPair
}

// PairedDevice identifies a wireless mouse paired to a HyperPolling dongle.
type PairedDevice struct {
	Status    byte
	ProductID uint16
	Name      string
}

// StatusSnapshot aggregates a full live readout of a connected Razer mouse.
type StatusSnapshot struct {
	HID           hid.DeviceInfo
	ModelName     string
	ShortName     string
	Transport     string
	Firmware      string
	DongleFW      string
	Serial        string
	Paired        []PairedDevice
	Battery       BatteryStatus
	DPI           DPIPair
	Stages        DPIStages
	PollingHz     uint16
	IdleSeconds   uint16
	LowBattPct    int
	DongleLEDMode byte
}

// Mouse is a live controller for a Razer mouse over native Windows HID Feature reports.
type Mouse struct {
	mu      sync.Mutex
	tr      hid.Transport
	spec    DeviceSpec
	wait    time.Duration
	profile byte
}

// ProbeHID returns all attached HID Feature-control interfaces matching supported
// Razer DeathAdder V3 Pro PIDs (HyperPolling dongle, standard dongle, or wired).
func ProbeHID(allHID []hid.DeviceInfo) []hid.DeviceInfo {
	var out []hid.DeviceInfo
	for _, d := range allHID {
		if d.VendorID != VendorID || int(d.FeatureReportLen) < HIDBufLen {
			continue
		}
		if _, ok := SpecForPID(d.ProductID); ok {
			out = append(out, d)
		}
	}
	return out
}

// Open finds and opens the first responsive supported Razer mouse.
func Open() (*Mouse, error) {
	return OpenByFilter("")
}

// OpenByFilter opens a connected supported Razer mouse matching filter (hex PID
// such as "00b2" / "0x00b2", or a case-insensitive substring of the model name
// or transport such as "v3 pro" or "wired"). An empty filter opens the first
// responsive mouse.
func OpenByFilter(filter string) (*Mouse, error) {
	devs, err := hid.Enumerate(VendorID, 0)
	if err != nil {
		return nil, err
	}
	cands := ProbeHID(devs)
	if len(cands) == 0 {
		return nil, fmt.Errorf("%w: Razer DeathAdder V3 / V3 Pro (VID 0x1532, PID 0x00B2/0x00B3/0x00B6/0x00B7)", hid.ErrNotFound)
	}

	want := strings.ToLower(strings.TrimSpace(filter))
	wantHex := strings.TrimPrefix(want, "0x")
	if want != "" {
		var filtered []hid.DeviceInfo
		for _, c := range cands {
			spec, _ := SpecForPID(c.ProductID)
			pidHex := fmt.Sprintf("%04x", c.ProductID)
			if pidHex == wantHex ||
				strings.Contains(strings.ToLower(spec.Name), want) ||
				strings.Contains(strings.ToLower(spec.ShortName), want) ||
				strings.Contains(strings.ToLower(spec.Transport), want) {
				filtered = append(filtered, c)
			}
		}
		if len(filtered) == 0 {
			return nil, fmt.Errorf("%w: no connected Razer mouse matches %q", hid.ErrNotFound, filter)
		}
		cands = filtered
	}

	// If multiple links are present, prefer the first one that answers a firmware query.
	var fallback *Mouse
	for _, c := range cands {
		m, err := OpenDevice(c)
		if err != nil {
			continue
		}
		if _, err := m.Firmware(); err == nil {
			if fallback != nil {
				_ = fallback.Close()
			}
			return m, nil
		}
		if fallback == nil {
			fallback = m
		} else {
			_ = m.Close()
		}
	}
	if fallback != nil {
		return fallback, nil
	}
	return nil, fmt.Errorf("%w: could not open Razer control interface", hid.ErrNotFound)
}

// OpenDevice opens a specific enumerated Razer HID control interface.
func OpenDevice(info hid.DeviceInfo) (*Mouse, error) {
	spec, ok := SpecForPID(info.ProductID)
	if !ok {
		return nil, fmt.Errorf("razer: unsupported product id 0x%04X", info.ProductID)
	}
	dev, err := hid.OpenFeatureOnly(info)
	if err != nil {
		return nil, err
	}
	return NewWithTransport(dev, spec), nil
}

// NewWithTransport wraps an existing Transport (used for unit tests and live devices).
func NewWithTransport(tr hid.Transport, spec DeviceSpec) *Mouse {
	return &Mouse{
		tr:      tr,
		spec:    spec,
		wait:    35 * time.Millisecond,
		profile: 1,
	}
}

// SetWait overrides the inter-report settle delay (used in unit tests).
func (m *Mouse) SetWait(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.wait = d
}

// Spec returns the static hardware spec for this connection.
func (m *Mouse) Spec() DeviceSpec { return m.spec }

// HIDInfo returns the underlying Windows HID metadata.
func (m *Mouse) HIDInfo() hid.DeviceInfo { return m.tr.Info() }

// Close releases the underlying HID handle.
func (m *Mouse) Close() error { return m.tr.Close() }

// Transact sends one 90-byte Razer Feature report and reads its matching reply.
// Because wireless dongles hold a single shared response slot, exchanges are
// serialized and retried cleanly on Busy/Timeout/collision.
func (m *Mouse) Transact(req Report) (Report, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if req.TransactionID == TIDMouse && m.spec.TransactionID != 0 {
		req.TransactionID = m.spec.TransactionID
	}

	reqBuf := req.ToHIDBuffer()
	respBuf := make([]byte, HIDBufLen)

	var lastErr error = errors.New("razer: no matching response")
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 && m.wait > 0 {
			time.Sleep(time.Duration(attempt) * 60 * time.Millisecond)
		}
		if err := m.tr.SetFeature(reqBuf[:]); err != nil {
			return Report{}, err
		}
		if m.wait > 0 {
			time.Sleep(m.wait)
		}

		for poll := 0; poll < 6; poll++ {
			clear(respBuf)
			respBuf[0] = 0x00
			if err := m.tr.GetFeature(respBuf); err != nil {
				return Report{}, err
			}
			resp, err := ParseHIDBuffer(respBuf)
			if err != nil {
				return Report{}, err
			}
			if !resp.Matches(req) {
				lastErr = errors.New("razer: response collision (retrying)")
				if m.wait > 0 {
					time.Sleep(25 * time.Millisecond)
				}
				continue
			}
			switch resp.Status {
			case StatusSuccessful:
				return resp, nil
			case StatusBusy, StatusNew:
				lastErr = ErrStatus{Code: resp.Status}
				if m.wait > 0 {
					time.Sleep(25 * time.Millisecond)
				}
				continue
			case StatusTimeout:
				lastErr = ErrStatus{Code: resp.Status}
				poll = 6 // break poll loop and retry full request
			default:
				return resp, ErrStatus{Code: resp.Status}
			}
		}
	}
	return Report{}, lastErr
}

// --- Identity & Status ---

func (m *Mouse) Firmware() (string, error) {
	r, err := m.Transact(CmdFirmwareVersion(TIDMouse))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d.%d", r.Arguments[0], r.Arguments[1]), nil
}

func (m *Mouse) DongleFirmware() (string, error) {
	if !m.spec.Wireless {
		return "", nil
	}
	r, err := m.Transact(CmdFirmwareVersion(TIDDongle))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d.%d", r.Arguments[0], r.Arguments[1]), nil
}

func (m *Mouse) Serial() (string, error) {
	r, err := m.Transact(CmdSerial(TIDMouse))
	if err != nil {
		return "", err
	}
	return trimASCII(r.Arguments[:22]), nil
}

func (m *Mouse) PairedDevices() ([]PairedDevice, error) {
	if !m.spec.HasDongleLED {
		return nil, nil
	}
	r, err := m.Transact(CmdGetPairedDevices(TIDDongle))
	if err != nil {
		return nil, err
	}
	count := int(r.Arguments[0])
	if count > 8 {
		count = 8
	}
	var out []PairedDevice
	for i := 0; i < count; i++ {
		off := 1 + i*3
		if off+2 >= len(r.Arguments) {
			break
		}
		st := r.Arguments[off]
		pid := binary.BigEndian.Uint16(r.Arguments[off+1 : off+3])
		if pid == 0 || pid == 0xFFFF {
			continue
		}
		out = append(out, PairedDevice{
			Status:    st,
			ProductID: pid,
			Name:      PairedModelName(pid),
		})
	}
	return out, nil
}

// QueryStatus reads a complete live snapshot of identity, battery, DPI,
// polling rate, power saving, low-power threshold, and dongle LED mode.
func (m *Mouse) QueryStatus() (StatusSnapshot, error) {
	snap := StatusSnapshot{
		HID:       m.HIDInfo(),
		ModelName: m.spec.Name,
		ShortName: m.spec.ShortName,
		Transport: m.spec.Transport,
	}

	fw, err := m.Firmware()
	if err != nil {
		return snap, err
	}
	snap.Firmware = fw

	if s, err := m.Serial(); err == nil {
		snap.Serial = s
	}
	if dfw, err := m.DongleFirmware(); err == nil {
		snap.DongleFW = dfw
	}
	if paired, err := m.PairedDevices(); err == nil && len(paired) > 0 {
		snap.Paired = paired
		snap.ModelName = paired[0].Name
		snap.ShortName = strings.TrimPrefix(paired[0].Name, "Razer ")
	}
	if m.spec.HasBattery {
		if b, err := m.Battery(); err == nil {
			snap.Battery = b
		}
	} else {
		snap.Battery = BatteryStatus{Percent: 100, Wired: true}
	}
	if dpi, err := m.DPI(); err == nil {
		snap.DPI = dpi
	}
	if st, err := m.DPIStages(); err == nil {
		snap.Stages = st
	}
	if hz, err := m.PollingRate(); err == nil {
		snap.PollingHz = hz
	}
	if m.spec.HasBattery {
		if idle, err := m.IdleTime(); err == nil {
			snap.IdleSeconds = idle
		}
		if low, err := m.LowBatteryThreshold(); err == nil {
			snap.LowBattPct = low
		}
	}
	if m.spec.HasDongleLED {
		if led, err := m.DongleLEDMode(); err == nil {
			snap.DongleLEDMode = led
		}
	}
	return snap, nil
}

// --- Power & Battery ---

func (m *Mouse) Battery() (BatteryStatus, error) {
	if !m.spec.HasBattery {
		return BatteryStatus{Percent: 100, Wired: true}, nil
	}
	lvl, err := m.Transact(CmdGetBatteryLevel())
	if err != nil {
		return BatteryStatus{}, err
	}
	charging := false
	if chg, err := m.Transact(CmdGetChargingStatus()); err == nil {
		charging = chg.Arguments[1] != 0
	}
	return BatteryStatus{
		Percent:  ByteToPercent(lvl.Arguments[1]),
		Charging: charging,
		Wired:    !m.spec.Wireless,
	}, nil
}

// IdleTime returns the Wireless Power Saving sleep timeout in seconds (60..900).
func (m *Mouse) IdleTime() (uint16, error) {
	if !m.spec.HasBattery {
		return 0, errors.New("razer: wireless sleep timer is not supported on wired-only mouse")
	}
	r, err := m.Transact(CmdGetIdleTime())
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(r.Arguments[0:2]), nil
}

// SetIdleTime sets the Wireless Power Saving sleep timeout in seconds (60..900).
func (m *Mouse) SetIdleTime(seconds uint16) error {
	if !m.spec.HasBattery {
		return errors.New("razer: wireless sleep timer is not supported on wired-only mouse")
	}
	_, err := m.Transact(CmdSetIdleTime(seconds))
	return err
}

// LowBatteryThreshold returns the Low Power Mode battery threshold (5..100%).
func (m *Mouse) LowBatteryThreshold() (int, error) {
	if !m.spec.HasBattery {
		return 0, errors.New("razer: low power mode is not supported on wired-only mouse")
	}
	r, err := m.Transact(CmdGetLowBatteryThreshold())
	if err != nil {
		return 0, err
	}
	return ByteToPercent(r.Arguments[0]), nil
}

// SetLowBatteryThreshold sets the Low Power Mode battery threshold (5..100%).
func (m *Mouse) SetLowBatteryThreshold(percent int) error {
	if !m.spec.HasBattery {
		return errors.New("razer: low power mode is not supported on wired-only mouse")
	}
	_, err := m.Transact(CmdSetLowBatteryThreshold(percent))
	return err
}

func (m *Mouse) DongleLEDMode() (byte, error) {
	if !m.spec.HasDongleLED {
		return 0, errors.New("razer: dongle LED indicator only supported on HyperPolling wireless dongle")
	}
	r, err := m.Transact(CmdGetDongleLEDMode())
	if err != nil {
		return 0, err
	}
	return r.Arguments[0], nil
}

func (m *Mouse) SetDongleLEDMode(mode byte) error {
	if !m.spec.HasDongleLED {
		return errors.New("razer: dongle LED indicator only supported on HyperPolling wireless dongle")
	}
	_, err := m.Transact(CmdSetDongleLEDMode(mode))
	return err
}

// --- Sensitivity & DPI Stages ---

func (m *Mouse) DPI() (DPIPair, error) {
	r, err := m.Transact(CmdGetDPI())
	if err != nil {
		return DPIPair{}, err
	}
	return DPIPair{
		X: binary.BigEndian.Uint16(r.Arguments[1:3]),
		Y: binary.BigEndian.Uint16(r.Arguments[3:5]),
	}, nil
}

func (m *Mouse) SetDPI(x, y uint16) error {
	x = clampDPI(x, m.spec.DPIMax)
	y = clampDPI(y, m.spec.DPIMax)
	_, err := m.Transact(CmdSetDPI(x, y))
	return err
}

func (m *Mouse) DPIStages() (DPIStages, error) {
	r, err := m.Transact(CmdGetDPIStages())
	if err != nil {
		return DPIStages{}, err
	}
	active := int(r.Arguments[1])
	count := int(r.Arguments[2])
	if count > 5 {
		count = 5
	}
	stages := make([]DPIPair, 0, count)
	for i := 0; i < count; i++ {
		off := 3 + i*7
		stages = append(stages, DPIPair{
			X: binary.BigEndian.Uint16(r.Arguments[off+1 : off+3]),
			Y: binary.BigEndian.Uint16(r.Arguments[off+3 : off+5]),
		})
	}
	return DPIStages{Active: active, Stages: stages}, nil
}

// SetDPIStages persists 1..5 onboard DPI stages and immediately applies the
// active stage's X/Y DPI so the sensor updates right away.
func (m *Mouse) SetDPIStages(active int, stages []DPIPair) error {
	if len(stages) == 0 {
		return errors.New("razer: at least one DPI stage is required")
	}
	if len(stages) > 5 {
		stages = stages[:5]
	}
	clamped := make([]DPIPair, len(stages))
	for i, st := range stages {
		clamped[i] = DPIPair{
			X: clampDPI(st.X, m.spec.DPIMax),
			Y: clampDPI(st.Y, m.spec.DPIMax),
		}
	}
	if active < 1 {
		active = 1
	}
	if active > len(clamped) {
		active = len(clamped)
	}
	if _, err := m.Transact(CmdSetDPIStages(active, clamped)); err != nil {
		return err
	}
	sel := clamped[active-1]
	return m.SetDPI(sel.X, sel.Y)
}

func clampDPI(v, maxDPI uint16) uint16 {
	if v < DPIMin {
		return DPIMin
	}
	if maxDPI == 0 {
		maxDPI = 30000
	}
	if v > maxDPI {
		return maxDPI
	}
	return v
}

// --- Polling Rate ---

func (m *Mouse) PollingRate() (uint16, error) {
	if m.spec.Polling == PollingHyperPolling {
		r, err := m.Transact(CmdGetPollingRate())
		if err != nil {
			return 0, err
		}
		if hz, ok := PollingFromCodeHyper(r.Arguments[1]); ok {
			return hz, nil
		}
		if hz, ok := PollingFromCodeHyper(r.Arguments[0]); ok {
			return hz, nil
		}
		return 0, fmt.Errorf("razer: unrecognized polling code 0x%02X/0x%02X", r.Arguments[0], r.Arguments[1])
	}
	r, err := m.Transact(CmdGetPollingRateClassic())
	if err != nil {
		return 0, err
	}
	hz, ok := PollingFromCodeClassic(r.Arguments[0])
	if !ok {
		return 0, fmt.Errorf("razer: unrecognized classic polling code 0x%02X", r.Arguments[0])
	}
	return hz, nil
}

func (m *Mouse) SetPollingRate(hz uint16) error {
	if !slices.Contains(m.spec.PollingRates, hz) {
		return fmt.Errorf("razer: polling rate %d Hz unsupported on %s (supported: %v)", hz, m.spec.Transport, m.spec.PollingRates)
	}
	if m.spec.Polling == PollingHyperPolling {
		if _, err := m.Transact(CmdSetPollingRate(hz, 0x00)); err != nil {
			return err
		}
		_, err := m.Transact(CmdSetPollingRate(hz, 0x01))
		return err
	}
	code, ok := PollingCodeClassic(hz)
	if !ok {
		return fmt.Errorf("razer: classic polling rate %d Hz unsupported", hz)
	}
	_, err := m.Transact(CmdSetPollingRateClassic(code))
	return err
}

// --- Buttons & Hypershift ---

func (m *Mouse) Button(buttonCode byte, hypershift bool) (ButtonFunction, error) {
	r, err := m.Transact(CmdGetButtonFunction(m.profile, buttonCode, hypershift))
	if err != nil {
		return ButtonFunction{}, err
	}
	var fn ButtonFunction
	copy(fn[:], r.Arguments[3:10])
	return fn, nil
}

func (m *Mouse) SetButton(buttonCode byte, hypershift bool, fn ButtonFunction) error {
	_, err := m.Transact(CmdSetButtonFunction(m.profile, buttonCode, hypershift, fn))
	return err
}

// AllButtons reads every physical button binding for the requested layer.
func (m *Mouse) AllButtons(hypershift bool) (map[byte]ButtonFunction, error) {
	out := make(map[byte]ButtonFunction, len(m.spec.Buttons))
	for _, b := range m.spec.Buttons {
		fn, err := m.Button(b.Code, hypershift)
		if err != nil {
			return out, fmt.Errorf("read %s button: %w", b.Name, err)
		}
		out[b.Code] = fn
	}
	return out, nil
}

func trimASCII(raw []byte) string {
	var b strings.Builder
	for _, c := range raw {
		if c == 0 {
			break
		}
		if c >= 0x20 && c <= 0x7E {
			b.WriteByte(c)
		}
	}
	return b.String()
}
