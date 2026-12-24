package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/sourcekris/ggez/internal/peripheral"
)

// DiscoveryStage identifies one incremental milestone during async TUI startup.
type DiscoveryStage int

const (
	StageScanning DiscoveryStage = iota
	StageDetected
	StageDeviceOpening
	StageDeviceReady
	StageDeviceFailed
	StageDone
)

// LoadingDeviceItem describes one peripheral row displayed on the loading splash.
type LoadingDeviceItem struct {
	Name   string
	Kind   peripheral.Kind
	Detail string
	State  LoadingItemState
}

// LoadingItemState tracks the lifecycle of one peripheral during startup.
type LoadingItemState int

const (
	ItemPending LoadingItemState = iota
	ItemOpening
	ItemReady
	ItemFailed
)

// DiscoveryUpdate carries async peripheral discovery progress into the Bubble Tea loop.
type DiscoveryUpdate struct {
	Stage   DiscoveryStage
	Message string
	Items   []LoadingDeviceItem // populated on StageDetected
	Index   int                 // target row index for Opening/Ready/Failed
	Name    string              // updated display name (optional)
	Detail  string              // e.g. "FW 1.19.7 • USB Wired" or error summary
	Mods    []peripheral.TUIModule
	Err     error
}

type loadingTickMsg time.Time
type discoveryUpdateMsg struct {
	update DiscoveryUpdate
	ok     bool
}

const loadingFrameInterval = 80 * time.Millisecond

var spinnerFrames = [...]string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

type loadingState struct {
	active    bool
	updates   <-chan DiscoveryUpdate
	startedAt time.Time
	frame     int
	status    string
	items     []LoadingDeviceItem
	doneCount int
	err       error
	cancelled bool
}

func loadingTickCmd() tea.Cmd {
	return tea.Tick(loadingFrameInterval, func(t time.Time) tea.Msg {
		return loadingTickMsg(t)
	})
}

func waitDiscoveryCmd(ch <-chan DiscoveryUpdate) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		upd, ok := <-ch
		return discoveryUpdateMsg{update: upd, ok: ok}
	}
}

// NewLoadingHost creates a Bubble Tea Host that starts immediately in an animated
// discovery splash screen and seamlessly transitions to the Overview once StageDone arrives.
func NewLoadingHost(version string, updates <-chan DiscoveryUpdate) Host {
	return Host{
		onOverview: true,
		version:    version,
		load: loadingState{
			active:    true,
			updates:   updates,
			startedAt: time.Now(),
			status:    "Scanning USB HID devices...",
		},
	}
}

// RunLoadingHost launches the Bubble Tea alt-screen TUI immediately with an animated
// loading screen while start discovers and opens peripherals asynchronously in the background.
// The callback receives emit to push live progress updates and must emit StageDone before returning.
func RunLoadingHost(version string, start func(emit func(DiscoveryUpdate), done <-chan struct{})) error {
	updates := make(chan DiscoveryUpdate, 64)
	stopCh := make(chan struct{})

	go func() {
		defer close(updates)
		emit := func(u DiscoveryUpdate) {
			select {
			case updates <- u:
			case <-stopCh:
			}
		}
		start(emit, stopCh)
	}()

	p := tea.NewProgram(
		NewLoadingHost(version, updates),
		tea.WithAltScreen(),
		tea.WithMouseCellMotion(),
	)
	finalModel, err := p.Run()
	close(stopCh)
	if err != nil {
		return err
	}
	if h, ok := finalModel.(Host); ok {
		if h.load.cancelled {
			return nil
		}
		if h.load.err != nil {
			return h.load.err
		}
	}
	return nil
}

func (h Host) updateLoading(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		h.width = msg.Width
		h.height = msg.Height
		return h, nil

	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c", "esc":
			h.load.cancelled = true
			return h, tea.Quit
		}
		return h, nil

	case loadingTickMsg:
		if !h.load.active {
			return h, nil
		}
		h.load.frame++
		return h, loadingTickCmd()

	case discoveryUpdateMsg:
		if !msg.ok {
			if len(h.mods) == 0 {
				h.load.err = fmt.Errorf("peripheral discovery ended unexpectedly")
				return h, tea.Quit
			}
			h.load.active = false
			return h, h.initModulesCmd()
		}
		u := msg.update
		switch u.Stage {
		case StageScanning:
			if u.Message != "" {
				h.load.status = u.Message
			}
			return h, waitDiscoveryCmd(h.load.updates)

		case StageDetected:
			h.load.items = append([]LoadingDeviceItem(nil), u.Items...)
			h.load.doneCount = 0
			for _, it := range h.load.items {
				if it.State == ItemReady || it.State == ItemFailed {
					h.load.doneCount++
				}
			}
			if u.Message != "" {
				h.load.status = u.Message
			} else {
				h.load.status = fmt.Sprintf("Connecting to %d detected peripheral(s)...", len(h.load.items))
			}
			return h, waitDiscoveryCmd(h.load.updates)

		case StageDeviceOpening:
			if u.Index >= 0 && u.Index < len(h.load.items) {
				h.load.items[u.Index].State = ItemOpening
				if u.Detail != "" {
					h.load.items[u.Index].Detail = u.Detail
				}
			}
			return h, waitDiscoveryCmd(h.load.updates)

		case StageDeviceReady:
			if u.Index >= 0 && u.Index < len(h.load.items) {
				if h.load.items[u.Index].State != ItemReady && h.load.items[u.Index].State != ItemFailed {
					h.load.doneCount++
				}
				h.load.items[u.Index].State = ItemReady
				if u.Name != "" {
					h.load.items[u.Index].Name = u.Name
				}
				if u.Detail != "" {
					h.load.items[u.Index].Detail = u.Detail
				}
			}
			return h, waitDiscoveryCmd(h.load.updates)

		case StageDeviceFailed:
			if u.Index >= 0 && u.Index < len(h.load.items) {
				if h.load.items[u.Index].State != ItemReady && h.load.items[u.Index].State != ItemFailed {
					h.load.doneCount++
				}
				h.load.items[u.Index].State = ItemFailed
				if u.Detail != "" {
					h.load.items[u.Index].Detail = u.Detail
				}
			}
			return h, waitDiscoveryCmd(h.load.updates)

		case StageDone:
			if u.Err != nil || len(u.Mods) == 0 {
				if u.Err != nil {
					h.load.err = u.Err
				} else {
					h.load.err = fmt.Errorf("no supported USB peripherals found (run `ggez devices` to see registered modules)")
				}
				return h, tea.Quit
			}
			h.mods = u.Mods
			h.activeDev = 0
			h.onOverview = true
			h.overviewCursor = 0
			h.showHelp = false
			h.load.active = false
			return h, h.initModulesCmd()
		}
	}
	return h, nil
}

func (h Host) renderLoading() string {
	spin := spinnerFrames[h.load.frame%len(spinnerFrames)]
	spinStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#38BDF8"))
	ver := strings.TrimSpace(h.version)
	if ver != "" && !strings.HasPrefix(ver, "v") {
		ver = "v" + ver
	}

	var b strings.Builder
	b.WriteByte('\n')
	b.WriteString("  " + styleLogoTop.Render("█▀▀▀ █▀▀▀ █▀▀▀ ▀▀▀█") + "\n")
	b.WriteString("  " + styleLogoMid.Render("█ ▀█ █ ▀█ █▀▀   ▄▀ ") + "   " + styleTitle.Render("ggez") + " " + styleLogoTop.Render(ver) + "\n")
	b.WriteString("  " + styleLogoBot.Render("▀▀▀▀ ▀▀▀▀ ▀▀▀▀ ▀▀▀▀") + "   " + styleMeta.Render("Barebones USB gaming peripheral controller") + "\n\n")

	// Status line with live elapsed clock and determinate progress counter.
	elapsed := time.Since(h.load.startedAt)
	if elapsed < 0 {
		elapsed = 0
	}
	statusText := h.load.status
	if len(h.load.items) > 0 {
		statusText = fmt.Sprintf("%s  (%d/%d)", h.load.status, h.load.doneCount, len(h.load.items))
	}
	b.WriteString(fmt.Sprintf("  %s %s  %s\n",
		spinStyle.Render(spin),
		styleTitle.Render(truncateText(statusText, 58)),
		styleDim.Render(fmt.Sprintf("%.1fs", elapsed.Seconds())),
	))

	// Animated progress bar: indeterminate comet during USB scan, filled bar once detected.
	const barW = 48
	bar, pctLabel := renderLoadingBar(barW, h.load.frame, h.load.doneCount, len(h.load.items))
	b.WriteString(fmt.Sprintf("  [%s] %s\n\n", bar, styleMeta.Render(pctLabel)))

	// Live peripheral discovery list.
	if len(h.load.items) == 0 {
		mods := peripheral.Modules()
		b.WriteString("  " + styleMeta.Render("Loaded peripheral modules:") + "\n")
		for i, m := range mods {
			dot := spinnerFrames[(h.load.frame+i*2)%len(spinnerFrames)]
			b.WriteString(fmt.Sprintf("    %s  %-30s %s\n",
				styleDim.Render(dot),
				styleMeta.Render(truncateText(m.Name(), 30)),
				styleDim.Render("["+string(m.Kind())+"]"),
			))
		}
	} else {
		for i, it := range h.load.items {
			var icon, detail string
			nameStyle := styleMeta
			switch it.State {
			case ItemPending:
				icon = styleDim.Render("·")
				detail = styleDim.Render("Queued")
			case ItemOpening:
				s := spinnerFrames[(h.load.frame+i*3)%len(spinnerFrames)]
				icon = spinStyle.Render(s)
				nameStyle = styleTitle
				txt := it.Detail
				if txt == "" {
					txt = "Connecting..."
				}
				detail = spinStyle.Render(truncateText(txt, 30))
			case ItemReady:
				icon = styleModeDirect.Render("✓")
				nameStyle = styleTitle
				detail = styleModeDirect.Render(truncateText(it.Detail, 30))
			case ItemFailed:
				icon = styleStatusErr.Render("✗")
				detail = styleStatusErr.Render(truncateText(it.Detail, 30))
			}
			kindTag := styleDim.Render(fmt.Sprintf("%-10s", "["+string(it.Kind)+"]"))
			b.WriteString(fmt.Sprintf("  %s  %-31s %s %s\n",
				icon,
				nameStyle.Render(fmt.Sprintf("%-31s", truncateText(it.Name, 31))),
				kindTag,
				detail,
			))
		}
	}

	b.WriteString("\n  " + styleDim.Render("Detecting keyboards, mice, and headsets in parallel • q / Ctrl+C cancel"))

	cardW := 86
	if h.width > 40 && h.width-2 < cardW {
		cardW = h.width - 2
	}
	card := styleBox.Width(cardW).Render(b.String())
	if h.width > 0 && h.height > 0 {
		return lipgloss.Place(h.width, h.height, lipgloss.Center, lipgloss.Center, card)
	}
	return card + "\n"
}

func renderLoadingBar(width, frame, done, total int) (string, string) {
	railStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#374151"))
	glowA := lipgloss.NewStyle().Foreground(lipgloss.Color("#38BDF8"))
	glowB := lipgloss.NewStyle().Foreground(lipgloss.Color("#60A5FA"))
	glowC := lipgloss.NewStyle().Foreground(lipgloss.Color("#818CF8"))
	fillStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#34D399"))

	if total <= 0 {
		// Indeterminate bouncing comet across width.
		const cometLen = 10
		span := width - cometLen
		if span < 1 {
			span = 1
		}
		cycle := span * 2
		pos := frame % cycle
		if pos > span {
			pos = cycle - pos
		}
		var sb strings.Builder
		for i := 0; i < width; i++ {
			rel := i - pos
			switch {
			case rel == 0 || rel == cometLen-1:
				sb.WriteString(glowC.Render("░"))
			case rel == 1 || rel == cometLen-2:
				sb.WriteString(glowB.Render("▒"))
			case rel >= 2 && rel <= cometLen-3:
				sb.WriteString(glowA.Render("█"))
			default:
				sb.WriteString(railStyle.Render("─"))
			}
		}
		return sb.String(), "Scanning"
	}

	pct := (done * 100) / total
	if pct > 100 {
		pct = 100
	}
	filled := (done * width) / total
	if done < total && filled < width-2 {
		// Add a gentle animated shimmer right at the leading edge while remaining devices open.
		shimmer := frame % 3
		var sb strings.Builder
		sb.WriteString(fillStyle.Render(strings.Repeat("█", filled)))
		tip := []string{"▓", "▒", "░"}
		for j := 0; j < 3 && filled+j < width; j++ {
			idx := (j + 3 - shimmer) % 3
			sb.WriteString(glowA.Render(tip[idx]))
		}
		rem := width - filled - 3
		if rem > 0 {
			sb.WriteString(railStyle.Render(strings.Repeat("─", rem)))
		}
		return sb.String(), fmt.Sprintf("%3d%%", pct)
	}
	var sb strings.Builder
	sb.WriteString(fillStyle.Render(strings.Repeat("█", filled)))
	if rem := width - filled; rem > 0 {
		sb.WriteString(railStyle.Render(strings.Repeat("─", rem)))
	}
	return sb.String(), fmt.Sprintf("%3d%%", pct)
}
