package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/sourcekris/ggez/internal/apex"
	"github.com/sourcekris/ggez/internal/oled"
)

const (
	minFrameInterval = 35 * time.Millisecond // keep safely under ~30 fps LED controller limit
	sliderWidth      = 32
)

type activeTab int

const (
	tabOverview activeTab = iota
	tabRGB
	tabOLED
	tabActuation
	tabProfiles
	tabRemap
	tabEvents
	tabCount
)

type sliderIdx int

const (
	sliderRed sliderIdx = iota
	sliderGreen
	sliderBlue
	sliderBrightness
	sliderCount
)

type oledMode int

const (
	oledBanner oledMode = iota
	oledText
	oledClock
	oledPattern
	oledBlank
	oledHUD
	oledModeCount
)

func (m oledMode) label() string {
	switch m {
	case oledBanner:
		return "Banner"
	case oledText:
		return "Text"
	case oledClock:
		return "Live Clock"
	case oledPattern:
		return "Pattern"
	case oledBlank:
		return "Blank"
	case oledHUD:
		return "Status HUD"
	default:
		return "Unknown"
	}
}

type preset struct {
	key   string
	label string
	color apex.Color
}

var presets = []preset{
	{"1", "Red", apex.Color{R: 255, G: 0, B: 0}},
	{"2", "Green", apex.Color{R: 0, G: 255, B: 0}},
	{"3", "Blue", apex.Color{R: 0, G: 0, B: 255}},
	{"4", "Cyan", apex.Color{R: 0, G: 215, B: 255}},
	{"5", "Amber", apex.Color{R: 255, G: 153, B: 0}},
	{"6", "Purple", apex.Color{R: 176, G: 0, B: 255}},
	{"7", "White", apex.Color{R: 255, G: 255, B: 255}},
	{"0", "Off", apex.Color{R: 0, G: 0, B: 0}},
}

// Async HID messages.
type rgbAppliedMsg struct {
	color apex.Color
	err   error
}

type rgbClearedMsg struct {
	err error
}

type oledAppliedMsg struct {
	desc string
	err  error
}

type oledClearedMsg struct {
	err error
}

type flushTickMsg struct{}
type clockTickMsg time.Time

// Model is the Bubble Tea state for ggez.
type Model struct {
	kb             *apex.Keyboard
	status         apex.Status
	version        string
	tab            activeTab
	showHelp       bool
	overviewCursor int

	// RGB tab state
	focused    sliderIdx
	r, g, b    int
	brightness int
	directRGB  bool
	rgbSending bool
	rgbDirty   bool
	tickQueued bool
	lastRGB    time.Time

	// OLED tab state
	oledMode      oledMode
	oledLive      bool
	oledText      string
	oledScale     int // 0=auto, 1..3
	oledInvert    bool
	oledEditing   bool
	oledClockOn   bool
	oledClockTime time.Time

	// Actuation tab state
	act actState

	// Profiles tab state (flash inspector, backup & verified write)
	profiles profilesState

	// Remap tab state (3-layer key remapping)
	remap remapState

	// Live 0xFFC1 hardware events state
	events  eventsState
	eventCh <-chan apex.Event

	statusLine string
	errLine    string
	width      int
	height     int
}

// New creates an initialized TUI model connected to kb.
// Both RGB and OLED start non-destructively (keyboard lighting/display remain
// untouched until the user applies a change).
func New(kb *apex.Keyboard, st apex.Status) Model {
	return Model{
		kb:            kb,
		status:        st,
		tab:           tabOverview,
		focused:       sliderRed,
		r:             255,
		g:             0,
		b:             0,
		brightness:    100,
		oledMode:      oledBanner,
		oledText:      "GGEZ|APEX PRO",
		oledScale:     0,
		oledClockTime: time.Now(),
		act:           newActState(),
		profiles:      newProfilesState(),
		remap:         newRemapState(),
		statusLine:    "Ready — press 1-6 or F1-F6 to open a section, or h for help",
	}
}

// WithVersion sets the ggez version string displayed on the Overview page.
func (m Model) WithVersion(v string) Model {
	m.version = v
	return m
}

func (m Model) Init() tea.Cmd {
	var cmds []tea.Cmd
	if m.kb != nil {
		// Silently read Slot 0 (Config 1) in the background to seed real stored settings.
		cmds = append(cmds, m.readProfileSlotCmd(0, false, true))
	}
	if m.eventCh != nil {
		cmds = append(cmds, waitNextEventCmd(m.eventCh))
	}
	return tea.Batch(cmds...)
}

func (m Model) rawColor() apex.Color {
	return apex.Color{R: uint8(m.r), G: uint8(m.g), B: uint8(m.b)}
}

func (m Model) outputColor() apex.Color {
	return m.rawColor().Scale(m.brightness)
}

func (m Model) currentOLEDBitmap() *oled.Bitmap {
	switch m.oledMode {
	case oledBanner:
		return oled.Banner(m.oledInvert)
	case oledText:
		return oled.RenderText(m.oledText, m.oledScale, m.oledInvert)
	case oledClock:
		t := m.oledClockTime
		if t.IsZero() {
			t = time.Now()
		}
		return oled.Clock(t, m.oledInvert)
	case oledPattern:
		return oled.TestPattern(m.oledInvert)
	case oledBlank:
		b := oled.New()
		if m.oledInvert {
			b.Invert()
		}
		return b
	case oledHUD:
		return oled.StatusHUD(m.act.hudState(), m.oledInvert)
	default:
		return oled.Banner(m.oledInvert)
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case rgbAppliedMsg:
		m.rgbSending = false
		m.lastRGB = time.Now()
		if msg.err != nil {
			m.errLine = fmt.Sprintf("RGB write failed: %v", msg.err)
			m.rgbDirty = false
			return m, nil
		}
		m.errLine = ""
		m.directRGB = true
		m.statusLine = fmt.Sprintf("Color set to %s (%d%% brightness)", msg.color.Hex(), m.brightness)
		if m.rgbDirty {
			return m.scheduleRGBSend()
		}
		return m, nil

	case rgbClearedMsg:
		m.rgbSending = false
		m.rgbDirty = false
		m.lastRGB = time.Now()
		if msg.err != nil {
			m.errLine = fmt.Sprintf("RGB restore failed: %v", msg.err)
			return m, nil
		}
		m.errLine = ""
		m.directRGB = false
		m.statusLine = "Restored onboard keyboard lighting"
		return m, nil

	case oledAppliedMsg:
		if msg.err != nil {
			m.errLine = fmt.Sprintf("OLED write failed: %v", msg.err)
			return m, nil
		}
		m.errLine = ""
		m.oledLive = true
		m.statusLine = fmt.Sprintf("OLED set to %s", msg.desc)
		return m, nil

	case oledClearedMsg:
		if msg.err != nil {
			m.errLine = fmt.Sprintf("OLED restore failed: %v", msg.err)
			return m, nil
		}
		m.errLine = ""
		m.oledLive = false
		m.oledClockOn = false
		m.statusLine = "Restored default OLED display"
		return m, nil

	case actAppliedMsg:
		if msg.err != nil {
			m.errLine = fmt.Sprintf("Actuation write failed: %v", msg.err)
			return m, nil
		}
		m.errLine = ""
		m.act.live = true
		m.statusLine = msg.desc
		return m, nil

	case slotLoadedMsg:
		if msg.err != nil {
			m.errLine = fmt.Sprintf("Load slot failed: %v", msg.err)
			return m, nil
		}
		m.errLine = ""
		m.act.live = false
		m.statusLine = fmt.Sprintf("Loaded Config %d from keyboard", msg.slot+1)
		return m, nil

	case profileLoadedMsg:
		return m.handleProfileLoaded(msg)

	case profileBackupMsg:
		if msg.err != nil {
			m.errLine = fmt.Sprintf("Backup failed: %v", msg.err)
			return m, nil
		}
		m.errLine = ""
		if len(msg.paths) == 1 {
			m.statusLine = fmt.Sprintf("Backup saved: %s", msg.paths[0])
		} else {
			m.statusLine = fmt.Sprintf("Saved %d profile backups to backups/", len(msg.paths))
		}
		return m, nil

	case profileJSONExportMsg:
		if msg.err != nil {
			m.errLine = fmt.Sprintf("JSON export failed: %v", msg.err)
			return m, nil
		}
		m.errLine = ""
		m.statusLine = fmt.Sprintf("Exported JSON: %s", msg.path)
		return m, nil

	case hwEventMsg:
		if msg.err != nil {
			m.events.errText = msg.err.Error()
			return m, nil
		}
		m.events.record(msg.ev)
		return m, waitNextEventCmd(m.eventCh)

	case profileSavedMsg:
		m.profiles.saving = false
		if msg.err != nil {
			m.errLine = fmt.Sprintf("Save failed: %v", msg.err)
			if msg.backupPath != "" {
				m.statusLine = fmt.Sprintf("Backup preserved: %s", msg.backupPath)
			}
			return m, nil
		}
		m.errLine = ""
		m.profiles.slots[msg.slot] = msg.prof
		m.statusLine = fmt.Sprintf("Saved & verified Slot %d (%s)", msg.slot+1, msg.prof.Name)
		return m, nil

	case remapLoadedMsg:
		return m.handleRemapLoaded(msg)

	case remapAppliedMsg:
		if msg.err != nil {
			m.errLine = fmt.Sprintf("Remap write failed: %v", msg.err)
			return m, nil
		}
		m.errLine = ""
		m.statusLine = msg.desc
		return m, nil

	case flushTickMsg:
		m.tickQueued = false
		if m.rgbDirty && !m.rgbSending {
			return m.scheduleRGBSend()
		}
		return m, nil

	case clockTickMsg:
		if !m.oledClockOn {
			return m, nil
		}
		m.oledClockTime = time.Time(msg)
		bmp := oled.Clock(m.oledClockTime, m.oledInvert)
		return m, tea.Batch(m.sendOLEDBitmap(bmp, "Live Clock"), scheduleClockTick())

	case tea.MouseMsg:
		switch m.tab {
		case tabRGB:
			switch msg.Button {
			case tea.MouseButtonWheelUp:
				m.adjustFocused(5)
				return m.scheduleRGBSend()
			case tea.MouseButtonWheelDown:
				m.adjustFocused(-5)
				return m.scheduleRGBSend()
			}
		case tabActuation:
			if !m.act.mapMode {
				switch msg.Button {
				case tea.MouseButtonWheelUp:
					return m.adjustActControl(1)
				case tea.MouseButtonWheelDown:
					return m.adjustActControl(-1)
				}
			}
		}
		return m, nil

	case tea.KeyMsg:
		// Always allow Ctrl+C to quit.
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}

		// Handle inline text inputs and confirmations before global hotkeys.
		if m.tab == tabOLED && m.oledEditing {
			return m.handleOLEDTextInput(msg)
		}
		if m.tab == tabRemap && m.remap.editing {
			return m.handleRemapInput(msg)
		}
		if m.tab == tabProfiles && m.profiles.confirmSave {
			return m.updateProfilesKey(msg)
		}

		// When the contextual help overlay is open, h/?/Esc closes it cleanly;
		// tab/F1-F6 still navigate directly.
		if m.showHelp {
			switch msg.String() {
			case "h", "?", "esc":
				m.showHelp = false
				return m, nil
			case "q":
				return m, tea.Quit
			case "tab":
				return m.switchTab((m.tab + 1) % tabCount)
			case "shift+tab":
				next := m.tab - 1
				if m.tab == 0 {
					next = tabCount - 1
				}
				return m.switchTab(next)
			case "f1":
				return m.switchTab(tabRGB)
			case "f2":
				return m.switchTab(tabOLED)
			case "f3":
				return m.switchTab(tabActuation)
			case "f4":
				return m.switchTab(tabProfiles)
			case "f5":
				return m.switchTab(tabRemap)
			case "f6":
				return m.switchTab(tabEvents)
			}
			return m, nil
		}

		// Global keys (outside text edit / help modes).
		switch msg.String() {
		case "q":
			return m, tea.Quit
		case "h", "?":
			m.act.mapMode = false
			m.showHelp = true
			return m, nil
		case "esc":
			if m.tab == tabActuation && m.act.mapMode {
				return m.updateActuationKey(msg)
			}
			if m.tab != tabOverview {
				return m.switchTab(tabOverview)
			}
			return m, nil
		case "tab":
			return m.switchTab((m.tab + 1) % tabCount)
		case "shift+tab":
			next := m.tab - 1
			if m.tab == 0 {
				next = tabCount - 1
			}
			return m.switchTab(next)
		case "f1":
			return m.switchTab(tabRGB)
		case "f2":
			return m.switchTab(tabOLED)
		case "f3":
			return m.switchTab(tabActuation)
		case "f4":
			return m.switchTab(tabProfiles)
		case "f5":
			return m.switchTab(tabRemap)
		case "f6":
			return m.switchTab(tabEvents)
		}

		switch m.tab {
		case tabOverview:
			return m.updateOverviewKey(msg)
		case tabRGB:
			return m.updateRGBKey(msg)
		case tabOLED:
			return m.updateOLEDKey(msg)
		case tabActuation:
			return m.updateActuationKey(msg)
		case tabProfiles:
			return m.updateProfilesKey(msg)
		case tabRemap:
			return m.updateRemapKey(msg)
		case tabEvents:
			return m.updateEventsKey(msg)
		}
	}

	return m, nil
}

func (m Model) switchTab(next activeTab) (tea.Model, tea.Cmd) {
	m.showHelp = false
	if next != m.tab {
		m.act.mapMode = false
		m.tab = next
		if !m.profiles.saving && !m.profiles.loading && !m.remap.loading {
			m.statusLine = ""
			m.errLine = ""
		}
	}
	if m.tab == tabProfiles && !m.profiles.loaded && !m.profiles.loading && m.kb != nil {
		return m.startReadAllProfiles()
	}
	if m.tab == tabRemap && !m.remap.loaded[m.remap.layer] && !m.remap.loading && m.kb != nil {
		return m.startReadRemapLayer(m.remap.layer)
	}
	return m, nil
}

func (m Model) updateRGBKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "up", "k":
		if m.focused > 0 {
			m.focused--
		} else {
			m.focused = sliderCount - 1
		}
		return m, nil

	case "down", "j":
		m.focused = (m.focused + 1) % sliderCount
		return m, nil

	case "left":
		m.adjustFocused(-5)
		return m.scheduleRGBSend()

	case "right":
		m.adjustFocused(5)
		return m.scheduleRGBSend()

	case "shift+left", "[":
		m.adjustFocused(-1)
		return m.scheduleRGBSend()

	case "shift+right", "]":
		m.adjustFocused(1)
		return m.scheduleRGBSend()

	case "pgdown":
		m.adjustFocused(-25)
		return m.scheduleRGBSend()

	case "pgup":
		m.adjustFocused(25)
		return m.scheduleRGBSend()

	case "home":
		m.setFocused(0)
		return m.scheduleRGBSend()

	case "end":
		m.setFocused(m.maxForFocused())
		return m.scheduleRGBSend()

	case "enter", " ":
		return m.scheduleRGBSend()

	case "r":
		return m.sendRGBClear()

	default:
		for _, p := range presets {
			if msg.String() == p.key {
				m.r = int(p.color.R)
				m.g = int(p.color.G)
				m.b = int(p.color.B)
				return m.scheduleRGBSend()
			}
		}
	}
	return m, nil
}

func (m Model) updateOLEDKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "1":
		return m.applyOLEDMode(oledBanner)
	case "2":
		return m.applyOLEDMode(oledText)
	case "3":
		return m.applyOLEDMode(oledClock)
	case "4":
		return m.applyOLEDMode(oledPattern)
	case "5":
		return m.applyOLEDMode(oledBlank)
	case "6":
		return m.applyOLEDMode(oledHUD)

	case "left":
		if m.oledMode == 0 {
			m.oledMode = oledModeCount - 1
		} else {
			m.oledMode--
		}
		return m.applyOLEDMode(m.oledMode)

	case "right":
		m.oledMode = (m.oledMode + 1) % oledModeCount
		return m.applyOLEDMode(m.oledMode)

	case "e":
		m.oledMode = oledText
		m.oledClockOn = false
		m.oledEditing = true
		m.statusLine = "Editing OLED text (use | for 2 lines, Enter to send, Esc to cancel)"
		return m, nil

	case "s":
		m.oledScale = (m.oledScale + 1) % 4
		if m.oledMode != oledText {
			m.oledMode = oledText
			m.oledClockOn = false
		}
		return m, m.sendOLEDBitmap(m.currentOLEDBitmap(), fmt.Sprintf("Text (%s)", scaleLabel(m.oledScale)))

	case "i":
		m.oledInvert = !m.oledInvert
		return m, m.sendOLEDBitmap(m.currentOLEDBitmap(), m.oledMode.label())

	case "enter", " ":
		return m.applyOLEDMode(m.oledMode)

	case "r":
		m.oledClockOn = false
		return m, m.sendOLEDClear()
	}
	return m, nil
}

func (m Model) handleOLEDTextInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.oledEditing = false
		m.statusLine = "Text edit finished"
		return m, nil
	case tea.KeyEnter:
		m.oledEditing = false
		return m, m.sendOLEDBitmap(m.currentOLEDBitmap(), "Custom Text")
	case tea.KeyBackspace:
		runes := []rune(m.oledText)
		if len(runes) > 0 {
			m.oledText = string(runes[:len(runes)-1])
		}
		return m, nil
	case tea.KeySpace:
		if len([]rune(m.oledText)) < 42 {
			m.oledText += " "
		}
		return m, nil
	case tea.KeyRunes:
		for _, r := range msg.Runes {
			if r >= 0x20 && r <= 0x7E && len([]rune(m.oledText)) < 42 {
				m.oledText += string(r)
			}
		}
		return m, nil
	}
	return m, nil
}

func (m Model) applyOLEDMode(mode oledMode) (tea.Model, tea.Cmd) {
	m.oledMode = mode
	if mode == oledClock {
		m.oledClockTime = time.Now()
		wasOn := m.oledClockOn
		m.oledClockOn = true
		bmp := m.currentOLEDBitmap()
		if wasOn {
			return m, m.sendOLEDBitmap(bmp, "Live Clock")
		}
		return m, tea.Batch(m.sendOLEDBitmap(bmp, "Live Clock"), scheduleClockTick())
	}
	m.oledClockOn = false
	return m, m.sendOLEDBitmap(m.currentOLEDBitmap(), mode.label())
}

func scheduleClockTick() tea.Cmd {
	now := time.Now()
	next := now.Truncate(time.Second).Add(time.Second)
	wait := time.Until(next)
	if wait < 50*time.Millisecond {
		wait = time.Second
	}
	return tea.Tick(wait, func(t time.Time) tea.Msg {
		return clockTickMsg(t)
	})
}

func (m Model) sendOLEDBitmap(bmp *oled.Bitmap, desc string) tea.Cmd {
	kb := m.kb
	return func() tea.Msg {
		if kb == nil {
			return oledAppliedMsg{desc: desc}
		}
		err := kb.SetOLEDLive(bmp)
		return oledAppliedMsg{desc: desc, err: err}
	}
}

func (m Model) sendOLEDClear() tea.Cmd {
	kb := m.kb
	return func() tea.Msg {
		if kb == nil {
			return oledClearedMsg{}
		}
		err := kb.ClearOLED()
		return oledClearedMsg{err: err}
	}
}

func (m *Model) maxForFocused() int {
	if m.focused == sliderBrightness {
		return 100
	}
	return 255
}

func (m *Model) setFocused(v int) {
	maxVal := m.maxForFocused()
	if v < 0 {
		v = 0
	}
	if v > maxVal {
		v = maxVal
	}
	switch m.focused {
	case sliderRed:
		m.r = v
	case sliderGreen:
		m.g = v
	case sliderBlue:
		m.b = v
	case sliderBrightness:
		m.brightness = v
	}
}

func (m *Model) adjustFocused(delta int) {
	switch m.focused {
	case sliderRed:
		m.setFocused(m.r + delta)
	case sliderGreen:
		m.setFocused(m.g + delta)
	case sliderBlue:
		m.setFocused(m.b + delta)
	case sliderBrightness:
		m.setFocused(m.brightness + delta)
	}
}

func (m Model) scheduleRGBSend() (tea.Model, tea.Cmd) {
	m.rgbDirty = true
	if m.rgbSending {
		return m, nil
	}
	if wait := minFrameInterval - time.Since(m.lastRGB); wait > 0 {
		if !m.tickQueued {
			m.tickQueued = true
			return m, tea.Tick(wait, func(time.Time) tea.Msg {
				return flushTickMsg{}
			})
		}
		return m, nil
	}
	m.rgbSending = true
	m.rgbDirty = false
	target := m.outputColor()
	kb := m.kb
	return m, func() tea.Msg {
		if kb == nil {
			return rgbAppliedMsg{color: target}
		}
		err := kb.SetSolidColor(target)
		return rgbAppliedMsg{color: target, err: err}
	}
}

func (m Model) sendRGBClear() (tea.Model, tea.Cmd) {
	m.rgbSending = true
	m.rgbDirty = false
	kb := m.kb
	return m, func() tea.Msg {
		if kb == nil {
			return rgbClearedMsg{}
		}
		err := kb.ClearLighting()
		return rgbClearedMsg{err: err}
	}
}

func scaleLabel(s int) string {
	if s <= 0 {
		return "Auto"
	}
	return fmt.Sprintf("%dx", s)
}

var (
	styleSidebar = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("#374151")).
			Padding(0, 1).
			Width(24)

	styleBox = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("#4B5563")).
			Padding(0, 2)

	styleLogoTop = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#FB923C"))

	styleLogoMid = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#F97316"))

	styleLogoBot = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#EA580C"))

	styleTitle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#F9FAFB"))

	styleMeta = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#9CA3AF"))

	styleTabActive = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#111827")).
			Background(lipgloss.Color("#38BDF8")).
			Width(22).
			Padding(0, 1)

	styleTabInactive = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#D1D5DB")).
				Width(22).
				Padding(0, 1)

	styleTabMuted = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#6B7280")).
			Padding(0, 1)

	styleLabelFocused = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("#F9FAFB")).
				Width(12)

	styleLabel = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#9CA3AF")).
			Width(12)

	styleValue = lipgloss.NewStyle().
			Width(5).
			Align(lipgloss.Right).
			Foreground(lipgloss.Color("#E5E7EB"))

	styleDim = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#6B7280"))

	styleModeDirect = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#34D399"))

	styleModeOnboard = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("#FBBF24"))

	styleStatusOK = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#93C5FD"))

	styleStatusErr = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#F87171"))

	styleOLEDFrame = lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).
			BorderForeground(lipgloss.Color("#374151")).
			Background(lipgloss.Color("#000000")).
			Foreground(lipgloss.Color("#F9FAFB")).
			Padding(0, 1)

	styleChipActive = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#111827")).
			Background(lipgloss.Color("#34D399")).
			Padding(0, 1)

	styleChip = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#D1D5DB")).
			Background(lipgloss.Color("#1F2937")).
			Padding(0, 1)

	styleEditBox = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#F9FAFB")).
			Background(lipgloss.Color("#1E3A8A")).
			Padding(0, 1)
)

func (m Model) renderSidebar(innerHeight int) string {
	fw := m.status.Firmware
	if fw == "" {
		fw = "unknown"
	}
	layout := m.status.LayoutName
	if layout == "" {
		layout = "US"
	}

	var top strings.Builder
	top.WriteString(" " + styleLogoTop.Render("█▀▀▀ █▀▀▀ █▀▀▀ ▀▀▀█") + "\n")
	top.WriteString(" " + styleLogoMid.Render("█ ▀█ █ ▀█ █▀▀   ▄▀ ") + "\n")
	top.WriteString(" " + styleLogoBot.Render("▀▀▀▀ ▀▀▀▀ ▀▀▀▀ ▀▀▀▀") + "\n")
	top.WriteString(styleTitle.Render(" Apex Pro TKL Gen 3") + "\n")
	top.WriteString(styleMeta.Render(fmt.Sprintf("FW %s • %s", fw, layout)) + "\n")
	top.WriteString(styleDim.Render(strings.Repeat("─", 22)) + "\n")

	evLabel := "F6 Events"
	if m.events.total > 0 {
		evLabel = fmt.Sprintf("F6 Events (%d)", m.events.total)
	}
	navItems := []struct {
		tab   activeTab
		label string
	}{
		{tabOverview, "Overview"},
		{tabRGB, "F1 RGB"},
		{tabOLED, "F2 OLED"},
		{tabActuation, "F3 Actuation"},
		{tabProfiles, "F4 Profiles"},
		{tabRemap, "F5 Remap"},
		{tabEvents, evLabel},
	}
	for i, item := range navItems {
		if i > 0 {
			top.WriteByte('\n')
		}
		if m.tab == item.tab {
			top.WriteString(styleTabActive.Render("▸ " + item.label))
		} else {
			top.WriteString(styleTabInactive.Render("  " + item.label))
		}
	}

	rgbState := styleModeOnboard.Render("Onboard")
	if m.directRGB {
		rgbState = styleModeDirect.Render("Custom")
	}
	oledState := styleModeOnboard.Render("Default")
	if m.oledLive {
		if m.oledClockOn {
			oledState = styleModeDirect.Render("Clock")
		} else if m.oledMode == oledHUD {
			oledState = styleModeDirect.Render("HUD")
		} else {
			oledState = styleModeDirect.Render("Custom")
		}
	}
	actState := styleModeOnboard.Render("Saved")
	if m.act.live {
		actState = styleModeDirect.Render("Custom")
	}
	evState := styleDim.Render("Offline")
	if m.events.connected {
		evState = styleModeDirect.Render("Live")
	}

	var bottom strings.Builder
	bottom.WriteString(styleDim.Render(strings.Repeat("─", 22)) + "\n")
	bottom.WriteString(styleMeta.Render("RGB:  ") + rgbState + "\n")
	bottom.WriteString(styleMeta.Render("OLED: ") + oledState + "\n")
	bottom.WriteString(styleMeta.Render("Keys: ") + actState + "\n")
	bottom.WriteString(styleMeta.Render("Evts: ") + evState)

	topStr := top.String()
	botStr := bottom.String()
	used := lipgloss.Height(topStr) + lipgloss.Height(botStr)
	newlines := 1
	if innerHeight > used {
		newlines = innerHeight - used + 1
	}
	content := topStr + strings.Repeat("\n", newlines) + botStr
	return styleSidebar.Height(innerHeight).Render(content)
}

func (m Model) View() string {
	var b strings.Builder

	if m.showHelp {
		m.renderHelpView(&b)
	} else {
		switch m.tab {
		case tabOverview:
			m.renderOverviewTab(&b)
		case tabRGB:
			m.renderRGBTab(&b)
		case tabOLED:
			m.renderOLEDTab(&b)
		case tabActuation:
			m.renderActuationTab(&b)
		case tabProfiles:
			m.renderProfilesTab(&b)
		case tabRemap:
			m.renderRemapTab(&b)
		case tabEvents:
			m.renderEventsTab(&b)
		}
	}

	mainBody := strings.TrimRight(b.String(), "\n")
	maxStatusW := 78
	if m.width > 36 {
		maxStatusW = m.width - 33
	}
	var statusFooter string
	if m.errLine != "" {
		statusFooter = styleStatusErr.Render(truncateText("Error: "+m.errLine, maxStatusW))
	} else if m.statusLine != "" {
		statusFooter = styleStatusOK.Render(truncateText(m.statusLine, maxStatusW))
	} else {
		statusFooter = " "
	}

	// Minimum inner height needed for the taller of the sidebar (19 rows) and main content.
	const sidebarMinInnerH = 19
	mainMinInnerH := lipgloss.Height(mainBody) + 1 + lipgloss.Height(statusFooter)
	innerH := max(sidebarMinInnerH, mainMinInnerH)

	// Maximize both panels to fill the terminal height (leaving 2 border rows + 1 help row).
	if m.height > 3 {
		if target := m.height - 3; target > innerH {
			innerH = target
		}
	}

	// Pin the status footer cleanly to the exact bottom row of the right pane.
	mainNewlines := innerH - lipgloss.Height(mainBody) - lipgloss.Height(statusFooter) + 1
	if mainNewlines < 2 {
		mainNewlines = 2
	}
	mainContent := mainBody + strings.Repeat("\n", mainNewlines) + statusFooter

	boxStyle := styleBox.Height(innerH)
	if m.width > 0 {
		// Sidebar outer width is 26 (Width 24 + 2 border) + 1 spacer + 2 main borders = 29.
		if mainW := m.width - 29; mainW > lipgloss.Width(mainContent)+4 {
			boxStyle = boxStyle.Width(mainW)
		}
	}

	sidebar := m.renderSidebar(innerH)
	mainCard := boxStyle.Render(mainContent)
	body := lipgloss.JoinHorizontal(lipgloss.Top, sidebar, " ", mainCard)

	var help string
	if m.showHelp {
		help = styleDim.Render(" h / Esc close help • Tab/F1-F6 switch page • q quit")
	} else {
		switch m.tab {
		case tabOverview:
			help = styleDim.Render(" 1-6 / F1-F6 / Enter open • ↑/↓ select • h help • q quit")
		case tabRGB:
			help = styleDim.Render(" Tab/F1-F6 • ↑/↓ slider • ←/→ ±5 • 1-7/0 presets • r restore • h help • q quit")
		case tabOLED:
			if m.oledEditing {
				help = styleDim.Render(" Type ASCII (| = 2 lines) • Backspace delete • Enter apply • Esc cancel")
			} else {
				help = styleDim.Render(" Tab/F1-F6 • 1-6 modes • e text • s scale • i invert • r restore • h help • q quit")
			}
		case tabActuation:
			if m.act.mapMode {
				help = styleDim.Render(" Arrows move cursor • Space toggle key • c clear • Enter/Esc done")
			} else {
				help = styleDim.Render(" Tab/F1-F6 • ↑/↓ select • ←/→ adjust • m keys • o HUD • h help • q quit")
			}
		case tabProfiles:
			help = styleDim.Render(" Tab/F1-F6 • ↑/↓ slot • Enter load • s/S save • e JSON • b backup • h help • q quit")
		case tabRemap:
			if m.remap.editing {
				help = styleDim.Render(" Type <key>=<target> (e.g. caps=esc, p=media:play) • Enter apply • Esc cancel")
			} else {
				help = styleDim.Render(" Tab/F1-F6 • 1-3 layer • a add/edit • d reset • f Fn key • h help • q quit")
			}
		case tabEvents:
			help = styleDim.Render(" Tab/F1-F6 • c clear log • Esc overview • h help • q quit")
		}
	}
	return body + "\n" + help
}

func truncateText(s string, maxChars int) string {
	if maxChars < 10 {
		return s
	}
	r := []rune(s)
	if len(r) <= maxChars {
		return s
	}
	return string(r[:maxChars-3]) + "..."
}

func (m Model) renderRGBTab(b *strings.Builder) {
	modeLabel := styleModeOnboard.Render("Onboard Profile")
	if m.directRGB {
		modeLabel = styleModeDirect.Render("Custom Color")
	}
	b.WriteString(styleTitle.Render("RGB Settings") + "  " + modeLabel + "\n\n")

	out := m.outputColor()
	swatch := lipgloss.NewStyle().
		Background(lipgloss.Color(out.Hex())).
		Foreground(lipgloss.Color(out.Hex())).
		Render("        ")

	colorText := fmt.Sprintf("%s  (output %s @ %d%%)", m.rawColor().Hex(), out.Hex(), m.brightness)
	b.WriteString(fmt.Sprintf("Preview: %s  %s\n\n", swatch, styleMeta.Render(colorText)))

	b.WriteString(renderSlider("Red", m.r, 255, "", m.focused == sliderRed, "#EF4444") + "\n")
	b.WriteString(renderSlider("Green", m.g, 255, "", m.focused == sliderGreen, "#22C55E") + "\n")
	b.WriteString(renderSlider("Blue", m.b, 255, "", m.focused == sliderBlue, "#3B82F6") + "\n")
	b.WriteString(renderSlider("Brightness", m.brightness, 100, "%", m.focused == sliderBrightness, "#F59E0B") + "\n\n")

	var presetParts []string
	for _, p := range presets {
		dot := lipgloss.NewStyle().Foreground(lipgloss.Color(p.color.Hex())).Render("●")
		if p.color == (apex.Color{}) {
			dot = styleDim.Render("○")
		}
		presetParts = append(presetParts, fmt.Sprintf("%s[%s]%s", dot, p.key, p.label))
	}
	b.WriteString(strings.Join(presetParts[:4], "   ") + "\n")
	b.WriteString(strings.Join(presetParts[4:], "   ") + "\n\n")
}

func (m Model) renderOLEDTab(b *strings.Builder) {
	oledStatus := styleModeOnboard.Render("Default")
	if m.oledLive {
		switch {
		case m.oledClockOn:
			oledStatus = styleModeDirect.Render("Live Clock")
		case m.oledMode == oledHUD:
			oledStatus = styleModeDirect.Render("Status HUD (auto-syncs with F3)")
		default:
			oledStatus = styleModeDirect.Render("Custom Display")
		}
	}
	b.WriteString(styleTitle.Render("OLED Display") + "  " + oledStatus + "    " + styleMeta.Render("128×40 monochrome") + "\n\n")

	// 1:1 Braille preview of the exact 128x40 pixel buffer
	bmp := m.currentOLEDBitmap()
	b.WriteString(styleOLEDFrame.Render(bmp.RenderBraille()) + "\n\n")

	// Mode selector chips
	modes := []struct {
		key  string
		mode oledMode
	}{
		{"1", oledBanner},
		{"2", oledText},
		{"3", oledClock},
		{"4", oledPattern},
		{"5", oledBlank},
		{"6", oledHUD},
	}
	var chips []string
	for _, item := range modes {
		lbl := fmt.Sprintf("[%s] %s", item.key, item.mode.label())
		if m.oledMode == item.mode {
			chips = append(chips, styleChipActive.Render(lbl))
		} else {
			chips = append(chips, styleChip.Render(lbl))
		}
	}
	b.WriteString(strings.Join(chips[:3], " ") + "\n")
	b.WriteString(strings.Join(chips[3:], " ") + "\n\n")

	// Text / Scale / Invert options row
	invCheck := "[ ]"
	if m.oledInvert {
		invCheck = "[x]"
	}
	textVal := m.oledText
	if m.oledEditing {
		textVal = styleEditBox.Render(m.oledText + "█")
	} else {
		textVal = styleMeta.Render(fmt.Sprintf("%q", m.oledText))
	}
	b.WriteString(fmt.Sprintf("Text [e]: %s   Scale [s]: %s   Invert [i]: %s\n\n",
		textVal,
		styleTitle.Render(scaleLabel(m.oledScale)),
		styleTitle.Render(invCheck),
	))
}

func renderSlider(label string, val, maxVal int, unit string, focused bool, accentHex string) string {
	cursor := "  "
	lblStyle := styleLabel
	if focused {
		cursor = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#38BDF8")).Render("▸ ")
		lblStyle = styleLabelFocused
	}

	filled := (val*sliderWidth + maxVal/2) / maxVal
	if filled < 0 {
		filled = 0
	}
	if filled > sliderWidth {
		filled = sliderWidth
	}
	empty := sliderWidth - filled

	barFilled := lipgloss.NewStyle().Foreground(lipgloss.Color(accentHex)).Render(strings.Repeat("█", filled))
	barEmpty := lipgloss.NewStyle().Foreground(lipgloss.Color("#374151")).Render(strings.Repeat("░", empty))

	valText := fmt.Sprintf("%d%s", val, unit)
	return fmt.Sprintf("%s%s [%s%s] %s", cursor, lblStyle.Render(label), barFilled, barEmpty, styleValue.Render(valText))
}

// Run starts the interactive Bubble Tea program and optionally streams live
// 0xFFC1 hardware notifications in the background.
func Run(kb *apex.Keyboard, st apex.Status, version string) error {
	m := New(kb, st).WithVersion(version)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if ln, err := apex.OpenEvents(); err == nil {
		defer ln.Close()
		m.events.connected = true
		m.eventCh = startEventPump(ctx, ln)
	} else {
		m.events.errText = err.Error()
	}

	p := tea.NewProgram(
		m,
		tea.WithAltScreen(),
		tea.WithMouseCellMotion(),
	)
	_, err := p.Run()
	return err
}
