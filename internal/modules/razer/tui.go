package razermod

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/sourcekris/ggez/internal/peripheral"
	"github.com/sourcekris/ggez/internal/razer"
)

const (
	tabSensitivity = iota
	tabPower
	tabHypershift
	razerTabCount
)

// Async messages for Razer HID operations.
type razerStatusLoadedMsg struct {
	snap razer.StatusSnapshot
	err  error
}

type razerAppliedMsg struct {
	desc string
	snap *razer.StatusSnapshot
	err  error
}

type razerButtonsLoadedMsg struct {
	normal     map[byte]razer.ButtonFunction
	hypershift map[byte]razer.ButtonFunction
	err        error
}

type razerButtonSavedMsg struct {
	code       byte
	hypershift bool
	fn         razer.ButtonFunction
	desc       string
	err        error
}

// TUI is the self-contained Bubble Tea peripheral module for Razer DeathAdder V3 Pro.
type TUI struct {
	mouse *razer.Mouse
	snap  razer.StatusSnapshot
	spec  razer.DeviceSpec
	tab   int

	// F1 Sensitivity state
	stages      []razer.DPIPair
	activeStage int // 1-based
	stageCursor int // 0-based
	splitXY     bool
	editAxisY   bool
	dpiDirty    bool

	// F2 Polling & Power state
	powerRow     int // 0=Polling, 1=Sleep, 2=LowPower, 3=DongleLED (if supported)
	pollHz       uint16
	idleMinutes  int // 1..15
	lowBattPct   int // 5..100
	dongleLED    byte
	powerChanged bool

	// F3 Buttons & Hypershift state
	hsLayer       bool // false=Normal, true=Hypershift
	btnCursor     int
	normalBtns    map[byte]razer.ButtonFunction
	hsBtns        map[byte]razer.ButtonFunction
	btnsLoaded    bool
	btnsLoading   bool
	editingAction bool
	actionInput   string

	statusLine string
	errLine    string
}

var (
	rzTitle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#F9FAFB"))
	rzMeta  = lipgloss.NewStyle().Foreground(lipgloss.Color("#9CA3AF"))
	rzDim   = lipgloss.NewStyle().Foreground(lipgloss.Color("#6B7280"))
	rzGood  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#34D399"))
	rzWarn  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#FBBF24"))
	rzHS    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#FB923C"))
	rzCur   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#38BDF8"))
	rzChipA = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#111827")).Background(lipgloss.Color("#34D399")).Padding(0, 1)
	rzChip  = lipgloss.NewStyle().Foreground(lipgloss.Color("#D1D5DB")).Background(lipgloss.Color("#1F2937")).Padding(0, 1)
	rzEdit  = lipgloss.NewStyle().Foreground(lipgloss.Color("#F9FAFB")).Background(lipgloss.Color("#1E3A8A")).Padding(0, 1)
	rzVal   = lipgloss.NewStyle().Width(7).Align(lipgloss.Right).Foreground(lipgloss.Color("#E5E7EB"))
	rzLbl   = lipgloss.NewStyle().Width(17).Foreground(lipgloss.Color("#9CA3AF"))
	rzLblF  = lipgloss.NewStyle().Width(17).Bold(true).Foreground(lipgloss.Color("#F9FAFB"))
)

// NewTUI creates a Razer DeathAdder V3 Pro TUI controller seeded with initial status.
func NewTUI(mouse *razer.Mouse, snap razer.StatusSnapshot) *TUI {
	spec, ok := razer.SpecForPID(snap.HID.ProductID)
	if !ok {
		spec, _ = razer.SpecForPID(razer.PIDHyperPollingDongle)
	}
	if mouse != nil {
		spec = mouse.Spec()
	}
	if snap.ModelName == "" {
		snap.ModelName = spec.Name
	}
	if snap.ShortName == "" {
		snap.ShortName = spec.ShortName
	}
	if snap.Transport == "" {
		snap.Transport = spec.Transport
	}

	t := &TUI{
		mouse:      mouse,
		snap:       snap,
		spec:       spec,
		normalBtns: make(map[byte]razer.ButtonFunction),
		hsBtns:     make(map[byte]razer.ButtonFunction),
	}
	for _, b := range spec.Buttons {
		t.normalBtns[b.Code] = b.Default
		t.hsBtns[b.Code] = b.Default
	}
	t.applySnapshot(snap)
	return t
}

func (t *TUI) applySnapshot(snap razer.StatusSnapshot) {
	t.snap = snap
	if len(snap.Stages.Stages) > 0 {
		t.stages = append([]razer.DPIPair(nil), snap.Stages.Stages...)
		t.activeStage = snap.Stages.Active
	} else if len(t.stages) == 0 {
		t.stages = []razer.DPIPair{{X: 400, Y: 400}, {X: 800, Y: 800}, {X: 1600, Y: 1600}, {X: 3200, Y: 3200}}
		t.activeStage = 2
	}
	if t.activeStage < 1 || t.activeStage > len(t.stages) {
		t.activeStage = 1
	}
	if t.stageCursor >= len(t.stages) {
		t.stageCursor = len(t.stages) - 1
	}
	for _, st := range t.stages {
		if st.X != st.Y {
			t.splitXY = true
			break
		}
	}

	if snap.PollingHz > 0 {
		t.pollHz = snap.PollingHz
	} else if t.pollHz == 0 {
		t.pollHz = 1000
	}
	if snap.IdleSeconds >= 60 {
		t.idleMinutes = int((snap.IdleSeconds + 30) / 60)
	} else if t.idleMinutes == 0 {
		t.idleMinutes = 3
	}
	if t.idleMinutes < 1 {
		t.idleMinutes = 1
	}
	if t.idleMinutes > 15 {
		t.idleMinutes = 15
	}
	if snap.LowBattPct >= 5 {
		t.lowBattPct = snap.LowBattPct
	} else if t.lowBattPct == 0 {
		t.lowBattPct = 30
	}
	if snap.DongleLEDMode >= 1 && snap.DongleLEDMode <= 3 {
		t.dongleLED = snap.DongleLEDMode
	} else if t.dongleLED == 0 {
		t.dongleLED = 1
	}
}

func (t *TUI) ID() string            { return ModuleID }
func (t *TUI) Kind() peripheral.Kind { return peripheral.KindMouse }
func (t *TUI) DisplayName() string {
	if t.snap.ShortName != "" {
		return t.snap.ShortName
	}
	return "DeathAdder V3 Pro"
}

func (t *TUI) MetaLine() string {
	fw := t.snap.Firmware
	if fw == "" {
		fw = "n/a"
	}
	if t.spec.HasBattery {
		return fmt.Sprintf("FW %s • Batt %d%%", fw, t.snap.Battery.Percent)
	}
	return fmt.Sprintf("FW %s • Wired 8K", fw)
}

func (t *TUI) Tabs() []peripheral.TabDef {
	f2 := peripheral.TabDef{Key: "F2", Name: "Power", Label: "F2 Polling & Power", About: "Polling rate (up to 8000 Hz), sleep timer & Low Power Mode"}
	if !t.spec.HasBattery {
		f2 = peripheral.TabDef{Key: "F2", Name: "Polling", Label: "F2 Polling Rate", About: "USB polling rate (125 - 8000 Hz HyperPolling)"}
	}
	return []peripheral.TabDef{
		{Key: "F1", Name: "Sensitivity", Label: "F1 Sensitivity", About: "Active DPI, X/Y split & 1-5 onboard DPI stages"},
		f2,
		{Key: "F3", Name: "Hypershift", Label: "F3 Hypershift", About: "Normal & Hypershift button remapping + activator"},
	}
}

func (t *TUI) SidebarStatus() []peripheral.StatusItem {
	dpi := t.activeDPI()
	dpiStr := fmt.Sprintf("%d", dpi.X)
	if dpi.X != dpi.Y {
		dpiStr = fmt.Sprintf("%dx%d", dpi.X, dpi.Y)
	}
	if !t.spec.HasBattery {
		hsAct := t.hypershiftActivatorName()
		if hsAct == "" {
			hsAct = "None"
		}
		return []peripheral.StatusItem{
			{Label: "DPI:  ", Value: dpiStr, Tone: peripheral.ToneActive},
			{Label: "Poll: ", Value: fmt.Sprintf("%dHz", t.pollHz), Tone: peripheral.ToneActive},
			{Label: "Link: ", Value: "USB Wired", Tone: peripheral.ToneDefault},
			{Label: "Shift:", Value: hsAct, Tone: peripheral.ToneDefault},
		}
	}
	battStr := fmt.Sprintf("%d%%", t.snap.Battery.Percent)
	battTone := peripheral.ToneActive
	if t.snap.Battery.Percent > 0 && t.snap.Battery.Percent <= t.lowBattPct {
		battTone = peripheral.ToneDefault
	}
	if t.snap.Battery.Charging {
		battStr += " Chg"
	}
	return []peripheral.StatusItem{
		{Label: "DPI:  ", Value: dpiStr, Tone: peripheral.ToneActive},
		{Label: "Poll: ", Value: fmt.Sprintf("%dHz", t.pollHz), Tone: peripheral.ToneActive},
		{Label: "Batt: ", Value: battStr, Tone: battTone},
		{Label: "Idle: ", Value: fmt.Sprintf("%dm / %d%%", t.idleMinutes, t.lowBattPct), Tone: peripheral.ToneDefault},
	}
}

func (t *TUI) OverviewLines() []string {
	fw := t.snap.Firmware
	if fw == "" {
		fw = "unknown"
	}
	dpi := t.activeDPI()
	dpiStr := fmt.Sprintf("%d DPI", dpi.X)
	if dpi.X != dpi.Y {
		dpiStr = fmt.Sprintf("%dx%d DPI", dpi.X, dpi.Y)
	}
	hsAct := t.hypershiftActivatorName()
	if hsAct == "" {
		hsAct = "None"
	}
	if !t.spec.HasBattery {
		return []string{
			fmt.Sprintf("Device:     %s • FW %s • %s", t.snap.ModelName, fw, t.snap.Transport),
			fmt.Sprintf("Sensor:     %s (Stage %d/%d) • Polling %d Hz", dpiStr, t.activeStage, len(t.stages), t.pollHz),
			fmt.Sprintf("Buttons:    8 programmable inputs • Hypershift Activator: %s", hsAct),
		}
	}
	chg := ""
	if t.snap.Battery.Charging {
		chg = " (charging)"
	}
	return []string{
		fmt.Sprintf("Device:     %s • FW %s • %s", t.snap.ModelName, fw, t.snap.Transport),
		fmt.Sprintf("Sensor:     %s (Stage %d/%d) • Polling %d Hz", dpiStr, t.activeStage, len(t.stages), t.pollHz),
		fmt.Sprintf("Power:      Battery %d%%%s • Sleep %dm • Low Power %d%% • Hypershift: %s",
			t.snap.Battery.Percent, chg, t.idleMinutes, t.lowBattPct, hsAct),
	}
}

func (t *TUI) ActiveTab() int { return t.tab }

func (t *TUI) SetTab(idx int) (peripheral.TUIModule, tea.Cmd) {
	if idx < 0 {
		idx = 0
	}
	if idx >= razerTabCount {
		idx = razerTabCount - 1
	}
	if idx != t.tab {
		t.tab = idx
		t.editingAction = false
		t.statusLine = ""
		t.errLine = ""
	}
	if t.tab == tabHypershift && !t.btnsLoaded && !t.btnsLoading && t.mouse != nil {
		t.btnsLoading = true
		t.statusLine = "Reading button & Hypershift bindings from mouse..."
		return t, t.readButtonsCmd()
	}
	return t, nil
}

func (t *TUI) CapturesInput() bool {
	return t.editingAction
}

func (t *TUI) Init() tea.Cmd {
	if t.mouse == nil {
		return nil
	}
	// Preload button bindings silently in the background so Overview shows Hypershift activator.
	t.btnsLoading = true
	return t.readButtonsCmd()
}

func (t *TUI) Footer() (string, string, string) {
	var hint string
	switch t.tab {
	case tabSensitivity:
		hint = " ↑/↓ stage • ←/→ ±50 DPI • Space activate • +/- add/del • x X/Y • Enter save • h help"
	case tabPower:
		if !t.spec.HasBattery {
			hint = " ←/→ select polling rate • r refresh • h help • q quit"
		} else {
			hint = " ↑/↓ setting • ←/→ adjust & apply • r refresh battery • h help • q quit"
		}
	case tabHypershift:
		if t.editingAction {
			hint = " Type action (hypershift, ctrl+c, vol-up, clutch:400, dpi-up, off) • Enter save • Esc"
		} else {
			hint = " 1/2 layer • ↑/↓ button • s set Hypershift • e edit • r default • R reload • h help"
		}
	}
	return t.statusLine, t.errLine, hint
}

func (t *TUI) Update(msg tea.Msg) (peripheral.TUIModule, tea.Cmd) {
	switch msg := msg.(type) {
	case razerStatusLoadedMsg:
		if msg.err != nil {
			t.errLine = msg.err.Error()
			return t, nil
		}
		t.errLine = ""
		t.applySnapshot(msg.snap)
		t.dpiDirty = false
		if t.spec.HasBattery {
			t.statusLine = fmt.Sprintf("Refreshed from mouse (Battery %d%%, %d Hz)", msg.snap.Battery.Percent, msg.snap.PollingHz)
		} else {
			t.statusLine = fmt.Sprintf("Refreshed from mouse (%d Hz, %d DPI)", msg.snap.PollingHz, msg.snap.DPI.X)
		}
		return t, nil

	case razerAppliedMsg:
		if msg.err != nil {
			t.errLine = msg.err.Error()
			return t, nil
		}
		t.errLine = ""
		t.dpiDirty = false
		if msg.snap != nil {
			t.applySnapshot(*msg.snap)
		}
		t.statusLine = msg.desc
		return t, nil

	case razerButtonsLoadedMsg:
		t.btnsLoading = false
		if msg.err != nil {
			t.errLine = msg.err.Error()
			return t, nil
		}
		t.errLine = ""
		t.btnsLoaded = true
		if msg.normal != nil {
			t.normalBtns = msg.normal
		}
		if msg.hypershift != nil {
			t.hsBtns = msg.hypershift
		}
		if t.tab == tabHypershift {
			t.statusLine = "Loaded Normal & Hypershift bindings from onboard memory"
		}
		return t, nil

	case razerButtonSavedMsg:
		if msg.err != nil {
			t.errLine = msg.err.Error()
			return t, nil
		}
		t.errLine = ""
		if msg.hypershift {
			t.hsBtns[msg.code] = msg.fn
		} else {
			t.normalBtns[msg.code] = msg.fn
		}
		t.statusLine = msg.desc
		return t, nil

	case tea.MouseMsg:
		return t.handleMouse(msg)

	case tea.KeyMsg:
		if t.editingAction {
			return t.handleActionInput(msg)
		}
		switch t.tab {
		case tabSensitivity:
			return t.updateSensitivityKey(msg)
		case tabPower:
			return t.updatePowerKey(msg)
		case tabHypershift:
			return t.updateHypershiftKey(msg)
		}
	}
	return t, nil
}

func (t *TUI) handleMouse(msg tea.MouseMsg) (peripheral.TUIModule, tea.Cmd) {
	if t.tab == tabSensitivity {
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			t.stepSelectedDPI(50)
			return t, nil
		case tea.MouseButtonWheelDown:
			t.stepSelectedDPI(-50)
			return t, nil
		}
	}
	isPress := msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft
	isRight := msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonRight
	isDrag := msg.Action == tea.MouseActionMotion && msg.Button == tea.MouseButtonLeft
	if !isPress && !isRight && !isDrag {
		return t, nil
	}

	switch t.tab {
	case tabSensitivity:
		// Line 0: clicking X/Y badge (x >= 40) toggles X/Y split (or axis on right-click).
		if (isPress || isRight) && msg.Y == 0 && msg.X >= 40 {
			if isRight && t.splitXY {
				t.editAxisY = !t.editAxisY
				return t, nil
			}
			return t.updateSensitivityKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
		}
		// Lines 4..4+len(stages)-1: stage rows ("  ▸ ● Stage 1  [" -> bar starts at x=16, width=24).
		idx := msg.Y - 4
		if idx >= 0 && idx < len(t.stages) {
			t.stageCursor = idx
			if msg.X >= 16 && msg.X < 40 && (isPress || isDrag) {
				barMax := uint16(6400)
				for _, st := range t.stages {
					if st.X > barMax {
						barMax = st.X
					}
					if st.Y > barMax {
						barMax = st.Y
					}
				}
				frac := float64(msg.X-16) / 23.0
				raw := int(frac*float64(barMax) + 0.5)
				snapped := ((raw + 25) / 50) * 50
				if snapped < int(razer.DPIMin) {
					snapped = int(razer.DPIMin)
				}
				if snapped > int(t.spec.DPIMax) {
					snapped = int(t.spec.DPIMax)
				}
				st := t.stages[idx]
				if !t.splitXY {
					st.X, st.Y = uint16(snapped), uint16(snapped)
				} else if t.editAxisY {
					st.Y = uint16(snapped)
				} else {
					st.X = uint16(snapped)
				}
				t.stages[idx] = st
				t.dpiDirty = true
				t.statusLine = "Unsaved DPI edit — click Save banner or press Enter to apply"
				return t, nil
			}
			if isPress && msg.X < 16 {
				t.activeStage = idx + 1
				return t, t.saveStagesCmd()
			}
			return t, nil
		}
		// Dirty save banner line right after stage list + blank line.
		if isPress && t.dpiDirty && msg.Y == 5+len(t.stages) {
			return t, t.saveStagesCmd()
		}

	case tabPower:
		// Line 2: Polling Rate chips starting at x=20 ("▸ Polling Rate      ").
		if isPress && msg.Y == 2 {
			t.powerRow = 0
			if msg.X >= 20 {
				x := 20
				for _, hz := range t.spec.PollingRates {
					text := fmt.Sprintf("%dHz", hz)
					if hz >= 1000 && hz%1000 == 0 {
						text = fmt.Sprintf("%dkHz", hz/1000)
					}
					w := len(text) + 2
					if msg.X >= x && msg.X < x+w {
						return t.setPollingRateDirect(hz)
					}
					x += w + 1
				}
			}
			return t, nil
		}
		if !t.spec.HasBattery {
			return t, nil
		}
		// Line 4: Wireless Sleep slider ("▸ Wireless Sleep    [" -> bar x=21..46, 1..15 min).
		if msg.Y == 4 && (isPress || isDrag) {
			t.powerRow = 1
			if msg.X >= 21 && msg.X < 47 {
				frac := float64(msg.X-21) / 25.0
				mins := 1 + int(frac*14.0+0.5)
				return t.setIdleMinutesDirect(mins)
			}
			return t, nil
		}
		// Line 7: Low Power Mode slider ("▸ Low Power Mode    [" -> bar x=21..46, 5..100% step 5).
		if msg.Y == 7 && (isPress || isDrag) {
			t.powerRow = 2
			if msg.X >= 21 && msg.X < 47 {
				frac := float64(msg.X-21) / 25.0
				pct := 5 + ((int(frac*95.0+2.5))/5)*5
				return t.setLowBattDirect(pct)
			}
			return t, nil
		}
		// Line 10: Dongle LED mode chips starting at x=20.
		if isPress && t.spec.HasDongleLED && msg.Y == 10 {
			t.powerRow = 3
			if msg.X >= 20 {
				x := 20
				for mode := byte(1); mode <= 3; mode++ {
					w := len(razer.DongleLEDModeName(mode)) + 2
					if msg.X >= x && msg.X < x+w {
						return t.setDongleLEDDirect(mode)
					}
					x += w + 1
				}
			}
			return t, nil
		}

	case tabHypershift:
		if t.editingAction || (!isPress && !isRight) {
			return t, nil
		}
		// Line 2: Layer chips ("  [1] Normal Layer  [2] Hypershift Layer").
		if isPress && msg.Y == 2 {
			if msg.X >= 2 && msg.X < 20 {
				t.hsLayer = false
				return t, nil
			}
			if msg.X >= 22 && msg.X < 44 {
				t.hsLayer = true
				return t, nil
			}
		}
		// Lines 4..4+len(Buttons)-1: button rows.
		idx := msg.Y - 4
		if idx >= 0 && idx < len(t.spec.Buttons) {
			wasSel := t.btnCursor == idx
			t.btnCursor = idx
			if isRight {
				return t.updateHypershiftKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
			}
			if wasSel {
				return t.updateHypershiftKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
			}
		}
	}
	return t, nil
}

func (t *TUI) setPollingRateDirect(hz uint16) (peripheral.TUIModule, tea.Cmd) {
	if hz == t.pollHz {
		return t, nil
	}
	t.pollHz = hz
	mouse := t.mouse
	return t, func() tea.Msg {
		desc := fmt.Sprintf("Polling rate set to %d Hz", hz)
		if mouse == nil {
			return razerAppliedMsg{desc: desc}
		}
		return razerAppliedMsg{desc: desc, err: mouse.SetPollingRate(hz)}
	}
}

func (t *TUI) setIdleMinutesDirect(next int) (peripheral.TUIModule, tea.Cmd) {
	if next < 1 {
		next = 1
	}
	if next > 15 {
		next = 15
	}
	if next == t.idleMinutes {
		return t, nil
	}
	t.idleMinutes = next
	secs := uint16(next * 60)
	mouse := t.mouse
	return t, func() tea.Msg {
		desc := fmt.Sprintf("Wireless Power Saving sleep timer set to %d min", next)
		if mouse == nil {
			return razerAppliedMsg{desc: desc}
		}
		return razerAppliedMsg{desc: desc, err: mouse.SetIdleTime(secs)}
	}
}

func (t *TUI) setLowBattDirect(next int) (peripheral.TUIModule, tea.Cmd) {
	if next < 5 {
		next = 5
	}
	if next > 100 {
		next = 100
	}
	if next == t.lowBattPct {
		return t, nil
	}
	t.lowBattPct = next
	mouse := t.mouse
	return t, func() tea.Msg {
		desc := fmt.Sprintf("Low Power Mode threshold set to %d%%", next)
		if mouse == nil {
			return razerAppliedMsg{desc: desc}
		}
		return razerAppliedMsg{desc: desc, err: mouse.SetLowBatteryThreshold(next)}
	}
}

func (t *TUI) setDongleLEDDirect(mode byte) (peripheral.TUIModule, tea.Cmd) {
	if mode == t.dongleLED {
		return t, nil
	}
	t.dongleLED = mode
	mouse := t.mouse
	return t, func() tea.Msg {
		desc := fmt.Sprintf("Dongle LED indicator set to %s", razer.DongleLEDModeName(mode))
		if mouse == nil {
			return razerAppliedMsg{desc: desc}
		}
		return razerAppliedMsg{desc: desc, err: mouse.SetDongleLEDMode(mode)}
	}
}

// --- F1 Sensitivity ---

func (t *TUI) updateSensitivityKey(msg tea.KeyMsg) (peripheral.TUIModule, tea.Cmd) {
	switch msg.String() {
	case "up", "k":
		if t.stageCursor > 0 {
			t.stageCursor--
		} else {
			t.stageCursor = len(t.stages) - 1
		}
	case "down", "j":
		t.stageCursor = (t.stageCursor + 1) % len(t.stages)
	case "left":
		t.stepSelectedDPI(-50)
	case "right":
		t.stepSelectedDPI(50)
	case "shift+left", "[":
		t.stepSelectedDPI(-100)
	case "shift+right", "]":
		t.stepSelectedDPI(100)
	case "pgdown":
		t.stepSelectedDPI(-400)
	case "pgup":
		t.stepSelectedDPI(400)
	case " ":
		t.activeStage = t.stageCursor + 1
		return t, t.saveStagesCmd()
	case "enter":
		return t, t.saveStagesCmd()
	case "+", "=", "a":
		if len(t.stages) < 5 {
			last := t.stages[len(t.stages)-1]
			next := last.X * 2
			if next > t.spec.DPIMax {
				next = t.spec.DPIMax
			}
			t.stages = append(t.stages, razer.DPIPair{X: next, Y: next})
			t.stageCursor = len(t.stages) - 1
			t.dpiDirty = true
			t.statusLine = fmt.Sprintf("Added Stage %d (%d DPI) — press Enter to save", len(t.stages), next)
		}
	case "-", "backspace":
		if len(t.stages) > 1 {
			t.stages = append(t.stages[:t.stageCursor], t.stages[t.stageCursor+1:]...)
			if t.stageCursor >= len(t.stages) {
				t.stageCursor = len(t.stages) - 1
			}
			if t.activeStage > len(t.stages) {
				t.activeStage = len(t.stages)
			}
			t.dpiDirty = true
			t.statusLine = "Removed DPI stage — press Enter to save"
		}
	case "x":
		t.splitXY = !t.splitXY
		if !t.splitXY {
			t.editAxisY = false
			for i := range t.stages {
				t.stages[i].Y = t.stages[i].X
			}
			t.dpiDirty = true
			t.statusLine = "X/Y DPI linked — press Enter to save"
		} else {
			t.statusLine = "Independent X/Y enabled — press y to switch X/Y axis"
		}
	case "y":
		if t.splitXY {
			t.editAxisY = !t.editAxisY
		}
	case "r":
		return t, t.refreshStatusCmd()
	case "1", "2", "3", "4", "5":
		idx := int(msg.String()[0]-'0') - 1
		if idx >= 0 && idx < len(t.stages) {
			t.stageCursor = idx
			t.activeStage = idx + 1
			return t, t.saveStagesCmd()
		}
	}
	return t, nil
}

func (t *TUI) stepSelectedDPI(delta int) {
	if t.stageCursor < 0 || t.stageCursor >= len(t.stages) {
		return
	}
	st := t.stages[t.stageCursor]
	clamp := func(v int) uint16 {
		if v < int(razer.DPIMin) {
			return razer.DPIMin
		}
		if v > int(t.spec.DPIMax) {
			return t.spec.DPIMax
		}
		return uint16(v)
	}
	if !t.splitXY {
		v := clamp(int(st.X) + delta)
		st.X, st.Y = v, v
	} else if t.editAxisY {
		st.Y = clamp(int(st.Y) + delta)
	} else {
		st.X = clamp(int(st.X) + delta)
	}
	t.stages[t.stageCursor] = st
	t.dpiDirty = true
	t.statusLine = "Unsaved DPI edit — press Enter to apply to mouse"
}

func (t *TUI) activeDPI() razer.DPIPair {
	if t.activeStage >= 1 && t.activeStage <= len(t.stages) {
		return t.stages[t.activeStage-1]
	}
	if t.snap.DPI.X > 0 {
		return t.snap.DPI
	}
	return razer.DPIPair{X: 800, Y: 800}
}

func (t *TUI) saveStagesCmd() tea.Cmd {
	mouse := t.mouse
	active := t.activeStage
	stages := append([]razer.DPIPair(nil), t.stages...)
	return func() tea.Msg {
		sel := stages[active-1]
		desc := fmt.Sprintf("Saved %d DPI stages — active Stage %d (%d DPI)", len(stages), active, sel.X)
		if sel.X != sel.Y {
			desc = fmt.Sprintf("Saved %d DPI stages — active Stage %d (%dx%d DPI)", len(stages), active, sel.X, sel.Y)
		}
		if mouse == nil {
			return razerAppliedMsg{desc: desc}
		}
		if err := mouse.SetDPIStages(active, stages); err != nil {
			return razerAppliedMsg{err: err}
		}
		return razerAppliedMsg{desc: desc}
	}
}

// --- F2 Polling & Power ---

func (t *TUI) powerRowCount() int {
	if !t.spec.HasBattery {
		return 1
	}
	if t.spec.HasDongleLED {
		return 4
	}
	return 3
}

func (t *TUI) updatePowerKey(msg tea.KeyMsg) (peripheral.TUIModule, tea.Cmd) {
	rows := t.powerRowCount()
	switch msg.String() {
	case "up", "k":
		if t.powerRow > 0 {
			t.powerRow--
		} else {
			t.powerRow = rows - 1
		}
	case "down", "j":
		t.powerRow = (t.powerRow + 1) % rows
	case "left":
		return t.adjustPowerRow(-1)
	case "right":
		return t.adjustPowerRow(1)
	case "r":
		return t, t.refreshStatusCmd()
	}
	return t, nil
}

func (t *TUI) adjustPowerRow(dir int) (peripheral.TUIModule, tea.Cmd) {
	switch t.powerRow {
	case 0: // Polling rate
		rates := t.spec.PollingRates
		if len(rates) == 0 {
			return t, nil
		}
		curIdx := 0
		for i, hz := range rates {
			if hz == t.pollHz {
				curIdx = i
				break
			}
		}
		nextIdx := curIdx + dir
		if nextIdx < 0 {
			nextIdx = 0
		}
		if nextIdx >= len(rates) {
			nextIdx = len(rates) - 1
		}
		if nextIdx == curIdx {
			return t, nil
		}
		t.pollHz = rates[nextIdx]
		hz := t.pollHz
		mouse := t.mouse
		return t, func() tea.Msg {
			desc := fmt.Sprintf("Polling rate set to %d Hz", hz)
			if mouse == nil {
				return razerAppliedMsg{desc: desc}
			}
			return razerAppliedMsg{desc: desc, err: mouse.SetPollingRate(hz)}
		}

	case 1: // Wireless Power Saving sleep timer (1..15 min)
		next := t.idleMinutes + dir
		if next < 1 {
			next = 1
		}
		if next > 15 {
			next = 15
		}
		if next == t.idleMinutes {
			return t, nil
		}
		t.idleMinutes = next
		secs := uint16(next * 60)
		mouse := t.mouse
		return t, func() tea.Msg {
			desc := fmt.Sprintf("Wireless Power Saving sleep timer set to %d min", next)
			if mouse == nil {
				return razerAppliedMsg{desc: desc}
			}
			return razerAppliedMsg{desc: desc, err: mouse.SetIdleTime(secs)}
		}

	case 2: // Low Power Mode battery threshold (5..100%, step 5%)
		next := t.lowBattPct + dir*5
		if next < 5 {
			next = 5
		}
		if next > 100 {
			next = 100
		}
		if next == t.lowBattPct {
			return t, nil
		}
		t.lowBattPct = next
		mouse := t.mouse
		return t, func() tea.Msg {
			desc := fmt.Sprintf("Low Power Mode threshold set to %d%%", next)
			if mouse == nil {
				return razerAppliedMsg{desc: desc}
			}
			return razerAppliedMsg{desc: desc, err: mouse.SetLowBatteryThreshold(next)}
		}

	case 3: // HyperPolling dongle indicator LED (1..3)
		next := int(t.dongleLED) + dir
		if next < 1 {
			next = 3
		}
		if next > 3 {
			next = 1
		}
		t.dongleLED = byte(next)
		mode := t.dongleLED
		mouse := t.mouse
		return t, func() tea.Msg {
			desc := fmt.Sprintf("Dongle LED indicator set to %s", razer.DongleLEDModeName(mode))
			if mouse == nil {
				return razerAppliedMsg{desc: desc}
			}
			return razerAppliedMsg{desc: desc, err: mouse.SetDongleLEDMode(mode)}
		}
	}
	return t, nil
}

// --- F3 Buttons & Hypershift ---

func (t *TUI) updateHypershiftKey(msg tea.KeyMsg) (peripheral.TUIModule, tea.Cmd) {
	btns := t.spec.Buttons
	if len(btns) == 0 {
		return t, nil
	}
	switch msg.String() {
	case "1":
		t.hsLayer = false
	case "2":
		t.hsLayer = true
	case "l":
		t.hsLayer = !t.hsLayer
	case "up", "k":
		if t.btnCursor > 0 {
			t.btnCursor--
		} else {
			t.btnCursor = len(btns) - 1
		}
	case "down", "j":
		t.btnCursor = (t.btnCursor + 1) % len(btns)
	case "s":
		btn := btns[t.btnCursor]
		if btn.Code == 0x01 {
			t.errLine = "Cannot assign Hypershift to Left Click"
			return t, nil
		}
		// Toggle Hypershift activator on Normal layer.
		t.hsLayer = false
		if t.normalBtns[btn.Code].IsHypershift() {
			return t, t.writeButtonCmd(btn, false, btn.Default)
		}
		return t, t.writeButtonCmd(btn, false, razer.HypershiftFn())
	case "e", "enter":
		t.editingAction = true
		t.actionInput = ""
		t.errLine = ""
		t.statusLine = fmt.Sprintf("Type new action for %s (e.g. hypershift, ctrl+c, vol-up, clutch:400, off)", btns[t.btnCursor].Label)
	case "r":
		btn := btns[t.btnCursor]
		return t, t.writeButtonCmd(btn, t.hsLayer, btn.Default)
	case "R":
		if t.mouse != nil && !t.btnsLoading {
			t.btnsLoading = true
			t.statusLine = "Reloading button & Hypershift bindings..."
			return t, t.readButtonsCmd()
		}
	}
	return t, nil
}

func (t *TUI) handleActionInput(msg tea.KeyMsg) (peripheral.TUIModule, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		t.editingAction = false
		t.actionInput = ""
		t.statusLine = "Edit cancelled"
		return t, nil
	case tea.KeyEnter:
		raw := strings.TrimSpace(t.actionInput)
		t.editingAction = false
		t.actionInput = ""
		if raw == "" {
			return t, nil
		}
		btn := t.spec.Buttons[t.btnCursor]
		fn, err := razer.ParseButtonAction(raw, btn.Default)
		if err != nil {
			t.errLine = err.Error()
			return t, nil
		}
		if t.hsLayer && fn.IsHypershift() {
			t.errLine = "Assign Hypershift on the Normal layer [1] instead"
			return t, nil
		}
		if !t.hsLayer && btn.Code == 0x01 && (fn.IsHypershift() || fn[0] == 0x00) {
			t.errLine = "Refusing to disable or Hypershift-lock Left Click"
			return t, nil
		}
		return t, t.writeButtonCmd(btn, t.hsLayer, fn)
	case tea.KeyBackspace:
		r := []rune(t.actionInput)
		if len(r) > 0 {
			t.actionInput = string(r[:len(r)-1])
		}
	case tea.KeySpace:
		if len(t.actionInput) < 28 {
			t.actionInput += " "
		}
	case tea.KeyRunes:
		for _, ch := range msg.Runes {
			if ch >= 0x20 && ch <= 0x7E && len(t.actionInput) < 28 {
				t.actionInput += string(ch)
			}
		}
	}
	return t, nil
}

func (t *TUI) writeButtonCmd(btn razer.PhysicalButton, hs bool, fn razer.ButtonFunction) tea.Cmd {
	mouse := t.mouse
	layerName := "Normal"
	if hs {
		layerName = "Hypershift"
	}
	desc := fmt.Sprintf("%s (%s) -> %s", btn.Label, layerName, fn.Describe())
	return func() tea.Msg {
		if mouse == nil {
			return razerButtonSavedMsg{code: btn.Code, hypershift: hs, fn: fn, desc: desc}
		}
		err := mouse.SetButton(btn.Code, hs, fn)
		return razerButtonSavedMsg{code: btn.Code, hypershift: hs, fn: fn, desc: desc, err: err}
	}
}

func (t *TUI) readButtonsCmd() tea.Cmd {
	mouse := t.mouse
	return func() tea.Msg {
		if mouse == nil {
			return razerButtonsLoadedMsg{}
		}
		norm, err := mouse.AllButtons(false)
		if err != nil {
			return razerButtonsLoadedMsg{err: err}
		}
		hs, err := mouse.AllButtons(true)
		if err != nil {
			return razerButtonsLoadedMsg{normal: norm, err: err}
		}
		return razerButtonsLoadedMsg{normal: norm, hypershift: hs}
	}
}

func (t *TUI) refreshStatusCmd() tea.Cmd {
	mouse := t.mouse
	return func() tea.Msg {
		if mouse == nil {
			return razerStatusLoadedMsg{snap: t.snap}
		}
		snap, err := mouse.QueryStatus()
		return razerStatusLoadedMsg{snap: snap, err: err}
	}
}

func (t *TUI) hypershiftActivatorName() string {
	for _, b := range t.spec.Buttons {
		if t.normalBtns[b.Code].IsHypershift() {
			return b.Label
		}
	}
	return ""
}

// --- Views ---

func (t *TUI) ViewTab(tabIdx int, b *strings.Builder) {
	switch tabIdx {
	case tabSensitivity:
		t.renderSensitivityTab(b)
	case tabPower:
		t.renderPowerTab(b)
	case tabHypershift:
		t.renderHypershiftTab(b)
	}
}

func (t *TUI) renderSensitivityTab(b *strings.Builder) {
	dpi := t.activeDPI()
	badge := rzGood.Render(fmt.Sprintf("%d DPI (Stage %d/%d)", dpi.X, t.activeStage, len(t.stages)))
	if dpi.X != dpi.Y {
		badge = rzGood.Render(fmt.Sprintf("%dx%d DPI (Stage %d/%d)", dpi.X, dpi.Y, t.activeStage, len(t.stages)))
	}
	linkBadge := rzMeta.Render("X/Y Linked")
	if t.splitXY {
		axis := "X"
		if t.editAxisY {
			axis = "Y"
		}
		linkBadge = rzWarn.Render("X/Y Split (editing " + axis + ")")
	}
	b.WriteString(rzTitle.Render("Sensitivity Settings") + "  " + badge + "  " + linkBadge + "\n\n")

	// Scale bar nicely against max(6400, highest configured stage) so typical FPS
	// ranges (400-3200 DPI) remain visually distinct.
	barMax := uint16(6400)
	for _, st := range t.stages {
		if st.X > barMax {
			barMax = st.X
		}
		if st.Y > barMax {
			barMax = st.Y
		}
	}

	b.WriteString(rzMeta.Render("  DPI Stages (stored in mouse onboard memory):") + "\n\n")
	for i, st := range t.stages {
		cursor := "  "
		stageStyle := rzMeta
		if i == t.stageCursor {
			cursor = rzCur.Render("▸ ")
			stageStyle = rzTitle
		}
		dot := rzDim.Render("○")
		if i+1 == t.activeStage {
			dot = rzGood.Render("●")
		}
		barVal := st.X
		if t.splitXY && t.editAxisY {
			barVal = st.Y
		}
		bar := renderMiniBar(int(barVal), int(barMax), 24, "#38BDF8")
		valStr := fmt.Sprintf("%5d DPI", st.X)
		if t.splitXY {
			valStr = fmt.Sprintf("%5d x %-5d", st.X, st.Y)
		}
		activeTag := ""
		if i+1 == t.activeStage {
			activeTag = "  " + rzGood.Render("ACTIVE")
		}
		b.WriteString(fmt.Sprintf("  %s%s %s  [%s] %s%s\n",
			cursor,
			dot,
			stageStyle.Render(fmt.Sprintf("Stage %d", i+1)),
			bar,
			rzTitle.Render(valStr),
			activeTag,
		))
	}

	b.WriteString("\n")
	dirtyNote := rzMeta.Render("  Stages synced with mouse onboard memory (100 - 30,000 DPI).")
	if t.dpiDirty {
		dirtyNote = rzWarn.Render("  Modified locally — press Enter to save stages to mouse.")
	}
	b.WriteString(dirtyNote + "\n")
	b.WriteString(rzDim.Render("  [1-5] activate stage  •  [+/-] add/remove stage  •  [x] X/Y split  •  [r] reload") + "\n")
}

func (t *TUI) renderPowerTab(b *strings.Builder) {
	if !t.spec.HasBattery {
		b.WriteString(rzTitle.Render("Polling Rate") + "  " + rzGood.Render(fmt.Sprintf("%d Hz", t.pollHz)) + "  " +
			rzMeta.Render(t.snap.Transport) + "\n\n")
	} else {
		battLabel := fmt.Sprintf("Battery %d%%", t.snap.Battery.Percent)
		if t.snap.Battery.Charging {
			battLabel += " (Charging)"
		}
		battStyle := rzGood
		if t.snap.Battery.Percent > 0 && t.snap.Battery.Percent <= t.lowBattPct {
			battStyle = rzWarn
		}
		b.WriteString(rzTitle.Render("Polling & Power") + "  " + battStyle.Render(battLabel) + "  " +
			rzMeta.Render(t.snap.Transport) + "\n\n")
	}

	// Row 0: Polling Rate chips
	cur0 := "  "
	lbl0 := rzLbl
	if t.powerRow == 0 {
		cur0 = rzCur.Render("▸ ")
		lbl0 = rzLblF
	}
	var rateChips []string
	for _, hz := range t.spec.PollingRates {
		text := fmt.Sprintf("%dHz", hz)
		if hz >= 1000 && hz%1000 == 0 {
			text = fmt.Sprintf("%dkHz", hz/1000)
		}
		if hz == t.pollHz {
			rateChips = append(rateChips, rzChipA.Render(text))
		} else {
			rateChips = append(rateChips, rzChip.Render(text))
		}
	}
	b.WriteString(fmt.Sprintf("%s%s %s\n\n", cur0, lbl0.Render("Polling Rate"), strings.Join(rateChips, " ")))

	if !t.spec.HasBattery {
		b.WriteString(rzDim.Render("  1000 Hz is standard; 2000-8000 Hz lowers click/motion latency over USB.") + "\n")
		b.WriteString(rzDim.Render("  Wired-only mouse: wireless sleep and low-power settings do not apply.") + "\n")
		return
	}

	// Row 1: Wireless Power Saving (Sleep Timer)
	b.WriteString(renderPowerSlider("Wireless Sleep", t.idleMinutes, 1, 15, fmt.Sprintf("%d min", t.idleMinutes), t.powerRow == 1, "#38BDF8") + "\n")
	b.WriteString(rzDim.Render("                   Mouse enters low-power sleep after inactivity (1-15 min).") + "\n\n")

	// Row 2: Low Power Mode threshold
	b.WriteString(renderPowerSlider("Low Power Mode", t.lowBattPct, 5, 100, fmt.Sprintf("%d%%", t.lowBattPct), t.powerRow == 2, "#F59E0B") + "\n")
	b.WriteString(rzDim.Render("                   Battery threshold for power-saving mode (active at <=1000 Hz).") + "\n")

	// Row 3: Dongle LED mode (HyperPolling dongle only)
	if t.spec.HasDongleLED {
		b.WriteByte('\n')
		cur3 := "  "
		lbl3 := rzLbl
		if t.powerRow == 3 {
			cur3 = rzCur.Render("▸ ")
			lbl3 = rzLblF
		}
		var ledChips []string
		for mode := byte(1); mode <= 3; mode++ {
			name := razer.DongleLEDModeName(mode)
			if mode == t.dongleLED {
				ledChips = append(ledChips, rzChipA.Render(name))
			} else {
				ledChips = append(ledChips, rzChip.Render(name))
			}
		}
		b.WriteString(fmt.Sprintf("%s%s %s\n", cur3, lbl3.Render("Dongle LED"), strings.Join(ledChips, " ")))
	}
}

func (t *TUI) renderHypershiftTab(b *strings.Builder) {
	actName := t.hypershiftActivatorName()
	actBadge := rzDim.Render("Activator: None (press s on a button)")
	if actName != "" {
		actBadge = rzHS.Render("Activator: " + actName)
	}
	b.WriteString(rzTitle.Render("Buttons & Hypershift") + "  " + actBadge + "\n\n")

	normChip := rzChip.Render("[1] Normal Layer")
	hsChip := rzChip.Render("[2] Hypershift Layer")
	if !t.hsLayer {
		normChip = rzChipA.Render("[1] Normal Layer")
	} else {
		hsChip = rzChipA.Render("[2] Hypershift Layer")
	}
	b.WriteString("  " + normChip + "  " + hsChip + "\n\n")

	activeMap := t.normalBtns
	if t.hsLayer {
		activeMap = t.hsBtns
	}

	for i, btn := range t.spec.Buttons {
		cursor := "  "
		lblStyle := rzMeta
		if i == t.btnCursor {
			cursor = rzCur.Render("▸ ")
			lblStyle = rzTitle
		}
		fn := activeMap[btn.Code]
		desc := fn.Describe()
		valStyle := rzMeta
		if fn.IsHypershift() {
			valStyle = rzHS
		} else if fn != btn.Default {
			valStyle = rzGood
		}
		tag := ""
		if fn == btn.Default {
			tag = rzDim.Render("  (default)")
		}
		b.WriteString(fmt.Sprintf("  %s%-16s  →  %s%s\n",
			cursor,
			lblStyle.Render(fmt.Sprintf("%-16s", btn.Label)),
			valStyle.Render(fmt.Sprintf("%-18s", desc)),
			tag,
		))
	}

	b.WriteByte('\n')
	if t.editingAction {
		btn := t.spec.Buttons[t.btnCursor]
		b.WriteString(fmt.Sprintf("  Assign %s: %s\n", rzTitle.Render(btn.Label), rzEdit.Render(t.actionInput+"█")))
	} else {
		b.WriteString(rzDim.Render("  Hold your Hypershift activator button to trigger Hypershift Layer [2] actions.") + "\n")
	}
}

func (t *TUI) HelpForTab(tabIdx int) (string, []peripheral.HelpRow) {
	switch tabIdx {
	case tabSensitivity:
		return "F1 Sensitivity Settings", []peripheral.HelpRow{
			{Heading: "Controls"},
			{Key: "↑ / ↓", Desc: "Select a DPI stage (1 to 5)"},
			{Key: "← / →", Desc: "Adjust selected stage by ±50 DPI"},
			{Key: "[ / ]  or  PgUp/Dn", Desc: "Step by ±100 DPI or ±400 DPI"},
			{Key: "Space  or  1 - 5", Desc: "Activate stage immediately on the mouse"},
			{Key: "+ / -", Desc: "Add or remove DPI stages (1 to 5 total)"},
			{Key: "x  /  y", Desc: "Toggle independent X/Y DPI and switch edited axis"},
			{Key: "Enter  /  r", Desc: "Save stages to mouse onboard memory / reload"},
		}
	case tabPower:
		if !t.spec.HasBattery {
			return "F2 Polling Rate", []peripheral.HelpRow{
				{Heading: "Controls"},
				{Key: "← / →", Desc: "Select USB polling rate (125 - 8000 Hz) and apply"},
				{Key: "r", Desc: "Refresh live polling rate & DPI from mouse"},
				{},
				{Heading: "Notes"},
				{Desc: "Higher polling rates (2000-8000 Hz) reduce input latency over USB."},
				{Desc: "Changes write directly to mouse onboard memory."},
			}
		}
		return "F2 Polling & Power", []peripheral.HelpRow{
			{Heading: "Controls"},
			{Key: "↑ / ↓", Desc: "Select Polling Rate, Wireless Sleep, Low Power, or LED"},
			{Key: "← / →", Desc: "Change value and write immediately to the mouse"},
			{Key: "r", Desc: "Refresh live battery level and charging status"},
			{},
			{Heading: "Power Notes"},
			{Desc: "Wireless Sleep puts the mouse to sleep after 1-15 min of idle time."},
			{Desc: "Low Power Mode activates below your battery % threshold at <=1000 Hz."},
		}
	case tabHypershift:
		return "F3 Buttons & Hypershift", []peripheral.HelpRow{
			{Heading: "Controls"},
			{Key: "1 / 2  or  l", Desc: "Switch between Normal Layer and Hypershift Layer"},
			{Key: "↑ / ↓", Desc: "Select a physical mouse button"},
			{Key: "s", Desc: "Toggle selected button as the Hypershift activator"},
			{Key: "e  or  Enter", Desc: "Type a custom action (writes directly to mouse)"},
			{Key: "r  /  R", Desc: "Reset selected button to default / reload all buttons"},
			{},
			{Heading: "Action Examples"},
			{Key: "hypershift / off", Desc: "Hypershift activator or disable button"},
			{Key: "ctrl+c / alt+tab", Desc: "Any keyboard key or modifier combo (e.g. f5, space)"},
			{Key: "dpi-up / clutch:400", Desc: "DPI cycle/up/down, dpi-stage:1..5, sensitivity clutch"},
			{Key: "play / vol-up / mute", Desc: "Media playback and volume controls"},
		}
	default:
		return "DeathAdder V3 Pro", nil
	}
}

func renderMiniBar(val, maxVal, width int, hex string) string {
	if maxVal <= 0 {
		maxVal = 1
	}
	filled := (val*width + maxVal/2) / maxVal
	if filled < 0 {
		filled = 0
	}
	if filled > width {
		filled = width
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color(hex)).Render(strings.Repeat("█", filled)) +
		lipgloss.NewStyle().Foreground(lipgloss.Color("#374151")).Render(strings.Repeat("░", width-filled))
}

func renderPowerSlider(label string, val, minVal, maxVal int, valText string, focused bool, hex string) string {
	cursor := "  "
	lblStyle := rzLbl
	if focused {
		cursor = rzCur.Render("▸ ")
		lblStyle = rzLblF
	}
	bar := renderMiniBar(val-minVal, maxVal-minVal, 26, hex)
	return fmt.Sprintf("%s%s [%s] %s", cursor, lblStyle.Render(label), bar, rzVal.Render(valText))
}
