// Package apexpro registers the wired SteelSeries Apex Pro TKL Gen 3 keyboard
// module with ggez's peripheral registry.
package apexpro

import (
	"context"
	"fmt"
	"strings"

	"github.com/sourcekris/ggez/internal/apex"
	"github.com/sourcekris/ggez/internal/hid"
	"github.com/sourcekris/ggez/internal/peripheral"
	"github.com/sourcekris/ggez/internal/tui"
)

const ModuleID = "apex-pro-tkl-gen3"

// CLIRunner is wired by cmd/ggez so `ggez apex ...` / `ggez keyboard ...`
// delegates to the existing Apex Pro CLI subcommands without duplicating code.
var CLIRunner func(args []string) error

func init() {
	peripheral.Register(Module{})
}

// Module implements peripheral.Module for SteelSeries Apex Pro TKL Gen 3.
type Module struct{}

func (Module) ID() string          { return ModuleID }
func (Module) Name() string        { return "SteelSeries Apex Pro TKL Gen 3" }
func (Module) Vendor() string      { return "SteelSeries" }
func (Module) Kind() peripheral.Kind { return peripheral.KindKeyboard }
func (Module) Aliases() []string   { return []string{"apex", "keyboard", "kb", "steelseries"} }

func (m Module) Probe(devs []hid.DeviceInfo) ([]peripheral.Detected, error) {
	for _, d := range devs {
		if d.VendorID == apex.VendorID &&
			d.ProductID == apex.ProductID &&
			d.UsagePage == apex.ControlUsagePage &&
			d.Usage == apex.ControlUsage {
			return []peripheral.Detected{{
				Module:    m,
				Name:      m.Name(),
				Vendor:    m.Vendor(),
				Kind:      m.Kind(),
				VendorID:  d.VendorID,
				ProductID: d.ProductID,
				Transport: "USB Wired",
				HIDInfo:   d,
			}}, nil
		}
	}
	return nil, nil
}

func (Module) Open(det peripheral.Detected) (peripheral.Device, error) {
	raw, err := hid.Open(det.HIDInfo)
	if err != nil {
		return nil, err
	}
	kb, err := apex.New(raw)
	if err != nil {
		_ = raw.Close()
		return nil, err
	}
	st, err := kb.QueryStatus()
	if err != nil {
		st = apex.Status{HID: kb.HIDInfo()}
	}

	ctx, cancel := context.WithCancel(context.Background())
	var evCh <-chan apex.Event
	var evListener *apex.EventListener
	var evErr string
	if ln, err := apex.OpenEvents(); err == nil {
		evListener = ln
		ch := make(chan apex.Event, 32)
		go func() {
			defer close(ch)
			for {
				ev, err := ln.ReadEvent(ctx)
				if err != nil {
					return
				}
				select {
				case ch <- ev:
				case <-ctx.Done():
					return
				}
			}
		}()
		evCh = ch
	} else {
		evErr = err.Error()
	}

	return &deviceHandle{
		kb:         kb,
		status:     st,
		evListener: evListener,
		evCh:       evCh,
		evErr:      evErr,
		cancelEv:   cancel,
	}, nil
}

func (Module) RunCLI(args []string) error {
	if CLIRunner == nil {
		return fmt.Errorf("apex CLI runner not configured")
	}
	return CLIRunner(args)
}

func (Module) CLIUsage() string {
	return strings.TrimSpace(`
SteelSeries Apex Pro TKL Gen 3 (module: apex / keyboard — also available at top level):
  ggez [apex] info | rgb | oled | actuation | rt | socd | slot | profile | remap | config | watch`)
}

type deviceHandle struct {
	kb         *apex.Keyboard
	status     apex.Status
	evListener *apex.EventListener
	evCh       <-chan apex.Event
	evErr      string
	cancelEv   context.CancelFunc
}

func (d *deviceHandle) Info() peripheral.Info {
	return peripheral.Info{
		ModuleID:  ModuleID,
		Name:      "SteelSeries Apex Pro TKL Gen 3",
		Vendor:    "SteelSeries",
		Kind:      peripheral.KindKeyboard,
		VendorID:  d.status.HID.VendorID,
		ProductID: d.status.HID.ProductID,
		Firmware:  d.status.Firmware,
		Transport: "USB Wired",
		Serial:    d.status.HID.Serial,
	}
}

func (d *deviceHandle) NewTUI() peripheral.TUIModule {
	return tui.NewApexModule(d.kb, d.status, d.evCh, d.evErr)
}

func (d *deviceHandle) Close() error {
	if d.cancelEv != nil {
		d.cancelEv()
	}
	if d.evListener != nil {
		_ = d.evListener.Close()
	}
	if d.kb != nil {
		return d.kb.Close()
	}
	return nil
}
