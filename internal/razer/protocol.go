// Package razer implements native Windows HID control for the Razer DeathAdder
// V3 Pro (wired 1532:00B6, standard wireless dongle 1532:00B7, and Razer
// HyperPolling Wireless Dongle 1532:00B3) without Synapse or third-party DLLs.
//
// Wire protocol command classes and payload layouts are informed by OpenRazer
// and the MIT-licensed freenapse project (github.com/MatthewSaintBull/freenapse),
// verified live against DeathAdder V3 Pro firmware 2.0 on Windows 11.
package razer

import (
	"encoding/binary"
	"fmt"
)

const (
	// ReportLen is the 90-byte Razer USB HID control payload length.
	ReportLen = 90
	// HIDBufLen is the 91-byte Windows HID Feature report buffer (0x00 Report ID + 90-byte payload).
	HIDBufLen = ReportLen + 1

	// TIDMouse routes requests to the mouse (directly or relayed through the dongle).
	TIDMouse byte = 0x1F
	// TIDDongle addresses the wireless dongle itself (paired device list, dongle FW/LED).
	TIDDongle byte = 0xFF

	// VarStore persists settings to onboard mouse memory.
	VarStore byte = 0x01
	// NoStore writes only to volatile RAM.
	NoStore byte = 0x00
)

// Status codes returned in byte 0 of a 90-byte Razer Feature response.
const (
	StatusNew          byte = 0x00
	StatusBusy         byte = 0x01
	StatusSuccessful   byte = 0x02
	StatusFailure      byte = 0x03
	StatusTimeout      byte = 0x04
	StatusNotSupported byte = 0x05
)

// StatusName returns a readable label for a Razer protocol status byte.
func StatusName(s byte) string {
	switch s {
	case StatusNew:
		return "new"
	case StatusBusy:
		return "busy"
	case StatusSuccessful:
		return "ok"
	case StatusFailure:
		return "failure"
	case StatusTimeout:
		return "timeout (mouse asleep or out of range)"
	case StatusNotSupported:
		return "not supported"
	default:
		return fmt.Sprintf("unknown (0x%02X)", s)
	}
}

// Report is a single 90-byte Razer USB HID Feature report.
type Report struct {
	Status           byte
	TransactionID    byte
	RemainingPackets uint16
	ProtocolType     byte
	DataSize         byte
	CommandClass     byte
	CommandID        byte
	Arguments        [80]byte
}

// NewReport constructs a request report with optional argument bytes.
func NewReport(tid, class, cmdID, dataSize byte, args ...byte) Report {
	r := Report{
		Status:        StatusNew,
		TransactionID: tid,
		DataSize:      dataSize,
		CommandClass:  class,
		CommandID:     cmdID,
	}
	copy(r.Arguments[:], args)
	return r
}

// CalculateCRC returns the XOR checksum of bytes [2..87] of a 90-byte Razer report.
func CalculateCRC(payload []byte) byte {
	var crc byte
	limit := 88
	if len(payload) < limit {
		limit = len(payload)
	}
	for i := 2; i < limit; i++ {
		crc ^= payload[i]
	}
	return crc
}

// ToHIDBuffer serializes the report into a 91-byte Windows HidD_SetFeature buffer
// (leading 0x00 Report ID + 90-byte Razer payload with CRC).
func (r Report) ToHIDBuffer() [HIDBufLen]byte {
	var buf [HIDBufLen]byte
	p := buf[1:]
	p[0] = r.Status
	p[1] = r.TransactionID
	binary.BigEndian.PutUint16(p[2:4], r.RemainingPackets)
	p[4] = r.ProtocolType
	p[5] = r.DataSize
	p[6] = r.CommandClass
	p[7] = r.CommandID
	copy(p[8:88], r.Arguments[:])
	p[88] = CalculateCRC(p)
	p[89] = 0x00
	return buf
}

// ParseHIDBuffer parses a 91-byte Windows HidD_GetFeature buffer into a Report.
func ParseHIDBuffer(buf []byte) (Report, error) {
	if len(buf) < HIDBufLen {
		return Report{}, fmt.Errorf("razer: feature buffer length %d < %d", len(buf), HIDBufLen)
	}
	p := buf[1:]
	var r Report
	r.Status = p[0]
	r.TransactionID = p[1]
	r.RemainingPackets = binary.BigEndian.Uint16(p[2:4])
	r.ProtocolType = p[4]
	r.DataSize = p[5]
	r.CommandClass = p[6]
	r.CommandID = p[7]
	copy(r.Arguments[:], p[8:88])
	return r, nil
}

// Matches reports whether this response belongs to req.
func (r Report) Matches(req Report) bool {
	return r.TransactionID == req.TransactionID &&
		r.CommandClass == req.CommandClass &&
		r.CommandID == req.CommandID
}

// --- Identity & dongle commands ---

func CmdFirmwareVersion(tid byte) Report { return NewReport(tid, 0x00, 0x81, 0x02) }
func CmdSerial(tid byte) Report          { return NewReport(tid, 0x00, 0x82, 0x16) }
func CmdGetDeviceMode() Report           { return NewReport(TIDMouse, 0x00, 0x84, 0x02) }
func CmdGetPairedDevices(tid byte) Report {
	return NewReport(tid, 0x00, 0xBF, 0x50)
}

// --- Power & battery commands (Class 0x07) ---

func CmdGetBatteryLevel() Report   { return NewReport(TIDMouse, 0x07, 0x80, 0x02) }
func CmdGetChargingStatus() Report { return NewReport(TIDMouse, 0x07, 0x84, 0x02) }
func CmdGetIdleTime() Report       { return NewReport(TIDMouse, 0x07, 0x83, 0x02) }

// CmdSetIdleTime sets wireless sleep timeout in seconds (clamped to 60..900).
func CmdSetIdleTime(seconds uint16) Report {
	if seconds < 60 {
		seconds = 60
	}
	if seconds > 900 {
		seconds = 900
	}
	var b [2]byte
	binary.BigEndian.PutUint16(b[:], seconds)
	return NewReport(TIDMouse, 0x07, 0x03, 0x02, b[0], b[1])
}

func CmdGetLowBatteryThreshold() Report { return NewReport(TIDMouse, 0x07, 0x81, 0x01) }

// CmdSetLowBatteryThreshold sets Low Power Mode battery threshold (5..100%).
func CmdSetLowBatteryThreshold(percent int) Report {
	if percent < 5 {
		percent = 5
	}
	if percent > 100 {
		percent = 100
	}
	return NewReport(TIDMouse, 0x07, 0x01, 0x01, PercentToByte(percent))
}

func CmdGetDongleLEDMode() Report { return NewReport(TIDDongle, 0x07, 0x90, 0x01) }

// CmdSetDongleLEDMode sets the HyperPolling dongle indicator LED mode:
// 1 = Connection Status, 2 = Battery Status, 3 = Battery Warning Only.
func CmdSetDongleLEDMode(mode byte) Report {
	if mode < 1 {
		mode = 1
	}
	if mode > 3 {
		mode = 3
	}
	return NewReport(TIDDongle, 0x07, 0x10, 0x01, mode)
}

// --- DPI & Sensitivity commands (Class 0x04) ---

// DPIPair holds independent X and Y DPI values.
type DPIPair struct {
	X uint16
	Y uint16
}

func CmdGetDPI() Report {
	return NewReport(TIDMouse, 0x04, 0x85, 0x07, VarStore)
}

func CmdSetDPI(x, y uint16) Report {
	var args [7]byte
	args[0] = VarStore
	binary.BigEndian.PutUint16(args[1:3], x)
	binary.BigEndian.PutUint16(args[3:5], y)
	return NewReport(TIDMouse, 0x04, 0x05, 0x07, args[:]...)
}

func CmdGetDPIStages() Report {
	return NewReport(TIDMouse, 0x04, 0x86, 0x26, VarStore)
}

// CmdSetDPIStages writes 1..5 onboard DPI stages and selects the 1-based active stage.
// Stage slot IDs are encoded 1-based (1..5), matching DeathAdder V3 Pro firmware 2.0.
func CmdSetDPIStages(active int, stages []DPIPair) Report {
	if len(stages) > 5 {
		stages = stages[:5]
	}
	if len(stages) == 0 {
		stages = []DPIPair{{X: 800, Y: 800}}
	}
	if active < 1 {
		active = 1
	}
	if active > len(stages) {
		active = len(stages)
	}

	args := make([]byte, 0, 3+len(stages)*7)
	args = append(args, VarStore, byte(active), byte(len(stages)))
	for i, st := range stages {
		var xBuf, yBuf [2]byte
		binary.BigEndian.PutUint16(xBuf[:], st.X)
		binary.BigEndian.PutUint16(yBuf[:], st.Y)
		args = append(args, byte(i+1), xBuf[0], xBuf[1], yBuf[0], yBuf[1], 0x00, 0x00)
	}
	return NewReport(TIDMouse, 0x04, 0x06, 0x26, args...)
}

// --- Polling Rate commands (Class 0x00) ---

func CmdGetPollingRate() Report {
	return NewReport(TIDMouse, 0x00, 0xC0, 0x02)
}

// CmdSetPollingRate builds the HyperPolling extended polling command.
// Razer firmware expects two writes: arg0=0x00 followed by arg0=0x01.
func CmdSetPollingRate(hz uint16, arg0 byte) Report {
	code, ok := PollingCodeHyper(hz)
	if !ok {
		code = 0x08 // 1000 Hz fallback
	}
	return NewReport(TIDMouse, 0x00, 0x40, 0x02, arg0, code)
}

func CmdGetPollingRateClassic() Report {
	return NewReport(TIDMouse, 0x00, 0x85, 0x01)
}

func CmdSetPollingRateClassic(code byte) Report {
	return NewReport(TIDMouse, 0x00, 0x05, 0x01, code)
}

// PollingCodeHyper maps polling frequency (Hz) to HyperPolling protocol byte.
func PollingCodeHyper(hz uint16) (byte, bool) {
	switch hz {
	case 8000:
		return 0x01, true
	case 4000:
		return 0x02, true
	case 2000:
		return 0x04, true
	case 1000:
		return 0x08, true
	case 500:
		return 0x10, true
	case 250:
		return 0x20, true
	case 125:
		return 0x40, true
	default:
		return 0, false
	}
}

// PollingFromCodeHyper decodes a HyperPolling byte to Hz.
func PollingFromCodeHyper(code byte) (uint16, bool) {
	switch code {
	case 0x01:
		return 8000, true
	case 0x02:
		return 4000, true
	case 0x04:
		return 2000, true
	case 0x08:
		return 1000, true
	case 0x10:
		return 500, true
	case 0x20:
		return 250, true
	case 0x40:
		return 125, true
	default:
		return 0, false
	}
}

// PollingCodeClassic maps polling frequency (Hz) to classic Razer polling byte.
func PollingCodeClassic(hz uint16) (byte, bool) {
	switch hz {
	case 1000:
		return 0x01, true
	case 500:
		return 0x02, true
	case 250:
		return 0x04, true
	case 125:
		return 0x08, true
	default:
		return 0, false
	}
}

// PollingFromCodeClassic decodes a classic Razer polling byte to Hz.
func PollingFromCodeClassic(code byte) (uint16, bool) {
	switch code {
	case 0x01:
		return 1000, true
	case 0x02:
		return 500, true
	case 0x04:
		return 250, true
	case 0x08:
		return 125, true
	default:
		return 0, false
	}
}

// --- Button Remapping & Hypershift commands (Class 0x02) ---

func CmdGetButtonFunction(profile, button byte, hypershift bool) Report {
	var hs byte
	if hypershift {
		hs = 1
	}
	return NewReport(TIDMouse, 0x02, 0x8C, 0x0A, profile, button, hs)
}

func CmdSetButtonFunction(profile, button byte, hypershift bool, fn ButtonFunction) Report {
	var hs byte
	if hypershift {
		hs = 1
	}
	var args [10]byte
	args[0] = profile
	args[1] = button
	args[2] = hs
	copy(args[3:10], fn[:])
	return NewReport(TIDMouse, 0x02, 0x0C, 0x0A, args[:]...)
}

// --- Helpers ---

// PercentToByte scales 0..100% into a 0..255 byte.
func PercentToByte(p int) byte {
	if p < 0 {
		p = 0
	}
	if p > 100 {
		p = 100
	}
	return byte((p*255 + 50) / 100)
}

// ByteToPercent scales a 0..255 byte into 0..100%.
func ByteToPercent(b byte) int {
	return (int(b)*100 + 127) / 255
}
