package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/sourcekris/ggez/internal/apex"
)

func TestModelSlidersAndView(t *testing.T) {
	m := New(nil, apex.Status{
		Firmware:   "1.19.7",
		LayoutName: "US (ANSI)",
		RegionName: "US",
	}).WithVersion("0.7.0")
	if !strings.Contains(m.View(), "v0.7.0") {
		t.Fatalf("expected overview to display version v0.7.0")
	}

	// Launch lands on the Overview greeting page.
	if m.tab != tabOverview {
		t.Fatalf("initial tab = %v, want tabOverview", m.tab)
	}
	if !strings.Contains(m.View(), "Welcome to ggez") {
		t.Fatalf("Overview view missing greeting header")
	}

	// Open F1 RGB and test sliders.
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyF1})
	m = next.(Model)
	view := m.View()
	for _, want := range []string{"█▀▀▀", "Apex Pro TKL Gen 3", "1.19.7", "US (ANSI)", "Red", "Green", "Blue", "Brightness", "Onboard Profile"} {
		if !strings.Contains(view, want) {
			t.Fatalf("View() missing %q", want)
		}
	}

	// Move down to Green slider and verify focus cycles cleanly.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(Model)
	if m.focused != sliderGreen {
		t.Fatalf("focused = %v, want sliderGreen", m.focused)
	}

	// Adjust green up by 5 and verify async command scheduled.
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m = next.(Model)
	if m.g != 5 {
		t.Fatalf("g = %d, want 5", m.g)
	}
	if cmd == nil {
		t.Fatalf("expected async HID command to be scheduled")
	}

	// Simulate successful HID reply.
	next, _ = m.Update(rgbAppliedMsg{color: m.outputColor()})
	m = next.(Model)
	if !m.directRGB {
		t.Fatalf("expected directRGB=true after rgbAppliedMsg")
	}
	if !strings.Contains(m.View(), "Custom Color") {
		t.Fatalf("expected Custom Color badge in view")
	}
}

func TestModelOLEDTabAndInlineEdit(t *testing.T) {
	m := New(nil, apex.Status{Firmware: "1.19.7"})

	// Jump to F2 OLED tab.
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyF2})
	m = next.(Model)
	if m.tab != tabOLED {
		t.Fatalf("tab = %v, want tabOLED", m.tab)
	}
	view := m.View()
	if !strings.Contains(view, "128×40 monochrome") || !strings.Contains(view, "[1] Banner") {
		t.Fatalf("OLED view missing expected elements")
	}

	// Press 'e' to edit text, type '!', press Enter.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	m = next.(Model)
	if !m.oledEditing {
		t.Fatalf("expected oledEditing=true")
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'!'}})
	m = next.(Model)
	if !strings.HasSuffix(m.oledText, "!") {
		t.Fatalf("expected '!' appended to oledText, got %q", m.oledText)
	}
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	if m.oledEditing {
		t.Fatalf("expected oledEditing=false after Enter")
	}
	if cmd == nil {
		t.Fatalf("expected OLED apply command after Enter")
	}
}

func TestModelActuationTabAndKeymap(t *testing.T) {
	m := New(nil, apex.Status{Firmware: "1.19.7"})

	// Jump straight to F3 Actuation tab.
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyF3})
	m = next.(Model)
	if m.tab != tabActuation {
		t.Fatalf("tab = %v, want tabActuation", m.tab)
	}
	view := m.View()
	for _, want := range []string{"Actuation & Switches", "Actuation", "Rapid Trig", "Rapid Tap", "SPACE"} {
		if !strings.Contains(view, want) {
			t.Fatalf("Actuation view missing %q", want)
		}
	}

	// Quick preset '1' sets actuation to 0.2 mm (level 2) and schedules HID write.
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'1'}})
	m = next.(Model)
	if m.act.curDepth != 2 || m.act.levels[0x1A] != 2 {
		t.Fatalf("expected depth=2 on preset 1, got cur=%d W=%d", m.act.curDepth, m.act.levels[0x1A])
	}
	if cmd == nil {
		t.Fatalf("expected actuation HID command")
	}

	// Press 'm' to enter keymap selection mode and toggle a key.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	m = next.(Model)
	if !m.act.mapMode || m.act.scope != scopeCustom {
		t.Fatalf("expected mapMode=true and scopeCustom")
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(Model)
	if m.act.mapMode {
		t.Fatalf("expected mapMode=false after Esc")
	}

	// Press 'o' on Actuation tab to activate Status HUD on OLED.
	next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'o'}})
	m = next.(Model)
	if m.oledMode != oledHUD {
		t.Fatalf("oledMode = %v, want oledHUD", m.oledMode)
	}
	if cmd == nil {
		t.Fatalf("expected OLED HUD command on 'o'")
	}
	next, _ = m.Update(oledAppliedMsg{desc: "Status HUD"})
	m = next.(Model)
	if !m.oledLive {
		t.Fatalf("expected oledLive=true")
	}
	// Verify HUD state reflects updated actuation & SOCD.
	m.act.socd = socdAD
	hud := m.act.hudState()
	if !hud.SOCDOn || hud.SOCDPairs != "A+D" {
		t.Fatalf("unexpected hud SOCD state: %+v", hud)
	}
}

func TestModelProfilesTabAndAdopt(t *testing.T) {
	m := New(nil, apex.Status{Firmware: "1.19.7"})
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyF4})
	m = next.(Model)
	if m.tab != tabProfiles {
		t.Fatalf("tab = %v, want tabProfiles", m.tab)
	}

	prof := &apex.OnboardProfile{
		Slot:                 0,
		Schema:               apex.ExpectedSchema,
		DeviceSchema:         apex.ExpectedDevSchema,
		Name:                 "Config 1",
		MetaToggleHID:        0xF0,
		ProtectionDurationMS: 500,
		PrimaryActuation:     map[byte]int{0x1A: 6},
		ReleaseModes:         map[byte]apex.ReleaseMode{0x1A: apex.ReleaseModeRapidTrigger},
		RTSensitivity:        map[byte]uint8{0x1A: 3},
		ProtectionDistance:   map[byte]uint8{0x1A: 20},
		RapidTapEnabled:      true,
		RapidTapPairs:        []apex.RapidTapPair{{HID1: 0x04, HID2: 0x07}},
	}
	next, _ = m.Update(profileLoadedMsg{slot: 0, prof: prof})
	m = next.(Model)

	view := m.View()
	for _, want := range []string{"Onboard Profiles", "Config 1", "OK"} {
		if !strings.Contains(view, want) {
			t.Fatalf("Profiles view missing %q", want)
		}
	}

	// Press Enter to adopt into F3 Actuation.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	if m.act.levels[0x1A] != 6 || m.act.rtModes[0x1A] != apex.ReleaseModeRapidTrigger || m.act.socd != socdAD {
		t.Fatalf("adoptProfile did not copy expected settings into F3 Actuation")
	}

	// Press 's' to enter flash-save confirmation, then Esc to cancel safely.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	m = next.(Model)
	if !m.profiles.confirmSave || !strings.Contains(m.View(), "SAVE TO") {
		t.Fatalf("expected flash save confirmation banner")
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(Model)
	if m.profiles.confirmSave {
		t.Fatalf("expected Esc to cancel flash save confirmation")
	}
}

func TestModelRemapTab(t *testing.T) {
	m := New(nil, apex.Status{Firmware: "1.19.7"})
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyF5})
	m = next.(Model)
	if m.tab != tabRemap {
		t.Fatalf("tab = %v, want tabRemap", m.tab)
	}
	m.remap.loaded[apex.LayerNormal] = true
	m.remap.layers[apex.LayerNormal] = map[byte]apex.Binding{
		0x39: apex.BindingKeyboard(0x29), // Caps -> Esc
	}
	view := m.View()
	if !strings.Contains(view, "Key Remapping") || !strings.Contains(view, "Caps") || !strings.Contains(view, "Esc") {
		t.Fatalf("Remap view missing expected binding display")
	}
}

func TestModelEventsTab(t *testing.T) {
	m := New(nil, apex.Status{Firmware: "1.19.7"})
	m.events.connected = true
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyF6})
	m = next.(Model)
	if m.tab != tabEvents {
		t.Fatalf("tab = %v, want tabEvents", m.tab)
	}
	next, _ = m.Update(hwEventMsg{ev: apex.DecodeEvent([]byte{0xB2, 0x01, 0, 0, 0, 0, 0, 0}, m.oledClockTime)})
	m = next.(Model)
	view := m.View()
	if !strings.Contains(view, "Hardware Events") || !strings.Contains(view, "profile_switch") {
		t.Fatalf("Events view missing decoded event")
	}
}

func TestAllTabsFitDefault30RowTerminal(t *testing.T) {
	m := New(nil, apex.Status{Firmware: "1.19.7", LayoutName: "US (ANSI)", RegionName: "US"}).WithVersion("0.7.0")
	for s := uint8(0); s < apex.ProfileSlotCount; s++ {
		m.profiles.slots[s] = &apex.OnboardProfile{
			Slot:                 s,
			Schema:               apex.ExpectedSchema,
			DeviceSchema:         apex.ExpectedDevSchema,
			Name:                 "WASD Rapid Trigger",
			MetaToggleHID:        0xF0,
			ProtectionDurationMS: 500,
			PrimaryActuation:     map[byte]int{0x1A: 20},
			ReleaseModes:         map[byte]apex.ReleaseMode{0x1A: apex.ReleaseModeRapidTrigger},
			RTSensitivity:        map[byte]uint8{0x1A: 2},
			ProtectionDistance:   map[byte]uint8{0x1A: 20},
		}
	}
	m.profiles.loaded = true

	for tab := activeTab(0); tab < tabCount; tab++ {
		m.tab = tab
		for _, helpMode := range []bool{false, true} {
			m.showHelp = helpMode
			v := m.View()
			lines := strings.Split(v, "\n")
			if len(lines) > 28 {
				t.Errorf("tab %d (help=%v) natural height = %d rows (exceeds 28-row budget)", tab, helpMode, len(lines))
			}
			maxW := 0
			for _, ln := range lines {
				if w := lipgloss.Width(ln); w > maxW {
					maxW = w
				}
			}
			if maxW > 118 {
				t.Errorf("tab %d (help=%v) natural width = %d cols (exceeds 118-col budget)", tab, helpMode, maxW)
			}
			if !helpMode {
				t.Logf("tab %d natural size = %dx%d", tab, maxW, len(lines))
			}
		}
	}
	m.showHelp = false

	// Verify 'h' toggles contextual help on and Esc closes it.
	m.tab = tabRGB
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'h'}})
	m = next.(Model)
	if !m.showHelp || !strings.Contains(m.View(), "Help — F1 RGB Lighting") {
		t.Fatalf("expected 'h' to open F1 RGB help screen")
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(Model)
	if m.showHelp {
		t.Fatalf("expected Esc to close help screen")
	}

	// Verify height maximization fills a 120x30 and 150x42 terminal cleanly.
	for _, sz := range []struct{ w, h int }{{120, 30}, {150, 42}} {
		next, _ := m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		sized := next.(Model)
		for tab := activeTab(0); tab < tabCount; tab++ {
			sized.tab = tab
			gotH := len(strings.Split(sized.View(), "\n"))
			if gotH != sz.h {
				t.Errorf("tab %d at %dx%d rendered %d rows, want %d", tab, sz.w, sz.h, gotH, sz.h)
			}
		}
	}
}
