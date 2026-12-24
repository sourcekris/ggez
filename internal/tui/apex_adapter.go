package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sourcekris/ggez/internal/apex"
	"github.com/sourcekris/ggez/internal/peripheral"
)

// ApexModule adapts the Apex Pro TKL Gen 3 Model to peripheral.TUIModule so it
// runs inside the multi-device TUI Host without duplicating any tab logic.
type ApexModule struct {
	m Model
}

// NewApexModule creates a TUIModule backed by an open Apex Pro TKL Gen 3 keyboard
// and an optional live 0xFFC1 hardware event channel.
func NewApexModule(kb *apex.Keyboard, st apex.Status, evCh <-chan apex.Event, evErr string) *ApexModule {
	m := New(kb, st)
	m.tab = tabRGB
	m.statusLine = ""
	if evCh != nil {
		m.events.connected = true
		m.eventCh = evCh
	} else if evErr != "" {
		m.events.errText = evErr
	}
	return &ApexModule{m: m}
}

func (a *ApexModule) ID() string            { return "apex-pro-tkl-gen3" }
func (a *ApexModule) Kind() peripheral.Kind { return peripheral.KindKeyboard }
func (a *ApexModule) DisplayName() string   { return "Apex Pro TKL Gen 3" }

func (a *ApexModule) MetaLine() string {
	fw := a.m.status.Firmware
	if fw == "" {
		fw = "unknown"
	}
	layout := a.m.status.LayoutName
	if layout == "" {
		layout = "US"
	}
	return fmt.Sprintf("FW %s • %s", fw, layout)
}

func (a *ApexModule) Tabs() []peripheral.TabDef {
	evLabel := "F6 Events"
	if a.m.events.total > 0 {
		evLabel = fmt.Sprintf("F6 Events (%d)", a.m.events.total)
	}
	return []peripheral.TabDef{
		{Key: "F1", Name: "RGB", Label: "F1 RGB", About: "Live solid color, presets & brightness sliders"},
		{Key: "F2", Name: "OLED", Label: "F2 OLED", About: "Banner, custom text, live clock & live Status HUD"},
		{Key: "F3", Name: "Actuation", Label: "F3 Actuation", About: "OmniPoint 3.0 depth, Rapid Trigger, Rapid Tap & Protection"},
		{Key: "F4", Name: "Profiles", Label: "F4 Profiles", About: "Inspect, back up, export JSON & save to keyboard slots 1-5"},
		{Key: "F5", Name: "Remap", Label: "F5 Remap", About: "Customize Normal, Fn & Dual-Actuation key bindings"},
		{Key: "F6", Name: "Events", Label: evLabel, About: "Live keyboard shortcut monitor & SS key reference"},
	}
}

func (a *ApexModule) SidebarStatus() []peripheral.StatusItem {
	rgbVal, rgbTone := "Onboard", peripheral.ToneDefault
	if a.m.directRGB {
		rgbVal, rgbTone = "Custom", peripheral.ToneActive
	}
	oledVal, oledTone := "Default", peripheral.ToneDefault
	if a.m.oledLive {
		oledTone = peripheral.ToneActive
		if a.m.oledClockOn {
			oledVal = "Clock"
		} else if a.m.oledMode == oledHUD {
			oledVal = "HUD"
		} else {
			oledVal = "Custom"
		}
	}
	actVal, actTone := "Saved", peripheral.ToneDefault
	if a.m.act.live {
		actVal, actTone = "Custom", peripheral.ToneActive
	}
	evVal, evTone := "Offline", peripheral.ToneDim
	if a.m.events.connected {
		evVal, evTone = "Live", peripheral.ToneActive
	}
	return []peripheral.StatusItem{
		{Label: "RGB:  ", Value: rgbVal, Tone: rgbTone},
		{Label: "OLED: ", Value: oledVal, Tone: oledTone},
		{Label: "Keys: ", Value: actVal, Tone: actTone},
		{Label: "Evts: ", Value: evVal, Tone: evTone},
	}
}

func (a *ApexModule) OverviewLines() []string {
	fw := a.m.status.Firmware
	if fw == "" {
		fw = "unknown"
	}
	layout := a.m.status.LayoutName
	if layout == "" {
		layout = "US"
	}
	region := a.m.status.RegionName
	if region == "" {
		region = "US"
	}
	hud := a.m.act.hudState()
	rtStr := "Off"
	if hud.RTEnabled {
		rtStr = fmt.Sprintf("On (%.1fmm %s)", hud.RTSensMM, hud.RTScope)
	}
	socdStr := "Off"
	if hud.SOCDOn {
		socdStr = "On (" + hud.SOCDPairs + ")"
	}
	slotName := fmt.Sprintf("Config %d", a.m.act.slot+1)
	if p := a.m.profiles.slots[a.m.act.slot]; p != nil && p.Name != "" {
		slotName = p.Name
	}
	return []string{
		fmt.Sprintf("Device:     Apex Pro TKL Gen 3 • FW %s • %s • %s", fw, layout, region),
		fmt.Sprintf("Profile:    Slot %d (%s) • Actuation %s", a.m.act.slot+1, slotName, hud.ActSummary),
		fmt.Sprintf("Switches:   Rapid Trigger %s • Rapid Tap %s", rtStr, socdStr),
	}
}

func (a *ApexModule) ActiveTab() int {
	if a.m.tab <= tabRGB {
		return 0
	}
	return int(a.m.tab - tabRGB)
}

func (a *ApexModule) SetTab(idx int) (peripheral.TUIModule, tea.Cmd) {
	if idx < 0 {
		idx = 0
	}
	maxIdx := int(tabCount-tabRGB) - 1
	if idx > maxIdx {
		idx = maxIdx
	}
	next, cmd := a.m.switchTab(activeTab(idx) + tabRGB)
	a.m = next.(Model)
	return a, cmd
}

func (a *ApexModule) CapturesInput() bool {
	if a.m.tab == tabOLED && a.m.oledEditing {
		return true
	}
	if a.m.tab == tabRemap && a.m.remap.editing {
		return true
	}
	if a.m.tab == tabProfiles && a.m.profiles.confirmSave {
		return true
	}
	if a.m.tab == tabActuation && a.m.act.mapMode {
		return true
	}
	return false
}

func (a *ApexModule) Init() tea.Cmd {
	return a.m.Init()
}

func (a *ApexModule) Update(msg tea.Msg) (peripheral.TUIModule, tea.Cmd) {
	switch k := msg.(type) {
	case tea.KeyMsg:
		if a.m.tab == tabOLED && a.m.oledEditing {
			next, cmd := a.m.handleOLEDTextInput(k)
			a.m = next.(Model)
			return a, cmd
		}
		if a.m.tab == tabRemap && a.m.remap.editing {
			next, cmd := a.m.handleRemapInput(k)
			a.m = next.(Model)
			return a, cmd
		}
		if a.m.tab == tabProfiles && a.m.profiles.confirmSave {
			next, cmd := a.m.updateProfilesKey(k)
			a.m = next.(Model)
			return a, cmd
		}
		var next tea.Model
		var cmd tea.Cmd
		switch a.m.tab {
		case tabRGB:
			next, cmd = a.m.updateRGBKey(k)
		case tabOLED:
			next, cmd = a.m.updateOLEDKey(k)
		case tabActuation:
			next, cmd = a.m.updateActuationKey(k)
		case tabProfiles:
			next, cmd = a.m.updateProfilesKey(k)
		case tabRemap:
			next, cmd = a.m.updateRemapKey(k)
		case tabEvents:
			next, cmd = a.m.updateEventsKey(k)
		default:
			return a, nil
		}
		a.m = next.(Model)
		return a, cmd

	case tea.MouseMsg:
		next, cmd := a.m.handleTabMouse(k)
		a.m = next.(Model)
		return a, cmd

	default:
		next, cmd := a.m.Update(msg)
		a.m = next.(Model)
		return a, cmd
	}
}

func (a *ApexModule) ViewTab(tabIdx int, b *strings.Builder) {
	switch activeTab(tabIdx) + tabRGB {
	case tabRGB:
		a.m.renderRGBTab(b)
	case tabOLED:
		a.m.renderOLEDTab(b)
	case tabActuation:
		a.m.renderActuationTab(b)
	case tabProfiles:
		a.m.renderProfilesTab(b)
	case tabRemap:
		a.m.renderRemapTab(b)
	case tabEvents:
		a.m.renderEventsTab(b)
	}
}

func (a *ApexModule) HelpForTab(tabIdx int) (string, []peripheral.HelpRow) {
	title, rows := helpContentForTab(activeTab(tabIdx) + tabRGB)
	out := make([]peripheral.HelpRow, len(rows))
	for i, r := range rows {
		out[i] = peripheral.HelpRow{
			Heading: r.heading,
			Key:     r.key,
			Desc:    r.desc,
		}
	}
	return title, out
}

func (a *ApexModule) Footer() (string, string, string) {
	var hint string
	switch a.m.tab {
	case tabRGB:
		hint = " ↑/↓ slider • ←/→ ±5 • 1-7/0 presets • r restore • h help • q quit"
	case tabOLED:
		if a.m.oledEditing {
			hint = " Type ASCII (| = 2 lines) • Backspace delete • Enter apply • Esc cancel"
		} else {
			hint = " 1-6 modes • e text • s scale • i invert • r restore • h help • q quit"
		}
	case tabActuation:
		if a.m.act.mapMode {
			hint = " Arrows move cursor • Space toggle key • c clear • Enter/Esc done"
		} else {
			hint = " ↑/↓ select • ←/→ adjust • m keys • o HUD • h help • q quit"
		}
	case tabProfiles:
		hint = " ↑/↓ slot • Enter load • s/S save • e JSON • b backup • h help • q quit"
	case tabRemap:
		if a.m.remap.editing {
			hint = " Type <key>=<target> (e.g. caps=esc, p=media:play) • Enter apply • Esc cancel"
		} else {
			hint = " 1-3 layer • a add/edit • d reset • f Fn key • h help • q quit"
		}
	case tabEvents:
		hint = " c clear log • Esc overview • h help • q quit"
	}
	return a.m.statusLine, a.m.errLine, hint
}
