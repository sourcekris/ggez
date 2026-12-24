package barracudamod

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/sourcekris/ggez/internal/barracuda"
	"github.com/sourcekris/ggez/internal/peripheral"
)

const (
	tabBarracudaEQ = iota
	tabBarracudaPower
	barracudaTabCount
)

const (
	powerRowStandby = iota
	powerRowDND
	powerRowPowerOff
	powerRowCount
)

type barracudaRefreshedMsg struct {
	snap barracuda.StatusSnapshot
	err  error
}

type barracudaAppliedMsg struct {
	desc       string
	preset     *barracuda.EQPreset
	customEQ   *[barracuda.EQBandCount]int8
	standbyMin *uint8
	dnd        *bool
	poweredOff bool
	err        error
}

// TUI is the self-contained Bubble Tea peripheral module for Razer Barracuda X (2022).
type TUI struct {
	hs   *barracuda.Headset
	snap barracuda.StatusSnapshot
	tab  int

	// F1 Equalizer state
	preset      barracuda.EQPreset
	customEQ    [barracuda.EQBandCount]int8
	savedCustom [barracuda.EQBandCount]int8
	bandCursor  int
	eqDirty     bool

	// F2 Power & Modes state
	powerCursor      int
	standbyMin       uint8
	dnd              bool
	confirmPowerOff  bool

	statusLine string
	errLine    string
}

var (
	bcTitle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#F9FAFB"))
	bcMeta   = lipgloss.NewStyle().Foreground(lipgloss.Color("#9CA3AF"))
	bcDim    = lipgloss.NewStyle().Foreground(lipgloss.Color("#6B7280"))
	bcGood   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#34D399"))
	bcWarn   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#FBBF24"))
	bcDanger = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#F87171"))
	bcCur    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#38BDF8"))
	bcChipA  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#111827")).Background(lipgloss.Color("#34D399")).Padding(0, 1)
	bcChip   = lipgloss.NewStyle().Foreground(lipgloss.Color("#D1D5DB")).Background(lipgloss.Color("#1F2937")).Padding(0, 1)
	bcChipW  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#111827")).Background(lipgloss.Color("#F87171")).Padding(0, 1)
	bcBarSel = lipgloss.NewStyle().Foreground(lipgloss.Color("#38BDF8"))
	bcBarPos = lipgloss.NewStyle().Foreground(lipgloss.Color("#34D399"))
	bcBarNeg = lipgloss.NewStyle().Foreground(lipgloss.Color("#FBBF24"))
	bcBarZer = lipgloss.NewStyle().Foreground(lipgloss.Color("#4B5563"))
)

// NewTUI creates a Barracuda X TUI module initialized from snap.
func NewTUI(hs *barracuda.Headset, snap barracuda.StatusSnapshot) *TUI {
	t := &TUI{
		hs:   hs,
		snap: snap,
	}
	t.applySnapshot(snap)
	return t
}

func (t *TUI) applySnapshot(snap barracuda.StatusSnapshot) {
	t.snap = snap
	if snap.EQPreset.IsValid() {
		t.preset = snap.EQPreset
	} else {
		t.preset = barracuda.EQDefault
	}
	t.customEQ = snap.CustomEQ
	t.savedCustom = snap.CustomEQ
	t.eqDirty = false
	if barracuda.IsValidStandby(snap.StandbyMin) {
		t.standbyMin = snap.StandbyMin
	} else {
		t.standbyMin = 15
	}
	t.dnd = snap.DND
}

func (t *TUI) ID() string           { return ModuleID }
func (t *TUI) Kind() peripheral.Kind { return peripheral.KindHeadset }

func (t *TUI) DisplayName() string {
	if t.snap.ShortName != "" {
		return t.snap.ShortName
	}
	return "Barracuda X"
}

func (t *TUI) MetaLine() string {
	if !t.snap.Linked {
		return "2.4 GHz • Offline"
	}
	if t.snap.BatteryPercent >= 0 {
		if t.snap.Charging {
			return fmt.Sprintf("2.4 GHz • %d%% Chg", t.snap.BatteryPercent)
		}
		return fmt.Sprintf("2.4 GHz • Batt %d%%", t.snap.BatteryPercent)
	}
	return "2.4 GHz • Connected"
}

func (t *TUI) Tabs() []peripheral.TabDef {
	return []peripheral.TabDef{
		{Key: "F1", Name: "Equalizer", Label: "F1 Equalizer", About: "EQ presets (Default/Game/Music/Movie/Custom) & 10-band EQ"},
		{Key: "F2", Name: "Power", Label: "F2 Power & Modes", About: "Auto standby timer, Do Not Disturb, battery & power-off"},
	}
}

func (t *TUI) SidebarStatus() []peripheral.StatusItem {
	linkVal, linkTone := "Offline", peripheral.ToneDim
	if t.snap.Linked {
		linkVal = "2.4 GHz"
		linkTone = peripheral.ToneActive
	}
	battVal, battTone := "Offline", peripheral.ToneDim
	if t.snap.Linked && t.snap.BatteryPercent >= 0 {
		if t.snap.Charging {
			battVal = fmt.Sprintf("%d%% Chg", t.snap.BatteryPercent)
			battTone = peripheral.ToneDefault
		} else if t.snap.VoltageMV > 0 {
			battVal = fmt.Sprintf("%d%% %.2fV", t.snap.BatteryPercent, float64(t.snap.VoltageMV)/1000.0)
			battTone = peripheral.ToneActive
			if t.snap.BatteryPercent <= 20 {
				battTone = peripheral.ToneDefault
			}
		} else {
			battVal = fmt.Sprintf("%d%%", t.snap.BatteryPercent)
			battTone = peripheral.ToneActive
		}
	}
	eqTone := peripheral.ToneDefault
	if t.preset == barracuda.EQCustom {
		eqTone = peripheral.ToneActive
	}
	return []peripheral.StatusItem{
		{Label: "Link: ", Value: linkVal, Tone: linkTone},
		{Label: "Batt: ", Value: battVal, Tone: battTone},
		{Label: "EQ:   ", Value: t.preset.String(), Tone: eqTone},
		{Label: "Idle: ", Value: barracuda.FormatStandby(t.standbyMin), Tone: peripheral.ToneDefault},
	}
}

func (t *TUI) OverviewLines() []string {
	bridge := t.snap.Bridge.Name()
	if !t.snap.Linked {
		reason := t.snap.OfflineReason
		if reason == "" {
			reason = "Headset powered off, out of range, or in Bluetooth mode"
		}
		return []string{
			fmt.Sprintf("Device:     %s • 2.4 GHz Dongle (%s)", t.snap.ModelName, bridge),
			fmt.Sprintf("Status:     %s", reason),
			"Tip:        Power on headset in 2.4 GHz mode, then open any tab and press r",
		}
	}

	fw := t.snap.Firmware
	if fw == "" {
		fw = "unknown"
	}
	line1 := fmt.Sprintf("Device:     %s • FW %s • 2.4 GHz (%s)", t.snap.ModelName, fw, bridge)

	battStr := "Battery n/a"
	if t.snap.BatteryPercent >= 0 {
		chg := "On battery"
		if t.snap.Charging {
			chg = "Charging"
		}
		if t.snap.VoltageMV > 0 {
			battStr = fmt.Sprintf("%d%% (%.2f V, %s)", t.snap.BatteryPercent, float64(t.snap.VoltageMV)/1000.0, chg)
		} else {
			battStr = fmt.Sprintf("%d%% (%s)", t.snap.BatteryPercent, chg)
		}
	}
	sigStr := ""
	if t.snap.HasRSSI {
		sigStr = fmt.Sprintf(" • Signal %d", t.snap.RSSI)
	}
	line2 := fmt.Sprintf("Battery:    %s%s • Standby %s", battStr, sigStr, barracuda.FormatStandby(t.standbyMin))

	dndStr := "Off"
	if t.dnd {
		dndStr = "On"
	}
	gmStr := "Off"
	if t.snap.GamingMode {
		gmStr = "On"
	}
	line3 := fmt.Sprintf("Audio:      EQ %s • Do Not Disturb %s • Gaming (BT) %s", t.preset.String(), dndStr, gmStr)
	return []string{line1, line2, line3}
}

func (t *TUI) ActiveTab() int { return t.tab }

func (t *TUI) SetTab(idx int) (peripheral.TUIModule, tea.Cmd) {
	if idx < 0 {
		idx = 0
	}
	if idx >= barracudaTabCount {
		idx = barracudaTabCount - 1
	}
	if idx != t.tab {
		t.tab = idx
		t.confirmPowerOff = false
		t.statusLine = ""
		t.errLine = ""
	}
	return t, nil
}

func (t *TUI) CapturesInput() bool { return t.confirmPowerOff }
func (t *TUI) Init() tea.Cmd       { return nil }

func (t *TUI) Footer() (string, string, string) {
	var hint string
	switch t.tab {
	case tabBarracudaEQ:
		hint = " ←/→ band • ↑/↓ ±1 • Enter apply custom • 1-5 presets • f flat • r refresh • h help"
	case tabBarracudaPower:
		if t.confirmPowerOff {
			hint = " Confirm headset power off: press y to power off • Esc or n to cancel"
		} else {
			hint = " ↑/↓ option • ←/→ or Space change • Enter confirm action • r refresh • h help"
		}
	}
	return t.statusLine, t.errLine, hint
}

func (t *TUI) Update(msg tea.Msg) (peripheral.TUIModule, tea.Cmd) {
	switch msg := msg.(type) {
	case barracudaRefreshedMsg:
		if msg.err != nil {
			t.errLine = msg.err.Error()
			return t, nil
		}
		t.errLine = ""
		t.applySnapshot(msg.snap)
		if !msg.snap.Linked {
			t.statusLine = "Headset offline (turn on in 2.4 GHz mode and press r)"
		} else {
			t.statusLine = fmt.Sprintf("Refreshed from headset (Battery %d%%, EQ %s, Standby %s)",
				msg.snap.BatteryPercent, t.preset.String(), barracuda.FormatStandby(t.standbyMin))
		}
		return t, nil

	case barracudaAppliedMsg:
		if msg.err != nil {
			t.errLine = msg.err.Error()
			return t, nil
		}
		t.errLine = ""
		if msg.preset != nil {
			t.preset = *msg.preset
			t.snap.EQPreset = *msg.preset
		}
		if msg.customEQ != nil {
			t.customEQ = *msg.customEQ
			t.savedCustom = *msg.customEQ
			t.snap.CustomEQ = *msg.customEQ
			t.eqDirty = false
		}
		if msg.standbyMin != nil {
			t.standbyMin = *msg.standbyMin
			t.snap.StandbyMin = *msg.standbyMin
		}
		if msg.dnd != nil {
			t.dnd = *msg.dnd
			t.snap.DND = *msg.dnd
		}
		if msg.poweredOff {
			t.snap.Linked = false
			t.snap.OfflineReason = "Headset powered off"
		}
		t.statusLine = msg.desc
		return t, nil

	case tea.MouseMsg:
		return t.handleMouse(msg)

	case tea.KeyMsg:
		if t.confirmPowerOff {
			return t.updateConfirmPowerOff(msg)
		}
		switch t.tab {
		case tabBarracudaEQ:
			return t.updateEQKey(msg)
		case tabBarracudaPower:
			return t.updatePowerKey(msg)
		}
	}
	return t, nil
}

func (t *TUI) handleMouse(msg tea.MouseMsg) (peripheral.TUIModule, tea.Cmd) {
	if msg.Button == tea.MouseButtonWheelUp {
		if t.tab == tabBarracudaEQ {
			t.nudgeBand(1)
		}
		return t, nil
	}
	if msg.Button == tea.MouseButtonWheelDown {
		if t.tab == tabBarracudaEQ {
			t.nudgeBand(-1)
		}
		return t, nil
	}
	isPress := msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft
	isRight := msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonRight
	isDrag := msg.Action == tea.MouseActionMotion && msg.Button == tea.MouseButtonLeft
	if !isPress && !isRight && !isDrag {
		return t, nil
	}

	switch t.tab {
	case tabBarracudaEQ:
		// Line 0: clicking "(unsaved — Enter to apply)" saves Custom EQ immediately.
		if isPress && msg.Y == 0 && t.eqDirty && msg.X >= 18 {
			return t.applyCustomEQ()
		}
		// Line 2: Preset chips starting at x=10 ("  Preset: ").
		if isPress && msg.Y == 2 && msg.X >= 10 {
			x := 10
			for i, p := range barracuda.AllEQPresets {
				w := len(fmt.Sprintf("[%d] %s", i+1, p.String())) + 2
				if msg.X >= x && msg.X < x+w {
					return t.applyPreset(p)
				}
				x += w + 1
			}
		}
		// Lines 4..14: 10-band vertical EQ graphic (+5 down to -5), axis width=6, col width=6.
		if msg.Y >= 4 && msg.Y <= 14 && msg.X >= 6 {
			band := (msg.X - 6) / 6
			if band >= 0 && band < barracuda.EQBandCount {
				t.bandCursor = band
				if isRight {
					t.customEQ[band] = 0
				} else {
					lvl := int8(barracuda.EQMaxGain - (msg.Y - 4))
					t.customEQ[band] = lvl
				}
				t.eqDirty = t.customEQ != t.savedCustom
				return t, nil
			}
		}
		// Lines 16..17: frequency labels / numeric values row.
		if (isPress || isRight) && (msg.Y == 16 || msg.Y == 17) && msg.X >= 6 {
			band := (msg.X - 6) / 6
			if band >= 0 && band < barracuda.EQBandCount {
				t.bandCursor = band
				if isRight {
					t.customEQ[band] = 0
					t.eqDirty = t.customEQ != t.savedCustom
				}
			}
		}

	case tabBarracudaPower:
		if !isPress && !isRight {
			return t, nil
		}
		// Line 2: Auto Standby chips starting at x=22 ("  ▸ Auto Standby      ").
		if msg.Y == 2 {
			t.powerCursor = powerRowStandby
			if msg.X >= 22 {
				x := 22
				for _, m := range barracuda.ValidStandbyMinutes {
					tag := fmt.Sprintf("%dm", m)
					if m == 0 {
						tag = "Never"
					}
					w := len(tag) + 2
					if msg.X >= x && msg.X < x+w {
						return t.setStandbyDirect(m)
					}
					x += w + 1
				}
			}
			return t, nil
		}
		// Line 5: Do Not Disturb chips ([Off] at 22..26, [On] at 28..31).
		if msg.Y == 5 {
			t.powerCursor = powerRowDND
			if msg.X >= 22 && msg.X < 27 {
				return t.setDNDDirect(false)
			}
			if msg.X >= 28 && msg.X < 32 {
				return t.setDNDDirect(true)
			}
			return t.setDNDDirect(!t.dnd)
		}
		// Line 8: Headset Power button / confirmation banner.
		if msg.Y == 8 {
			t.powerCursor = powerRowPowerOff
			if !t.confirmPowerOff && msg.X >= 22 {
				t.confirmPowerOff = true
				t.errLine = ""
				t.statusLine = "Click [y] Yes (or press y) to power off headset, or Cancel/Esc"
				return t, nil
			}
			if t.confirmPowerOff && msg.X >= 22 {
				// " Confirm power off? [y] Yes  [Esc/n] Cancel " starts at x=22.
				if msg.X >= 42 && msg.X < 50 {
					return t.updateConfirmPowerOff(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
				}
				if msg.X >= 50 {
					return t.updateConfirmPowerOff(tea.KeyMsg{Type: tea.KeyEsc})
				}
			}
		}
	}
	return t, nil
}

func (t *TUI) setStandbyDirect(next uint8) (peripheral.TUIModule, tea.Cmd) {
	if next == t.standbyMin {
		return t, nil
	}
	hs := t.hs
	return t, func() tea.Msg {
		desc := fmt.Sprintf("Auto standby set to %s", barracuda.FormatStandby(next))
		cp := next
		if hs == nil {
			return barracudaAppliedMsg{desc: desc, standbyMin: &cp}
		}
		if err := hs.SetStandby(next); err != nil {
			return barracudaAppliedMsg{err: err}
		}
		return barracudaAppliedMsg{desc: desc, standbyMin: &cp}
	}
}

func (t *TUI) setDNDDirect(next bool) (peripheral.TUIModule, tea.Cmd) {
	if next == t.dnd {
		return t, nil
	}
	hs := t.hs
	return t, func() tea.Msg {
		lbl := "Off"
		if next {
			lbl = "On"
		}
		desc := fmt.Sprintf("Do Not Disturb set to %s", lbl)
		cp := next
		if hs == nil {
			return barracudaAppliedMsg{desc: desc, dnd: &cp}
		}
		if err := hs.SetDND(next); err != nil {
			return barracudaAppliedMsg{err: err}
		}
		return barracudaAppliedMsg{desc: desc, dnd: &cp}
	}
}

func (t *TUI) nudgeBand(delta int8) {
	v := int(t.customEQ[t.bandCursor]) + int(delta)
	if v < barracuda.EQMinGain {
		v = barracuda.EQMinGain
	}
	if v > barracuda.EQMaxGain {
		v = barracuda.EQMaxGain
	}
	t.customEQ[t.bandCursor] = int8(v)
	t.eqDirty = t.customEQ != t.savedCustom
}

func (t *TUI) updateEQKey(msg tea.KeyMsg) (peripheral.TUIModule, tea.Cmd) {
	switch msg.String() {
	case "left":
		if t.bandCursor > 0 {
			t.bandCursor--
		} else {
			t.bandCursor = barracuda.EQBandCount - 1
		}
	case "right":
		t.bandCursor = (t.bandCursor + 1) % barracuda.EQBandCount
	case "up", "k", "+", "=":
		t.nudgeBand(1)
	case "down", "j", "-":
		t.nudgeBand(-1)
	case "0":
		t.customEQ[t.bandCursor] = 0
		t.eqDirty = t.customEQ != t.savedCustom
	case "f":
		var flat [barracuda.EQBandCount]int8
		t.customEQ = flat
		t.eqDirty = t.customEQ != t.savedCustom
		t.statusLine = "Flattened all 10 bands to 0 (press Enter to apply to headset)"
	case "enter", "a":
		return t.applyCustomEQ()
	case "1", "2", "3", "4", "5":
		idx := int(msg.String()[0] - '1')
		if idx >= 0 && idx < len(barracuda.AllEQPresets) {
			return t.applyPreset(barracuda.AllEQPresets[idx])
		}
	case "r":
		return t, t.refreshCmd()
	}
	return t, nil
}

func (t *TUI) applyPreset(p barracuda.EQPreset) (peripheral.TUIModule, tea.Cmd) {
	hs := t.hs
	return t, func() tea.Msg {
		desc := fmt.Sprintf("EQ preset set to %s", p.String())
		if hs == nil {
			cp := p
			return barracudaAppliedMsg{desc: desc, preset: &cp}
		}
		if err := hs.SetEQPreset(p); err != nil {
			return barracudaAppliedMsg{err: err}
		}
		cp := p
		return barracudaAppliedMsg{desc: desc, preset: &cp}
	}
}

func (t *TUI) applyCustomEQ() (peripheral.TUIModule, tea.Cmd) {
	bands := t.customEQ
	hs := t.hs
	return t, func() tea.Msg {
		desc := "Saved 10-band Custom EQ and activated Custom preset"
		cpPreset := barracuda.EQCustom
		cpBands := bands
		if hs == nil {
			return barracudaAppliedMsg{desc: desc, preset: &cpPreset, customEQ: &cpBands}
		}
		if err := hs.SetCustomEQ(bands, true); err != nil {
			return barracudaAppliedMsg{err: err}
		}
		return barracudaAppliedMsg{desc: desc, preset: &cpPreset, customEQ: &cpBands}
	}
}

func (t *TUI) updatePowerKey(msg tea.KeyMsg) (peripheral.TUIModule, tea.Cmd) {
	switch msg.String() {
	case "up", "k":
		if t.powerCursor > 0 {
			t.powerCursor--
		} else {
			t.powerCursor = powerRowCount - 1
		}
	case "down", "j":
		t.powerCursor = (t.powerCursor + 1) % powerRowCount
	case "left":
		return t.adjustPowerRow(-1)
	case "right", " ":
		return t.adjustPowerRow(1)
	case "enter":
		if t.powerCursor == powerRowPowerOff {
			t.confirmPowerOff = true
			t.errLine = ""
			t.statusLine = "Press y to power off headset, or Esc/n to cancel"
			return t, nil
		}
		return t.adjustPowerRow(1)
	case "r":
		return t, t.refreshCmd()
	}
	return t, nil
}

func (t *TUI) updateConfirmPowerOff(msg tea.KeyMsg) (peripheral.TUIModule, tea.Cmd) {
	switch strings.ToLower(msg.String()) {
	case "y":
		t.confirmPowerOff = false
		hs := t.hs
		return t, func() tea.Msg {
			if hs == nil {
				return barracudaAppliedMsg{desc: "Headset powered off", poweredOff: true}
			}
			if err := hs.PowerOff(); err != nil {
				return barracudaAppliedMsg{err: err}
			}
			return barracudaAppliedMsg{desc: "Headset powered off cleanly (use physical power button to turn back on)", poweredOff: true}
		}
	case "n", "esc":
		t.confirmPowerOff = false
		t.statusLine = "Power-off cancelled"
		return t, nil
	}
	return t, nil
}

func (t *TUI) adjustPowerRow(dir int) (peripheral.TUIModule, tea.Cmd) {
	switch t.powerCursor {
	case powerRowStandby:
		vals := barracuda.ValidStandbyMinutes
		idx := 0
		for i, v := range vals {
			if v == t.standbyMin {
				idx = i
				break
			}
		}
		next := vals[(idx+dir+len(vals))%len(vals)]
		hs := t.hs
		return t, func() tea.Msg {
			desc := fmt.Sprintf("Auto standby set to %s", barracuda.FormatStandby(next))
			cp := next
			if hs == nil {
				return barracudaAppliedMsg{desc: desc, standbyMin: &cp}
			}
			if err := hs.SetStandby(next); err != nil {
				return barracudaAppliedMsg{err: err}
			}
			return barracudaAppliedMsg{desc: desc, standbyMin: &cp}
		}

	case powerRowDND:
		next := !t.dnd
		hs := t.hs
		return t, func() tea.Msg {
			lbl := "Off"
			if next {
				lbl = "On"
			}
			desc := fmt.Sprintf("Do Not Disturb set to %s", lbl)
			cp := next
			if hs == nil {
				return barracudaAppliedMsg{desc: desc, dnd: &cp}
			}
			if err := hs.SetDND(next); err != nil {
				return barracudaAppliedMsg{err: err}
			}
			return barracudaAppliedMsg{desc: desc, dnd: &cp}
		}

	case powerRowPowerOff:
		t.confirmPowerOff = true
		t.errLine = ""
		t.statusLine = "Press y to power off headset, or Esc/n to cancel"
		return t, nil
	}
	return t, nil
}

func (t *TUI) refreshCmd() tea.Cmd {
	hs := t.hs
	return func() tea.Msg {
		if hs == nil {
			return barracudaRefreshedMsg{snap: t.snap}
		}
		snap, err := hs.QueryStatus()
		return barracudaRefreshedMsg{snap: snap, err: err}
	}
}

// --- Views ---

func (t *TUI) ViewTab(tabIdx int, b *strings.Builder) {
	switch tabIdx {
	case tabBarracudaEQ:
		t.renderEQTab(b)
	case tabBarracudaPower:
		t.renderPowerTab(b)
	}
}

func (t *TUI) renderEQTab(b *strings.Builder) {
	badge := bcGood.Render(t.preset.String())
	if !t.snap.Linked {
		badge = bcWarn.Render("Offline")
	} else if t.eqDirty {
		badge += "  " + bcWarn.Render("(unsaved — Enter to apply)")
	}
	b.WriteString(bcTitle.Render("Equalizer") + "  " + badge + "\n\n")

	var chips []string
	for i, p := range barracuda.AllEQPresets {
		lbl := fmt.Sprintf("[%d] %s", i+1, p.String())
		if p == t.preset {
			chips = append(chips, bcChipA.Render(lbl))
		} else {
			chips = append(chips, bcChip.Render(lbl))
		}
	}
	b.WriteString("  " + bcMeta.Render("Preset:") + " " + strings.Join(chips, " ") + "\n\n")

	// 10-band vertical graphic EQ (+5 down to -5).
	for lvl := barracuda.EQMaxGain; lvl >= barracuda.EQMinGain; lvl-- {
		axis := fmt.Sprintf("%+2d", lvl)
		if lvl == 0 {
			axis = " 0"
		}
		b.WriteString("  " + bcDim.Render(axis+" │"))
		for i, g := range t.customEQ {
			sel := i == t.bandCursor
			var cell string
			switch {
			case lvl > 0:
				if int(g) >= lvl {
					st := bcBarPos
					if sel {
						st = bcBarSel
					}
					cell = "  " + st.Render("██") + "  "
				} else if sel {
					cell = "  " + bcDim.Render("··") + "  "
				} else {
					cell = "      "
				}
			case lvl == 0:
				if g == 0 {
					st := bcBarZer
					if sel {
						st = bcBarSel
					}
					cell = " " + st.Render("━━━━") + " "
				} else {
					st := bcBarPos
					if g < 0 {
						st = bcBarNeg
					}
					if sel {
						st = bcBarSel
					}
					cell = "  " + st.Render("██") + "  "
				}
			default: // lvl < 0
				if int(g) <= lvl {
					st := bcBarNeg
					if sel {
						st = bcBarSel
					}
					cell = "  " + st.Render("██") + "  "
				} else if sel {
					cell = "  " + bcDim.Render("··") + "  "
				} else {
					cell = "      "
				}
			}
			b.WriteString(cell)
		}
		b.WriteByte('\n')
	}

	b.WriteString("     " + bcDim.Render("└"+strings.Repeat("─", barracuda.EQBandCount*6)) + "\n")

	// Frequency band labels row.
	b.WriteString("      ")
	for i, lbl := range barracuda.EQBandLabels {
		txt := centerCell(lbl, 6)
		if i == t.bandCursor {
			b.WriteString(bcCur.Render(txt))
		} else {
			b.WriteString(bcMeta.Render(txt))
		}
	}
	b.WriteByte('\n')

	// Numeric gain values row.
	b.WriteString("      ")
	for i, g := range t.customEQ {
		v := fmt.Sprintf("%+d", g)
		if g == 0 {
			v = "0"
		}
		txt := centerCell(v, 6)
		if i == t.bandCursor {
			b.WriteString(bcTitle.Render(txt))
		} else if g != 0 {
			b.WriteString(bcGood.Render(txt))
		} else {
			b.WriteString(bcDim.Render(txt))
		}
	}
	b.WriteString("\n\n")

	if !t.snap.Linked {
		b.WriteString(bcWarn.Render("  Headset offline — turn on in 2.4 GHz mode and press r to refresh.") + "\n")
	} else {
		b.WriteString(bcDim.Render("  1-5 switch preset live; Enter writes all 10 custom bands and selects Custom.") + "\n")
	}
}

func (t *TUI) renderPowerTab(b *strings.Builder) {
	badge := bcWarn.Render("Offline")
	if t.snap.Linked {
		if t.snap.BatteryPercent >= 0 {
			st := bcGood
			if t.snap.BatteryPercent <= 20 && !t.snap.Charging {
				st = bcWarn
			}
			badge = st.Render(fmt.Sprintf("Battery %d%%", t.snap.BatteryPercent))
			if t.snap.VoltageMV > 0 {
				badge += "  " + bcMeta.Render(fmt.Sprintf("%.2f V", float64(t.snap.VoltageMV)/1000.0))
			}
			if t.snap.HasRSSI {
				badge += "  " + bcMeta.Render(fmt.Sprintf("Signal %d", t.snap.RSSI))
			}
		} else {
			badge = bcGood.Render("Connected")
		}
	}
	b.WriteString(bcTitle.Render("Power & Modes") + "  " + badge + "\n\n")

	// Row 1: Auto Standby
	cur0, lbl0 := rowStyles(t.powerCursor == powerRowStandby)
	var stChips []string
	for _, m := range barracuda.ValidStandbyMinutes {
		tag := fmt.Sprintf("%dm", m)
		if m == 0 {
			tag = "Never"
		}
		if m == t.standbyMin {
			stChips = append(stChips, bcChipA.Render(tag))
		} else {
			stChips = append(stChips, bcChip.Render(tag))
		}
	}
	b.WriteString(fmt.Sprintf("  %s%-16s  %s\n", cur0, lbl0.Render(fmt.Sprintf("%-16s", "Auto Standby")), strings.Join(stChips, " ")))
	b.WriteString(bcDim.Render("                    Powers headset off automatically when idle") + "\n\n")

	// Row 2: Do Not Disturb
	cur1, lbl1 := rowStyles(t.powerCursor == powerRowDND)
	dndOff, dndOn := bcChip.Render("Off"), bcChip.Render("On")
	if t.dnd {
		dndOn = bcChipA.Render("On")
	} else {
		dndOff = bcChipA.Render("Off")
	}
	b.WriteString(fmt.Sprintf("  %s%-16s  %s %s\n", cur1, lbl1.Render(fmt.Sprintf("%-16s", "Do Not Disturb")), dndOff, dndOn))
	b.WriteString(bcDim.Render("                    Blocks incoming Bluetooth calls while on 2.4 GHz") + "\n\n")

	// Row 3: Remote Power Off
	cur2, lbl2 := rowStyles(t.powerCursor == powerRowPowerOff)
	var pwrWidget string
	if t.confirmPowerOff {
		pwrWidget = bcChipW.Render("Confirm power off? [y] Yes  [Esc/n] Cancel")
	} else {
		pwrWidget = bcChip.Render("Press Enter to Power Off Headset")
	}
	b.WriteString(fmt.Sprintf("  %s%-16s  %s\n", cur2, lbl2.Render(fmt.Sprintf("%-16s", "Headset Power")), pwrWidget))
	b.WriteString(bcDim.Render("                    Cleanly shuts headset down (turn back on via button)") + "\n\n")

	// Live telemetry readout
	if t.snap.Linked && t.snap.BatteryPercent >= 0 {
		barColor := "#34D399"
		if t.snap.BatteryPercent <= 20 && !t.snap.Charging {
			barColor = "#FBBF24"
		}
		bar := renderBarracudaBar(t.snap.BatteryPercent, 100, 26, barColor)
		chg := "On battery"
		if t.snap.Charging {
			chg = "Charging cable connected"
		}
		volt := ""
		if t.snap.VoltageMV > 0 {
			volt = fmt.Sprintf(" • %.2f V", float64(t.snap.VoltageMV)/1000.0)
		}
		b.WriteString(fmt.Sprintf("  %s  [%s] %s%s\n",
			bcMeta.Render("Battery: "),
			bar,
			bcTitle.Render(fmt.Sprintf("%3d%%", t.snap.BatteryPercent)),
			bcMeta.Render(volt+" • "+chg),
		))
	} else {
		b.WriteString(bcWarn.Render("  Battery:   Headset offline (turn on in 2.4 GHz mode and press r)") + "\n")
	}

	fw := t.snap.Firmware
	if fw == "" {
		fw = "unknown"
	}
	sig := "n/a"
	if t.snap.HasRSSI {
		sig = fmt.Sprintf("%d", t.snap.RSSI)
	}
	b.WriteString(bcMeta.Render(fmt.Sprintf("  Hardware:  FW %s • Bridge %s (0x%04X) • Signal %s",
		fw, t.snap.Bridge.Name(), t.snap.HID.ProductID, sig)) + "\n")

	gm := "Off"
	if t.snap.GamingMode {
		gm = "On"
	}
	b.WriteString(bcDim.Render(fmt.Sprintf("  Gaming:    %s (Bluetooth low-latency mode; read-only over 2.4 GHz)", gm)) + "\n")
}

func (t *TUI) HelpForTab(tabIdx int) (string, []peripheral.HelpRow) {
	switch tabIdx {
	case tabBarracudaEQ:
		return "F1 Equalizer", []peripheral.HelpRow{
			{Heading: "Controls"},
			{Key: "1 - 5", Desc: "Switch preset live (Default/Game/Music/Movie/Custom)"},
			{Key: "← / →", Desc: "Select frequency band (31 Hz to 16 kHz)"},
			{Key: "↑ / ↓  or  Scroll", Desc: "Adjust selected band from -5 to +5"},
			{Key: "0  /  f", Desc: "Zero selected band / flatten all 10 bands to 0"},
			{Key: "Enter  or  a", Desc: "Save 10-band Custom EQ and select Custom preset"},
			{Key: "r", Desc: "Reload current EQ settings from headset"},
			{},
			{Heading: "Notes"},
			{Desc: "Preset and 10-band EQ changes persist in headset memory and are"},
			{Desc: "verified by readback after each write."},
		}
	case tabBarracudaPower:
		return "F2 Power & Modes", []peripheral.HelpRow{
			{Heading: "Controls"},
			{Key: "↑ / ↓", Desc: "Select Auto Standby, Do Not Disturb, or Headset Power"},
			{Key: "← / →  or  Space", Desc: "Change standby timer or toggle Do Not Disturb live"},
			{Key: "Enter", Desc: "Trigger confirmed power-off on Headset Power row"},
			{Key: "r", Desc: "Refresh live battery, voltage, signal, and link state"},
			{},
			{Heading: "Notes"},
			{Desc: "Auto Standby accepts Never, 5, 15, 30, 45, or 60 minutes."},
			{Desc: "Gaming Mode only applies over Bluetooth (read-only here)."},
		}
	default:
		return "Razer Barracuda X (2022)", nil
	}
}

func rowStyles(selected bool) (string, lipgloss.Style) {
	if selected {
		return bcCur.Render("▸ "), bcTitle
	}
	return "  ", bcMeta
}

func centerCell(s string, w int) string {
	if len(s) >= w {
		return s[:w]
	}
	left := (w - len(s)) / 2
	right := w - len(s) - left
	return strings.Repeat(" ", left) + s + strings.Repeat(" ", right)
}

func renderBarracudaBar(val, maxVal, width int, hex string) string {
	if maxVal <= 0 {
		maxVal = 1
	}
	if val < 0 {
		val = 0
	}
	if val > maxVal {
		val = maxVal
	}
	filled := (val*width + maxVal/2) / maxVal
	if filled > width {
		filled = width
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color(hex)).Render(strings.Repeat("█", filled)) +
		lipgloss.NewStyle().Foreground(lipgloss.Color("#374151")).Render(strings.Repeat("░", width-filled))
}
