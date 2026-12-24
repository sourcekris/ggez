package peripheral

import (
	"testing"

	"github.com/sourcekris/ggez/internal/hid"
)

type fakeModule struct {
	id      string
	name    string
	vendor  string
	kind    Kind
	aliases []string
	vid     uint16
	pid     uint16
}

func (f fakeModule) ID() string        { return f.id }
func (f fakeModule) Name() string      { return f.name }
func (f fakeModule) Vendor() string    { return f.vendor }
func (f fakeModule) Kind() Kind        { return f.kind }
func (f fakeModule) Aliases() []string { return f.aliases }
func (f fakeModule) Probe(devs []hid.DeviceInfo) ([]Detected, error) {
	for _, d := range devs {
		if d.VendorID == f.vid && d.ProductID == f.pid {
			return []Detected{{
				Module:    f,
				Name:      f.name,
				Vendor:    f.vendor,
				Kind:      f.kind,
				VendorID:  d.VendorID,
				ProductID: d.ProductID,
				Transport: "USB",
				HIDInfo:   d,
			}}, nil
		}
	}
	return nil, nil
}
func (f fakeModule) Open(Detected) (Device, error) { return nil, nil }
func (f fakeModule) RunCLI([]string) error         { return nil }
func (f fakeModule) CLIUsage() string              { return "" }

func TestRegistryLookupAndDiscover(t *testing.T) {
	// Save and restore global registry so tests stay isolated.
	regMu.Lock()
	saved := append([]Module(nil), modules...)
	modules = nil
	regMu.Unlock()
	defer func() {
		regMu.Lock()
		modules = saved
		regMu.Unlock()
	}()

	kb := fakeModule{id: "test-kb", name: "Test KB", vendor: "SteelSeries", kind: KindKeyboard, aliases: []string{"kb", "apex"}, vid: 0x1038, pid: 0x1642}
	ms := fakeModule{id: "test-mouse", name: "Test Mouse", vendor: "Razer", kind: KindMouse, aliases: []string{"mouse", "razer"}, vid: 0x1532, pid: 0x00B3}
	Register(kb)
	Register(ms)

	if len(Modules()) != 2 {
		t.Fatalf("Modules() len = %d, want 2", len(Modules()))
	}
	if m, ok := Lookup("RAZER"); !ok || m.ID() != "test-mouse" {
		t.Fatalf("Lookup(RAZER) = %v, %v", m, ok)
	}
	if m, ok := Lookup("test-kb"); !ok || m.ID() != "test-kb" {
		t.Fatalf("Lookup(test-kb) = %v, %v", m, ok)
	}

	found, err := DiscoverFrom([]hid.DeviceInfo{
		{VendorID: 0x1038, ProductID: 0x1642},
		{VendorID: 0x1532, ProductID: 0x00B3},
		{VendorID: 0x9999, ProductID: 0x0001},
	})
	if err != nil {
		t.Fatalf("DiscoverFrom error: %v", err)
	}
	if len(found) != 2 {
		t.Fatalf("DiscoverFrom found %d devices, want 2", len(found))
	}
	if found[0].Kind != KindKeyboard || found[1].Kind != KindMouse {
		t.Fatalf("unexpected detected kinds: %+v", found)
	}
}
