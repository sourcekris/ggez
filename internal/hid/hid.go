package hid

import (
	"errors"
	"fmt"
	"time"
)

// ErrTimeout is returned when an HID I/O operation does not finish within its timeout.
var ErrTimeout = errors.New("hid: i/o timeout")

// ErrNotFound is returned when no matching HID collection is attached.
var ErrNotFound = errors.New("hid: device not found")

// DeviceInfo describes a single Windows HID top-level collection.
type DeviceInfo struct {
	Path             string
	VendorID         uint16
	ProductID        uint16
	VersionNumber    uint16
	UsagePage        uint16
	Usage            uint16
	InputReportLen   uint16
	OutputReportLen  uint16
	FeatureReportLen uint16
	Manufacturer     string
	Product          string
	Serial           string
}

// String formats a concise human-readable summary of the HID collection.
func (d DeviceInfo) String() string {
	return fmt.Sprintf(
		"VID=0x%04X PID=0x%04X Ver=0x%04X UP=0x%04X U=0x%04X In=%d Out=%d Feat=%d",
		d.VendorID, d.ProductID, d.VersionNumber,
		d.UsagePage, d.Usage,
		d.InputReportLen, d.OutputReportLen, d.FeatureReportLen,
	)
}

// Transport abstracts low-level HID report I/O so protocol code can be tested
// without physical hardware attached.
type Transport interface {
	Info() DeviceInfo
	FlushInput() error
	WriteOutput(report []byte, timeout time.Duration) error
	ReadInput(buf []byte, timeout time.Duration) (int, error)
	SetFeature(report []byte) error
	GetFeature(report []byte) error
	Close() error
}

// InputReportGetter is implemented by HID transports that support synchronous
// control-pipe HidD_GetInputReport queries (such as YS-Tech USB audio bridges).
type InputReportGetter interface {
	GetInputReport(report []byte) error
}
