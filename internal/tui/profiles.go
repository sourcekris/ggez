package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/sourcekris/ggez/internal/apex"
)

type profileLoadedMsg struct {
	slot       uint8
	prof       *apex.OnboardProfile
	err        error
	continueAll bool
	startupSeed bool
}

type profileBackupMsg struct {
	paths []string
	err   error
}

type profilesState struct {
	selected int
	loading  bool
	loaded   bool
	slots    [apex.ProfileSlotCount]*apex.OnboardProfile
	errs     [apex.ProfileSlotCount]string
}

func newProfilesState() profilesState {
	return profilesState{selected: 0}
}

func (m Model) readProfileSlotCmd(slot uint8, continueAll, startupSeed bool) tea.Cmd {
	kb := m.kb
	return func() tea.Msg {
		if kb == nil {
			return profileLoadedMsg{slot: slot, continueAll: continueAll, startupSeed: startupSeed}
		}
		p, err := kb.ReadOnboardProfile(slot)
		return profileLoadedMsg{
			slot:        slot,
			prof:        p,
			err:         err,
			continueAll: continueAll,
			startupSeed: startupSeed,
		}
	}
}

func (m Model) handleProfileLoaded(msg profileLoadedMsg) (tea.Model, tea.Cmd) {
	if int(msg.slot) < apex.ProfileSlotCount {
		m.profiles.slots[msg.slot] = msg.prof
		if msg.err != nil {
			m.profiles.errs[msg.slot] = msg.err.Error()
		} else {
			m.profiles.errs[msg.slot] = ""
		}
	}

	// On initial startup, silently adopt Slot 0 into F3 Actuation if the user
	// has not touched any actuation settings yet.
	if msg.startupSeed {
		if msg.prof != nil && msg.prof.Valid() && !m.act.live {
			m.act.adoptProfile(msg.prof)
			m.statusLine = fmt.Sprintf("Synced Slot 1 (%q, CRC OK) into F3 Actuation — press Tab / F1-F4", msg.prof.Name)
		}
		return m, nil
	}

	if msg.continueAll && int(msg.slot)+1 < apex.ProfileSlotCount {
		nextSlot := msg.slot + 1
		m.statusLine = fmt.Sprintf("Reading onboard flash slot %d/%d...", nextSlot+1, apex.ProfileSlotCount)
		return m, m.readProfileSlotCmd(nextSlot, true, false)
	}

	m.profiles.loading = false
	m.profiles.loaded = true
	validCount := 0
	for _, p := range m.profiles.slots {
		if p != nil && p.Valid() {
			validCount++
		}
	}
	m.errLine = ""
	m.statusLine = fmt.Sprintf("Read %d/%d onboard flash slots (STM32 CRC-32 verified, read-only)", validCount, apex.ProfileSlotCount)
	return m, nil
}

func (m Model) startReadAllProfiles() (tea.Model, tea.Cmd) {
	if m.profiles.loading {
		return m, nil
	}
	m.profiles.loading = true
	m.errLine = ""
	m.statusLine = fmt.Sprintf("Reading onboard flash slot 1/%d...", apex.ProfileSlotCount)
	return m, m.readProfileSlotCmd(0, true, false)
}

func (m Model) updateProfilesKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "up", "k":
		if m.profiles.selected > 0 {
			m.profiles.selected--
		} else {
			m.profiles.selected = apex.ProfileSlotCount - 1
		}
		return m, nil

	case "down", "j":
		m.profiles.selected = (m.profiles.selected + 1) % apex.ProfileSlotCount
		return m, nil

	case "1", "2", "3", "4", "5":
		m.profiles.selected = int(msg.String()[0] - '1')
		return m, nil

	case "r":
		return m.startReadAllProfiles()

	case "enter", "a":
		p := m.profiles.slots[m.profiles.selected]
		if p == nil {
			m.errLine = "Slot not loaded yet — press r to read from flash"
			return m, nil
		}
		m.act.adoptProfile(p)
		cmd := m.sendLoadSlot(p.Slot)
		return m, m.withAutoHUD(cmd)

	case "b":
		p := m.profiles.slots[m.profiles.selected]
		if p == nil {
			m.errLine = "Slot not loaded yet — press r to read from flash"
			return m, nil
		}
		return m, saveBackupsCmd([]*apex.OnboardProfile{p})

	case "B":
		var list []*apex.OnboardProfile
		for _, p := range m.profiles.slots {
			if p != nil {
				list = append(list, p)
			}
		}
		if len(list) == 0 {
			m.errLine = "No slots loaded yet — press r to read from flash"
			return m, nil
		}
		return m, saveBackupsCmd(list)
	}
	return m, nil
}

func saveBackupsCmd(profiles []*apex.OnboardProfile) tea.Cmd {
	return func() tea.Msg {
		if err := os.MkdirAll("backups", 0o755); err != nil {
			return profileBackupMsg{err: fmt.Errorf("create backups dir: %w", err)}
		}
		stamp := time.Now().Format("20060102-150405")
		var paths []string
		for _, p := range profiles {
			safe := sanitizeFilename(p.Name)
			if safe == "" {
				safe = fmt.Sprintf("slot%d", p.Slot+1)
			}
			fname := fmt.Sprintf("slot-%d-%s-%s.bin", p.Slot+1, safe, stamp)
			full := filepath.Join("backups", fname)
			if err := os.WriteFile(full, p.Raw[:], 0o644); err != nil {
				return profileBackupMsg{paths: paths, err: err}
			}
			paths = append(paths, full)
		}
		return profileBackupMsg{paths: paths}
	}
}

func sanitizeFilename(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == ' ' || r == '-' || r == '_':
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

func (m Model) renderProfilesTab(b *strings.Builder) {
	badge := styleModeDirect.Render("Read-Only Flash Inspector")
	if m.profiles.loading {
		badge = styleModeOnboard.Render("Reading Flash...")
	}
	b.WriteString(fmt.Sprintf("Onboard Flash: %s    %s\n\n", badge, styleMeta.Render("5 slots × 12,324 bytes (STM32 CRC-32)")))

	// 5-slot summary table
	for i := 0; i < apex.ProfileSlotCount; i++ {
		cursor := "  "
		if i == m.profiles.selected {
			cursor = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#38BDF8")).Render("▸ ")
		}

		p := m.profiles.slots[i]
		errTxt := m.profiles.errs[i]
		var row string
		switch {
		case p != nil:
			crcBadge := styleModeDirect.Render("CRC OK")
			if !p.Valid() {
				crcBadge = styleStatusErr.Render("CRC BAD")
			}
			name := p.Name
			if name == "" {
				name = fmt.Sprintf("Slot %d", i+1)
			}
			nameStyle := styleMeta
			if i == m.profiles.selected {
				nameStyle = styleTitle
			}
			row = fmt.Sprintf("[%d] %-20s  %s  ACT %-9s  RT %-11s  SOCD %s",
				i+1,
				nameStyle.Render(fmt.Sprintf("%-20s", name)),
				crcBadge,
				p.ActuationSummary(),
				p.RapidTriggerSummary(),
				p.RapidTapSummary(),
			)
		case errTxt != "":
			row = fmt.Sprintf("[%d] %s", i+1, styleStatusErr.Render(errTxt))
		default:
			row = fmt.Sprintf("[%d] %s", i+1, styleDim.Render("(not loaded — press r to read)"))
		}
		b.WriteString(cursor + row + "\n")
	}

	b.WriteString("\n")

	// Detailed inspector + stored OLED Braille preview for selected slot
	p := m.profiles.slots[m.profiles.selected]
	if p == nil {
		b.WriteString(styleMeta.Render("  Press [r] to read all 5 slots from onboard flash (100% read-only).") + "\n\n")
		return
	}

	crcState := "VALID"
	if !p.ValidCRC() {
		crcState = fmt.Sprintf("MISMATCH (calc 0x%08X)", p.ComputedCRC)
	}
	protDist := byte(0)
	if d, ok := p.ProtectionDistance[0x1A]; ok {
		protDist = d
	}

	b.WriteString(fmt.Sprintf("%s  Schema %d/%d  •  CRC 0x%08X (%s)\n",
		styleTitle.Render(fmt.Sprintf("Slot %d (%s)", p.Slot+1, p.Name)),
		p.Schema, p.DeviceSchema, p.StoredCRC, crcState,
	))
	b.WriteString(styleMeta.Render(fmt.Sprintf(
		"Fn Key: %s (0x%02X)  •  Protection: %dms (dist %d)  •  Dual Act: %d keys",
		apex.KeyName(p.MetaToggleHID), p.MetaToggleHID,
		p.ProtectionDurationMS, protDist,
		len(p.SecondActuation),
	)) + "\n")
	b.WriteString(styleMeta.Render(fmt.Sprintf(
		"Remaps: %d custom normal, %d custom Fn (+%d stock 0x62 preserved)",
		p.NormalCustomCount, p.MetaCustomCount, p.MetaFnActionCount,
	)) + "\n")
	b.WriteString(styleMeta.Render("Stored Onboard OLED Bitmap (offset 2010):") + "\n")
	b.WriteString(styleOLEDFrame.Render(p.OLEDBitmap().RenderBraille()) + "\n\n")
}
