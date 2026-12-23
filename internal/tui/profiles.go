package tui

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/sourcekris/ggez/internal/apex"
	"github.com/sourcekris/ggez/internal/oled"
	"github.com/sourcekris/ggez/internal/profilecfg"
)

type profileLoadedMsg struct {
	slot        uint8
	prof        *apex.OnboardProfile
	err         error
	continueAll bool
	startupSeed bool
}

type profileBackupMsg struct {
	paths []string
	err   error
}

type profileJSONExportMsg struct {
	path string
	err  error
}

type profileSavedMsg struct {
	slot       uint8
	prof       *apex.OnboardProfile
	backupPath string
	err        error
}

type profilesState struct {
	selected      int
	loading       bool
	loaded        bool
	saving        bool
	confirmSave   bool
	confirmOLED   bool // true when user pressed 'S' to also persist current OLED bitmap
	slots         [apex.ProfileSlotCount]*apex.OnboardProfile
	errs          [apex.ProfileSlotCount]string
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
			if msg.prof.MetaToggleHID != 0 {
				m.remap.fnKey = msg.prof.MetaToggleHID
			}
			m.statusLine = fmt.Sprintf("Synced Slot 1 (%q, CRC OK) into F3 Actuation — press Tab / F1-F5", msg.prof.Name)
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
	if m.profiles.saving {
		return m, nil
	}
	if m.profiles.confirmSave {
		switch msg.String() {
		case "y", "Y":
			m.profiles.confirmSave = false
			m.profiles.saving = true
			includeOLED := m.profiles.confirmOLED
			slot := uint8(m.profiles.selected)
			m.errLine = ""
			m.statusLine = fmt.Sprintf("Backing up, erasing, flashing & verifying Slot %d (~2-3s, do not unplug)...", slot+1)
			return m, m.flashSaveSlotCmd(slot, includeOLED)
		case "n", "N", "esc":
			m.profiles.confirmSave = false
			m.statusLine = "Flash save cancelled (flash untouched)"
			return m, nil
		}
		return m, nil
	}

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
		if p.MetaToggleHID != 0 {
			m.remap.fnKey = p.MetaToggleHID
		}
		cmd := m.sendLoadSlot(p.Slot)
		return m, m.withAutoHUD(cmd)

	case "s", "S":
		p := m.profiles.slots[m.profiles.selected]
		if p == nil {
			m.errLine = "Slot not loaded yet — press r to read from flash first"
			return m, nil
		}
		m.profiles.confirmSave = true
		m.profiles.confirmOLED = (msg.String() == "S")
		m.errLine = ""
		return m, nil

	case "b":
		p := m.profiles.slots[m.profiles.selected]
		if p == nil {
			m.errLine = "Slot not loaded yet — press r to read from flash"
			return m, nil
		}
		return m, saveBackupsCmd([]*apex.OnboardProfile{p})

	case "e":
		p := m.profiles.slots[m.profiles.selected]
		if p == nil {
			m.errLine = "Slot not loaded yet — press r to read from flash"
			return m, nil
		}
		return m, exportJSONCmd(p)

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

func (m Model) flashSaveSlotCmd(slot uint8, includeOLED bool) tea.Cmd {
	kb := m.kb
	levels := maps.Clone(m.act.levels)
	rtModes := maps.Clone(m.act.rtModes)
	rtSens := maps.Clone(m.act.rtSens)
	protMS := m.act.protMS
	protDist := m.act.protDist
	socdOn := m.act.socd != socdOff
	socdPairs := m.act.socd.pairs()
	fnKey := m.remap.fnKey
	var loadedLayers [3]bool
	var layerCopies [3]map[byte]apex.Binding
	for i := 0; i < 3; i++ {
		loadedLayers[i] = m.remap.loaded[i]
		if m.remap.loaded[i] {
			layerCopies[i] = maps.Clone(m.remap.layers[i])
		}
	}
	var oledBmp *oled.Bitmap
	if includeOLED {
		oledBmp = m.currentOLEDBitmap()
	}

	return func() tea.Msg {
		if kb == nil {
			return profileSavedMsg{slot: slot, err: fmt.Errorf("no keyboard connected")}
		}
		// Always read the current flash image fresh for true read-modify-write.
		prof, err := kb.ReadOnboardProfile(slot)
		if err != nil {
			return profileSavedMsg{slot: slot, err: fmt.Errorf("pre-write read failed: %w", err)}
		}
		// Save automatic pre-write safety backup.
		if err := os.MkdirAll("backups", 0o755); err != nil {
			return profileSavedMsg{slot: slot, err: fmt.Errorf("create backups dir: %w", err)}
		}
		stamp := time.Now().Format("20060102-150405")
		backupPath := filepath.Join("backups", fmt.Sprintf("pre-write-slot-%d-%s.bin", slot+1, stamp))
		if err := os.WriteFile(backupPath, prof.Raw[:], 0o644); err != nil {
			return profileSavedMsg{slot: slot, err: fmt.Errorf("save pre-write backup: %w", err)}
		}

		// Apply staged F3 Actuation + Protection + SOCD + F5 Remap + optional F2 OLED.
		prof.SetPrimaryActuation(levels)
		prof.SetReleaseModes(rtModes)
		prof.SetRTSensitivity(rtSens)
		protMap := make(map[byte]uint8, len(apex.AnalogKeys))
		for _, code := range apex.AnalogKeys {
			protMap[code] = protDist
		}
		prof.SetProtection(protMS, protMap)
		prof.SetRapidTap(socdOn, socdPairs)
		if fnKey != 0 {
			prof.SetMetaToggleHID(fnKey)
		}
		for i := 0; i < 3; i++ {
			if loadedLayers[i] {
				prof.SetBindings(apex.MappingLayer(i), layerCopies[i])
			}
		}
		if oledBmp != nil {
			prof.SetOLED(oledBmp)
		}

		if err := kb.WriteOnboardProfile(slot, prof, true); err != nil {
			return profileSavedMsg{slot: slot, backupPath: backupPath, err: err}
		}
		return profileSavedMsg{slot: slot, prof: prof, backupPath: backupPath}
	}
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

func exportJSONCmd(p *apex.OnboardProfile) tea.Cmd {
	return func() tea.Msg {
		if err := os.MkdirAll("backups", 0o755); err != nil {
			return profileJSONExportMsg{err: fmt.Errorf("create backups dir: %w", err)}
		}
		safe := sanitizeFilename(p.Name)
		if safe == "" {
			safe = fmt.Sprintf("slot%d", p.Slot+1)
		}
		outPath := filepath.Join("backups", fmt.Sprintf("slot-%d-%s.json", p.Slot+1, safe))
		cfg := profilecfg.ExportFromProfile(p)
		if err := profilecfg.SaveFile(outPath, cfg); err != nil {
			return profileJSONExportMsg{err: err}
		}
		return profileJSONExportMsg{path: outPath}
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
	badge := styleModeDirect.Render("Flash Inspector & Persistence")
	if m.profiles.saving {
		badge = styleStatusErr.Render("WRITING FLASH — DO NOT UNPLUG")
	} else if m.profiles.loading {
		badge = styleModeOnboard.Render("Reading Flash...")
	}
	b.WriteString(fmt.Sprintf("Onboard Flash: %s  %s\n", badge, styleMeta.Render("5 slots × 12,324B (CRC-32)")))

	if m.profiles.confirmSave {
		p := m.profiles.slots[m.profiles.selected]
		name := fmt.Sprintf("Slot %d", m.profiles.selected+1)
		if p != nil && p.Name != "" {
			name = fmt.Sprintf("Slot %d (%q)", p.Slot+1, p.Name)
		}
		oledNote := "preserves OLED"
		if m.profiles.confirmOLED {
			oledNote = "+ overwrites OLED"
		}
		b.WriteString(styleStatusErr.Render(fmt.Sprintf(
			"CONFIRM FLASH WRITE to %s (%s)? [y] Flash  [n/Esc] Cancel", name, oledNote)) + "\n")
	}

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

	b.WriteString(fmt.Sprintf("%s  Schema %d/%d • CRC 0x%08X (%s)\n",
		styleTitle.Render(fmt.Sprintf("Slot %d (%s)", p.Slot+1, p.Name)),
		p.Schema, p.DeviceSchema, p.StoredCRC, crcState,
	))
	b.WriteString(styleMeta.Render(fmt.Sprintf(
		"Fn: %s • Prot: %dms/d%d • Dual: %d • Remaps: %d norm, %d Fn (+%d stock)",
		apex.KeyName(p.MetaToggleHID),
		p.ProtectionDurationMS, protDist,
		len(p.SecondActuation),
		p.NormalCustomCount, p.MetaCustomCount, p.MetaFnActionCount,
	)) + "\n")
	b.WriteString(styleOLEDFrame.Render(p.OLEDBitmap().RenderBraille()) + "\n")
}
