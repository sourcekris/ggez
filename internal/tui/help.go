package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type overviewItem struct {
	key   string
	tab   activeTab
	name  string
	about string
}

var overviewMenu = []overviewItem{
	{"F1", tabRGB, "RGB", "Live solid color, presets & brightness sliders"},
	{"F2", tabOLED, "OLED", "Banner, custom text, live clock & live Status HUD"},
	{"F3", tabActuation, "Actuation", "OmniPoint 3.0 depth, Rapid Trigger, Rapid Tap & Protection"},
	{"F4", tabProfiles, "Profiles", "Inspect, back up, export JSON & save to keyboard slots 1-5"},
	{"F5", tabRemap, "Remap", "Customize Normal, Fn & Dual-Actuation key bindings"},
	{"F6", tabEvents, "Events", "Live keyboard shortcut monitor & SS key reference"},
}

func (m Model) updateOverviewKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "up", "k":
		if m.overviewCursor > 0 {
			m.overviewCursor--
		} else {
			m.overviewCursor = len(overviewMenu) - 1
		}
		return m, nil
	case "down", "j":
		m.overviewCursor = (m.overviewCursor + 1) % len(overviewMenu)
		return m, nil
	case "enter", " ":
		return m.switchTab(overviewMenu[m.overviewCursor].tab)
	case "1":
		return m.switchTab(tabRGB)
	case "2":
		return m.switchTab(tabOLED)
	case "3":
		return m.switchTab(tabActuation)
	case "4":
		return m.switchTab(tabProfiles)
	case "5":
		return m.switchTab(tabRemap)
	case "6":
		return m.switchTab(tabEvents)
	}
	return m, nil
}

func (m Model) renderOverviewTab(b *strings.Builder) {
	fw := m.status.Firmware
	if fw == "" {
		fw = "unknown"
	}
	layout := m.status.LayoutName
	if layout == "" {
		layout = "US"
	}
	region := m.status.RegionName
	if region == "" {
		region = "US"
	}

	heading := styleTitle.Render("Welcome to ggez")
	if v := strings.TrimSpace(m.version); v != "" {
		if !strings.HasPrefix(v, "v") {
			v = "v" + v
		}
		heading += " " + styleLogoTop.Render(v)
	}
	b.WriteString(heading + "  " +
		styleMeta.Render("Barebones SteelSeries Apex Pro TKL Gen 3 controller") + "\n\n")

	// Live keyboard summary snapshot
	hud := m.act.hudState()
	rtStr := "Off"
	if hud.RTEnabled {
		rtStr = fmt.Sprintf("On (%.1fmm %s)", hud.RTSensMM, hud.RTScope)
	}
	socdStr := "Off"
	if hud.SOCDOn {
		socdStr = "On (" + hud.SOCDPairs + ")"
	}
	slotName := fmt.Sprintf("Config %d", m.act.slot+1)
	if p := m.profiles.slots[m.act.slot]; p != nil && p.Name != "" {
		slotName = p.Name
	}

	b.WriteString(styleMeta.Render(fmt.Sprintf("  Device:     Apex Pro TKL Gen 3 • FW %s • %s • %s", fw, layout, region)) + "\n")
	b.WriteString(styleMeta.Render(fmt.Sprintf("  Profile:    Slot %d (%s) • Actuation %s", m.act.slot+1, slotName, hud.ActSummary)) + "\n")
	b.WriteString(styleMeta.Render(fmt.Sprintf("  Switches:   Rapid Trigger %s • Rapid Tap %s", rtStr, socdStr)) + "\n\n")

	b.WriteString(styleTitle.Render("  Sections") + "  " + styleDim.Render("(press 1-6, F1-F6, or ↑/↓ + Enter)") + "\n")
	for i, item := range overviewMenu {
		cursor := "  "
		nameStyle := styleMeta
		if i == m.overviewCursor {
			cursor = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#38BDF8")).Render("▸ ")
			nameStyle = styleTitle
		}
		keyBadge := styleModeDirect.Render(fmt.Sprintf("[%s]", item.key))
		b.WriteString(fmt.Sprintf("  %s%s %-10s  %s\n",
			cursor,
			keyBadge,
			nameStyle.Render(fmt.Sprintf("%-10s", item.name)),
			styleDim.Render(item.about),
		))
	}

	b.WriteString("\n")
	b.WriteString(styleMeta.Render("  Live changes apply immediately without touching flash memory.") + "\n")
	b.WriteString(styleMeta.Render("  To keep changes across power cycles, save to a slot in F4 Profiles.") + "\n")
}

func (m Model) renderHelpView(b *strings.Builder) {
	title, lines := helpContentForTab(m.tab)
	b.WriteString(styleTitle.Render("Help — "+title) + "  " + styleDim.Render("(press h or Esc to close)") + "\n\n")
	for _, ln := range lines {
		if ln.heading != "" {
			b.WriteString(styleModeDirect.Render("  "+ln.heading) + "\n")
			continue
		}
		if ln.key == "" && ln.desc == "" {
			b.WriteByte('\n')
			continue
		}
		if ln.key == "" {
			b.WriteString(styleMeta.Render("  "+ln.desc) + "\n")
			continue
		}
		b.WriteString(fmt.Sprintf("  %-18s  %s\n",
			styleTitle.Render(fmt.Sprintf("%-18s", ln.key)),
			styleMeta.Render(ln.desc),
		))
	}
}

type helpRow struct {
	heading string
	key     string
	desc    string
}

func helpContentForTab(tab activeTab) (string, []helpRow) {
	switch tab {
	case tabOverview:
		return "Overview & Global Keys", []helpRow{
			{heading: "Navigation"},
			{key: "Tab / Shift+Tab", desc: "Cycle through all sidebar pages"},
			{key: "F1 - F6", desc: "Jump directly to any page from anywhere"},
			{key: "1 - 6 / Enter", desc: "Open a section from the Overview menu"},
			{key: "Esc", desc: "Return to Overview (or cancel an open edit)"},
			{key: "h  or  ?", desc: "Toggle contextual help for the current page"},
			{key: "q  or  Ctrl+C", desc: "Quit ggez (keeps active live settings applied)"},
			{},
			{heading: "Live vs. Saved Settings"},
			{desc: "Edits in RGB, OLED, Actuation & Remap apply live in keyboard RAM."},
			{desc: "Open F4 Profiles and press s (or S) to save permanently to flash."},
		}

	case tabRGB:
		return "F1 RGB Lighting", []helpRow{
			{heading: "Controls"},
			{key: "↑ / ↓  (k / j)", desc: "Select Red, Green, Blue, or Brightness slider"},
			{key: "← / →", desc: "Adjust selected slider by ±5 (or mouse wheel)"},
			{key: "[ / ]  Shift+←/→", desc: "Fine-adjust slider by ±1"},
			{key: "PgUp / PgDn", desc: "Jump slider by ±25"},
			{key: "Home / End", desc: "Set slider to minimum (0) or maximum"},
			{key: "1 - 7  /  0", desc: "Color presets (Red..White) or 0 for Off"},
			{key: "Enter / Space", desc: "Apply current color to all keys"},
			{key: "r", desc: "Restore the keyboard's onboard lighting"},
			{},
			{desc: "Note: Direct RGB is temporary until you press r or unplug."},
		}

	case tabOLED:
		return "F2 OLED Display", []helpRow{
			{heading: "Display Modes"},
			{key: "1 - 6  or  ← / →", desc: "Switch mode: Banner, Text, Clock, Pattern, Blank, HUD"},
			{key: "[6] Status HUD", desc: "Shows live Actuation, Rapid Trigger & SOCD (auto-updates)"},
			{key: "e", desc: "Edit custom text inline (use | to split into 2 lines)"},
			{key: "s", desc: "Cycle text font size (Auto / 1x / 2x / 3x)"},
			{key: "i", desc: "Invert black/white pixels"},
			{key: "Enter / Space", desc: "Send current preview frame to the OLED"},
			{key: "r", desc: "Restore the keyboard's default OLED screen"},
			{},
			{desc: "Tip: To store your OLED image permanently, press S in F4 Profiles."},
		}

	case tabActuation:
		return "F3 OmniPoint 3.0 Actuation", []helpRow{
			{heading: "Controls"},
			{key: "↑ / ↓  (k / j)", desc: "Select Target, Actuation, Rapid Trigger, SOCD, Protection, Slot"},
			{key: "← / →", desc: "Adjust slider (±0.1mm), toggle setting, or pick slot"},
			{key: "PgUp / PgDn", desc: "Jump Actuation or RT sensitivity by ±0.5mm"},
			{key: "1 / 2 / 3 / 4", desc: "Quick actuation presets: 0.2, 1.0, 1.8, or 3.0 mm"},
			{key: "m", desc: "Pick individual keys on the keymap (Space toggle, c clear)"},
			{key: "[ / ]", desc: "Adjust Protection Mode distance when Protection is focused"},
			{key: "o", desc: "Show live Actuation / RT / SOCD Status HUD on the OLED"},
			{key: "Enter on Slot", desc: "Load that onboard Config 1-5 from keyboard memory"},
			{},
			{desc: "Changes take effect immediately; save to flash in F4 Profiles."},
		}

	case tabProfiles:
		return "F4 Onboard Profiles", []helpRow{
			{heading: "Slot Actions"},
			{key: "↑ / ↓  or  1 - 5", desc: "Highlight an onboard keyboard slot (Config 1-5)"},
			{key: "Enter  or  a", desc: "Load slot into F3 Actuation and activate it on keyboard"},
			{key: "s", desc: "Save current F3/F5 settings to slot (keeps existing OLED)"},
			{key: "S  (Shift+s)", desc: "Save current F3/F5 settings AND current F2 OLED image"},
			{key: "e", desc: "Export highlighted slot to human-readable JSON in backups/"},
			{key: "b  /  B", desc: "Back up selected slot (b) or all 5 slots (B) as .bin"},
			{key: "r", desc: "Re-read all 5 slots from keyboard flash"},
			{},
			{desc: "Safety: Every save auto-backs up first and verifies every byte."},
		}

	case tabRemap:
		return "F5 Key Remapping", []helpRow{
			{heading: "Controls"},
			{key: "1 / 2 / 3", desc: "Switch layer: Normal, Fn (held), or Dual Actuation"},
			{key: "↑ / ↓  (k / j)", desc: "Select a custom remap entry"},
			{key: "a  or  Enter", desc: "Add or edit a remap: <key>=<target>"},
			{key: "d  or  Del", desc: "Reset the highlighted key back to default"},
			{key: "f", desc: "Change which key triggers the Fn layer (default: SS)"},
			{key: "r", desc: "Re-read active layer bindings from the keyboard"},
			{},
			{heading: "Target Examples"},
			{desc: "caps=esc  •  caps=ctrl+a  •  p=media:play  •  q=mouse:right  •  caps=disabled"},
			{desc: "The 9 built-in SteelSeries Fn shortcuts are always preserved."},
		}

	case tabEvents:
		return "F6 Hardware Events", []helpRow{
			{heading: "Controls & Purpose"},
			{key: "c", desc: "Clear the live event log"},
			{},
			{desc: "Displays hardware sync notifications sent by the keyboard when"},
			{desc: "you trigger built-in SteelSeries (SS) key shortcuts:"},
			{desc: "  SS+F9 (Profile) • SS+F10 (Macro) • SS+F11/F12 (Brightness)"},
			{desc: "  SS+I/O (Actuation) • SS+T (Rapid Trigger) • SS+Q (Rapid Tap)"},
			{desc: "  SS+Win (Windows Key Lock)"},
		}

	default:
		return "ggez", nil
	}
}
