package apex

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sourcekris/ggez/internal/hid"
)

const (
	NotifyUsagePage uint16 = 0xFFC1
	NotifyUsage     uint16 = 0x0001
)

// Event represents a single hardware notification packet received on the
// keyboard's input-only vendor interface (MI_04, UsagePage 0xFFC1).
type Event struct {
	Timestamp time.Time `json:"timestamp"`
	Opcode    byte      `json:"opcode"`
	Kind      string    `json:"kind"`
	Summary   string    `json:"summary"`
	Hex       string    `json:"hex"`
	Raw       []byte    `json:"-"`
}

// EventListener streams incoming hardware notifications from UsagePage 0xFFC1.
type EventListener struct {
	tr hid.Transport
}

// OpenEvents opens the keyboard's input-only 0xFFC1 notification interface (MI_04).
func OpenEvents() (*EventListener, error) {
	dev, err := hid.OpenMatchingReadOnly(VendorID, ProductID, NotifyUsagePage, NotifyUsage)
	if err != nil {
		return nil, err
	}
	return NewEventListener(dev)
}

// NewEventListener wraps a read-only HID transport for event streaming.
func NewEventListener(tr hid.Transport) (*EventListener, error) {
	info := tr.Info()
	if info.InputReportLen < 2 {
		_ = tr.Close()
		return nil, fmt.Errorf("unexpected 0xFFC1 InputReportLen=%d", info.InputReportLen)
	}
	return &EventListener{tr: tr}, nil
}

// Info returns the underlying HID collection metadata.
func (l *EventListener) Info() hid.DeviceInfo {
	return l.tr.Info()
}

// Close releases the underlying read-only HID handle.
func (l *EventListener) Close() error {
	if l == nil || l.tr == nil {
		return nil
	}
	return l.tr.Close()
}

// ReadEvent blocks until the next hardware notification arrives or ctx is cancelled.
func (l *EventListener) ReadEvent(ctx context.Context) (Event, error) {
	buf := make([]byte, l.tr.Info().InputReportLen)
	for {
		if err := ctx.Err(); err != nil {
			return Event{}, err
		}
		n, err := l.tr.ReadInput(buf, 200*time.Millisecond)
		if errors.Is(err, hid.ErrTimeout) {
			continue
		}
		if err != nil {
			return Event{}, err
		}
		if n < 2 {
			continue
		}
		// Strip leading Windows Report ID byte (buf[0]).
		payload := append([]byte(nil), buf[1:n]...)
		return DecodeEvent(payload, time.Now()), nil
	}
}

// DecodeEvent classifies a 64-byte payload received on UsagePage 0xFFC1.
func DecodeEvent(payload []byte, ts time.Time) Event {
	if len(payload) == 0 {
		return Event{Timestamp: ts, Kind: "empty", Summary: "Empty packet"}
	}

	trimmed := trimTrailingZeros(payload, 8)
	hexStr := formatSpacedHex(trimmed)
	op := payload[0]

	ev := Event{
		Timestamp: ts,
		Opcode:    op,
		Kind:      "vendor_event",
		Hex:       hexStr,
		Raw:       payload,
	}

	switch op {
	case 0xB2, 0x89:
		slot := byte(0)
		if len(payload) > 1 {
			slot = payload[1]
		}
		ev.Kind = "profile_switch"
		if slot <= MaxProfileSlot {
			ev.Summary = fmt.Sprintf("Onboard profile switched -> Config %d (opcode 0x%02X)", slot+1, op)
		} else {
			ev.Summary = fmt.Sprintf("Profile notification (0x%02X: %s)", op, hexStr)
		}
	case 0x38:
		sub := byte(0)
		if len(payload) > 1 {
			sub = payload[1]
		}
		ev.Kind = "switch_config"
		ev.Summary = fmt.Sprintf("OmniPoint / switch event (0x38 0x%02X: %s)", sub, hexStr)
	case 0x72:
		ev.Kind = "external_action"
		ev.Summary = fmt.Sprintf("Host-assisted external binding event (%s)", hexStr)
	case 0xC1, 0xC2, 0xC3:
		ev.Kind = "onboard_menu"
		ev.Summary = fmt.Sprintf("Onboard OLED / roller menu event (0x%02X: %s)", op, hexStr)
	default:
		ev.Summary = fmt.Sprintf("Vendor event 0x%02X  [%s]", op, hexStr)
	}
	return ev
}

func trimTrailingZeros(b []byte, minLen int) []byte {
	end := len(b)
	for end > minLen && b[end-1] == 0 {
		end--
	}
	if end < minLen && len(b) >= minLen {
		end = minLen
	}
	return b[:end]
}

func formatSpacedHex(b []byte) string {
	s := strings.ToUpper(hex.EncodeToString(b))
	var out strings.Builder
	for i := 0; i < len(s); i += 2 {
		if i > 0 {
			out.WriteByte(' ')
		}
		out.WriteString(s[i : i+2])
	}
	return out.String()
}
