// Package logitech implements a native Windows HID++ 2.0+ driver for Logitech
// peripherals over Logi Bolt (046D:C548), Unifying (046D:C52B), Lightspeed, and
// direct USB HID++ links without Logi Options+, G HUB, or third-party DLLs.
//
// Because HID++ 2.0+ devices self-describe their capabilities via IRoot (0x0000)
// and IFeatureSet (0x0001), this package discovers features dynamically at
// runtime and adapts automatically across models (starting with the Signature
// M650 L and extensible to MX, Lift, and G-series hardware).
//
// Protocol details follow Logitech's published HID++ 2.0 specification and
// community documentation (Solaar / libratbag).
package logitech

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/sourcekris/ggez/internal/hid"
)

const (
	VendorID uint16 = 0x046D

	PIDLogiBolt   uint16 = 0xC548
	PIDUnifying   uint16 = 0xC52B
	PIDLightspeed uint16 = 0xC539
	PIDLightspeed2 uint16 = 0xC53F
	PIDLightspeed3 uint16 = 0xC547

	HIDPPUsagePage  uint16 = 0xFF00
	UsageShort      uint16 = 0x0001 // 7-byte report ID 0x10
	UsageLong       uint16 = 0x0002 // 20-byte report ID 0x11
	ShortReportID   byte   = 0x10
	LongReportID    byte   = 0x11
	ShortReportLen         = 7
	LongReportLen          = 20
	DeviceIdxRecvr  byte   = 0xFF
	softwareID      byte   = 0x0A
)

// ReceiverSpec describes a known Logitech USB receiver PID.
type ReceiverSpec struct {
	ProductID uint16
	Name      string
	IsBolt    bool
	MaxSlots  byte
}

var knownReceivers = []ReceiverSpec{
	{ProductID: PIDLogiBolt, Name: "Logi Bolt Receiver", IsBolt: true, MaxSlots: 6},
	{ProductID: PIDUnifying, Name: "Logitech Unifying Receiver", IsBolt: false, MaxSlots: 6},
	{ProductID: PIDLightspeed, Name: "Logitech Lightspeed Receiver", IsBolt: false, MaxSlots: 1},
	{ProductID: PIDLightspeed2, Name: "Logitech Lightspeed Receiver", IsBolt: false, MaxSlots: 1},
	{ProductID: PIDLightspeed3, Name: "Logitech Lightspeed Receiver", IsBolt: false, MaxSlots: 1},
}

// LookupReceiver returns receiver metadata for a Logitech USB PID.
func LookupReceiver(pid uint16) (ReceiverSpec, bool) {
	for _, r := range knownReceivers {
		if r.ProductID == pid {
			return r, true
		}
	}
	return ReceiverSpec{}, false
}

// HIDPPError wraps a standard HID++ 2.0 error reply (feature index 0xFF).
type HIDPPError struct {
	Code byte
}

func (e HIDPPError) Error() string {
	return fmt.Sprintf("hid++ error 0x%02X (%s)", e.Code, hidppErrorName(e.Code))
}

func hidppErrorName(code byte) string {
	switch code {
	case 0x01:
		return "unknown"
	case 0x02:
		return "invalid argument"
	case 0x03:
		return "out of range"
	case 0x04:
		return "hardware error"
	case 0x05:
		return "internal error"
	case 0x06:
		return "invalid feature index"
	case 0x07:
		return "invalid function id"
	case 0x08:
		return "busy"
	case 0x09:
		return "unsupported"
	default:
		return "unknown error"
	}
}

// PacketIO abstracts the short (7-byte) and long (20-byte) Windows HID++
// collections so protocol logic is unit-testable without hardware attached.
type PacketIO interface {
	Info() hid.DeviceInfo
	HasShort() bool
	Flush()
	WriteShort(pkt []byte, timeout time.Duration) error
	ReadShort(buf []byte, timeout time.Duration) (int, error)
	WriteLong(pkt []byte, timeout time.Duration) error
	ReadLong(buf []byte, timeout time.Duration) (int, error)
	Close() error
}

type winPacketIO struct {
	info  hid.DeviceInfo
	short *hid.Device // optional 7-byte (0x10) collection
	long  *hid.Device // required 20-byte (0x11) collection
}

func (w *winPacketIO) Info() hid.DeviceInfo { return w.info }
func (w *winPacketIO) HasShort() bool       { return w.short != nil }

func (w *winPacketIO) Flush() {
	if w.short != nil {
		_ = w.short.FlushInput()
	}
	if w.long != nil {
		_ = w.long.FlushInput()
	}
}

func (w *winPacketIO) WriteShort(pkt []byte, timeout time.Duration) error {
	if w.short == nil {
		return errors.New("logitech: short HID++ collection not available")
	}
	return w.short.WriteOutput(pkt, timeout)
}

func (w *winPacketIO) ReadShort(buf []byte, timeout time.Duration) (int, error) {
	if w.short == nil {
		return 0, errors.New("logitech: short HID++ collection not available")
	}
	return w.short.ReadInput(buf, timeout)
}

func (w *winPacketIO) WriteLong(pkt []byte, timeout time.Duration) error {
	if w.long == nil {
		return errors.New("logitech: long HID++ collection not available")
	}
	return w.long.WriteOutput(pkt, timeout)
}

func (w *winPacketIO) ReadLong(buf []byte, timeout time.Duration) (int, error) {
	if w.long == nil {
		return 0, errors.New("logitech: long HID++ collection not available")
	}
	return w.long.ReadInput(buf, timeout)
}

func (w *winPacketIO) Close() error {
	var firstErr error
	if w.short != nil {
		if err := w.short.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if w.long != nil {
		if err := w.long.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// ReceiverLink groups the Windows HID++ short & long collections belonging to
// a single Logitech USB receiver or direct USB HID++ peripheral.
type ReceiverLink struct {
	Spec      ReceiverSpec
	LongInfo  hid.DeviceInfo
	ShortInfo *hid.DeviceInfo
}

// ProbeReceivers finds all attached Logitech HID++ 2.0 receiver/device links
// from a pre-enumerated HID snapshot.
func ProbeReceivers(allHID []hid.DeviceInfo) []ReceiverLink {
	// Group collections by (PID, MI container prefix) so short & long pairs stay matched.
	type pair struct {
		long  *hid.DeviceInfo
		short *hid.DeviceInfo
	}
	byKey := make(map[string]*pair)
	var order []string

	for i := range allHID {
		d := allHID[i]
		if d.VendorID != VendorID || d.UsagePage != HIDPPUsagePage {
			continue
		}
		if d.InputReportLen != LongReportLen && d.InputReportLen != ShortReportLen {
			continue
		}
		key := containerKey(d)
		p, ok := byKey[key]
		if !ok {
			p = &pair{}
			byKey[key] = p
			order = append(order, key)
		}
		cp := d
		if d.Usage == UsageLong && d.InputReportLen == LongReportLen && d.OutputReportLen == LongReportLen {
			p.long = &cp
		} else if d.Usage == UsageShort && d.InputReportLen == ShortReportLen && d.OutputReportLen == ShortReportLen {
			p.short = &cp
		}
	}

	var links []ReceiverLink
	for _, key := range order {
		p := byKey[key]
		if p.long == nil {
			continue
		}
		spec, ok := LookupReceiver(p.long.ProductID)
		if !ok {
			spec = ReceiverSpec{
				ProductID: p.long.ProductID,
				Name:      fallbackProd(p.long.Product, p.long.ProductID),
				IsBolt:    false,
				MaxSlots:  1,
			}
		}
		links = append(links, ReceiverLink{
			Spec:      spec,
			LongInfo:  *p.long,
			ShortInfo: p.short,
		})
	}
	return links
}

func containerKey(d hid.DeviceInfo) string {
	// Windows HID paths for sibling collections on one USB interface look like:
	//   \\?\hid#vid_046d&pid_c548&mi_02&col01#a&2a985a21&0&0000#{guid}
	//   \\?\hid#vid_046d&pid_c548&mi_02&col02#a&2a985a21&0&0001#{guid}
	// Strip "&colXX" from segment 1 and the trailing "&000X" ordinal from segment 2
	// so col01 (short 0x10) and col02 (long 0x11) pair to the exact same receiver.
	parts := strings.Split(strings.ToLower(d.Path), "#")
	if len(parts) >= 3 {
		seg1 := parts[1]
		if idx := strings.Index(seg1, "&col"); idx > 0 {
			seg1 = seg1[:idx]
		}
		seg2 := parts[2]
		if idx := strings.LastIndex(seg2, "&"); idx > 0 {
			seg2 = seg2[:idx]
		}
		return fmt.Sprintf("%04x:%s#%s", d.ProductID, seg1, seg2)
	}
	return fmt.Sprintf("%04x:%s", d.ProductID, strings.ToLower(d.Path))
}

func fallbackProd(prod string, pid uint16) string {
	if strings.TrimSpace(prod) != "" {
		return prod
	}
	return fmt.Sprintf("Logitech HID++ Device (0x%04X)", pid)
}

// OpenReceiverLink opens the short and long HID++ collections of a ReceiverLink.
func OpenReceiverLink(link ReceiverLink) (*Channel, error) {
	longDev, err := hid.Open(link.LongInfo)
	if err != nil {
		return nil, fmt.Errorf("open Logitech long HID++ interface: %w", err)
	}
	var shortDev *hid.Device
	if link.ShortInfo != nil {
		if sd, err := hid.Open(*link.ShortInfo); err == nil {
			shortDev = sd
		}
	}
	return NewChannel(&winPacketIO{
		info:  link.LongInfo,
		short: shortDev,
		long:  longDev,
	}, link.Spec), nil
}

// Channel serializes HID++ 1.0 receiver queries and HID++ 2.0 device requests
// over one Logitech USB receiver or direct USB link.
type Channel struct {
	mu      sync.Mutex
	io      PacketIO
	spec    ReceiverSpec
	timeout time.Duration
	refs    int
	closed  bool
}

// NewChannel creates a thread-safe HID++ channel over io.
func NewChannel(io PacketIO, spec ReceiverSpec) *Channel {
	return &Channel{
		io:      io,
		spec:    spec,
		timeout: 1200 * time.Millisecond,
		refs:    1,
	}
}

// SetTimeout overrides the per-request read timeout (useful for tests).
func (c *Channel) SetTimeout(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.timeout = d
}

// Spec returns the receiver specification.
func (c *Channel) Spec() ReceiverSpec { return c.spec }

// Info returns the underlying long HID++ collection metadata.
func (c *Channel) Info() hid.DeviceInfo { return c.io.Info() }

// Retain increments the reference count when multiple paired devices share one receiver.
func (c *Channel) Retain() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refs++
}

// Close decrements the reference count and closes the underlying handles on 0.
func (c *Channel) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.refs--
	if c.refs > 0 {
		return nil
	}
	c.closed = true
	return c.io.Close()
}

// Request sends an HID++ 2.0 long report (0x11) to devIdx/featIdx/fn and waits
// for the matching 16-byte response payload. Retries once on timeout so sleeping
// wireless devices have time to wake up.
func (c *Channel) Request(devIdx, featIdx, fn byte, params ...byte) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, errors.New("logitech: channel closed")
	}

	req := make([]byte, LongReportLen)
	req[0] = LongReportID
	req[1] = devIdx
	req[2] = featIdx
	req[3] = (fn << 4) | softwareID
	copy(req[4:], params)

	var lastErr error = hid.ErrTimeout
	for attempt := 0; attempt < 2; attempt++ {
		c.io.Flush()
		if err := c.io.WriteLong(req, 500*time.Millisecond); err != nil {
			return nil, fmt.Errorf("hid++ write: %w", err)
		}

		deadline := time.Now().Add(c.timeout)
		resp := make([]byte, LongReportLen)
		for {
			rem := time.Until(deadline)
			if rem <= 0 {
				lastErr = hid.ErrTimeout
				break
			}
			n, err := c.io.ReadLong(resp, rem)
			if err != nil {
				lastErr = err
				if errors.Is(err, hid.ErrTimeout) {
					break
				}
				return nil, fmt.Errorf("hid++ read: %w", err)
			}
			if n < LongReportLen || resp[1] != devIdx {
				continue
			}
			// HID++ 2.0 error reply: [0x11, devIdx, 0xFF, featIdx, fn|swID, errCode, ...]
			if resp[2] == 0xFF && resp[3] == featIdx && (resp[4]&0x0F) == softwareID {
				return nil, HIDPPError{Code: resp[5]}
			}
			// HID++ 1.0 error reply (e.g., device offline / empty slot)
			if resp[2] == 0x8F {
				return nil, fmt.Errorf("hid++ 1.0 error sub=0x%02X code=0x%02X", resp[3], resp[5])
			}
			if resp[2] == featIdx && resp[3] == ((fn<<4)|softwareID) {
				out := make([]byte, 16)
				copy(out, resp[4:20])
				return out, nil
			}
		}
	}
	return nil, lastErr
}

// PairedSlot holds metadata discovered from a Logi Bolt receiver's pairing table.
type PairedSlot struct {
	Slot byte
	WPID uint16
	Name string
}

// BoltPairedSlots reads paired device entries directly from a Logi Bolt
// receiver's pairing registers (0x83 B5 0x50+slot & 0x60+slot). Works even when
// a paired peripheral is currently asleep.
func (c *Channel) BoltPairedSlots() []PairedSlot {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || !c.spec.IsBolt || !c.io.HasShort() {
		return nil
	}

	var slots []PairedSlot
	longBuf := make([]byte, LongReportLen)
	for slot := byte(1); slot <= c.spec.MaxSlots; slot++ {
		c.io.Flush()
		req := []byte{ShortReportID, DeviceIdxRecvr, 0x83, 0xB5, 0x50 + slot, 0x00, 0x00}
		if err := c.io.WriteShort(req, 300*time.Millisecond); err != nil {
			continue
		}
		n, err := c.io.ReadLong(longBuf, 200*time.Millisecond)
		if err != nil || n < 10 || longBuf[1] != DeviceIdxRecvr || longBuf[2] != 0x83 || longBuf[3] != 0xB5 || longBuf[4] != 0x50+slot {
			continue
		}
		wpid := binary.LittleEndian.Uint16(longBuf[6:8])
		if wpid == 0 {
			continue
		}
		entry := PairedSlot{Slot: slot, WPID: wpid}

		// Read cached friendly name from Bolt register 0x60+slot, chunk 1.
		c.io.Flush()
		nameReq := []byte{ShortReportID, DeviceIdxRecvr, 0x83, 0xB5, 0x60 + slot, 0x01, 0x00}
		if err := c.io.WriteShort(nameReq, 300*time.Millisecond); err == nil {
			if n2, err2 := c.io.ReadLong(longBuf, 200*time.Millisecond); err2 == nil && n2 >= 8 && longBuf[2] == 0x83 && longBuf[4] == 0x60+slot {
				nameLen := int(longBuf[6])
				if nameLen > 13 {
					nameLen = 13
				}
				if 7+nameLen <= n2 {
					entry.Name = trimPrintable(longBuf[7 : 7+nameLen])
				}
			}
		}
		slots = append(slots, entry)
	}
	return slots
}

func trimPrintable(raw []byte) string {
	var b strings.Builder
	for _, ch := range raw {
		if ch == 0 {
			break
		}
		if ch >= 0x20 && ch <= 0x7E {
			b.WriteByte(ch)
		}
	}
	return strings.TrimSpace(b.String())
}
