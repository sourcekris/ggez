// Package peripheral defines the plugin/module architecture for ggez.
//
// Every supported USB gaming peripheral implements Module and registers itself
// via Register (typically from an init() function imported by
// internal/modules/all). The CLI and Bubble Tea TUI host discover attached
// devices dynamically across all registered modules without hard-coding
// vendor-specific logic into the shell.
package peripheral

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sourcekris/ggez/internal/hid"
)

// Kind categorizes a gaming peripheral.
type Kind string

const (
	KindKeyboard Kind = "keyboard"
	KindMouse    Kind = "mouse"
	KindHeadset  Kind = "headset"
	KindOther    Kind = "other"
)

// Info summarizes a connected peripheral instance.
type Info struct {
	ModuleID  string
	Name      string
	Vendor    string
	Kind      Kind
	VendorID  uint16
	ProductID uint16
	Firmware  string
	Transport string
	Serial    string
}

// Detected represents a matching attached peripheral discovered by a Module.
type Detected struct {
	Module    Module
	Name      string
	Vendor    string
	Kind      Kind
	VendorID  uint16
	ProductID uint16
	Transport string
	HIDInfo   hid.DeviceInfo
	Private   any // optional module-internal handle metadata (e.g. receiver slot)
}

// TabDef describes one navigation tab exposed by a peripheral TUI module.
type TabDef struct {
	Key   string // e.g. "F1"
	Name  string // short name, e.g. "Sensitivity"
	Label string // sidebar label, e.g. "F1 Sensitivity"
	About string // 1-line description shown on the Overview menu
}

// StatusItem is one compact key/value telemetry row in the bottom of the sidebar.
type StatusItem struct {
	Label string // padded label, e.g. "DPI:  "
	Value string // display value, e.g. "3200"
	Tone  StatusTone
}

// StatusTone controls the semantic color of a sidebar status badge.
type StatusTone int

const (
	ToneDefault StatusTone = iota // muted/onboard amber
	ToneActive                    // green live/custom
	ToneDim                       // grey offline/neutral
)

// HelpRow is one line inside a contextual help overlay (h / ?).
type HelpRow struct {
	Heading string
	Key     string
	Desc    string
}

// TUIModule is the self-contained Bubble Tea controller for a single attached
// peripheral. The host TUI renders the shared frame (sidebar, device switcher,
// overview, contextual help, footer) and delegates active-device tabs here.
type TUIModule interface {
	ID() string
	Kind() Kind
	DisplayName() string
	MetaLine() string

	Tabs() []TabDef
	SidebarStatus() []StatusItem
	OverviewLines() []string

	ActiveTab() int
	SetTab(idx int) (TUIModule, tea.Cmd)
	CapturesInput() bool

	Init() tea.Cmd
	Update(msg tea.Msg) (TUIModule, tea.Cmd)
	ViewTab(tabIdx int, b *strings.Builder)
	HelpForTab(tabIdx int) (title string, rows []HelpRow)
	Footer() (statusLine, errLine, hint string)
}

// Device is an open peripheral session returned by Module.Open.
type Device interface {
	Info() Info
	NewTUI() TUIModule
	Close() error
}

// Module is a peripheral driver plugin registered with ggez.
type Module interface {
	ID() string
	Name() string
	Vendor() string
	Kind() Kind
	Aliases() []string
	Probe(devs []hid.DeviceInfo) ([]Detected, error)
	Open(det Detected) (Device, error)
	RunCLI(args []string) error
	CLIUsage() string
}

var (
	regMu   sync.RWMutex
	modules []Module
)

// Register adds a peripheral module to the global registry.
// Duplicate module IDs replace the earlier entry so tests stay isolated.
func Register(m Module) {
	if m == nil {
		return
	}
	regMu.Lock()
	defer regMu.Unlock()
	for i, existing := range modules {
		if existing.ID() == m.ID() {
			modules[i] = m
			return
		}
	}
	modules = append(modules, m)
}

// Modules returns a deterministically ordered snapshot of all registered
// peripheral modules (keyboards, mice, headsets, other; then by ID).
func Modules() []Module {
	regMu.RLock()
	defer regMu.RUnlock()
	out := make([]Module, len(modules))
	copy(out, modules)
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := kindOrder(out[i].Kind()), kindOrder(out[j].Kind())
		if ri != rj {
			return ri < rj
		}
		return out[i].ID() < out[j].ID()
	})
	return out
}

func kindOrder(k Kind) int {
	switch k {
	case KindKeyboard:
		return 0
	case KindMouse:
		return 1
	case KindHeadset:
		return 2
	default:
		return 3
	}
}

// Lookup finds a registered module by ID or CLI alias (case-insensitive).
func Lookup(name string) (Module, bool) {
	want := strings.ToLower(strings.TrimSpace(name))
	if want == "" {
		return nil, false
	}
	regMu.RLock()
	defer regMu.RUnlock()
	for _, m := range modules {
		if strings.ToLower(m.ID()) == want {
			return m, true
		}
		for _, a := range m.Aliases() {
			if strings.ToLower(a) == want {
				return m, true
			}
		}
	}
	return nil, false
}

// Discover enumerates all present USB HID collections once and probes every
// registered peripheral module against that snapshot.
func Discover() ([]Detected, error) {
	allHID, err := hid.Enumerate(0, 0)
	if err != nil {
		return nil, fmt.Errorf("enumerate USB HID devices: %w", err)
	}
	return DiscoverFrom(allHID)
}

// DiscoverFrom probes all registered modules against a pre-enumerated HID slice.
func DiscoverFrom(allHID []hid.DeviceInfo) ([]Detected, error) {
	mods := Modules()
	var found []Detected
	for _, m := range mods {
		dets, err := m.Probe(allHID)
		if err != nil {
			continue
		}
		for i := range dets {
			if dets[i].Module == nil {
				dets[i].Module = m
			}
			if dets[i].Kind == "" {
				dets[i].Kind = m.Kind()
			}
			if dets[i].Vendor == "" {
				dets[i].Vendor = m.Vendor()
			}
		}
		found = append(found, dets...)
	}
	return found, nil
}
