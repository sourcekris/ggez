// Package apex implements the USB HID command protocol for the wired
// SteelSeries Apex Pro TKL Gen 3 (USB VID 0x1038, PID 0x1642).
//
// Protocol documentation adapted from Apex Control
// (https://github.com/Rikearon/apex-control, docs/PROTOCOL.md),
// licensed under CC BY 4.0 (https://creativecommons.org/licenses/by/4.0/).
package apex

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/sourcekris/ggez/internal/hid"
)

const (
	VendorID         uint16 = 0x1038
	ProductID        uint16 = 0x1642
	ControlUsagePage uint16 = 0xFFC0
	ControlUsage     uint16 = 0x0001

	ReportID          byte = 0x00
	OutputReportSize       = 65  // 1-byte Report ID + 64-byte payload
	InputReportSize        = 65  // 1-byte Report ID + 64-byte payload
	FeatureReportSize      = 645 // 1-byte Report ID + 644-byte payload

	cmdDirectRGB     byte = 0x40
	cmdClearRGB      byte = 0x41
	cmdEnableDirect  byte = 0x4B
	cmdQueryFirmware byte = 0x90
	cmdQueryLayout   byte = 0xF2
	cmdQueryRegion   byte = 0xF5

	defaultIOTimeout = 500 * time.Millisecond
)

// Status holds read-only identity metadata queried from the keyboard.
type Status struct {
	HID        hid.DeviceInfo
	Firmware   string
	LayoutID   byte
	LayoutName string
	RegionID   byte
	RegionName string
}

// Keyboard controls a connected SteelSeries Apex Pro TKL Gen 3 (1038:1642).
type Keyboard struct {
	mu           sync.Mutex
	tr           hid.Transport
	directActive bool
}

// Open finds and connects to the attached wired Apex Pro TKL Gen 3 control interface.
func Open() (*Keyboard, error) {
	dev, err := hid.OpenMatching(VendorID, ProductID, ControlUsagePage, ControlUsage)
	if err != nil {
		return nil, err
	}
	return New(dev)
}

// New wraps an already-open HID transport and validates its report lengths.
func New(tr hid.Transport) (*Keyboard, error) {
	info := tr.Info()
	if info.OutputReportLen != OutputReportSize ||
		info.InputReportLen != InputReportSize ||
		info.FeatureReportLen != FeatureReportSize {
		_ = tr.Close()
		return nil, fmt.Errorf(
			"unexpected HID report lengths (in=%d out=%d feat=%d), want (%d/%d/%d)",
			info.InputReportLen, info.OutputReportLen, info.FeatureReportLen,
			InputReportSize, OutputReportSize, FeatureReportSize,
		)
	}
	return &Keyboard{tr: tr}, nil
}

// Close closes the underlying HID handles.
func (k *Keyboard) Close() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.tr == nil {
		return nil
	}
	return k.tr.Close()
}

// HIDInfo returns the raw Windows HID collection metadata.
func (k *Keyboard) HIDInfo() hid.DeviceInfo {
	return k.tr.Info()
}

// QueryStatus reads the firmware version, keyboard layout, and region (all read-only).
func (k *Keyboard) QueryStatus() (Status, error) {
	st := Status{HID: k.tr.Info()}

	fw, err := k.ReadFirmwareVersion()
	if err != nil {
		return st, fmt.Errorf("read firmware: %w", err)
	}
	st.Firmware = fw

	layoutID, err := k.ReadLayout()
	if err == nil {
		st.LayoutID = layoutID
		st.LayoutName = LayoutName(layoutID)
	}

	regionID, err := k.ReadRegion()
	if err == nil {
		st.RegionID = regionID
		st.RegionName = RegionName(regionID)
	}

	return st, nil
}

// ReadFirmwareVersion queries output command 90 00 and parses the ASCII reply.
func (k *Keyboard) ReadFirmwareVersion() (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	reply, err := k.queryLocked([]byte{cmdQueryFirmware, 0x00}, func(p []byte) bool {
		return len(p) >= 3 && p[0] == cmdQueryFirmware && p[1] == 0x00
	})
	if err != nil {
		return "", err
	}

	raw := reply[2:]
	if idx := bytes.IndexByte(raw, 0x00); idx >= 0 {
		raw = raw[:idx]
	}
	return strings.TrimSpace(string(raw)), nil
}

// ReadLayout queries output command F2 (0=US, 1=EU, 2=JP).
func (k *Keyboard) ReadLayout() (byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	reply, err := k.queryLocked([]byte{cmdQueryLayout}, func(p []byte) bool {
		return len(p) >= 3 && p[0] == cmdQueryLayout
	})
	if err != nil {
		return 0, err
	}
	if reply[1] != 0 {
		return 0, fmt.Errorf("layout query returned error code 0x%02X", reply[1])
	}
	return reply[2], nil
}

// ReadRegion queries output command F5.
func (k *Keyboard) ReadRegion() (byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	reply, err := k.queryLocked([]byte{cmdQueryRegion}, func(p []byte) bool {
		return len(p) >= 3 && p[0] == cmdQueryRegion
	})
	if err != nil {
		return 0, err
	}
	if reply[1] != 0 {
		return 0, fmt.Errorf("region query returned error code 0x%02X", reply[1])
	}
	return reply[2], nil
}

// EnableDirectLighting sends Output 0x4B to put the LED controller in direct host mode.
func (k *Keyboard) EnableDirectLighting() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.enableDirectLocked()
}

func (k *Keyboard) enableDirectLocked() error {
	if err := k.writeOutputLocked([]byte{cmdEnableDirect}); err != nil {
		return fmt.Errorf("enable direct lighting (0x4B): %w", err)
	}
	k.directActive = true
	return nil
}

// SetSolidColor sets all 86 addressable LEDs to a single color (RAM-only).
func (k *Keyboard) SetSolidColor(c Color) error {
	return k.SetKeyColors(nil, c)
}

// SetKeyColors paints all 86 addressable LEDs in a single 645-byte Feature report (RAM-only).
// Any LED present in overrides uses its mapped color; all remaining LEDs use fallback.
func (k *Keyboard) SetKeyColors(overrides map[byte]Color, fallback Color) error {
	k.mu.Lock()
	defer k.mu.Unlock()

	if !k.directActive {
		if err := k.enableDirectLocked(); err != nil {
			return err
		}
	}

	report := BuildDirectRGBReport(overrides, fallback)
	if err := k.tr.SetFeature(report); err != nil {
		return fmt.Errorf("write direct RGB frame (0x40): %w", err)
	}
	return nil
}

// ClearLighting sends Output 0x41 to hand RGB control back to the onboard profile.
func (k *Keyboard) ClearLighting() error {
	k.mu.Lock()
	defer k.mu.Unlock()

	if err := k.writeOutputLocked([]byte{cmdClearRGB}); err != nil {
		return fmt.Errorf("clear direct lighting (0x41): %w", err)
	}
	k.directActive = false
	return nil
}

// BuildDirectRGBReport builds a 645-byte Windows HID Feature report
// ([0x00, 0x40, count, hid, R, G, B, ...]) covering all 86 addressable LEDs.
func BuildDirectRGBReport(overrides map[byte]Color, fallback Color) []byte {
	report := make([]byte, FeatureReportSize)
	report[0] = ReportID
	report[1] = cmdDirectRGB
	report[2] = byte(len(AddressableLEDs))

	pos := 3
	for _, hidCode := range AddressableLEDs {
		c := fallback
		if overrides != nil {
			if ov, ok := overrides[hidCode]; ok {
				c = ov
			}
		}
		report[pos] = hidCode
		report[pos+1] = c.R
		report[pos+2] = c.G
		report[pos+3] = c.B
		pos += 4
	}
	return report
}

func (k *Keyboard) writeOutputLocked(payload []byte) error {
	report := make([]byte, OutputReportSize)
	report[0] = ReportID
	copy(report[1:], payload)
	return k.tr.WriteOutput(report, defaultIOTimeout)
}

func (k *Keyboard) queryLocked(payload []byte, match func([]byte) bool) ([]byte, error) {
	_ = k.tr.FlushInput()
	if err := k.writeOutputLocked(payload); err != nil {
		return nil, err
	}

	buf := make([]byte, InputReportSize)
	deadline := time.Now().Add(defaultIOTimeout)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, hid.ErrTimeout
		}
		n, err := k.tr.ReadInput(buf, remaining)
		if err != nil {
			return nil, err
		}
		if n < 2 {
			continue
		}
		reply := make([]byte, n-1)
		copy(reply, buf[1:n])
		if match(reply) {
			return reply, nil
		}
	}
}

// LayoutName converts a keyboard layout ID returned by 0xF2 to a label.
func LayoutName(id byte) string {
	switch id {
	case 0:
		return "US (ANSI)"
	case 1:
		return "EU (ISO)"
	case 2:
		return "JP (JIS)"
	default:
		return fmt.Sprintf("Unknown (0x%02X)", id)
	}
}

// RegionName converts a keyboard region ID returned by 0xF5 to a label.
func RegionName(id byte) string {
	switch id {
	case 1:
		return "US"
	case 3:
		return "UK"
	case 4:
		return "Germany"
	case 6:
		return "France"
	case 10:
		return "Nordic"
	case 13:
		return "Japan"
	case 20:
		return "Turkish"
	default:
		return fmt.Sprintf("Unknown (%d)", id)
	}
}
