package apex

import (
	"fmt"

	"github.com/sourcekris/ggez/internal/oled"
)

const (
	cmdOLEDLiveDevice    byte = 0x1F
	cmdOLEDLiveWrite     byte = 0x81
	cmdOLEDReset         byte = 0x82
	cmdOLEDPersistDevice byte = 0x38
	cmdOLEDPersistWrite  byte = 0x83
)

// BuildOLEDLiveReport builds a 645-byte Windows HID Feature report for volatile
// OLED display updates: [0x00, 0x1F, 0x81, <640-byte SSD1306 payload>, 0x00, 0x00].
func BuildOLEDLiveReport(packed [oled.PackedSize]byte) []byte {
	report := make([]byte, FeatureReportSize)
	report[0] = ReportID
	report[1] = cmdOLEDLiveDevice
	report[2] = cmdOLEDLiveWrite
	copy(report[3:3+oled.PackedSize], packed[:])
	return report
}

// BuildOLEDPersistReport builds a 645-byte Windows HID Feature report for the
// persistent OLED command: [0x00, 0x38, 0x83, 0x00, <640-byte SSD1306 payload>, 0x00].
func BuildOLEDPersistReport(packed [oled.PackedSize]byte) []byte {
	report := make([]byte, FeatureReportSize)
	report[0] = ReportID
	report[1] = cmdOLEDPersistDevice
	report[2] = cmdOLEDPersistWrite
	report[3] = 0x00
	copy(report[4:4+oled.PackedSize], packed[:])
	return report
}

// SetOLEDLive sends a volatile 128x40 monochrome frame to the OLED display (0x1F 0x81).
// This writes to RAM only and does not wear onboard flash.
func (k *Keyboard) SetOLEDLive(bmp *oled.Bitmap) error {
	if bmp == nil {
		bmp = oled.New()
	}
	return k.SetOLEDLiveRaw(bmp.PackSSD1306())
}

// SetOLEDLiveRaw sends an already SSD1306-packed 640-byte frame via Feature 0x1F 0x81.
func (k *Keyboard) SetOLEDLiveRaw(packed [oled.PackedSize]byte) error {
	k.mu.Lock()
	defer k.mu.Unlock()

	report := BuildOLEDLiveReport(packed)
	if err := k.tr.SetFeature(report); err != nil {
		return fmt.Errorf("write live OLED frame (0x1F 0x81): %w", err)
	}
	return nil
}

// SetOLEDPersist sends the onboard OLED image command (Feature 0x38 0x83 0x00).
// To also survive a power cycle, save the bitmap inside an onboard flash profile.
func (k *Keyboard) SetOLEDPersist(bmp *oled.Bitmap) error {
	if bmp == nil {
		bmp = oled.New()
	}
	k.mu.Lock()
	defer k.mu.Unlock()

	report := BuildOLEDPersistReport(bmp.PackSSD1306())
	if err := k.tr.SetFeature(report); err != nil {
		return fmt.Errorf("write persistent OLED frame (0x38 0x83): %w", err)
	}
	return nil
}

// ClearOLED sends Output 0x1F 0x82 to hand OLED control back to the keyboard firmware.
func (k *Keyboard) ClearOLED() error {
	k.mu.Lock()
	defer k.mu.Unlock()

	if err := k.writeOutputLocked([]byte{cmdOLEDLiveDevice, cmdOLEDReset}); err != nil {
		return fmt.Errorf("reset OLED (0x1F 0x82): %w", err)
	}
	return nil
}
