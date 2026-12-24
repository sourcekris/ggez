package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sourcekris/ggez/internal/apex"
)

// handleTabMouse processes mouse clicks, drags, and scroll events translated into
// main-card content-relative coordinates (relX=0, relY=0 is the top-left of ViewTab).
func (m Model) handleTabMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	// Scroll wheel support on sliders and actuation options.
	if msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown {
		delta := 1
		if msg.Button == tea.MouseButtonWheelDown {
			delta = -1
		}
		switch m.tab {
		case tabRGB:
			m.adjustFocused(delta * 5)
			return m.scheduleRGBSend()
		case tabActuation:
			if !m.act.mapMode {
				return m.adjustActControl(delta)
			}
		}
		return m, nil
	}

	isPress := msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft
	isRight := msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonRight
	isDrag := msg.Action == tea.MouseActionMotion && msg.Button == tea.MouseButtonLeft
	if !isPress && !isRight && !isDrag {
		return m, nil
	}

	switch m.tab {
	case tabRGB:
		return m.handleRGBMouse(msg, isPress, isDrag)
	case tabOLED:
		return m.handleOLEDMouse(msg, isPress)
	case tabActuation:
		return m.handleActuationMouse(msg, isPress, isRight, isDrag)
	case tabProfiles:
		return m.handleProfilesMouse(msg, isPress)
	case tabRemap:
		return m.handleRemapMouse(msg, isPress)
	}
	return m, nil
}

func (m Model) handleRGBMouse(msg tea.MouseMsg, isPress, isDrag bool) (tea.Model, tea.Cmd) {
	// Lines 4..7: Red, Green, Blue, Brightness sliders.
	// Layout: cursor(2) + label(12) + " ["(2) -> bar at x=16..47 (width 32).
	if msg.Y >= 4 && msg.Y <= 7 && (isPress || isDrag) {
		idx := sliderIdx(msg.Y - 4)
		m.focused = idx
		if msg.X >= 16 && msg.X < 16+sliderWidth {
			frac := float64(msg.X-16) / float64(sliderWidth-1)
			switch idx {
			case sliderRed:
				m.r = clampMouse(int(frac*255.0+0.5), 0, 255)
			case sliderGreen:
				m.g = clampMouse(int(frac*255.0+0.5), 0, 255)
			case sliderBlue:
				m.b = clampMouse(int(frac*255.0+0.5), 0, 255)
			case sliderBrightness:
				m.brightness = clampMouse(int(frac*100.0+0.5), 0, 100)
			}
			return m.scheduleRGBSend()
		}
		return m, nil
	}

	// Lines 9 and 10: Preset color rows (4 presets per row, separated by "   ").
	if isPress && (msg.Y == 9 || msg.Y == 10) {
		start := 0
		if msg.Y == 10 {
			start = 4
		}
		x := 0
		for i := start; i < start+4 && i < len(presets); i++ {
			p := presets[i]
			w := 1 + 3 + len(p.label) // "●" + "[k]" + label
			if msg.X >= x && msg.X < x+w {
				m.r = int(p.color.R)
				m.g = int(p.color.G)
				m.b = int(p.color.B)
				if p.color != (apex.Color{}) && m.brightness == 0 {
					m.brightness = 100
				}
				return m.scheduleRGBSend()
			}
			x += w + 3
		}
	}
	return m, nil
}

func (m Model) handleOLEDMouse(msg tea.MouseMsg, isPress bool) (tea.Model, tea.Cmd) {
	if !isPress || m.oledEditing {
		return m, nil
	}
	// Lines 15 and 16: Mode selector chips (3 per row, Padding(0,1), sep " ").
	modes := []struct {
		key  string
		mode oledMode
	}{
		{"1", oledBanner}, {"2", oledText}, {"3", oledClock},
		{"4", oledPattern}, {"5", oledBlank}, {"6", oledHUD},
	}
	if msg.Y == 15 || msg.Y == 16 {
		start := 0
		if msg.Y == 16 {
			start = 3
		}
		x := 0
		for i := start; i < start+3; i++ {
			lbl := fmt.Sprintf("[%s] %s", modes[i].key, modes[i].mode.label())
			w := len(lbl) + 2
			if msg.X >= x && msg.X < x+w {
				return m.applyOLEDMode(modes[i].mode)
			}
			x += w + 1
		}
		return m, nil
	}

	// Line 18: Text [e]: "<text>"   Scale [s]: <scale>   Invert [i]: [ ]
	if msg.Y == 18 {
		textSeg := fmt.Sprintf("Text [e]: %q", m.oledText)
		scaleSeg := fmt.Sprintf("Scale [s]: %s", scaleLabel(m.oledScale))
		textEnd := len(textSeg)
		scaleStart := textEnd + 3
		scaleEnd := scaleStart + len(scaleSeg)
		invStart := scaleEnd + 3
		switch {
		case msg.X >= 0 && msg.X < textEnd:
			return m.updateOLEDKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
		case msg.X >= scaleStart && msg.X < scaleEnd:
			return m.updateOLEDKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
		case msg.X >= invStart:
			return m.updateOLEDKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'i'}})
		}
	}
	return m, nil
}

func (m Model) handleActuationMouse(msg tea.MouseMsg, isPress, isRight, isDrag bool) (tea.Model, tea.Cmd) {
	// Lines 2..6: Clickable 5-row ANSI OmniPoint analog keymap.
	if isPress && msg.Y >= 2 && msg.Y < 2+len(ansiAnalogRows) {
		r := msg.Y - 2
		x := 2 // leading "  "
		for c, cap := range ansiAnalogRows[r] {
			w := len(cap.label) + 2 // " " + label + " "
			if msg.X >= x && msg.X < x+w {
				m.act.curRow = r
				m.act.curCol = c
				m.act.scope = scopeCustom
				if m.act.custom[cap.hid] {
					delete(m.act.custom, cap.hid)
				} else {
					m.act.custom[cap.hid] = true
				}
				m.act.syncSlidersToScope()
				m.statusLine = fmt.Sprintf("Toggled %s (%d custom key(s) selected)", strings.TrimSpace(cap.label), len(m.act.custom))
				return m, nil
			}
			x += w + 1
		}
		return m, nil
	}

	// Lines 10..16: Actuation controls (actCtrlScope..actCtrlSlot).
	ctrlIdx := msg.Y - 10
	if ctrlIdx >= 0 && ctrlIdx < int(actCtrlCount) {
		m.act.mapMode = false
		m.act.ctrl = actControlIdx(ctrlIdx)
		dir := 1
		if isRight {
			dir = -1
		}
		switch actControlIdx(ctrlIdx) {
		case actCtrlDepth:
			if (isPress || isDrag) && msg.X >= 16 && msg.X < 16+sliderWidth {
				frac := float64(msg.X-16) / float64(sliderWidth-1)
				lvl := clampMouse(1+int(frac*39.0+0.5), 1, 40)
				if lvl != m.act.curDepth {
					m.act.applyDepthToScope(lvl)
					return m, m.withAutoHUD(m.sendPrimaryActuation())
				}
			}
			return m, nil

		case actCtrlRTSens:
			if (isPress || isDrag) && msg.X >= 16 && msg.X < 16+sliderWidth {
				frac := float64(msg.X-16) / float64(sliderWidth-1)
				sens := uint8(clampMouse(1+int(frac*19.0+0.5), int(apex.MinRTSensitivity), int(apex.MaxRTSensitivity)))
				if sens != m.act.curSens {
					m.act.applySensToScope(sens)
					return m, m.withAutoHUD(m.sendRTSensitivity())
				}
			}
			return m, nil

		case actCtrlScope, actCtrlRT, actCtrlSOCD, actCtrlProt:
			if isPress || isRight {
				return m.adjustActControl(dir)
			}
			return m, nil

		case actCtrlSlot:
			if isRight {
				return m.adjustActControl(-1)
			}
			if isPress {
				if msg.X >= 25 {
					return m, m.sendLoadSlot(m.act.slot)
				}
				return m.adjustActControl(1)
			}
		}
		return m, nil
	}

	// Line 18: "  Quick depth: [1] 0.2mm  [2] 1.0mm  [3] 1.8mm  [4] 3.0mm   •   [o] Show HUD on OLED"
	if isPress && msg.Y == 18 {
		switch {
		case msg.X >= 15 && msg.X < 25:
			m.act.applyDepthToScope(2)
			return m, m.withAutoHUD(m.sendPrimaryActuation())
		case msg.X >= 26 && msg.X < 36:
			m.act.applyDepthToScope(10)
			return m, m.withAutoHUD(m.sendPrimaryActuation())
		case msg.X >= 37 && msg.X < 47:
			m.act.applyDepthToScope(18)
			return m, m.withAutoHUD(m.sendPrimaryActuation())
		case msg.X >= 48 && msg.X < 58:
			m.act.applyDepthToScope(30)
			return m, m.withAutoHUD(m.sendPrimaryActuation())
		case msg.X >= 62:
			return m.applyOLEDMode(oledHUD)
		}
	}
	return m, nil
}

func (m Model) handleProfilesMouse(msg tea.MouseMsg, isPress bool) (tea.Model, tea.Cmd) {
	if !isPress {
		return m, nil
	}
	slotStartY := 2
	if m.profiles.confirmSave {
		slotStartY = 3
		if msg.Y == 2 {
			// "SAVE TO ... [y] Confirm  [n/Esc] Cancel"
			if msg.X >= 34 && msg.X < 54 {
				return m.updateProfilesKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
			}
			if msg.X >= 54 {
				return m.updateProfilesKey(tea.KeyMsg{Type: tea.KeyEsc})
			}
			return m, nil
		}
	}
	idx := msg.Y - slotStartY
	if idx >= 0 && idx < apex.ProfileSlotCount {
		m.profiles.selected = idx
		return m, nil
	}
	return m, nil
}

func (m Model) handleRemapMouse(msg tea.MouseMsg, isPress bool) (tea.Model, tea.Cmd) {
	if !isPress || m.remap.editing {
		return m, nil
	}
	// Line 0: clicking "Fn Key [f]: ..." opens Fn trigger key editor.
	if msg.Y == 0 && msg.X >= 24 {
		return m.updateRemapKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}})
	}
	// Line 2: Layer chips ("[1] Normal (91)", "[2] Fn Layer (91)", "[3] Dual Act (68)").
	if msg.Y == 2 {
		chips := []struct {
			key   rune
			label string
		}{
			{'1', "[1] Normal (91)"},
			{'2', "[2] Fn Layer (91)"},
			{'3', "[3] Dual Act (68)"},
		}
		x := 0
		for _, c := range chips {
			w := len(c.label) + 2
			if msg.X >= x && msg.X < x+w {
				return m.updateRemapKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{c.key}})
			}
			x += w + 1
		}
		return m, nil
	}
	// Custom bindings list rows.
	entries := m.remap.customEntries()
	if len(entries) > 0 && msg.Y >= 5 {
		idx := msg.Y - 5
		if idx >= 0 && idx < len(entries) {
			m.remap.selected = idx
		}
	}
	return m, nil
}

func clampMouse(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
