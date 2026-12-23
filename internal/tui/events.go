package tui

import (
	"context"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/sourcekris/ggez/internal/apex"
)

const maxEventLogEntries = 14

type hwEventMsg struct {
	ev  apex.Event
	err error
}

type eventsState struct {
	connected bool
	errText   string
	log       []apex.Event
	total     int
}

func waitNextEventCmd(ch <-chan apex.Event) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return nil
		}
		return hwEventMsg{ev: ev}
	}
}

func startEventPump(ctx context.Context, ln *apex.EventListener) <-chan apex.Event {
	if ln == nil {
		return nil
	}
	ch := make(chan apex.Event, 32)
	go func() {
		defer close(ch)
		for {
			ev, err := ln.ReadEvent(ctx)
			if err != nil {
				return
			}
			select {
			case ch <- ev:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch
}

func (e *eventsState) record(ev apex.Event) {
	e.total++
	e.log = append(e.log, ev)
	if len(e.log) > maxEventLogEntries {
		e.log = e.log[len(e.log)-maxEventLogEntries:]
	}
}

func (m Model) updateEventsKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "c":
		m.events.log = nil
		m.statusLine = "Cleared 0xFFC1 event log"
		return m, nil
	}
	return m, nil
}

func (m Model) renderEventsTab(b *strings.Builder) {
	badge := styleModeOnboard.Render("0xFFC1 Offline")
	if m.events.connected {
		badge = styleModeDirect.Render("Listening on MI_04 (0xFFC1, Read-Only)")
	}
	b.WriteString(fmt.Sprintf("Hardware Events: %s    %s\n\n", badge, styleMeta.Render(fmt.Sprintf("Received: %d", m.events.total))))

	if m.events.errText != "" {
		b.WriteString(styleStatusErr.Render("  Listener note: "+m.events.errText) + "\n\n")
	}

	if len(m.events.log) == 0 {
		b.WriteString(styleMeta.Render("  Waiting for hardware notifications from the keyboard...") + "\n")
		b.WriteString(styleDim.Render("  Try pressing the OLED menu button, switching onboard Config 1-5 on the keyboard, or adjusting actuation via the roller.") + "\n\n")
		return
	}

	kindStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#38BDF8"))
	for _, ev := range m.events.log {
		ts := styleDim.Render(ev.Timestamp.Format("15:04:05.000"))
		b.WriteString(fmt.Sprintf("  %s  %-15s  %s\n", ts, kindStyle.Render(ev.Kind), ev.Summary))
	}
	b.WriteString("\n")
}
