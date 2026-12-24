package barracudamod

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sourcekris/ggez/internal/barracuda"
	"github.com/sourcekris/ggez/internal/hid"
)

func TestBarracudaTUIInteractions(t *testing.T) {
	m := NewTUI(nil, barracuda.StatusSnapshot{
		HID:            hid.DeviceInfo{VendorID: barracuda.VendorID, ProductID: barracuda.PIDYSTech},
		Bridge:         barracuda.BridgeYSTech,
		ModelName:      "Razer Barracuda X (2022)",
		ShortName:      "Barracuda X",
		Firmware:       "1.7.0.0",
		Linked:         true,
		BatteryPercent: 56,
		VoltageMV:      3870,
		RSSI:           -51,
		HasRSSI:        true,
		EQPreset:       barracuda.EQDefault,
		StandbyMin:     15,
	})

	// Adjust band 0 up twice, then apply Custom EQ.
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if !m.eqDirty || m.customEQ[0] != 2 {
		t.Fatalf("expected band 0 = +2 dirty, got %d dirty=%v", m.customEQ[0], m.eqDirty)
	}
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("expected apply cmd on Enter")
	}
	m.Update(cmd())
	if m.preset != barracuda.EQCustom || m.eqDirty {
		t.Fatalf("expected Custom preset saved cleanly, got preset=%v dirty=%v", m.preset, m.eqDirty)
	}

	// Switch to Game preset via '2'.
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'2'}})
	m.Update(cmd())
	if m.preset != barracuda.EQGame {
		t.Fatalf("expected EQGame, got %v", m.preset)
	}

	// Switch to F2 Power & Modes, step Standby (15 -> 30), toggle DND, and test PowerOff confirmation.
	m.SetTab(tabBarracudaPower)
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m.Update(cmd())
	if m.standbyMin != 30 {
		t.Fatalf("expected standby 30m, got %d", m.standbyMin)
	}

	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeySpace})
	m.Update(cmd())
	if !m.dnd {
		t.Fatalf("expected DND enabled")
	}

	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.CapturesInput() {
		t.Fatalf("expected power-off confirmation to capture input")
	}
	// Cancel with Esc.
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.CapturesInput() {
		t.Fatalf("expected Esc to cancel power-off confirmation")
	}

	// Confirm offline rendering doesn't panic and mentions offline state.
	off := NewTUI(nil, barracuda.StatusSnapshot{
		ModelName: "Razer Barracuda X (2022)",
		Bridge:    barracuda.BridgeYSTech,
		Linked:    false,
	})
	var b strings.Builder
	off.ViewTab(tabBarracudaEQ, &b)
	if !strings.Contains(b.String(), "Offline") {
		t.Fatalf("expected offline indicator in EQ tab:\n%s", b.String())
	}
}
