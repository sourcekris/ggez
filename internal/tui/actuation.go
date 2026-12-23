package tui

import (
	"fmt"
	"maps"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/sourcekris/ggez/internal/apex"
	"github.com/sourcekris/ggez/internal/oled"
)

type actControlIdx int

const (
	actCtrlScope actControlIdx = iota
	actCtrlDepth
	actCtrlRT
	actCtrlRTSens
	actCtrlSOCD
	actCtrlProt
	actCtrlSlot
	actCtrlCount
)

type keyScope int

const (
	scopeAll keyScope = iota
	scopeWASD
	scopeFPS
	scopeCustom
	scopeCount
)

func (s keyScope) label(customCount int) string {
	switch s {
	case scopeAll:
		return "All (68 analog)"
	case scopeWASD:
		return "WASD (4 keys)"
	case scopeFPS:
		return "FPS (WASD+Spc+Shf+Ctl+R)"
	case scopeCustom:
		return fmt.Sprintf("Custom (%d keys)", customCount)
	default:
		return "All"
	}
}

type socdPreset int

const (
	socdOff socdPreset = iota
	socdAD
	socdADWS
	socdCount
)

func (p socdPreset) label() string {
	switch p {
	case socdOff:
		return "Off"
	case socdAD:
		return "On (A + D)"
	case socdADWS:
		return "On (A + D, W + S)"
	default:
		return "Off"
	}
}

func (p socdPreset) pairs() []apex.RapidTapPair {
	switch p {
	case socdAD:
		return []apex.RapidTapPair{
			{HID1: 0x04, HID2: 0x07, Mode: 0}, // A + D
		}
	case socdADWS:
		return []apex.RapidTapPair{
			{HID1: 0x04, HID2: 0x07, Mode: 0}, // A + D
			{HID1: 0x1A, HID2: 0x16, Mode: 0}, // W + S
		}
	default:
		return nil
	}
}

type keyCap struct {
	hid   byte
	label string
}

// Compact 5-row ANSI OmniPoint analog key grid (61 visible ANSI magnetic switches).
var ansiAnalogRows = [][]keyCap{
	{
		{0x35, "`"}, {0x1E, "1"}, {0x1F, "2"}, {0x20, "3"}, {0x21, "4"}, {0x22, "5"}, {0x23, "6"},
		{0x24, "7"}, {0x25, "8"}, {0x26, "9"}, {0x27, "0"}, {0x2D, "-"}, {0x2E, "="}, {0x2A, "BKSP"},
	},
	{
		{0x2B, "TB"}, {0x14, "Q"}, {0x1A, "W"}, {0x08, "E"}, {0x15, "R"}, {0x17, "T"}, {0x1C, "Y"},
		{0x18, "U"}, {0x0C, "I"}, {0x12, "O"}, {0x13, "P"}, {0x2F, "["}, {0x30, "]"}, {0x31, `\`},
	},
	{
		{0x39, "CP"}, {0x04, "A"}, {0x16, "S"}, {0x07, "D"}, {0x09, "F"}, {0x0A, "G"}, {0x0B, "H"},
		{0x0D, "J"}, {0x0E, "K"}, {0x0F, "L"}, {0x33, ";"}, {0x34, "'"}, {0x28, "ENT"},
	},
	{
		{0xE1, "SH"}, {0x1D, "Z"}, {0x1B, "X"}, {0x06, "C"}, {0x19, "V"}, {0x05, "B"}, {0x11, "N"},
		{0x10, "M"}, {0x36, ","}, {0x37, "."}, {0x38, "/"}, {0xE5, "RSH"},
	},
	{
		{0xE0, "CT"}, {0xE3, "WN"}, {0xE2, "AL"}, {0x2C, "   SPACE   "},
		{0xE6, "RA"}, {0xE7, "RW"}, {0xF0, "SS"}, {0xE4, "RC"},
	},
}

type actAppliedMsg struct {
	desc string
	err  error
}

type slotLoadedMsg struct {
	slot uint8
	err  error
}

type actState struct {
	ctrl     actControlIdx
	scope    keyScope
	mapMode  bool // true when navigating individual keys in the keymap
	curRow   int
	curCol   int
	live     bool
	slot     uint8 // 0..4
	socd     socdPreset
	custom   map[byte]bool
	levels   map[byte]int              // HID -> 1..40 (0.1..4.0 mm)
	rtModes  map[byte]apex.ReleaseMode // HID -> Off / RapidTrigger
	rtSens   map[byte]uint8            // HID -> 1..20 (0.1..2.0 mm)
	curDepth int // slider mirror for selected scope
	curRT    bool
	curSens  uint8
	protMS   uint32 // Protection Mode duration in ms (flash-persisted, factory 500)
	protDist uint8  // Protection Mode distance (flash-persisted, factory 20)
}

func newActState() actState {
	levels := make(map[byte]int, len(apex.AnalogKeys))
	rtModes := make(map[byte]apex.ReleaseMode, len(apex.AnalogKeys))
	rtSens := make(map[byte]uint8, len(apex.AnalogKeys))
	for _, code := range apex.AnalogKeys {
		levels[code] = apex.DefaultActuation
		rtModes[code] = apex.ReleaseModeOff
		rtSens[code] = apex.DefaultRTSensitivity
	}
	custom := map[byte]bool{0x1A: true, 0x04: true, 0x16: true, 0x07: true} // default WASD
	return actState{
		ctrl:     actCtrlDepth,
		scope:    scopeAll,
		curRow:   1,
		curCol:   2, // 'W'
		slot:     0,
		socd:     socdOff,
		custom:   custom,
		levels:   levels,
		rtModes:  rtModes,
		rtSens:   rtSens,
		curDepth: apex.DefaultActuation,
		curRT:    false,
		curSens:  apex.DefaultRTSensitivity,
		protMS:   500,
		protDist: 20,
	}
}

func (a *actState) targetKeys() []byte {
	switch a.scope {
	case scopeWASD:
		return apex.WASDKeys
	case scopeFPS:
		return apex.FPSKeys
	case scopeCustom:
		out := make([]byte, 0, len(a.custom))
		for _, code := range apex.AnalogKeys {
			if a.custom[code] {
				out = append(out, code)
			}
		}
		if len(out) == 0 {
			return []byte{ansiAnalogRows[a.curRow][a.curCol].hid}
		}
		return out
	default:
		return apex.AnalogKeys
	}
}

func (a *actState) isKeySelected(code byte) bool {
	switch a.scope {
	case scopeAll:
		return true
	case scopeWASD:
		for _, k := range apex.WASDKeys {
			if k == code {
				return true
			}
		}
		return false
	case scopeFPS:
		for _, k := range apex.FPSKeys {
			if k == code {
				return true
			}
		}
		return false
	case scopeCustom:
		return a.custom[code]
	default:
		return false
	}
}

// syncSlidersToScope updates the displayed slider values to reflect the first
// key in the currently selected scope.
func (a *actState) syncSlidersToScope() {
	keys := a.targetKeys()
	if len(keys) == 0 {
		return
	}
	first := keys[0]
	if lvl, ok := a.levels[first]; ok {
		a.curDepth = lvl
	}
	a.curRT = a.rtModes[first] == apex.ReleaseModeRapidTrigger
	if s, ok := a.rtSens[first]; ok && s > 0 {
		a.curSens = s
	}
}

func (a *actState) applyDepthToScope(level int) {
	level = apex.ClampLevel(level)
	a.curDepth = level
	for _, code := range a.targetKeys() {
		a.levels[code] = level
	}
}

func (a *actState) applyRTToScope(on bool) {
	a.curRT = on
	mode := apex.ReleaseModeOff
	if on {
		mode = apex.ReleaseModeRapidTrigger
	}
	for _, code := range a.targetKeys() {
		a.rtModes[code] = mode
	}
}

func (a *actState) applySensToScope(sens uint8) {
	if sens < apex.MinRTSensitivity {
		sens = apex.MinRTSensitivity
	}
	if sens > apex.MaxRTSensitivity {
		sens = apex.MaxRTSensitivity
	}
	a.curSens = sens
	for _, code := range a.targetKeys() {
		a.rtSens[code] = sens
	}
}

// hudState builds a concise summary of live Actuation, Rapid Trigger, and
// Rapid Tap (SOCD) state for rendering on the 128x40 OLED Status HUD.
func (a *actState) hudState() oled.HUDState {
	minLvl, maxLvl := apex.MaxActuationLevel, apex.MinActuationLevel
	rtCount := 0
	var rtSensSum uint8
	for _, code := range apex.AnalogKeys {
		lvl := a.levels[code]
		if lvl <= 0 {
			lvl = apex.DefaultActuation
		}
		if lvl < minLvl {
			minLvl = lvl
		}
		if lvl > maxLvl {
			maxLvl = lvl
		}
		if a.rtModes[code] == apex.ReleaseModeRapidTrigger {
			rtCount++
			if rtSensSum == 0 {
				rtSensSum = a.rtSens[code]
			}
		}
	}

	actSummary := fmt.Sprintf("%.1fmm", apex.MMFromLevel(minLvl))
	if minLvl != maxLvl {
		actSummary = fmt.Sprintf("%.1f-%.1f", apex.MMFromLevel(minLvl), apex.MMFromLevel(maxLvl))
	}

	rtScope := ""
	if rtCount == len(apex.AnalogKeys) {
		rtScope = "ALL"
	} else if rtCount > 0 {
		if a.rtMatchesExactly(apex.WASDKeys) {
			rtScope = "WASD"
		} else if a.rtMatchesExactly(apex.FPSKeys) {
			rtScope = "FPS"
		} else {
			rtScope = fmt.Sprintf("%dK", rtCount)
		}
	}
	if rtSensSum == 0 {
		rtSensSum = a.curSens
	}

	socdPairs := ""
	switch a.socd {
	case socdAD:
		socdPairs = "A+D"
	case socdADWS:
		socdPairs = "A+D W+S"
	}

	return oled.HUDState{
		ActSummary: actSummary,
		RTEnabled:  rtCount > 0,
		RTSensMM:   float64(rtSensSum) / 10.0,
		RTScope:    rtScope,
		SOCDOn:     a.socd != socdOff,
		SOCDPairs:  socdPairs,
	}
}

func (a *actState) rtMatchesExactly(group []byte) bool {
	inGroup := make(map[byte]bool, len(group))
	for _, k := range group {
		inGroup[k] = true
	}
	for _, code := range apex.AnalogKeys {
		rtOn := a.rtModes[code] == apex.ReleaseModeRapidTrigger
		if rtOn != inGroup[code] {
			return false
		}
	}
	return true
}

// adoptProfile seeds the Actuation tab state from a verified onboard flash profile.
func (a *actState) adoptProfile(p *apex.OnboardProfile) {
	if p == nil {
		return
	}
	a.slot = p.Slot
	for _, code := range apex.AnalogKeys {
		if lvl, ok := p.PrimaryActuation[code]; ok && lvl > 0 {
			a.levels[code] = lvl
		}
		if mode, ok := p.ReleaseModes[code]; ok {
			a.rtModes[code] = mode
		}
		if sens, ok := p.RTSensitivity[code]; ok && sens > 0 {
			a.rtSens[code] = sens
		}
	}
	if !p.RapidTapEnabled || len(p.RapidTapPairs) == 0 {
		a.socd = socdOff
	} else if len(p.RapidTapPairs) >= 2 {
		a.socd = socdADWS
	} else {
		a.socd = socdAD
	}
	if p.ProtectionDurationMS > 0 {
		a.protMS = p.ProtectionDurationMS
	}
	if d, ok := p.ProtectionDistance[0x1A]; ok {
		a.protDist = d
	}
	a.syncSlidersToScope()
}

func (m Model) updateActuationKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Keymap cursor navigation mode for selecting individual keys.
	if m.act.mapMode {
		switch msg.String() {
		case "esc", "m", "enter":
			m.act.mapMode = false
			m.act.syncSlidersToScope()
			m.statusLine = fmt.Sprintf("Selected %d custom analog key(s)", len(m.act.targetKeys()))
			return m, nil
		case "up", "k":
			if m.act.curRow > 0 {
				m.act.curRow--
				if m.act.curCol >= len(ansiAnalogRows[m.act.curRow]) {
					m.act.curCol = len(ansiAnalogRows[m.act.curRow]) - 1
				}
			}
			return m, nil
		case "down", "j":
			if m.act.curRow < len(ansiAnalogRows)-1 {
				m.act.curRow++
				if m.act.curCol >= len(ansiAnalogRows[m.act.curRow]) {
					m.act.curCol = len(ansiAnalogRows[m.act.curRow]) - 1
				}
			}
			return m, nil
		case "left", "h":
			if m.act.curCol > 0 {
				m.act.curCol--
			}
			return m, nil
		case "right", "l":
			if m.act.curCol < len(ansiAnalogRows[m.act.curRow])-1 {
				m.act.curCol++
			}
			return m, nil
		case " ":
			code := ansiAnalogRows[m.act.curRow][m.act.curCol].hid
			m.act.scope = scopeCustom
			if m.act.custom[code] {
				delete(m.act.custom, code)
			} else {
				m.act.custom[code] = true
			}
			m.act.syncSlidersToScope()
			return m, nil
		case "c":
			m.act.scope = scopeCustom
			clear(m.act.custom)
			return m, nil
		}
		return m, nil
	}

	switch msg.String() {
	case "up", "k":
		if m.act.ctrl > 0 {
			m.act.ctrl--
		} else {
			m.act.ctrl = actCtrlCount - 1
		}
		return m, nil

	case "down", "j":
		m.act.ctrl = (m.act.ctrl + 1) % actCtrlCount
		return m, nil

	case "m":
		m.act.scope = scopeCustom
		m.act.mapMode = true
		m.statusLine = "Keymap select: arrows move, Space toggle key, c clear, Enter/Esc done"
		return m, nil

	case "o":
		return m.applyOLEDMode(oledHUD)

	case "1":
		m.act.applyDepthToScope(2) // 0.2 mm
		return m, m.withAutoHUD(m.sendPrimaryActuation())
	case "2":
		m.act.applyDepthToScope(10) // 1.0 mm
		return m, m.withAutoHUD(m.sendPrimaryActuation())
	case "3":
		m.act.applyDepthToScope(18) // 1.8 mm
		return m, m.withAutoHUD(m.sendPrimaryActuation())
	case "4":
		m.act.applyDepthToScope(30) // 3.0 mm
		return m, m.withAutoHUD(m.sendPrimaryActuation())

	case "left", "h":
		return m.adjustActControl(-1)
	case "right", "l":
		return m.adjustActControl(1)
	case "[":
		if m.act.ctrl == actCtrlProt && m.act.protDist > 0 {
			m.act.protDist--
			m.statusLine = fmt.Sprintf("Protection Mode staged: %d ms, dist %d (save in F4 Profiles to persist)", m.act.protMS, m.act.protDist)
		}
		return m, nil
	case "]":
		if m.act.ctrl == actCtrlProt && m.act.protDist < 40 {
			m.act.protDist++
			m.statusLine = fmt.Sprintf("Protection Mode staged: %d ms, dist %d (save in F4 Profiles to persist)", m.act.protMS, m.act.protDist)
		}
		return m, nil
	case "pgdown":
		if m.act.ctrl == actCtrlDepth {
			m.act.applyDepthToScope(m.act.curDepth - 5)
			return m, m.withAutoHUD(m.sendPrimaryActuation())
		}
		if m.act.ctrl == actCtrlRTSens {
			return m.adjustActControl(-5)
		}
		return m, nil
	case "pgup":
		if m.act.ctrl == actCtrlDepth {
			m.act.applyDepthToScope(m.act.curDepth + 5)
			return m, m.withAutoHUD(m.sendPrimaryActuation())
		}
		if m.act.ctrl == actCtrlRTSens {
			return m.adjustActControl(5)
		}
		return m, nil

	case "enter", " ":
		switch m.act.ctrl {
		case actCtrlScope:
			m.act.scope = (m.act.scope + 1) % scopeCount
			m.act.syncSlidersToScope()
			return m, nil
		case actCtrlDepth:
			return m, m.withAutoHUD(m.sendPrimaryActuation())
		case actCtrlRT:
			m.act.applyRTToScope(!m.act.curRT)
			return m, m.withAutoHUD(m.sendReleaseMode())
		case actCtrlRTSens:
			return m, m.withAutoHUD(m.sendRTSensitivity())
		case actCtrlSOCD:
			m.act.socd = (m.act.socd + 1) % socdCount
			return m, m.withAutoHUD(m.sendSOCD())
		case actCtrlSlot:
			return m, m.sendLoadSlot(m.act.slot)
		}
	}
	return m, nil
}

func (m Model) adjustActControl(delta int) (tea.Model, tea.Cmd) {
	switch m.act.ctrl {
	case actCtrlScope:
		n := int(m.act.scope) + delta
		for n < 0 {
			n += int(scopeCount)
		}
		m.act.scope = keyScope(n % int(scopeCount))
		m.act.syncSlidersToScope()
		return m, nil

	case actCtrlDepth:
		m.act.applyDepthToScope(m.act.curDepth + delta)
		return m, m.withAutoHUD(m.sendPrimaryActuation())

	case actCtrlRT:
		m.act.applyRTToScope(!m.act.curRT)
		return m, m.withAutoHUD(m.sendReleaseMode())

	case actCtrlRTSens:
		next := int(m.act.curSens) + delta
		if next < int(apex.MinRTSensitivity) {
			next = int(apex.MinRTSensitivity)
		}
		if next > int(apex.MaxRTSensitivity) {
			next = int(apex.MaxRTSensitivity)
		}
		m.act.applySensToScope(uint8(next))
		return m, m.withAutoHUD(m.sendRTSensitivity())

	case actCtrlSOCD:
		n := int(m.act.socd) + delta
		for n < 0 {
			n += int(socdCount)
		}
		m.act.socd = socdPreset(n % int(socdCount))
		return m, m.withAutoHUD(m.sendSOCD())

	case actCtrlProt:
		next := int(m.act.protMS) + delta*50
		if next < 100 {
			next = 100
		}
		if next > 2000 {
			next = 2000
		}
		m.act.protMS = uint32(next)
		m.statusLine = fmt.Sprintf("Protection Mode staged: %d ms, dist %d (save in F4 Profiles to persist)", m.act.protMS, m.act.protDist)
		return m, nil

	case actCtrlSlot:
		n := int(m.act.slot) + delta
		for n < 0 {
			n += apex.MaxProfileSlot + 1
		}
		m.act.slot = uint8(n % (apex.MaxProfileSlot + 1))
		return m, nil
	}
	return m, nil
}

// withAutoHUD batches an OLED Status HUD refresh alongside an actuation command
// whenever the live OLED is currently displaying the Status HUD.
func (m Model) withAutoHUD(cmd tea.Cmd) tea.Cmd {
	if m.oledLive && m.oledMode == oledHUD {
		return tea.Batch(cmd, m.sendOLEDBitmap(m.currentOLEDBitmap(), "Status HUD"))
	}
	return cmd
}

func (m Model) sendPrimaryActuation() tea.Cmd {
	kb := m.kb
	snapshot := maps.Clone(m.act.levels)
	desc := fmt.Sprintf("Actuation %.1f mm on %s (RAM-only 0x38 0x61)",
		apex.MMFromLevel(m.act.curDepth), m.act.scope.label(len(m.act.custom)))
	return func() tea.Msg {
		if kb == nil {
			return actAppliedMsg{desc: desc}
		}
		err := kb.SetPrimaryActuation(snapshot, apex.DefaultActuation)
		return actAppliedMsg{desc: desc, err: err}
	}
}

func (m Model) sendReleaseMode() tea.Cmd {
	kb := m.kb
	snapshot := maps.Clone(m.act.rtModes)
	state := "OFF"
	if m.act.curRT {
		state = "ON"
	}
	desc := fmt.Sprintf("Rapid Trigger %s on %s (RAM-only 0x38 0x62)",
		state, m.act.scope.label(len(m.act.custom)))
	return func() tea.Msg {
		if kb == nil {
			return actAppliedMsg{desc: desc}
		}
		err := kb.SetReleaseMode(snapshot, apex.ReleaseModeOff)
		return actAppliedMsg{desc: desc, err: err}
	}
}

func (m Model) sendRTSensitivity() tea.Cmd {
	kb := m.kb
	snapshot := maps.Clone(m.act.rtSens)
	desc := fmt.Sprintf("RT sensitivity %.1f mm on %s (RAM-only 0x38 0x65)",
		float64(m.act.curSens)/10.0, m.act.scope.label(len(m.act.custom)))
	return func() tea.Msg {
		if kb == nil {
			return actAppliedMsg{desc: desc}
		}
		err := kb.SetRTSensitivity(snapshot, apex.DefaultRTSensitivity)
		return actAppliedMsg{desc: desc, err: err}
	}
}

func (m Model) sendSOCD() tea.Cmd {
	kb := m.kb
	preset := m.act.socd
	pairs := preset.pairs()
	enabled := preset != socdOff
	desc := fmt.Sprintf("Rapid Tap (SOCD) %s (RAM-only 0x38 0x66/67)", preset.label())
	return func() tea.Msg {
		if kb == nil {
			return actAppliedMsg{desc: desc}
		}
		if err := kb.SetRapidTapPairs(pairs); err != nil {
			return actAppliedMsg{desc: desc, err: err}
		}
		err := kb.SetRapidTapEnable(enabled)
		return actAppliedMsg{desc: desc, err: err}
	}
}

func (m Model) sendLoadSlot(slot uint8) tea.Cmd {
	kb := m.kb
	return func() tea.Msg {
		if kb == nil {
			return slotLoadedMsg{slot: slot}
		}
		err := kb.LoadOnboardProfile(slot)
		return slotLoadedMsg{slot: slot, err: err}
	}
}

var (
	styleKeyNormal = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#9CA3AF")).
			Background(lipgloss.Color("#1F2937"))

	styleKeySelected = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("#0F172A")).
				Background(lipgloss.Color("#38BDF8"))

	styleKeyRT = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#052E16")).
			Background(lipgloss.Color("#4ADE80"))

	styleKeySelectedRT = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("#111827")).
				Background(lipgloss.Color("#FB923C"))

	styleKeyCursor = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#111827")).
			Background(lipgloss.Color("#F9FAFB"))
)

func (m Model) renderActuationTab(b *strings.Builder) {
	badge := styleModeOnboard.Render("Staged (onboard untouched)")
	if m.act.live {
		badge = styleModeDirect.Render("Live RAM Override")
	}
	b.WriteString(fmt.Sprintf("OmniPoint 3.0: %s    %s\n\n", badge, styleMeta.Render("68 magnetic keys (Esc/F-row/Nav are fixed)")))

	// Compact 5-row ANSI OmniPoint keymap
	for rIdx, row := range ansiAnalogRows {
		var cells []string
		for cIdx, cap := range row {
			sel := m.act.isKeySelected(cap.hid)
			rtOn := m.act.rtModes[cap.hid] == apex.ReleaseModeRapidTrigger
			isCursor := m.act.mapMode && rIdx == m.act.curRow && cIdx == m.act.curCol

			st := styleKeyNormal
			switch {
			case isCursor:
				st = styleKeyCursor
			case sel && rtOn:
				st = styleKeySelectedRT
			case sel:
				st = styleKeySelected
			case rtOn:
				st = styleKeyRT
			}
			cells = append(cells, st.Render(" "+cap.label+" "))
		}
		b.WriteString("  " + strings.Join(cells, " ") + "\n")
	}

	// Focused key detail / legend line
	focusCap := ansiAnalogRows[m.act.curRow][m.act.curCol]
	rtTxt := "Off"
	if m.act.rtModes[focusCap.hid] == apex.ReleaseModeRapidTrigger {
		rtTxt = fmt.Sprintf("ON (%.1fmm)", float64(m.act.rtSens[focusCap.hid])/10.0)
	}
	legend := fmt.Sprintf("  %s Sel  %s Sel+RT  %s RT   •   Inspect [%s]: %.1f mm, RT %s",
		styleKeySelected.Render(" "),
		styleKeySelectedRT.Render(" "),
		styleKeyRT.Render(" "),
		strings.TrimSpace(focusCap.label),
		apex.MMFromLevel(m.act.levels[focusCap.hid]),
		rtTxt,
	)
	b.WriteString("\n" + styleMeta.Render(legend) + "\n\n")

	// Controls
	b.WriteString(renderOptionRow("Target [m]", m.act.scope.label(len(m.act.custom)), !m.act.mapMode && m.act.ctrl == actCtrlScope) + "\n")
	b.WriteString(renderFloatSlider("Actuation", m.act.curDepth, 1, 40, fmt.Sprintf("%.1fmm", apex.MMFromLevel(m.act.curDepth)), !m.act.mapMode && m.act.ctrl == actCtrlDepth, "#38BDF8") + "\n")

	rtVal := "[ ] Off"
	if m.act.curRT {
		rtVal = "[x] Rapid Trigger ON"
	}
	b.WriteString(renderOptionRow("Rapid Trig", rtVal, !m.act.mapMode && m.act.ctrl == actCtrlRT) + "\n")
	b.WriteString(renderFloatSlider("RT Sens", int(m.act.curSens), 1, 20, fmt.Sprintf("%.1fmm", float64(m.act.curSens)/10.0), !m.act.mapMode && m.act.ctrl == actCtrlRTSens, "#FB923C") + "\n")
	b.WriteString(renderOptionRow("Rapid Tap", m.act.socd.label(), !m.act.mapMode && m.act.ctrl == actCtrlSOCD) + "\n")
	b.WriteString(renderOptionRow("Protection", fmt.Sprintf("%d ms · dist %d  ([/] dist, flash-saved)", m.act.protMS, m.act.protDist), !m.act.mapMode && m.act.ctrl == actCtrlProt) + "\n")
	b.WriteString(renderOptionRow("Load Slot", fmt.Sprintf("Config %d  (Enter to load from flash)", m.act.slot+1), !m.act.mapMode && m.act.ctrl == actCtrlSlot) + "\n\n")

	b.WriteString(styleMeta.Render("  Quick depth: [1] 0.2mm  [2] 1.0mm  [3] 1.8mm  [4] 3.0mm   •   [o] Show HUD on OLED") + "\n\n")
}

func renderOptionRow(label, value string, focused bool) string {
	cursor := "  "
	lblStyle := styleLabel
	valStyle := styleMeta
	if focused {
		cursor = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#38BDF8")).Render("▸ ")
		lblStyle = styleLabelFocused
		valStyle = styleTitle
	}
	return fmt.Sprintf("%s%s ◂ %s ▸", cursor, lblStyle.Render(label), valStyle.Render(value))
}

func renderFloatSlider(label string, val, minVal, maxVal int, formatted string, focused bool, accentHex string) string {
	cursor := "  "
	lblStyle := styleLabel
	if focused {
		cursor = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#38BDF8")).Render("▸ ")
		lblStyle = styleLabelFocused
	}
	span := maxVal - minVal
	filled := ((val-minVal)*sliderWidth + span/2) / span
	if filled < 0 {
		filled = 0
	}
	if filled > sliderWidth {
		filled = sliderWidth
	}
	empty := sliderWidth - filled

	barFilled := lipgloss.NewStyle().Foreground(lipgloss.Color(accentHex)).Render(strings.Repeat("█", filled))
	barEmpty := lipgloss.NewStyle().Foreground(lipgloss.Color("#374151")).Render(strings.Repeat("░", empty))
	return fmt.Sprintf("%s%s [%s%s] %s", cursor, lblStyle.Render(label), barFilled, barEmpty, styleValue.Render(formatted))
}
