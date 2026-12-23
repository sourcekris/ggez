package tui

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/sourcekris/ggez/internal/apex"
)

type remapLoadedMsg struct {
	layer    apex.MappingLayer
	bindings map[byte]apex.Binding
	err      error
}

type remapAppliedMsg struct {
	layer apex.MappingLayer
	desc  string
	err   error
}

type remapEntry struct {
	hid     byte
	binding apex.Binding
}

type remapState struct {
	layer    apex.MappingLayer
	loading  bool
	loaded   [3]bool
	layers   [3]map[byte]apex.Binding
	fnKey    byte
	selected int

	editing   bool
	editFnKey bool
	input     string
}

func newRemapState() remapState {
	return remapState{
		layer: apex.LayerNormal,
		fnKey: 0xF0, // factory SteelSeries/Fn key
	}
}

func (r *remapState) customEntries() []remapEntry {
	m := r.layers[r.layer]
	if len(m) == 0 {
		return nil
	}
	var out []remapEntry
	for _, code := range r.layer.HIDOrder() {
		b, ok := m[code]
		if !ok {
			continue
		}
		if b.IsBlankFor(r.layer, code) {
			continue
		}
		// Keep stock 0x62 firmware Fn shortcuts summarized separately so users
		// don't accidentally delete built-in brightness/OLED shortcuts.
		if r.layer == apex.LayerMeta && b.Function == apex.FnFirmwareMeta {
			continue
		}
		out = append(out, remapEntry{hid: code, binding: b})
	}
	return out
}

func (r *remapState) stockFnKeys() []string {
	m := r.layers[apex.LayerMeta]
	if len(m) == 0 {
		return nil
	}
	var out []string
	for _, code := range apex.MappableKeys {
		if b, ok := m[code]; ok && b.Function == apex.FnFirmwareMeta {
			out = append(out, apex.KeyName(code))
		}
	}
	return out
}

func (m Model) readRemapLayerCmd(layer apex.MappingLayer) tea.Cmd {
	kb := m.kb
	return func() tea.Msg {
		if kb == nil {
			return remapLoadedMsg{layer: layer, bindings: map[byte]apex.Binding{}}
		}
		b, err := kb.ReadMappings(layer)
		return remapLoadedMsg{layer: layer, bindings: b, err: err}
	}
}

func (m Model) startReadRemapLayer(layer apex.MappingLayer) (tea.Model, tea.Cmd) {
	m.remap.layer = layer
	m.remap.selected = 0
	if m.remap.loading {
		return m, nil
	}
	m.remap.loading = true
	m.errLine = ""
	m.statusLine = fmt.Sprintf("Reading %s layer bindings via 0xB6...", layer)
	return m, m.readRemapLayerCmd(layer)
}

func (m Model) handleRemapLoaded(msg remapLoadedMsg) (tea.Model, tea.Cmd) {
	m.remap.loading = false
	if msg.err != nil {
		m.errLine = fmt.Sprintf("Read %s mappings failed: %v", msg.layer, msg.err)
		return m, nil
	}
	m.errLine = ""
	m.remap.layers[msg.layer] = msg.bindings
	m.remap.loaded[msg.layer] = true
	entries := m.remap.customEntries()
	if m.remap.selected >= len(entries) && len(entries) > 0 {
		m.remap.selected = len(entries) - 1
	}
	m.statusLine = fmt.Sprintf("Read %d keys from %s layer (%d custom remaps)",
		len(msg.bindings), msg.layer, len(entries))
	return m, nil
}

func (m Model) updateRemapKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.remap.editing {
		return m.handleRemapInput(msg)
	}

	switch msg.String() {
	case "1":
		if !m.remap.loaded[apex.LayerNormal] && m.kb != nil {
			return m.startReadRemapLayer(apex.LayerNormal)
		}
		m.remap.layer = apex.LayerNormal
		m.remap.selected = 0
		return m, nil
	case "2":
		if !m.remap.loaded[apex.LayerMeta] && m.kb != nil {
			return m.startReadRemapLayer(apex.LayerMeta)
		}
		m.remap.layer = apex.LayerMeta
		m.remap.selected = 0
		return m, nil
	case "3":
		if !m.remap.loaded[apex.LayerSecondActuation] && m.kb != nil {
			return m.startReadRemapLayer(apex.LayerSecondActuation)
		}
		m.remap.layer = apex.LayerSecondActuation
		m.remap.selected = 0
		return m, nil

	case "up", "k":
		entries := m.remap.customEntries()
		if len(entries) > 0 {
			if m.remap.selected > 0 {
				m.remap.selected--
			} else {
				m.remap.selected = len(entries) - 1
			}
		}
		return m, nil

	case "down", "j":
		entries := m.remap.customEntries()
		if len(entries) > 0 {
			m.remap.selected = (m.remap.selected + 1) % len(entries)
		}
		return m, nil

	case "r":
		return m.startReadRemapLayer(m.remap.layer)

	case "a", "enter":
		if !m.remap.loaded[m.remap.layer] && m.kb != nil {
			m.errLine = "Layer not read yet — press r first so existing bindings are preserved"
			return m, nil
		}
		m.remap.editing = true
		m.remap.editFnKey = false
		m.remap.input = ""
		m.errLine = ""
		m.statusLine = "Enter remap as <key>=<target> (e.g. caps=esc, caps=ctrl+a, w=media:play, caps=disabled)"
		return m, nil

	case "f":
		m.remap.editing = true
		m.remap.editFnKey = true
		m.remap.input = ""
		m.errLine = ""
		m.statusLine = "Enter new Fn trigger key (e.g. ss, caps, rwin) and press Enter"
		return m, nil

	case "d", "delete", "backspace":
		entries := m.remap.customEntries()
		if len(entries) == 0 || m.remap.selected >= len(entries) {
			return m, nil
		}
		target := entries[m.remap.selected]
		layer := m.remap.layer
		if m.remap.layers[layer] == nil {
			m.remap.layers[layer] = make(map[byte]apex.Binding)
		}
		m.remap.layers[layer][target.hid] = layer.BlankBinding(target.hid)
		if m.remap.selected > 0 && m.remap.selected >= len(m.remap.customEntries()) {
			m.remap.selected--
		}
		return m, m.writeRemapLayerCmd(layer, fmt.Sprintf("Reset %s on %s layer to default", apex.KeyName(target.hid), layer))
	}
	return m, nil
}

func (m Model) handleRemapInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.remap.editing = false
		m.remap.input = ""
		m.statusLine = "Remap edit cancelled"
		return m, nil
	case tea.KeyBackspace:
		runes := []rune(m.remap.input)
		if len(runes) > 0 {
			m.remap.input = string(runes[:len(runes)-1])
		}
		return m, nil
	case tea.KeyRunes:
		for _, r := range msg.Runes {
			if r >= 0x20 && r <= 0x7E && len(m.remap.input) < 48 {
				m.remap.input += string(r)
			}
		}
		return m, nil
	case tea.KeyEnter:
		raw := strings.TrimSpace(m.remap.input)
		m.remap.editing = false
		m.remap.input = ""
		if raw == "" {
			return m, nil
		}

		if m.remap.editFnKey {
			code, err := apex.ParseKeyHID(raw)
			if err != nil {
				m.errLine = err.Error()
				return m, nil
			}
			m.remap.fnKey = code
			kb := m.kb
			desc := fmt.Sprintf("Set Fn trigger key to %s (0x%02X, RAM-only 0x35)", apex.KeyName(code), code)
			return m, func() tea.Msg {
				if kb == nil {
					return remapAppliedMsg{layer: apex.LayerMeta, desc: desc}
				}
				return remapAppliedMsg{layer: apex.LayerMeta, desc: desc, err: kb.SetMetaToggleKey(code)}
			}
		}

		lhs, rhs, ok := strings.Cut(raw, "=")
		if !ok {
			m.errLine = "Expected <key>=<target> (e.g. caps=esc or caps=ctrl+a)"
			return m, nil
		}
		srcHID, err := apex.ParseKeyHID(lhs)
		if err != nil {
			m.errLine = err.Error()
			return m, nil
		}
		layer := m.remap.layer
		if !slices.Contains(layer.HIDOrder(), srcHID) {
			m.errLine = fmt.Sprintf("Key %s (0x%02X) is not rebindable on %s layer", apex.KeyName(srcHID), srcHID, layer)
			return m, nil
		}

		var bind apex.Binding
		if strings.EqualFold(strings.TrimSpace(rhs), "default") || strings.EqualFold(strings.TrimSpace(rhs), "reset") {
			bind = layer.BlankBinding(srcHID)
		} else {
			bind, err = apex.ParseBindingSpec(rhs)
			if err != nil {
				m.errLine = err.Error()
				return m, nil
			}
		}

		if m.remap.layers[layer] == nil {
			m.remap.layers[layer] = make(map[byte]apex.Binding)
		}
		m.remap.layers[layer][srcHID] = bind
		desc := fmt.Sprintf("Remapped %s -> %s on %s layer (RAM-only 0x36)", apex.KeyName(srcHID), bind.Summary(), layer)
		return m, m.writeRemapLayerCmd(layer, desc)
	}
	return m, nil
}

func (m Model) writeRemapLayerCmd(layer apex.MappingLayer, desc string) tea.Cmd {
	kb := m.kb
	snapshot := maps.Clone(m.remap.layers[layer])
	return func() tea.Msg {
		if kb == nil {
			return remapAppliedMsg{layer: layer, desc: desc}
		}
		err := kb.WriteMappings(layer, snapshot)
		return remapAppliedMsg{layer: layer, desc: desc, err: err}
	}
}

func (m Model) renderRemapTab(b *strings.Builder) {
	status := styleModeDirect.Render("Live RAM Bindings (0x36 / 0xB6)")
	if m.remap.loading {
		status = styleModeOnboard.Render("Reading 0xB6...")
	}
	b.WriteString(fmt.Sprintf("Key Remapping: %s    %s\n\n", status, styleMeta.Render(fmt.Sprintf("Fn Trigger [f]: %s (0x%02X)", apex.KeyName(m.remap.fnKey), m.remap.fnKey))))

	// Layer chips
	layers := []struct {
		key   string
		layer apex.MappingLayer
		label string
	}{
		{"1", apex.LayerNormal, "Normal (91)"},
		{"2", apex.LayerMeta, "Fn Layer (91)"},
		{"3", apex.LayerSecondActuation, "Dual Act (68)"},
	}
	var chips []string
	for _, item := range layers {
		lbl := fmt.Sprintf("[%s] %s", item.key, item.label)
		if m.remap.layer == item.layer {
			chips = append(chips, styleChipActive.Render(lbl))
		} else {
			chips = append(chips, styleChip.Render(lbl))
		}
	}
	b.WriteString(strings.Join(chips, " ") + "\n\n")

	if m.remap.editing {
		prompt := "Remap <key>=<target>: "
		if m.remap.editFnKey {
			prompt = "New Fn Trigger Key: "
		}
		b.WriteString(fmt.Sprintf("  %s%s\n\n", styleTitle.Render(prompt), styleEditBox.Render(m.remap.input+"█")))
	}

	if !m.remap.loaded[m.remap.layer] && m.kb != nil {
		b.WriteString(styleMeta.Render("  Press [r] to read current bindings from keyboard RAM via 0xB6.") + "\n\n")
		return
	}

	entries := m.remap.customEntries()
	if len(entries) == 0 {
		b.WriteString(styleMeta.Render(fmt.Sprintf("  No custom remaps on %s layer (all keys at factory default).", m.remap.layer)) + "\n")
	} else {
		maxShow := 10
		if len(entries) < maxShow {
			maxShow = len(entries)
		}
		for i := 0; i < maxShow; i++ {
			e := entries[i]
			cursor := "  "
			keyStyle := styleMeta
			if i == m.remap.selected {
				cursor = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#38BDF8")).Render("▸ ")
				keyStyle = styleTitle
			}
			b.WriteString(fmt.Sprintf("%s%-10s  →  %s\n",
				cursor,
				keyStyle.Render(fmt.Sprintf("%-10s", apex.KeyName(e.hid))),
				styleModeDirect.Render(e.binding.Summary()),
			))
		}
		if len(entries) > maxShow {
			b.WriteString(styleDim.Render(fmt.Sprintf("  ... and %d more custom remaps\n", len(entries)-maxShow)))
		}
	}

	b.WriteString("\n")
	if m.remap.layer == apex.LayerMeta {
		stock := m.remap.stockFnKeys()
		if len(stock) > 0 {
			b.WriteString(styleMeta.Render(fmt.Sprintf("  Preserved stock 0x62 Fn shortcuts (%d): %s", len(stock), strings.Join(stock, ", "))) + "\n")
		}
	}
	b.WriteString(styleMeta.Render("  Actions: [a] Add/Edit remap  •  [d] Reset selected  •  [f] Fn key  •  Save permanently in F4 Profiles") + "\n\n")
}
