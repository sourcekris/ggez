package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/sourcekris/ggez/internal/peripheral"
)

// Host is the device-agnostic multi-peripheral Bubble Tea TUI shell.
// It hosts one or more peripheral.TUIModule plugins, rendering the shared
// sidebar, device switcher, multi-device Overview, contextual help overlay,
// and status/hint footer while delegating active tabs to the selected plugin.
type Host struct {
	mods           []peripheral.TUIModule
	activeDev      int
	onOverview     bool
	overviewCursor int
	showHelp       bool
	version        string
	width          int
	height         int
	load           loadingState
}

// NewHost initializes a multi-peripheral TUI Host.
func NewHost(mods []peripheral.TUIModule, version string) Host {
	return Host{
		mods:       mods,
		activeDev:  0,
		onOverview: true,
		version:    version,
	}
}

// RunHost launches the interactive Bubble Tea program with all attached peripheral modules.
func RunHost(mods []peripheral.TUIModule, version string) error {
	if len(mods) == 0 {
		return fmt.Errorf("no supported peripherals connected")
	}
	p := tea.NewProgram(
		NewHost(mods, version),
		tea.WithAltScreen(),
		tea.WithMouseCellMotion(),
	)
	_, err := p.Run()
	return err
}

func (h Host) active() peripheral.TUIModule {
	if len(h.mods) == 0 {
		return nil
	}
	return h.mods[h.activeDev]
}

func (h Host) Init() tea.Cmd {
	if h.load.active {
		return tea.Batch(loadingTickCmd(), waitDiscoveryCmd(h.load.updates))
	}
	return h.initModulesCmd()
}

func (h Host) initModulesCmd() tea.Cmd {
	var cmds []tea.Cmd
	for _, mod := range h.mods {
		if c := mod.Init(); c != nil {
			cmds = append(cmds, c)
		}
	}
	return tea.Batch(cmds...)
}

func (h Host) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if h.load.active {
		return h.updateLoading(msg)
	}
	if len(h.mods) == 0 {
		if k, ok := msg.(tea.KeyMsg); ok && (k.String() == "q" || k.String() == "ctrl+c") {
			return h, tea.Quit
		}
		return h, nil
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		h.width = msg.Width
		h.height = msg.Height
		return h, nil

	case tea.MouseMsg:
		return h.handleMouse(msg)

	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return h, tea.Quit
		}

		// When the active module is capturing text/confirmation/keymap input,
		// forward directly so global hotkeys do not steal keystrokes.
		if !h.onOverview && !h.showHelp && h.mods[h.activeDev].CapturesInput() {
			updated, cmd := h.mods[h.activeDev].Update(msg)
			h.mods[h.activeDev] = updated
			return h, cmd
		}

		// Contextual help overlay keys.
		if h.showHelp {
			switch msg.String() {
			case "h", "?", "esc":
				h.showHelp = false
				return h, nil
			case "q":
				return h, tea.Quit
			case "f9", "ctrl+n":
				return h.switchDevice(1)
			case "shift+f9", "ctrl+p":
				return h.switchDevice(-1)
			case "tab":
				return h.cyclePage(1)
			case "shift+tab":
				return h.cyclePage(-1)
			default:
				if idx, ok := fKeyIndex(msg.String()); ok {
					return h.openModuleTab(idx)
				}
			}
			return h, nil
		}

		// Global hotkeys (outside input capture / help).
		switch msg.String() {
		case "q":
			return h, tea.Quit
		case "h", "?":
			h.showHelp = true
			return h, nil
		case "esc":
			if !h.onOverview {
				h.onOverview = true
				return h, nil
			}
			return h, nil
		case "f9", "ctrl+n":
			return h.switchDevice(1)
		case "shift+f9", "ctrl+p":
			return h.switchDevice(-1)
		case "tab":
			return h.cyclePage(1)
		case "shift+tab":
			return h.cyclePage(-1)
		default:
			if idx, ok := fKeyIndex(msg.String()); ok {
				return h.openModuleTab(idx)
			}
		}

		if h.onOverview {
			return h.updateOverviewKey(msg)
		}

		updated, cmd := h.mods[h.activeDev].Update(msg)
		h.mods[h.activeDev] = updated
		return h, cmd

	default:
		// Fan out async hardware messages to every mounted peripheral module so
		// background profile reads, live clocks, and event pumps never stall.
		var cmds []tea.Cmd
		for i := range h.mods {
			updated, cmd := h.mods[i].Update(msg)
			h.mods[i] = updated
			if cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		return h, tea.Batch(cmds...)
	}
}

func (h Host) switchDevice(delta int) (tea.Model, tea.Cmd) {
	if len(h.mods) <= 1 {
		return h, nil
	}
	h.showHelp = false
	n := len(h.mods)
	h.activeDev = (h.activeDev + delta + n) % n
	h.overviewCursor = 0
	// Stay on Overview when switching from Overview; otherwise land cleanly on the new device's active tab.
	if !h.onOverview {
		idx := h.mods[h.activeDev].ActiveTab()
		updated, cmd := h.mods[h.activeDev].SetTab(idx)
		h.mods[h.activeDev] = updated
		return h, cmd
	}
	return h, nil
}

func (h Host) cyclePage(delta int) (tea.Model, tea.Cmd) {
	h.showHelp = false
	tabs := h.mods[h.activeDev].Tabs()
	total := 1 + len(tabs) // 0 = Overview, 1..N = module tabs
	cur := 0
	if !h.onOverview {
		cur = 1 + h.mods[h.activeDev].ActiveTab()
	}
	next := (cur + delta + total) % total
	if next == 0 {
		h.onOverview = true
		return h, nil
	}
	return h.openModuleTab(next - 1)
}

func (h Host) openModuleTab(idx int) (tea.Model, tea.Cmd) {
	tabs := h.mods[h.activeDev].Tabs()
	if idx < 0 || idx >= len(tabs) {
		return h, nil
	}
	h.showHelp = false
	h.onOverview = false
	updated, cmd := h.mods[h.activeDev].SetTab(idx)
	h.mods[h.activeDev] = updated
	return h, cmd
}

func (h Host) updateOverviewKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	tabs := h.mods[h.activeDev].Tabs()
	switch msg.String() {
	case "d", "right":
		return h.switchDevice(1)
	case "left":
		return h.switchDevice(-1)
	case "up", "k":
		if len(tabs) > 0 {
			if h.overviewCursor > 0 {
				h.overviewCursor--
			} else {
				h.overviewCursor = len(tabs) - 1
			}
		}
		return h, nil
	case "down", "j":
		if len(tabs) > 0 {
			h.overviewCursor = (h.overviewCursor + 1) % len(tabs)
		}
		return h, nil
	case "enter", " ":
		if len(tabs) > 0 {
			return h.openModuleTab(h.overviewCursor)
		}
	case "1", "2", "3", "4", "5", "6":
		idx := int(msg.String()[0] - '1')
		if idx >= 0 && idx < len(tabs) {
			return h.openModuleTab(idx)
		}
	}
	return h, nil
}

func fKeyIndex(s string) (int, bool) {
	switch s {
	case "f1":
		return 0, true
	case "f2":
		return 1, true
	case "f3":
		return 2, true
	case "f4":
		return 3, true
	case "f5":
		return 4, true
	case "f6":
		return 5, true
	default:
		return -1, false
	}
}

// --- Rendering ---

func (h Host) renderSidebar(innerHeight int) string {
	mod := h.active()
	tabs := mod.Tabs()

	var top strings.Builder
	top.WriteString(" " + styleLogoTop.Render("█▀▀▀ █▀▀▀ █▀▀▀ ▀▀▀█") + "\n")
	top.WriteString(" " + styleLogoMid.Render("█ ▀█ █ ▀█ █▀▀   ▄▀ ") + "\n")
	top.WriteString(" " + styleLogoBot.Render("▀▀▀▀ ▀▀▀▀ ▀▀▀▀ ▀▀▀▀") + "\n")
	top.WriteString(styleTitle.Render(" "+truncateText(mod.DisplayName(), 21)) + "\n")
	top.WriteString(styleMeta.Render(truncateText(mod.MetaLine(), 22)) + "\n")
	if len(h.mods) > 1 {
		sw := fmt.Sprintf("[F9] Device %d/%d <->", h.activeDev+1, len(h.mods))
		top.WriteString(lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#38BDF8")).Render(sw) + "\n")
	}
	top.WriteString(styleDim.Render(strings.Repeat("─", 22)) + "\n")

	if h.onOverview {
		top.WriteString(styleTabActive.Render("▸ Overview"))
	} else {
		top.WriteString(styleTabInactive.Render("  Overview"))
	}
	for i, item := range tabs {
		top.WriteByte('\n')
		if !h.onOverview && mod.ActiveTab() == i {
			top.WriteString(styleTabActive.Render("▸ " + truncateText(item.Label, 18)))
		} else {
			top.WriteString(styleTabInactive.Render("  " + truncateText(item.Label, 18)))
		}
	}

	var bottom strings.Builder
	bottom.WriteString(styleDim.Render(strings.Repeat("─", 22)))
	for _, st := range mod.SidebarStatus() {
		bottom.WriteByte('\n')
		valStyle := styleModeOnboard
		switch st.Tone {
		case peripheral.ToneActive:
			valStyle = styleModeDirect
		case peripheral.ToneDim:
			valStyle = styleDim
		}
		bottom.WriteString(styleMeta.Render(st.Label) + valStyle.Render(truncateText(st.Value, 15)))
	}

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

func (h Host) renderOverview(b *strings.Builder) {
	mod := h.active()
	heading := styleTitle.Render("Welcome to ggez")
	if v := strings.TrimSpace(h.version); v != "" {
		if !strings.HasPrefix(v, "v") {
			v = "v" + v
		}
		heading += " " + styleLogoTop.Render(v)
	}
	subtitle := "Barebones USB gaming peripheral controller"
	if len(h.mods) == 1 {
		subtitle = "Barebones " + mod.DisplayName() + " controller"
	}
	b.WriteString(heading + "  " + styleMeta.Render(subtitle) + "\n\n")

	// Multi-device selector bar when 2+ peripherals are attached (wraps cleanly at 78 cols).
	if len(h.mods) > 1 {
		layout := h.overviewLayout()
		for _, ln := range layout.chipLines {
			b.WriteString(ln + "\n")
		}
		b.WriteByte('\n')
	}

	for _, ln := range mod.OverviewLines() {
		b.WriteString(styleMeta.Render("  "+ln) + "\n")
	}
	b.WriteByte('\n')

	tabs := mod.Tabs()
	maxKey := fmt.Sprintf("1-%d, F1-F%d", len(tabs), len(tabs))
	b.WriteString(styleTitle.Render("  Sections") + "  " +
		styleDim.Render(fmt.Sprintf("(press %s, click, or ↑/↓ + Enter)", maxKey)) + "\n")

	for i, item := range tabs {
		cursor := "  "
		nameStyle := styleMeta
		if i == h.overviewCursor {
			cursor = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#38BDF8")).Render("▸ ")
			nameStyle = styleTitle
		}
		keyBadge := styleModeDirect.Render(fmt.Sprintf("[%s]", item.Key))
		b.WriteString(fmt.Sprintf("  %s%s %-11s  %s\n",
			cursor,
			keyBadge,
			nameStyle.Render(fmt.Sprintf("%-11s", item.Name)),
			styleDim.Render(item.About),
		))
	}

	b.WriteByte('\n')
	switch mod.Kind() {
	case peripheral.KindMouse:
		b.WriteString(styleMeta.Render("  Settings write directly to onboard mouse memory (no vendor bloatware needed).") + "\n")
	case peripheral.KindHeadset:
		b.WriteString(styleMeta.Render("  Settings write directly to headset memory over 2.4 GHz (no mobile app needed).") + "\n")
	default:
		b.WriteString(styleMeta.Render("  Live changes apply immediately; save permanently to flash in F4 Profiles.") + "\n")
	}
}

// Host outer layout constants matching styleSidebar (Width 24 + 2 border = 26),
// 1-col spacer, and styleBox (1 left border + 2 left padding = 3; 1 top border = 1).
const (
	hostSidebarOuterW = 26
	hostMainCardX     = 27
	hostMainContentX  = 30
	hostMainContentY  = 1
)

type hitRect struct {
	y, x0, x1 int
	index     int
}

type overviewGeometry struct {
	chipLines     []string
	chipHits      []hitRect
	sectionStartY int
}

func (h Host) overviewLayout() overviewGeometry {
	var g overviewGeometry
	y := 2 // line 0 = heading, line 1 = blank
	if len(h.mods) > 1 {
		prefix := "  " + styleTitle.Render("Devices") + " " + styleDim.Render("[d / F9]:") + " "
		cont := "                    "
		prefixW := lipgloss.Width(prefix)
		line := prefix
		lineW := prefixW
		for i, dev := range h.mods {
			var chip string
			if i == h.activeDev {
				chip = styleChipActive.Render(dev.DisplayName())
			} else {
				chip = styleChip.Render(dev.DisplayName())
			}
			cw := lipgloss.Width(chip)
			if lineW > prefixW && lineW+2+cw > 80 {
				g.chipLines = append(g.chipLines, line)
				y++
				line = cont + chip
				g.chipHits = append(g.chipHits, hitRect{y: y, x0: len(cont), x1: len(cont) + cw, index: i})
				lineW = len(cont) + cw
			} else {
				if lineW > prefixW {
					line += "  "
					lineW += 2
				}
				g.chipHits = append(g.chipHits, hitRect{y: y, x0: lineW, x1: lineW + cw, index: i})
				line += chip
				lineW += cw
			}
		}
		g.chipLines = append(g.chipLines, line)
		y += 2 // last chip line + blank line
	}
	y += len(h.active().OverviewLines()) + 1 // overview lines + blank line
	y++                                      // "Sections" header line
	g.sectionStartY = y
	return g
}

func (h Host) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	isClick := msg.Action == tea.MouseActionPress &&
		(msg.Button == tea.MouseButtonLeft || msg.Button == tea.MouseButtonRight)
	isDrag := msg.Action == tea.MouseActionMotion && msg.Button == tea.MouseButtonLeft
	isWheel := msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown

	// 1. Sidebar clicks (x in 0..25).
	if isClick && msg.X >= 0 && msg.X < hostSidebarOuterW {
		if len(h.mods) > 1 && (msg.Y == 4 || msg.Y == 6) {
			delta := 1
			if msg.Button == tea.MouseButtonRight {
				delta = -1
			}
			return h.switchDevice(delta)
		}
		navStartY := 7
		if len(h.mods) > 1 {
			navStartY = 8
		}
		if msg.Y == navStartY {
			h.showHelp = false
			h.onOverview = true
			return h, nil
		}
		tabs := h.active().Tabs()
		tabIdx := msg.Y - (navStartY + 1)
		if tabIdx >= 0 && tabIdx < len(tabs) {
			return h.openModuleTab(tabIdx)
		}
		return h, nil
	}

	// 2. Help overlay: click inside main card closes help.
	if h.showHelp {
		if isClick && msg.X >= hostMainCardX {
			h.showHelp = false
		}
		return h, nil
	}

	// 3. Bottom hint bar: clicking on the last row near "h help" toggles help.
	if isClick && h.height > 0 && msg.Y == h.height-1 {
		if msg.X >= 40 {
			h.showHelp = !h.showHelp
		}
		return h, nil
	}

	// 4. Translate to main-card content-relative coordinates.
	if msg.X < hostMainCardX {
		return h, nil
	}
	rel := msg
	rel.X = msg.X - hostMainContentX
	rel.Y = msg.Y - hostMainContentY

	// 5. Overview clicks (device chips & section menu rows).
	if h.onOverview {
		if !isClick {
			return h, nil
		}
		geo := h.overviewLayout()
		for _, box := range geo.chipHits {
			if rel.Y == box.y && rel.X >= box.x0 && rel.X < box.x1 {
				if box.index != h.activeDev {
					h.activeDev = box.index
					h.overviewCursor = 0
				}
				return h, nil
			}
		}
		tabs := h.active().Tabs()
		secIdx := rel.Y - geo.sectionStartY
		if secIdx >= 0 && secIdx < len(tabs) {
			h.overviewCursor = secIdx
			return h.openModuleTab(secIdx)
		}
		return h, nil
	}

	// 6. Active peripheral tab: forward translated mouse events (clicks, drags, wheel).
	if isClick || isDrag || isWheel {
		updated, cmd := h.mods[h.activeDev].Update(rel)
		h.mods[h.activeDev] = updated
		return h, cmd
	}
	return h, nil
}

func (h Host) renderHelp(b *strings.Builder) {
	var title string
	var rows []peripheral.HelpRow
	if h.onOverview {
		title = "Overview & Global Keys"
		rows = []peripheral.HelpRow{
			{Heading: "Navigation"},
			{Key: "Tab / Shift+Tab", Desc: "Cycle through all sidebar pages"},
			{Key: "F1 - F6", Desc: "Jump directly to a section of the active peripheral"},
			{Key: "1 - 6 / Enter", Desc: "Open a section from the Overview menu"},
			{Key: "Esc", Desc: "Return to Overview (or cancel an open edit)"},
			{Key: "h  or  ?", Desc: "Toggle contextual help for the current page"},
			{Key: "q  or  Ctrl+C", Desc: "Quit ggez"},
			{},
			{Heading: "Multiple Peripherals"},
			{Key: "F9  or  Ctrl+N/P", Desc: "Switch between connected USB peripherals from any page"},
			{Key: "d  or  ← / →", Desc: "Switch active peripheral directly on the Overview page"},
		}
	} else {
		mod := h.active()
		title, rows = mod.HelpForTab(mod.ActiveTab())
	}

	b.WriteString(styleTitle.Render("Help — "+title) + "  " + styleDim.Render("(press h or Esc to close)") + "\n\n")
	for _, ln := range rows {
		if ln.Heading != "" {
			b.WriteString(styleModeDirect.Render("  "+ln.Heading) + "\n")
			continue
		}
		if ln.Key == "" && ln.Desc == "" {
			b.WriteByte('\n')
			continue
		}
		if ln.Key == "" {
			b.WriteString(styleMeta.Render("  "+ln.Desc) + "\n")
			continue
		}
		b.WriteString(fmt.Sprintf("  %-18s  %s\n",
			styleTitle.Render(fmt.Sprintf("%-18s", ln.Key)),
			styleMeta.Render(ln.Desc),
		))
	}
}

func (h Host) View() string {
	if h.load.active {
		return h.renderLoading()
	}
	if len(h.mods) == 0 {
		return "No supported peripherals connected. Press q to quit.\n"
	}
	mod := h.active()
	var b strings.Builder

	if h.showHelp {
		h.renderHelp(&b)
	} else if h.onOverview {
		h.renderOverview(&b)
	} else {
		mod.ViewTab(mod.ActiveTab(), &b)
	}

	mainBody := strings.TrimRight(b.String(), "\n")
	maxStatusW := 78
	if h.width > 36 {
		maxStatusW = h.width - 33
	}

	statusLine, errLine, modHint := mod.Footer()
	if h.onOverview && statusLine == "" && errLine == "" {
		if len(h.mods) > 1 {
			statusLine = fmt.Sprintf("Ready — %d peripherals connected (press d or F9 to switch, h for help)", len(h.mods))
		} else {
			statusLine = "Ready — press 1-6 or F1-F6 to open a section, or h for help"
		}
	}

	var statusFooter string
	if errLine != "" {
		statusFooter = styleStatusErr.Render(truncateText("Error: "+errLine, maxStatusW))
	} else if statusLine != "" {
		statusFooter = styleStatusOK.Render(truncateText(statusLine, maxStatusW))
	} else {
		statusFooter = " "
	}

	const sidebarMinInnerH = 19
	mainMinInnerH := lipgloss.Height(mainBody) + 1 + lipgloss.Height(statusFooter)
	innerH := max(sidebarMinInnerH, mainMinInnerH)
	if h.height > 3 {
		if target := h.height - 3; target > innerH {
			innerH = target
		}
	}

	mainNewlines := innerH - lipgloss.Height(mainBody) - lipgloss.Height(statusFooter) + 1
	if mainNewlines < 2 {
		mainNewlines = 2
	}
	mainContent := mainBody + strings.Repeat("\n", mainNewlines) + statusFooter

	boxStyle := styleBox.Height(innerH)
	if h.width > 0 {
		if mainW := h.width - 29; mainW > lipgloss.Width(mainContent)+4 {
			boxStyle = boxStyle.Width(mainW)
		}
	}

	sidebar := h.renderSidebar(innerH)
	mainCard := boxStyle.Render(mainContent)
	body := lipgloss.JoinHorizontal(lipgloss.Top, sidebar, " ", mainCard)

	var help string
	switch {
	case h.showHelp:
		help = styleDim.Render(" h / Esc close help • Tab/F1-F6 switch page • F9 switch device • q quit")
	case h.onOverview:
		if len(h.mods) > 1 {
			help = styleDim.Render(" d/F9/←→ switch device • 1-6/Enter open • ↑/↓ select • h help • q quit")
		} else {
			help = styleDim.Render(" 1-6 / F1-F6 / Enter open • ↑/↓ select • h help • q quit")
		}
	default:
		if len(h.mods) > 1 && !mod.CapturesInput() {
			help = styleDim.Render(" F9 device •" + modHint)
		} else {
			help = styleDim.Render(modHint)
		}
	}
	return body + "\n" + help
}
