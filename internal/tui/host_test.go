package tui_test

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/sourcekris/ggez/internal/apex"
	"github.com/sourcekris/ggez/internal/barracuda"
	"github.com/sourcekris/ggez/internal/hid"
	"github.com/sourcekris/ggez/internal/logitech"
	barracudamod "github.com/sourcekris/ggez/internal/modules/barracuda"
	logimod "github.com/sourcekris/ggez/internal/modules/logitech"
	razermod "github.com/sourcekris/ggez/internal/modules/razer"
	"github.com/sourcekris/ggez/internal/peripheral"
	"github.com/sourcekris/ggez/internal/razer"
	"github.com/sourcekris/ggez/internal/tui"
)

func TestMultiDeviceHostAndLayoutBounds(t *testing.T) {
	kbMod := tui.NewApexModule(nil, apex.Status{
		Firmware:   "1.19.7",
		LayoutName: "US (ANSI)",
		RegionName: "US",
	}, nil, "")

	mouseMod := razermod.NewTUI(nil, razer.StatusSnapshot{
		HID:           hid.DeviceInfo{VendorID: razer.VendorID, ProductID: razer.PIDHyperPollingDongle},
		ModelName:     "Razer DeathAdder V3 Pro",
		ShortName:     "DeathAdder V3 Pro",
		Transport:     "HyperPolling Wireless Dongle",
		Firmware:      "2.0",
		Battery:       razer.BatteryStatus{Percent: 100, Charging: true},
		DPI:           razer.DPIPair{X: 3200, Y: 3200},
		Stages:        razer.DPIStages{Active: 4, Stages: []razer.DPIPair{{X: 400, Y: 400}, {X: 800, Y: 800}, {X: 1600, Y: 1600}, {X: 3200, Y: 3200}, {X: 6400, Y: 6400}}},
		PollingHz:     1000,
		IdleSeconds:   180,
		LowBattPct:    30,
		DongleLEDMode: 1,
	})

	mouseWiredMod := razermod.NewTUI(nil, razer.StatusSnapshot{
		HID:       hid.DeviceInfo{VendorID: razer.VendorID, ProductID: razer.PIDDeathAdderV3Wired},
		ModelName: "Razer DeathAdder V3",
		ShortName: "DeathAdder V3",
		Transport: "USB Wired (8K HyperPolling)",
		Firmware:  "1.1",
		DPI:       razer.DPIPair{X: 1600, Y: 1600},
		Stages:    razer.DPIStages{Active: 3, Stages: []razer.DPIPair{{X: 400, Y: 400}, {X: 800, Y: 800}, {X: 1600, Y: 1600}, {X: 3200, Y: 3200}, {X: 6400, Y: 6400}}},
		PollingHz: 1000,
	})

	logiMod := logimod.NewTUI(nil, logitech.StatusSnapshot{
		HID:             hid.DeviceInfo{VendorID: logitech.VendorID, ProductID: logitech.PIDLogiBolt},
		ReceiverName:    "Logi Bolt Receiver",
		Slot:            2,
		WPID:            0xB032,
		ProtoMajor:      4,
		ProtoMinor:      5,
		ModelName:       "Signature M650 L For Business",
		ShortName:       "Signature M650 L",
		FriendlyName:    "Logi M650 L B",
		FriendlyMaxLen:  18,
		CanFriendlyName: true,
		Firmware:        "RBM 16.10.0014",
		FeatureCount:    29,
		DeviceType:      3,
		Battery:         logitech.BatteryStatus{Supported: true, Percent: 90, Level: "Full", StatusText: "Discharging"},
		DPICaps:         logitech.DPICaps{Supported: true, Min: 400, Max: 4000, Step: 100},
		CurrentDPI:      1000,
		DefaultDPI:      1000,
		Controls: []logitech.ControlInfo{
			{CID: 0x0050, Flags: 0x01, Group: 1, GroupMask: 0x00},
			{CID: 0x0051, Flags: 0x01, Group: 1, GroupMask: 0x00},
			{CID: 0x0052, Flags: 0x31, Group: 3, GroupMask: 0x07},
			{CID: 0x0053, Flags: 0x31, Group: 2, GroupMask: 0x03},
			{CID: 0x0056, Flags: 0x31, Group: 2, GroupMask: 0x03},
		},
	})

	headsetMod := barracudamod.NewTUI(nil, barracuda.StatusSnapshot{
		HID:            hid.DeviceInfo{VendorID: barracuda.VendorID, ProductID: barracuda.PIDYSTech},
		Bridge:         barracuda.BridgeYSTech,
		ModelName:      "Razer Barracuda X (2022)",
		ShortName:      "Barracuda X",
		Firmware:       "1.7.0.0",
		Linked:         true,
		BatteryPercent: 56,
		BatteryExact:   true,
		VoltageMV:      3870,
		Charging:       false,
		ChargingKnown:  true,
		RSSI:           -51,
		HasRSSI:        true,
		EQPreset:       barracuda.EQDefault,
		CustomEQ:       [barracuda.EQBandCount]int8{2, 1, 0, -1, 0, 1, 2, 1, 0, -2},
		StandbyMin:     15,
	})

	h := tui.NewHost([]peripheral.TUIModule{kbMod, mouseMod, mouseWiredMod, logiMod, headsetMod}, "0.9.5")

	// Landing view must be Overview showing version and all 5 devices.
	v := h.View()
	if !strings.Contains(v, "v0.9.5") || !strings.Contains(v, "Apex Pro TKL Gen 3") || !strings.Contains(v, "DeathAdder V3 Pro") || !strings.Contains(v, "Signature M650 L") || !strings.Contains(v, "Barracuda X") {
		t.Fatalf("Overview missing expected 5-device header:\n%s", v)
	}

	// Switch to DeathAdder V3 Pro via 'd' on Overview.
	next, _ := h.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	h = next.(tui.Host)
	v = h.View()
	if !strings.Contains(v, "3200 DPI") || !strings.Contains(v, "Polling 1000 Hz") {
		t.Fatalf("expected DeathAdder V3 Pro summary after switching devices:\n%s", v)
	}

	// Verify every tab and help view across ALL 5 devices fits default 120x30 terminal (<= 118 cols, <= 28 rows).
	for devIdx := 0; devIdx < 5; devIdx++ {
		for _, page := range []tea.KeyMsg{
			{Type: tea.KeyEsc}, // Overview
			{Type: tea.KeyF1},
			{Type: tea.KeyF2},
			{Type: tea.KeyF3},
			{Type: tea.KeyF4},
			{Type: tea.KeyF5},
			{Type: tea.KeyF6},
		} {
			next, _ = h.Update(page)
			h = next.(tui.Host)
			for _, help := range []bool{false, true} {
				if help {
					next, _ = h.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'h'}})
					h = next.(tui.Host)
				}
				view := h.View()
				lines := strings.Split(view, "\n")
				if len(lines) > 28 {
					t.Errorf("dev=%d key=%v help=%v height=%d > 28", devIdx, page, help, len(lines))
				}
				maxW := 0
				for _, ln := range lines {
					if w := lipgloss.Width(ln); w > maxW {
						maxW = w
					}
				}
				if maxW > 118 {
					t.Errorf("dev=%d key=%v help=%v width=%d > 118", devIdx, page, help, maxW)
				}
				if help {
					next, _ = h.Update(tea.KeyMsg{Type: tea.KeyEsc})
					h = next.(tui.Host)
				}
			}
		}
		// Switch device with F9 from anywhere.
		next, _ = h.Update(tea.KeyMsg{Type: tea.KeyF9})
		h = next.(tui.Host)
	}

	// Verify WindowSizeMsg height maximization at 120x30 and 150x42.
	for _, sz := range []struct{ w, h int }{{120, 30}, {150, 42}} {
		next, _ = h.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		sized := next.(tui.Host)
		if gotH := len(strings.Split(sized.View(), "\n")); gotH != sz.h {
			t.Errorf("size %dx%d rendered %d rows, want %d", sz.w, sz.h, gotH, sz.h)
		}
	}
}

func TestLoadingSplashAndTransition(t *testing.T) {
	ch := make(chan tui.DiscoveryUpdate, 6)
	kbMod := tui.NewApexModule(nil, apex.Status{Firmware: "1.19.7", LayoutName: "US (ANSI)"}, nil, "")
	ch <- tui.DiscoveryUpdate{
		Stage: tui.StageDetected,
		Items: []tui.LoadingDeviceItem{
			{Name: "SteelSeries Apex Pro TKL Gen 3", Kind: peripheral.KindKeyboard, State: tui.ItemOpening, Detail: "USB Wired"},
			{Name: "Razer Barracuda X (2022)", Kind: peripheral.KindHeadset, State: tui.ItemReady, Detail: "FW 1.7.0.0 • 2.4 GHz"},
		},
	}
	ch <- tui.DiscoveryUpdate{Stage: tui.StageDeviceReady, Index: 0, Detail: "FW 1.19.7 • USB Wired"}
	ch <- tui.DiscoveryUpdate{Stage: tui.StageDone, Mods: []peripheral.TUIModule{kbMod}}
	close(ch)

	h := tui.NewLoadingHost("0.9.5", ch)
	next, _ := h.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	h = next.(tui.Host)

	// Frame 0: scanning splash with comet bar, sized cleanly to 120x30.
	v := h.View()
	if !strings.Contains(v, "ggez") || !strings.Contains(v, "Scanning") {
		t.Fatalf("expected scanning splash view:\n%s", v)
	}
	if lines := strings.Split(v, "\n"); len(lines) != 30 {
		t.Fatalf("loading view height = %d, want 30", len(lines))
	}

	// Step through Init() batch -> StageDetected -> StageDeviceReady -> StageDone.
	batch := h.Init()().(tea.BatchMsg)
	if len(batch) != 2 {
		t.Fatalf("expected 2 commands from loading Init (tick + wait), got %d", len(batch))
	}
	// Run tick once to verify animation advances without panic.
	next, _ = h.Update(batch[0]())
	h = next.(tui.Host)

	// Drain waitDiscoveryCmd chain: StageDetected -> 50% progress with full untruncated name.
	next, waitCmd := h.Update(batch[1]())
	h = next.(tui.Host)
	vDet := h.View()
	if !strings.Contains(vDet, "50%") || !strings.Contains(vDet, "SteelSeries Apex Pro TKL Gen 3") {
		t.Fatalf("expected 50%% determinate progress and full device name:\n%s", vDet)
	}

	// StageDeviceReady -> 100%
	next, waitCmd = h.Update(waitCmd())
	h = next.(tui.Host)
	if !strings.Contains(h.View(), "100%") {
		t.Fatalf("expected 100%% progress after ready update:\n%s", h.View())
	}

	// StageDone -> transitions seamlessly to Overview.
	next, _ = h.Update(waitCmd())
	h = next.(tui.Host)
	finalView := h.View()
	if !strings.Contains(finalView, "Welcome to ggez") || !strings.Contains(finalView, "Apex Pro TKL Gen 3") {
		t.Fatalf("expected seamless transition to Overview after StageDone:\n%s", finalView)
	}

	// Verify 'q' cancels cleanly during loading.
	hCancel := tui.NewLoadingHost("0.9.5", make(chan tui.DiscoveryUpdate))
	_, quitCmd := hCancel.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	if quitCmd == nil {
		t.Fatalf("expected tea.Quit when pressing q during loading")
	}
}

func TestMouseClickingAcrossHostAndModules(t *testing.T) {
	kbMod := tui.NewApexModule(nil, apex.Status{Firmware: "1.19.7", LayoutName: "US (ANSI)", RegionName: "US"}, nil, "")
	mouseMod := razermod.NewTUI(nil, razer.StatusSnapshot{
		HID:           hid.DeviceInfo{VendorID: razer.VendorID, ProductID: razer.PIDHyperPollingDongle},
		ModelName:     "Razer DeathAdder V3 Pro",
		ShortName:     "DeathAdder V3 Pro",
		Transport:     "HyperPolling Wireless Dongle",
		Firmware:      "2.0",
		Battery:       razer.BatteryStatus{Percent: 85},
		DPI:           razer.DPIPair{X: 1600, Y: 1600},
		Stages:        razer.DPIStages{Active: 2, Stages: []razer.DPIPair{{X: 800, Y: 800}, {X: 1600, Y: 1600}, {X: 3200, Y: 3200}}},
		PollingHz:     1000,
		IdleSeconds:   180,
		LowBattPct:    30,
		DongleLEDMode: 1,
	})
	logiMod := logimod.NewTUI(nil, logitech.StatusSnapshot{
		HID:          hid.DeviceInfo{VendorID: logitech.VendorID, ProductID: logitech.PIDLogiBolt},
		ReceiverName: "Logi Bolt Receiver",
		Slot:         2,
		ModelName:    "Signature M650 L For Business",
		ShortName:    "Signature M650 L",
		Firmware:     "RBM 16.10.0014",
		ProtoMajor:   4,
		ProtoMinor:   5,
		DPICaps:      logitech.DPICaps{Supported: true, Min: 400, Max: 4000, Step: 100},
		CurrentDPI:   1000,
		DefaultDPI:   1000,
		Controls: []logitech.ControlInfo{
			{CID: 0x0050, Flags: 0x01, Group: 1, GroupMask: 0x00},
			{CID: 0x0053, Flags: 0x31, Group: 2, GroupMask: 0x03},
			{CID: 0x0056, Flags: 0x31, Group: 2, GroupMask: 0x03},
		},
	})
	headsetMod := barracudamod.NewTUI(nil, barracuda.StatusSnapshot{
		HID:            hid.DeviceInfo{VendorID: barracuda.VendorID, ProductID: barracuda.PIDYSTech},
		Bridge:         barracuda.BridgeYSTech,
		ModelName:      "Razer Barracuda X (2022)",
		ShortName:      "Barracuda X",
		Firmware:       "1.7.0.0",
		Linked:         true,
		BatteryPercent: 56,
		VoltageMV:      3870,
		RSSI:           -51,
		HasRSSI:        true,
		EQPreset:       barracuda.EQDefault,
		StandbyMin:     15,
	})

	h := tui.NewHost([]peripheral.TUIModule{kbMod, mouseMod, logiMod, headsetMod}, "0.9.5")
	next, _ := h.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	h = next.(tui.Host)

	click := func(x, y int) {
		var cmd tea.Cmd
		next, cmd = h.Update(tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
		h = next.(tui.Host)
		if cmd != nil {
			msg := cmd()
			if msg != nil {
				next, _ = h.Update(msg)
				h = next.(tui.Host)
			}
		}
	}

	// 1. Click F1 RGB in sidebar (y=9 when multi-device) -> opens Apex RGB tab.
	click(10, 9)
	if !strings.Contains(h.View(), "RGB Settings") {
		t.Fatalf("sidebar click y=9 did not open RGB Settings")
	}
	// Click RGB Green preset ("[2]Green" on relY=9 -> screen Y=10, relX=10 -> screen X=40).
	click(40, 10)
	if !strings.Contains(h.View(), "#00FF00") {
		t.Fatalf("clicking RGB Green preset did not apply #00FF00:\n%s", h.View())
	}

	// 2. Click F3 Actuation in sidebar (y=11) and click the Q keycap on row 1 (relY=3 -> screen Y=4, relX=8 -> screen X=38).
	click(10, 11)
	if !strings.Contains(h.View(), "Actuation & Switches") {
		t.Fatalf("sidebar click y=11 did not open Actuation tab")
	}
	click(38, 4)
	if !strings.Contains(h.View(), "Toggled Q") {
		t.Fatalf("clicking Q keymap cap did not toggle custom key selection:\n%s", h.View())
	}

	// 3. Click sidebar device switcher (y=6) -> switches to DeathAdder V3 Pro.
	click(10, 6)
	if !strings.Contains(h.View(), "Sensitivity Settings") {
		t.Fatalf("sidebar device switcher click did not switch to DeathAdder V3 Pro:\n%s", h.View())
	}
	// Click F2 Polling & Power in sidebar (y=10) and click "2kHz" chip (relY=2 -> screen Y=3).
	click(10, 10)
	if !strings.Contains(h.View(), "Polling & Power") {
		t.Fatalf("sidebar click y=10 did not open Razer Polling & Power")
	}
	// Polling chips on relY=2 start at relX=20 (screen X=50): 125Hz(7) 250Hz(7) 500Hz(7) 1kHz(6) 2kHz(6) -> 2kHz starts at relX=51 -> screen X=81.
	click(82, 3)
	if !strings.Contains(h.View(), "2000 Hz") {
		t.Fatalf("clicking 2kHz chip did not set 2000 Hz:\n%s", h.View())
	}

	// 4. Switch to Overview (sidebar y=8), then click Barracuda X chip on Overview!
	click(10, 8)
	if !strings.Contains(h.View(), "Welcome to ggez") {
		t.Fatalf("sidebar click y=8 did not return to Overview")
	}
	// Cycle via sidebar device switcher twice to Barracuda X, then open F1 Equalizer via sidebar y=9.
	click(10, 6) // Logi
	click(10, 6) // Barracuda X
	click(10, 9) // F1 Equalizer
	if !strings.Contains(h.View(), "Equalizer") {
		t.Fatalf("expected Barracuda X Equalizer tab:\n%s", h.View())
	}
	// Click directly on band 2 at level +3 (relY=6 -> screen Y=7, relX=6+2*6+2=20 -> screen X=50).
	click(50, 7)
	if !strings.Contains(h.View(), "+3") || !strings.Contains(h.View(), "unsaved") {
		t.Fatalf("clicking 10-band EQ column did not adjust band to +3:\n%s", h.View())
	}
	// Click F2 Power & Modes (sidebar y=10) and click Do Not Disturb [On] (relY=5 -> screen Y=6, relX=29 -> screen X=59).
	click(10, 10)
	click(59, 6)
	if !strings.Contains(h.View(), "Do Not Disturb set to On") {
		t.Fatalf("clicking DND [On] chip did not enable DND:\n%s", h.View())
	}

	// 5. Open Help via 'h', then click inside main card to close help.
	next, _ = h.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'h'}})
	h = next.(tui.Host)
	if !strings.Contains(h.View(), "Help —") {
		t.Fatalf("expected Help overlay")
	}
	click(50, 10)
	if strings.Contains(h.View(), "Help —") {
		t.Fatalf("clicking inside main card did not close Help overlay")
	}
}
