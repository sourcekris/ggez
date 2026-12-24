// Package razermod registers the Razer DeathAdder V3 Pro peripheral module
// (CLI + Bubble Tea TUI controller) with ggez's peripheral registry.
package razermod

import (
	"fmt"
	"strings"

	"github.com/sourcekris/ggez/internal/hid"
	"github.com/sourcekris/ggez/internal/peripheral"
	"github.com/sourcekris/ggez/internal/razer"
)

const ModuleID = "razer-deathadder-v3"

func init() {
	peripheral.Register(Module{})
}

// Module implements peripheral.Module for the Razer DeathAdder V3 series
// (DeathAdder V3 Pro wireless/wired + DeathAdder V3 wired 8K).
type Module struct{}

func (Module) ID() string            { return ModuleID }
func (Module) Name() string          { return "Razer DeathAdder V3 Series" }
func (Module) Vendor() string        { return "Razer" }
func (Module) Kind() peripheral.Kind { return peripheral.KindMouse }
func (Module) Aliases() []string     { return []string{"razer", "mouse", "deathadder", "dav3"} }

func (m Module) Probe(devs []hid.DeviceInfo) ([]peripheral.Detected, error) {
	matches := razer.ProbeHID(devs)
	if len(matches) == 0 {
		return nil, nil
	}
	// Deduplicate by PID so a single physical link only appears once.
	seen := make(map[uint16]bool)
	var out []peripheral.Detected
	for _, d := range matches {
		if seen[d.ProductID] {
			continue
		}
		seen[d.ProductID] = true
		spec, _ := razer.SpecForPID(d.ProductID)
		out = append(out, peripheral.Detected{
			Module:    m,
			Name:      spec.Name,
			Vendor:    "Razer",
			Kind:      peripheral.KindMouse,
			VendorID:  d.VendorID,
			ProductID: d.ProductID,
			Transport: spec.Transport,
			HIDInfo:   d,
		})
	}
	return out, nil
}

func (Module) Open(det peripheral.Detected) (peripheral.Device, error) {
	mouse, err := razer.OpenDevice(det.HIDInfo)
	if err != nil {
		return nil, err
	}
	snap, err := mouse.QueryStatus()
	if err != nil {
		// Keep handle open even if mouse is briefly asleep so the user can still
		// see it in the TUI and refresh once awake.
		spec := mouse.Spec()
		snap = razer.StatusSnapshot{
			HID:       mouse.HIDInfo(),
			ModelName: spec.Name,
			ShortName: spec.ShortName,
			Transport: spec.Transport,
		}
	}
	return &deviceHandle{mouse: mouse, snap: snap}, nil
}

func (Module) CLIUsage() string {
	return strings.TrimSpace(`
Razer DeathAdder V3 / V3 Pro (module: mouse / razer; optional --pid <hex> or --mouse <name>):
  ggez mouse info                                           Show firmware, battery, DPI, polling & power
  ggez mouse dpi [get|set <x> [y]]                          Get or set active X/Y DPI (100-30000)
  ggez mouse stages [get|set <d1,d2,...> [--active N]]      Get or set 1-5 onboard DPI stages
  ggez mouse poll [get|set <125..8000>]                     Get or set USB polling rate (Hz)
  ggez mouse power [get|sleep <1m-15m>|low-battery <5-100>] Wireless sleep & Low Power Mode (V3 Pro)
  ggez mouse dongle-led [get|set <conn|battery|warn>]       HyperPolling dongle LED mode (V3 Pro)
  ggez mouse button list [--layer normal|hypershift|all]    List button & Hypershift assignments
  ggez mouse button set <btn> <action> [--layer ...]        Assign button or Hypershift action
  ggez mouse button reset <btn|all> [--layer ...]           Reset button(s) to factory defaults`)
}

type deviceHandle struct {
	mouse *razer.Mouse
	snap  razer.StatusSnapshot
}

func (d *deviceHandle) Info() peripheral.Info {
	return peripheral.Info{
		ModuleID:  ModuleID,
		Name:      d.snap.ModelName,
		Vendor:    "Razer",
		Kind:      peripheral.KindMouse,
		VendorID:  d.snap.HID.VendorID,
		ProductID: d.snap.HID.ProductID,
		Firmware:  d.snap.Firmware,
		Transport: d.snap.Transport,
		Serial:    d.snap.Serial,
	}
}

func (d *deviceHandle) NewTUI() peripheral.TUIModule {
	return NewTUI(d.mouse, d.snap)
}

func (d *deviceHandle) Close() error {
	if d.mouse == nil {
		return nil
	}
	return d.mouse.Close()
}

func formatSleep(secs uint16) string {
	if secs == 0 {
		return "n/a"
	}
	if secs%60 == 0 {
		return fmt.Sprintf("%dm", secs/60)
	}
	return fmt.Sprintf("%ds", secs)
}
