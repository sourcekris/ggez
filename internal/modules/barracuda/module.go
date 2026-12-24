// Package barracudamod registers the Razer Barracuda X (2022) wireless headset
// peripheral module with ggez.
package barracudamod

import (
	"fmt"
	"strings"

	"github.com/sourcekris/ggez/internal/barracuda"
	"github.com/sourcekris/ggez/internal/hid"
	"github.com/sourcekris/ggez/internal/peripheral"
)

const ModuleID = "razer-barracuda-x"

func init() {
	peripheral.Register(Module{})
}

// Module implements peripheral.Module for the Razer Barracuda X (2022) 2.4 GHz headset.
type Module struct{}

func (Module) ID() string            { return ModuleID }
func (Module) Name() string          { return "Razer Barracuda X (2022)" }
func (Module) Vendor() string        { return "Razer" }
func (Module) Kind() peripheral.Kind { return peripheral.KindHeadset }
func (Module) Aliases() []string     { return []string{"barracuda", "headset", "audio"} }

func (m Module) Probe(devs []hid.DeviceInfo) ([]peripheral.Detected, error) {
	dongles := barracuda.ProbeDongles(devs)
	if len(dongles) == 0 {
		return nil, nil
	}
	out := make([]peripheral.Detected, 0, len(dongles))
	for _, d := range dongles {
		out = append(out, peripheral.Detected{
			Module:    m,
			Name:      d.Name,
			Vendor:    "Razer",
			Kind:      peripheral.KindHeadset,
			VendorID:  d.HIDInfo.VendorID,
			ProductID: d.HIDInfo.ProductID,
			Transport: fmt.Sprintf("2.4 GHz Dongle (%s)", d.Bridge.Name()),
			HIDInfo:   d.HIDInfo,
			Private:   d,
		})
	}
	return out, nil
}

func (Module) Open(det peripheral.Detected) (peripheral.Device, error) {
	dongle, ok := det.Private.(barracuda.DetectedDongle)
	if !ok {
		return nil, fmt.Errorf("barracuda: missing dongle detection metadata")
	}
	hs, err := barracuda.Open(dongle)
	if err != nil {
		return nil, err
	}
	snap, qErr := hs.QueryStatus()
	if qErr != nil && snap.OfflineReason == "" {
		snap.OfflineReason = qErr.Error()
	}
	return &deviceHandle{
		hs:   hs,
		snap: snap,
	}, nil
}

func (Module) CLIUsage() string {
	return strings.TrimSpace(`
Razer Barracuda X (2022) Headset (module: barracuda / headset / audio):
  ggez headset info                                         Show link, firmware, battery, signal, EQ & standby
  ggez headset battery                                      Show battery percentage, voltage & cable status
  ggez headset eq [get | default | game | music | movie]    Get or switch onboard EQ preset
  ggez headset eq custom <b1> ... <b10>                     Set 10-band custom EQ (-5..+5 for 31Hz..16kHz)
  ggez headset eq flat                                      Reset custom 10-band EQ to flat (all 0)
  ggez headset standby [get | never | 5|15|30|45|60]        Get or set auto power-off timer in minutes
  ggez headset dnd [get | on | off]                         Get or toggle Do Not Disturb (BT calls on 2.4 GHz)
  ggez headset poweroff --yes                               Power off headset cleanly over 2.4 GHz`)
}

type deviceHandle struct {
	hs   *barracuda.Headset
	snap barracuda.StatusSnapshot
}

func (d *deviceHandle) Info() peripheral.Info {
	return peripheral.Info{
		ModuleID:  ModuleID,
		Name:      d.snap.ModelName,
		Vendor:    "Razer",
		Kind:      peripheral.KindHeadset,
		VendorID:  d.snap.HID.VendorID,
		ProductID: d.snap.HID.ProductID,
		Firmware:  d.snap.Firmware,
		Transport: fmt.Sprintf("2.4 GHz Dongle (%s)", d.snap.Bridge.Name()),
		Serial:    d.snap.HID.Serial,
	}
}

func (d *deviceHandle) NewTUI() peripheral.TUIModule {
	return NewTUI(d.hs, d.snap)
}

func (d *deviceHandle) Close() error {
	if d.hs == nil {
		return nil
	}
	return d.hs.Close()
}
