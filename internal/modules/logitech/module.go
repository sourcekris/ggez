// Package logimod registers the Logitech HID++ 2.0+ peripheral module
// (Logi Bolt, Unifying, Lightspeed, and direct USB HID++ devices) with ggez.
package logimod

import (
	"fmt"
	"strings"
	"sync"

	"github.com/sourcekris/ggez/internal/hid"
	"github.com/sourcekris/ggez/internal/logitech"
	"github.com/sourcekris/ggez/internal/peripheral"
)

const ModuleID = "logitech-hidpp"

func init() {
	peripheral.Register(Module{})
}

type slotTarget struct {
	link       logitech.ReceiverLink
	slot       byte
	wpid       uint16
	cachedName string
}

// Module implements peripheral.Module for Logitech HID++ 2.0+ devices.
type Module struct{}

func (Module) ID() string            { return ModuleID }
func (Module) Name() string          { return "Logitech HID++ 2.0 Peripherals" }
func (Module) Vendor() string        { return "Logitech" }
func (Module) Kind() peripheral.Kind { return peripheral.KindMouse }
func (Module) Aliases() []string     { return []string{"logi", "logitech", "bolt", "m650", "m650l"} }

func (m Module) Probe(devs []hid.DeviceInfo) ([]peripheral.Detected, error) {
	links := logitech.ProbeReceivers(devs)
	if len(links) == 0 {
		return nil, nil
	}

	var out []peripheral.Detected
	for _, link := range links {
		ch, err := logitech.OpenReceiverLink(link)
		if err != nil {
			continue
		}

		if link.Spec.IsBolt {
			paired := ch.BoltPairedSlots()
			for _, ps := range paired {
				name := ps.Name
				if name == "" {
					name = fmt.Sprintf("Logitech Device (Slot %d)", ps.Slot)
				}
				out = append(out, peripheral.Detected{
					Module:    m,
					Name:      name,
					Vendor:    "Logitech",
					Kind:      peripheral.KindMouse,
					VendorID:  link.LongInfo.VendorID,
					ProductID: link.LongInfo.ProductID,
					Transport: fmt.Sprintf("%s (Slot %d)", link.Spec.Name, ps.Slot),
					HIDInfo:   link.LongInfo,
					Private: slotTarget{
						link:       link,
						slot:       ps.Slot,
						wpid:       ps.WPID,
						cachedName: ps.Name,
					},
				})
			}
		} else {
			// Generic HID++ 2.0 receiver/direct USB probe (slots 1..MaxSlots or 0xFF).
			slotsToTry := make([]byte, 0, link.Spec.MaxSlots+1)
			for s := byte(1); s <= link.Spec.MaxSlots; s++ {
				slotsToTry = append(slotsToTry, s)
			}
			for _, slot := range slotsToTry {
				dev, err := logitech.OpenSlot(ch, slot, 0)
				if err != nil {
					continue
				}
				name, devType, _ := dev.DeviceName()
				_ = dev.Close()
				if name == "" {
					name = link.Spec.Name
				}
				kind := peripheral.KindMouse
				if devType == 0 {
					kind = peripheral.KindKeyboard
				}
				out = append(out, peripheral.Detected{
					Module:    m,
					Name:      name,
					Vendor:    "Logitech",
					Kind:      kind,
					VendorID:  link.LongInfo.VendorID,
					ProductID: link.LongInfo.ProductID,
					Transport: fmt.Sprintf("%s (Slot %d)", link.Spec.Name, slot),
					HIDInfo:   link.LongInfo,
					Private: slotTarget{
						link:       link,
						slot:       slot,
						cachedName: name,
					},
				})
			}
		}
		_ = ch.Close()
	}
	return out, nil
}

// Shared open receiver channels so multiple Logitech devices paired to one
// Logi Bolt / Unifying receiver share a single serialized mutex bus.
var (
	chMu       sync.Mutex
	sharedChan = make(map[string]*logitech.Channel)
)

func acquireChannel(link logitech.ReceiverLink) (*logitech.Channel, error) {
	chMu.Lock()
	defer chMu.Unlock()
	key := strings.ToLower(link.LongInfo.Path)
	if ch, ok := sharedChan[key]; ok {
		ch.Retain()
		return ch, nil
	}
	ch, err := logitech.OpenReceiverLink(link)
	if err != nil {
		return nil, err
	}
	sharedChan[key] = ch
	return ch, nil
}

func releaseChannel(link logitech.ReceiverLink, ch *logitech.Channel) error {
	chMu.Lock()
	defer chMu.Unlock()
	key := strings.ToLower(link.LongInfo.Path)
	err := ch.Close()
	// If the underlying channel closed (refcount reached 0), evict from cache.
	if existing, ok := sharedChan[key]; ok && existing == ch {
		// Check if still open by attempting nothing destructive; if caller's ref was last,
		// evict cleanly when next Acquire recreates or keep only while active.
		delete(sharedChan, key)
	}
	return err
}

func (Module) Open(det peripheral.Detected) (peripheral.Device, error) {
	tgt, ok := det.Private.(slotTarget)
	if !ok {
		return nil, fmt.Errorf("logitech: missing receiver slot metadata")
	}
	ch, err := acquireChannel(tgt.link)
	if err != nil {
		return nil, err
	}
	dev, err := logitech.OpenSlot(ch, tgt.slot, tgt.wpid)
	if err != nil {
		_ = releaseChannel(tgt.link, ch)
		return nil, err
	}
	// OpenSlot retained ch once; drop acquireChannel's extra ref so dev owns the sole ref.
	_ = ch.Close()

	snap, err := dev.QueryStatus()
	if err != nil {
		snap = logitech.StatusSnapshot{
			HID:          tgt.link.LongInfo,
			ReceiverName: tgt.link.Spec.Name,
			Slot:         tgt.slot,
			WPID:         tgt.wpid,
			ModelName:    det.Name,
			ShortName:    det.Name,
		}
	}
	return &deviceHandle{
		link: tgt.link,
		ch:   ch,
		dev:  dev,
		snap: snap,
	}, nil
}

func (Module) CLIUsage() string {
	return strings.TrimSpace(`
Logitech HID++ 2.0 / Logi Bolt (module: logi / logitech / m650; optional --slot <1-6>):
  ggez logi info                                            Show firmware, battery, DPI, buttons & Bolt slot
  ggez logi features                                        List all dynamically discovered HID++ 2.0 features
  ggez logi dpi [get|set <dpi>|reset]                       Get, set, or reset sensor DPI (e.g. 400-4000)
  ggez logi button list                                     List controls & hardware-remappable targets
  ggez logi button set <btn> <target>                       Hardware-remap button (e.g. back forward)
  ggez logi button reset <btn|all>                          Reset button(s) to factory defaults
  ggez logi name [get|set <name>|reset]                     Get, set, or reset persistent friendly name`)
}

type deviceHandle struct {
	link logitech.ReceiverLink
	ch   *logitech.Channel
	dev  *logitech.Device
	snap logitech.StatusSnapshot
}

func (d *deviceHandle) Info() peripheral.Info {
	kind := peripheral.KindMouse
	if d.snap.DeviceType == 0 {
		kind = peripheral.KindKeyboard
	}
	return peripheral.Info{
		ModuleID:  ModuleID,
		Name:      d.snap.ModelName,
		Vendor:    "Logitech",
		Kind:      kind,
		VendorID:  d.snap.HID.VendorID,
		ProductID: d.snap.HID.ProductID,
		Firmware:  d.snap.Firmware,
		Transport: fmt.Sprintf("%s (Slot %d)", d.snap.ReceiverName, d.snap.Slot),
		Serial:    d.snap.UnitID,
	}
}

func (d *deviceHandle) NewTUI() peripheral.TUIModule {
	return NewTUI(d.dev, d.snap)
}

func (d *deviceHandle) Close() error {
	if d.dev == nil {
		return nil
	}
	chMu.Lock()
	delete(sharedChan, strings.ToLower(d.link.LongInfo.Path))
	chMu.Unlock()
	return d.dev.Close()
}
