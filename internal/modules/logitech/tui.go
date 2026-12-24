package logimod

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/sourcekris/ggez/internal/logitech"
	"github.com/sourcekris/ggez/internal/peripheral"
)

const (
	tabLogiPointer = iota
	tabLogiButtons
	logiTabCount
)

type logiRefreshedMsg struct {
	snap logitech.StatusSnapshot
	err  error
}

type logiAppliedMsg struct {
	desc     string
	dpi      uint16
	friendly string
	controls []logitech.ControlInfo
	wheel    *logitech.HiResWheelStatus
	err      error
}

// TUI is the self-contained Bubble Tea peripheral module for Logitech HID++ 2.0+ devices.
type TUI struct {
	dev  *logitech.Device
	snap logitech.StatusSnapshot
	tab  int

	// F1 Pointer & Device state
	dpi         uint16
	presets     []uint16
	friendly    string
	editingName bool
	nameInput   string
	wheel       logitech.HiResWheelStatus

	// F2 Buttons state
	controls  []logitech.ControlInfo // physical controls only (excluding virtual)
	allCtrls  []logitech.ControlInfo // full list for group-mask target lookup
	btnCursor int

	statusLine string
	errLine    string
}

var (
	lgTitle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#F9FAFB"))
	lgMeta  = lipgloss.NewStyle().Foreground(lipgloss.Color("#9CA3AF"))
	lgDim   = lipgloss.NewStyle().Foreground(lipgloss.Color("#6B7280"))
	lgGood  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#34D399"))
	lgWarn  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#FBBF24"))
	lgCur   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#38BDF8"))
	lgChipA = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#111827")).Background(lipgloss.Color("#34D399")).Padding(0, 1)
	lgChip  = lipgloss.NewStyle().Foreground(lipgloss.Color("#D1D5DB")).Background(lipgloss.Color("#1F2937")).Padding(0, 1)
	lgEdit  = lipgloss.NewStyle().Foreground(lipgloss.Color("#F9FAFB")).Background(lipgloss.Color("#1E3A8A")).Padding(0, 1)
)

// NewTUI builds a Logitech HID++ 2.0 TUI module initialized from snap.
func NewTUI(dev *logitech.Device, snap logitech.StatusSnapshot) *TUI {
	t := &TUI{
		dev:  dev,
		snap: snap,
	}
	t.applySnapshot(snap)
	return t
}

func (t *TUI) applySnapshot(snap logitech.StatusSnapshot) {
	t.snap = snap
	if snap.CurrentDPI > 0 {
		t.dpi = snap.CurrentDPI
	} else if t.dpi == 0 {
		t.dpi = 1000
	}
	t.friendly = snap.FriendlyName
	t.wheel = snap.HiResWheel
	t.allCtrls = snap.Controls
	t.controls = nil
	for _, c := range snap.Controls {
		if !c.IsVirtual() {
			t.controls = append(t.controls, c)
		}
	}
	if t.btnCursor >= len(t.controls) && len(t.controls) > 0 {
		t.btnCursor = len(t.controls) - 1
	}

	// Build up to 6 clean DPI presets within this sensor's actual range.
	if snap.DPICaps.Supported {
		candidates := []uint16{400, 800, 1000, 1600, 2400, 3200, 4000}
		seen := make(map[uint16]bool)
		t.presets = nil
		for _, v := range candidates {
			snapped := snap.DPICaps.ClampAndSnap(v)
			if !seen[snapped] && len(t.presets) < 6 {
				seen[snapped] = true
				t.presets = append(t.presets, snapped)
			}
		}
	}
}

func (t *TUI) ID() string { return ModuleID }

func (t *TUI) Kind() peripheral.Kind {
	if t.snap.DeviceType == 0 {
		return peripheral.KindKeyboard
	}
	return peripheral.KindMouse
}

func (t *TUI) DisplayName() string {
	if t.snap.ShortName != "" {
		return t.snap.ShortName
	}
	if t.snap.ModelName != "" {
		return t.snap.ModelName
	}
	return "Logitech Mouse"
}

func (t *TUI) MetaLine() string {
	if t.snap.Battery.Supported {
		return fmt.Sprintf("HID++ %d.%d • Batt %d%%", t.snap.ProtoMajor, t.snap.ProtoMinor, t.snap.Battery.Percent)
	}
	return fmt.Sprintf("HID++ %d.%d • Slot %d", t.snap.ProtoMajor, t.snap.ProtoMinor, t.snap.Slot)
}

func (t *TUI) Tabs() []peripheral.TabDef {
	tabs := []peripheral.TabDef{
		{Key: "F1", Name: "Pointer", Label: "F1 Pointer & Device", About: "Sensor DPI slider, presets, battery & device friendly name"},
	}
	if len(t.controls) > 0 {
		tabs = append(tabs, peripheral.TabDef{
			Key: "F2", Name: "Buttons", Label: "F2 Buttons", About: "Hardware-native button remapping (zero background daemon)",
		})
	}
	return tabs
}

func (t *TUI) SidebarStatus() []peripheral.StatusItem {
	dpiStr := "n/a"
	if t.snap.DPICaps.Supported {
		dpiStr = fmt.Sprintf("%d", t.dpi)
	}
	battStr, battTone := "n/a", peripheral.ToneDim
	if t.snap.Battery.Supported {
		battStr = fmt.Sprintf("%d%% %s", t.snap.Battery.Percent, t.snap.Battery.Level)
		battTone = peripheral.ToneActive
		if t.snap.Battery.Level == "Low" || t.snap.Battery.Level == "Critical" {
			battTone = peripheral.ToneDefault
		}
	}
	customCount := 0
	for _, c := range t.controls {
		if c.IsCustomRemapped() {
			customCount++
		}
	}
	remapStr, remapTone := "Default", peripheral.ToneDefault
	if customCount > 0 {
		remapStr = fmt.Sprintf("%d Custom", customCount)
		remapTone = peripheral.ToneActive
	}
	linkStr := fmt.Sprintf("Slot %d", t.snap.Slot)
	if strings.Contains(strings.ToLower(t.snap.ReceiverName), "bolt") {
		linkStr = fmt.Sprintf("Bolt #%d", t.snap.Slot)
	}
	return []peripheral.StatusItem{
		{Label: "DPI:  ", Value: dpiStr, Tone: peripheral.ToneActive},
		{Label: "Batt: ", Value: battStr, Tone: battTone},
		{Label: "Link: ", Value: linkStr, Tone: peripheral.ToneDefault},
		{Label: "Btns: ", Value: remapStr, Tone: remapTone},
	}
}

func (t *TUI) shortReceiver() string {
	r := strings.TrimSuffix(t.snap.ReceiverName, " Receiver")
	if r == "" {
		r = "HID++"
	}
	return fmt.Sprintf("%s #%d", r, t.snap.Slot)
}

func (t *TUI) OverviewLines() []string {
	fw := t.snap.Firmware
	if fw == "" {
		fw = "unknown"
	}
	line1 := fmt.Sprintf("Device:     %s • FW %s • %s",
		t.DisplayName(), fw, t.shortReceiver())

	dpiDesc := "Fixed DPI"
	if t.snap.DPICaps.Supported {
		if t.snap.DPICaps.Step > 0 {
			dpiDesc = fmt.Sprintf("%d DPI (%d-%d, step %d)", t.dpi, t.snap.DPICaps.Min, t.snap.DPICaps.Max, t.snap.DPICaps.Step)
		} else {
			dpiDesc = fmt.Sprintf("%d DPI", t.dpi)
		}
	}
	line2 := fmt.Sprintf("Sensor:     %s • HID++ %d.%d (%d features)",
		dpiDesc, t.snap.ProtoMajor, t.snap.ProtoMinor, t.snap.FeatureCount)

	battDesc := "Battery n/a"
	if t.snap.Battery.Supported {
		cell := "AA"
		if t.snap.Battery.Rechargeable {
			cell = t.snap.Battery.StatusText
		}
		battDesc = fmt.Sprintf("Battery %d%% (%s, %s)", t.snap.Battery.Percent, t.snap.Battery.Level, cell)
	}
	nameDesc := ""
	if t.snap.CanFriendlyName && t.friendly != "" {
		nameDesc = fmt.Sprintf(" • Name: %q", t.friendly)
	}
	line3 := fmt.Sprintf("Power:      %s%s", battDesc, nameDesc)
	return []string{line1, line2, line3}
}

func (t *TUI) ActiveTab() int { return t.tab }

func (t *TUI) SetTab(idx int) (peripheral.TUIModule, tea.Cmd) {
	maxIdx := len(t.Tabs()) - 1
	if idx < 0 {
		idx = 0
	}
	if idx > maxIdx {
		idx = maxIdx
	}
	if idx != t.tab {
		t.tab = idx
		t.editingName = false
		t.statusLine = ""
		t.errLine = ""
	}
	return t, nil
}

func (t *TUI) CapturesInput() bool { return t.editingName }
func (t *TUI) Init() tea.Cmd       { return nil }

func (t *TUI) Footer() (string, string, string) {
	var hint string
	switch t.tab {
	case tabLogiPointer:
		if t.editingName {
			hint = " Type friendly name • Backspace delete • Enter save to mouse • Esc cancel"
		} else {
			hint = " ←/→ ±100 DPI • 1-6 presets • e rename • R reset name • r refresh • h help"
		}
	case tabLogiButtons:
		hint = " ↑/↓ button • ←/→ or Space cycle remap • r reset default • R reload • h help"
	}
	return t.statusLine, t.errLine, hint
}

func (t *TUI) Update(msg tea.Msg) (peripheral.TUIModule, tea.Cmd) {
	switch msg := msg.(type) {
	case logiRefreshedMsg:
		if msg.err != nil {
			t.errLine = msg.err.Error()
			return t, nil
		}
		t.errLine = ""
		t.applySnapshot(msg.snap)
		t.statusLine = fmt.Sprintf("Refreshed from mouse (Battery %d%%, %d DPI)", msg.snap.Battery.Percent, t.dpi)
		return t, nil

	case logiAppliedMsg:
		if msg.err != nil {
			t.errLine = msg.err.Error()
			return t, nil
		}
		t.errLine = ""
		if msg.dpi > 0 {
			t.dpi = msg.dpi
		}
		if msg.friendly != "" {
			t.friendly = msg.friendly
		}
		if msg.controls != nil {
			t.allCtrls = msg.controls
			t.controls = nil
			for _, c := range msg.controls {
				if !c.IsVirtual() {
					t.controls = append(t.controls, c)
				}
			}
		}
		if msg.wheel != nil {
			t.wheel = *msg.wheel
		}
		t.statusLine = msg.desc
		return t, nil

	case tea.MouseMsg:
		return t.handleMouse(msg)

	case tea.KeyMsg:
		if t.editingName {
			return t.handleNameInput(msg)
		}
		switch t.tab {
		case tabLogiPointer:
			return t.updatePointerKey(msg)
		case tabLogiButtons:
			return t.updateButtonsKey(msg)
		}
	}
	return t, nil
}

func (t *TUI) handleMouse(msg tea.MouseMsg) (peripheral.TUIModule, tea.Cmd) {
	if t.tab == tabLogiPointer && t.snap.DPICaps.Supported {
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			return t.applyDPI(t.snap.DPICaps.NextStep(t.dpi, 1))
		case tea.MouseButtonWheelDown:
			return t.applyDPI(t.snap.DPICaps.NextStep(t.dpi, -1))
		}
	}
	isPress := msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft
	isRight := msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonRight
	isDrag := msg.Action == tea.MouseActionMotion && msg.Button == tea.MouseButtonLeft
	if !isPress && !isRight && !isDrag {
		return t, nil
	}

	switch t.tab {
	case tabLogiPointer:
		if t.editingName {
			return t, nil
		}
		y := 2
		if t.snap.DPICaps.Supported {
			// Line 2: "  ▸ Sensor DPI  [" -> bar starts at x=17, width=30 (x in 17..46).
			if msg.Y == y && (isPress || isDrag) && msg.X >= 17 && msg.X < 47 {
				caps := t.snap.DPICaps
				frac := float64(msg.X-17) / 29.0
				raw := int(caps.Min) + int(frac*float64(caps.Max-caps.Min)+0.5)
				return t.applyDPI(caps.ClampAndSnap(uint16(raw)))
			}
			y += 2
			if t.snap.DPICaps.Step > 0 {
				y++ // range subtitle line
			}
			if len(t.presets) > 0 {
				// Preset chips row: "  Presets: " = 11 cols.
				if isPress && msg.Y == y && msg.X >= 11 {
					x := 11
					for i, v := range t.presets {
						w := len(fmt.Sprintf("[%d] %d", i+1, v)) + 2
						if msg.X >= x && msg.X < x+w {
							return t.applyDPI(v)
						}
						x += w + 1
					}
				}
				y += 2
			}
		}
		if t.wheel.Supported {
			if isPress && msg.Y == y {
				return t.updatePointerKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'i'}})
			}
			y += 2
		}
		if t.snap.CanFriendlyName && isPress && msg.Y == y {
			return t.updatePointerKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
		}

	case tabLogiButtons:
		if !isPress && !isRight {
			return t, nil
		}
		idx := msg.Y - 2
		if idx >= 0 && idx < len(t.controls) {
			wasSel := t.btnCursor == idx
			t.btnCursor = idx
			if isRight {
				return t.cycleButtonTarget(-1)
			}
			if wasSel || msg.X >= 20 {
				return t.cycleButtonTarget(1)
			}
		}
	}
	return t, nil
}

func (t *TUI) updatePointerKey(msg tea.KeyMsg) (peripheral.TUIModule, tea.Cmd) {
	switch msg.String() {
	case "left":
		if t.snap.DPICaps.Supported {
			return t.applyDPI(t.snap.DPICaps.NextStep(t.dpi, -1))
		}
	case "right":
		if t.snap.DPICaps.Supported {
			return t.applyDPI(t.snap.DPICaps.NextStep(t.dpi, 1))
		}
	case "pgdown", "[":
		if t.snap.DPICaps.Supported {
			return t.applyDPI(t.snap.DPICaps.ClampAndSnap(uint16(max(int(t.snap.DPICaps.Min), int(t.dpi)-400))))
		}
	case "pgup", "]":
		if t.snap.DPICaps.Supported {
			return t.applyDPI(t.snap.DPICaps.ClampAndSnap(uint16(min(int(t.snap.DPICaps.Max), int(t.dpi)+400))))
		}
	case "0":
		if t.snap.DPICaps.Supported && t.snap.DefaultDPI > 0 {
			return t.applyDPI(t.snap.DefaultDPI)
		}
	case "1", "2", "3", "4", "5", "6":
		idx := int(msg.String()[0] - '1')
		if idx >= 0 && idx < len(t.presets) {
			return t.applyDPI(t.presets[idx])
		}
	case "i":
		if t.wheel.Supported {
			nextWheel := t.wheel
			nextWheel.Invert = !nextWheel.Invert
			dev := t.dev
			return t, func() tea.Msg {
				desc := fmt.Sprintf("Scroll direction invert: %v", nextWheel.Invert)
				if dev == nil {
					return logiAppliedMsg{desc: desc, wheel: &nextWheel}
				}
				return logiAppliedMsg{desc: desc, wheel: &nextWheel, err: dev.SetHiResWheel(nextWheel.HiRes, nextWheel.Invert)}
			}
		}
	case "e":
		if t.snap.CanFriendlyName {
			t.editingName = true
			t.nameInput = t.friendly
			t.errLine = ""
			t.statusLine = fmt.Sprintf("Edit friendly name (max %d chars, Enter to save, Esc to cancel)", t.snap.FriendlyMaxLen)
		}
	case "R":
		if t.snap.CanFriendlyName {
			dev := t.dev
			return t, func() tea.Msg {
				if dev == nil {
					return logiAppliedMsg{desc: "Reset friendly name to default", friendly: "Logi M650 L B"}
				}
				if err := dev.ResetFriendlyName(); err != nil {
					return logiAppliedMsg{err: err}
				}
				fn, _, _ := dev.FriendlyName()
				return logiAppliedMsg{desc: fmt.Sprintf("Reset friendly name to %q", fn), friendly: fn}
			}
		}
	case "r":
		return t, t.refreshCmd()
	}
	return t, nil
}

func (t *TUI) handleNameInput(msg tea.KeyMsg) (peripheral.TUIModule, tea.Cmd) {
	maxLen := t.snap.FriendlyMaxLen
	if maxLen <= 0 {
		maxLen = 18
	}
	switch msg.Type {
	case tea.KeyEsc:
		t.editingName = false
		t.statusLine = "Rename cancelled"
		return t, nil
	case tea.KeyEnter:
		val := strings.TrimSpace(t.nameInput)
		t.editingName = false
		if val == "" {
			t.statusLine = "Rename cancelled"
			return t, nil
		}
		dev := t.dev
		return t, func() tea.Msg {
			desc := fmt.Sprintf("Saved persistent friendly name %q", val)
			if dev == nil {
				return logiAppliedMsg{desc: desc, friendly: val}
			}
			if err := dev.SetFriendlyName(val); err != nil {
				return logiAppliedMsg{err: err}
			}
			fn, _, _ := dev.FriendlyName()
			if fn == "" {
				fn = val
			}
			return logiAppliedMsg{desc: fmt.Sprintf("Saved persistent friendly name %q", fn), friendly: fn}
		}
	case tea.KeyBackspace:
		r := []rune(t.nameInput)
		if len(r) > 0 {
			t.nameInput = string(r[:len(r)-1])
		}
	case tea.KeySpace:
		if len(t.nameInput) < maxLen {
			t.nameInput += " "
		}
	case tea.KeyRunes:
		for _, ch := range msg.Runes {
			if ch >= 0x20 && ch <= 0x7E && len(t.nameInput) < maxLen {
				t.nameInput += string(ch)
			}
		}
	}
	return t, nil
}

func (t *TUI) applyDPI(target uint16) (peripheral.TUIModule, tea.Cmd) {
	if target == t.dpi {
		return t, nil
	}
	t.dpi = target
	dev := t.dev
	return t, func() tea.Msg {
		desc := fmt.Sprintf("Sensor DPI set to %d", target)
		if dev == nil {
			return logiAppliedMsg{desc: desc, dpi: target}
		}
		return logiAppliedMsg{desc: desc, dpi: target, err: dev.SetDPI(target)}
	}
}

func (t *TUI) updateButtonsKey(msg tea.KeyMsg) (peripheral.TUIModule, tea.Cmd) {
	if len(t.controls) == 0 {
		return t, nil
	}
	switch msg.String() {
	case "up", "k":
		if t.btnCursor > 0 {
			t.btnCursor--
		} else {
			t.btnCursor = len(t.controls) - 1
		}
	case "down", "j":
		t.btnCursor = (t.btnCursor + 1) % len(t.controls)
	case "left":
		return t.cycleButtonTarget(-1)
	case "right", " ", "enter":
		return t.cycleButtonTarget(1)
	case "r":
		c := t.controls[t.btnCursor]
		if !c.IsRemappable() {
			t.errLine = logitech.CIDName(c.CID) + " is fixed on this mouse"
			return t, nil
		}
		return t.remapButton(c.CID, c.CID)
	case "R":
		return t, t.refreshCmd()
	}
	return t, nil
}

func (t *TUI) cycleButtonTarget(dir int) (peripheral.TUIModule, tea.Cmd) {
	c := t.controls[t.btnCursor]
	if !c.IsRemappable() {
		t.errLine = logitech.CIDName(c.CID) + " is fixed (not hardware-remappable)"
		return t, nil
	}
	targets := c.AllowedTargets(t.allCtrls)
	if len(targets) == 0 {
		return t, nil
	}
	curCID := c.EffectiveCID()
	idx := 0
	for i, tgt := range targets {
		if tgt.CID == curCID {
			idx = i
			break
		}
	}
	nextIdx := (idx + dir + len(targets)) % len(targets)
	return t.remapButton(c.CID, targets[nextIdx].CID)
}

func (t *TUI) remapButton(srcCID, dstCID uint16) (peripheral.TUIModule, tea.Cmd) {
	dev := t.dev
	// Update local copy immediately for offline/mock responsiveness.
	updatedAll := make([]logitech.ControlInfo, len(t.allCtrls))
	copy(updatedAll, t.allCtrls)
	for i := range updatedAll {
		if updatedAll[i].CID == srcCID {
			if dstCID == srcCID {
				updatedAll[i].RemapCID = 0
			} else {
				updatedAll[i].RemapCID = dstCID
			}
		}
	}
	desc := fmt.Sprintf("%s -> %s", logitech.CIDName(srcCID), logitech.CIDName(dstCID))
	if dstCID == srcCID {
		desc = fmt.Sprintf("Reset %s to default", logitech.CIDName(srcCID))
	}
	return t, func() tea.Msg {
		if dev == nil {
			return logiAppliedMsg{desc: desc, controls: updatedAll}
		}
		if err := dev.RemapControl(srcCID, dstCID); err != nil {
			return logiAppliedMsg{err: err}
		}
		fresh, err := dev.Controls()
		if err != nil {
			fresh = updatedAll
		}
		return logiAppliedMsg{desc: desc, controls: fresh}
	}
}

func (t *TUI) refreshCmd() tea.Cmd {
	dev := t.dev
	return func() tea.Msg {
		if dev == nil {
			return logiRefreshedMsg{snap: t.snap}
		}
		snap, err := dev.QueryStatus()
		return logiRefreshedMsg{snap: snap, err: err}
	}
}

// --- Views ---

func (t *TUI) ViewTab(tabIdx int, b *strings.Builder) {
	switch tabIdx {
	case tabLogiPointer:
		t.renderPointerTab(b)
	case tabLogiButtons:
		t.renderButtonsTab(b)
	}
}

func (t *TUI) renderPointerTab(b *strings.Builder) {
	battBadge := ""
	if t.snap.Battery.Supported {
		st := lgGood
		if t.snap.Battery.Level == "Low" || t.snap.Battery.Level == "Critical" {
			st = lgWarn
		}
		battBadge = "  " + st.Render(fmt.Sprintf("Battery %d%% (%s)", t.snap.Battery.Percent, t.snap.Battery.Level))
	}
	b.WriteString(lgTitle.Render("Pointer & Device") + "  " + lgGood.Render(fmt.Sprintf("%d DPI", t.dpi)) + battBadge + "\n\n")

	if t.snap.DPICaps.Supported {
		caps := t.snap.DPICaps
		bar := renderLogiBar(int(t.dpi-caps.Min), int(caps.Max-caps.Min), 30, "#38BDF8")
		b.WriteString(fmt.Sprintf("  %s%s  [%s] %s\n",
			lgCur.Render("▸ "),
			lgTitle.Render("Sensor DPI"),
			bar,
			lgTitle.Render(fmt.Sprintf("%4d DPI", t.dpi)),
		))
		if caps.Step > 0 {
			b.WriteString(lgDim.Render(fmt.Sprintf("                Range %d - %d DPI (step %d)  •  Default: %d DPI",
				caps.Min, caps.Max, caps.Step, t.snap.DefaultDPI)) + "\n\n")
		} else {
			b.WriteByte('\n')
		}

		if len(t.presets) > 0 {
			var chips []string
			for i, v := range t.presets {
				lbl := fmt.Sprintf("[%d] %d", i+1, v)
				if v == t.dpi {
					chips = append(chips, lgChipA.Render(lbl))
				} else {
					chips = append(chips, lgChip.Render(lbl))
				}
			}
			b.WriteString("  " + lgMeta.Render("Presets:") + " " + strings.Join(chips, " ") + "\n\n")
		}
	}

	if t.wheel.Supported {
		inv := "Standard"
		if t.wheel.Invert {
			inv = "Inverted"
		}
		b.WriteString(fmt.Sprintf("  %s  %s  %s\n\n",
			lgMeta.Render("Scroll Wheel [i]:"),
			lgTitle.Render(inv),
			lgDim.Render(fmt.Sprintf("(Hi-Res %dx)", t.wheel.Multiplier)),
		))
	}

	if t.snap.CanFriendlyName {
		nameVal := lgTitle.Render(fmt.Sprintf("%q", t.friendly))
		if t.editingName {
			nameVal = lgEdit.Render(t.nameInput + "█")
		}
		b.WriteString(fmt.Sprintf("  %s  %s  %s\n",
			lgMeta.Render("Friendly Name [e]:"),
			nameVal,
			lgDim.Render("(persisted on mouse; [R] reset)"),
		))
	}

	b.WriteByte('\n')
	b.WriteString(lgMeta.Render(fmt.Sprintf("  Hardware:   %s  •  FW %s", t.DisplayName(), t.snap.Firmware)) + "\n")
	b.WriteString(lgMeta.Render(fmt.Sprintf("  Receiver:   %s  •  HID++ %d.%d (%d features)",
		t.shortReceiver(), t.snap.ProtoMajor, t.snap.ProtoMinor, t.snap.FeatureCount)) + "\n\n")
	b.WriteString(lgDim.Render("  DPI changes apply live in mouse RAM (resets to default if power-cycled).") + "\n")
}

func (t *TUI) renderButtonsTab(b *strings.Builder) {
	b.WriteString(lgTitle.Render("Button Remapping") + "  " + lgGood.Render("Hardware Native") + "\n\n")

	for i, c := range t.controls {
		cursor := "  "
		lblStyle := lgMeta
		if i == t.btnCursor {
			cursor = lgCur.Render("▸ ")
			lblStyle = lgTitle
		}
		action := logitech.CIDName(c.EffectiveCID())
		valStyle := lgMeta
		tag := lgDim.Render("  (default)")
		if !c.IsRemappable() {
			valStyle = lgDim
			tag = lgDim.Render("  (fixed)")
		} else if c.IsCustomRemapped() {
			valStyle = lgGood
			tag = lgGood.Render("  (custom)")
		}
		b.WriteString(fmt.Sprintf("  %s%-16s  →  %s%s\n",
			cursor,
			lblStyle.Render(fmt.Sprintf("%-16s", logitech.CIDName(c.CID))),
			valStyle.Render(fmt.Sprintf("%-16s", action)),
			tag,
		))
	}

	b.WriteByte('\n')
	if t.btnCursor >= 0 && t.btnCursor < len(t.controls) {
		sel := t.controls[t.btnCursor]
		if sel.IsRemappable() {
			var opts []string
			for _, tgt := range sel.AllowedTargets(t.allCtrls) {
				opts = append(opts, logitech.CIDName(tgt.CID))
			}
			b.WriteString(lgMeta.Render("  Allowed targets: "+strings.Join(opts, ", ")) + "\n")
		} else {
			b.WriteString(lgDim.Render("  Left and Right clicks are hardware-fixed on this mouse.") + "\n")
		}
	}
	b.WriteString(lgDim.Render("  Hardware remaps run directly in mouse firmware (no background daemon needed).") + "\n")
}

func (t *TUI) HelpForTab(tabIdx int) (string, []peripheral.HelpRow) {
	switch tabIdx {
	case tabLogiPointer:
		return "F1 Pointer & Device", []peripheral.HelpRow{
			{Heading: "Controls"},
			{Key: "← / →", Desc: "Step sensor DPI down or up (100 DPI increments on M650 L)"},
			{Key: "[ / ]  or  PgUp/Dn", Desc: "Jump ±400 DPI"},
			{Key: "1 - 6  /  0", Desc: "Apply a quick DPI preset / reset to default DPI"},
			{Key: "e  /  R", Desc: "Rename persistent Bluetooth/Bolt friendly name / reset default"},
			{Key: "r", Desc: "Refresh live battery percentage and DPI from mouse"},
			{},
			{Heading: "Notes"},
			{Desc: "Friendly name is persisted in mouse memory; DPI lives in mouse RAM."},
			{Desc: "Re-apply DPI anytime via `ggez logi dpi set <dpi>`."},
		}
	case tabLogiButtons:
		return "F2 Button Remapping", []peripheral.HelpRow{
			{Heading: "Controls"},
			{Key: "↑ / ↓", Desc: "Select a mouse button"},
			{Key: "← / →  or  Space", Desc: "Cycle hardware-permitted remap targets and apply live"},
			{Key: "r  /  R", Desc: "Reset selected button to default / reload from mouse"},
			{},
			{Heading: "Notes"},
			{Desc: "Middle, Back, and Forward support native hardware remapping with zero"},
			{Desc: "background daemon. Remaps reset to default if the mouse is power-cycled."},
		}
	default:
		return "Logitech HID++ 2.0", nil
	}
}

func renderLogiBar(val, maxVal, width int, hex string) string {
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
