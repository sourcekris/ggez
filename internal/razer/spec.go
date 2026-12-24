package razer

import "fmt"

const (
	VendorID                   uint16 = 0x1532
	PIDDeathAdderV3Wired       uint16 = 0x00B2
	PIDHyperPollingDongle      uint16 = 0x00B3
	PIDDeathAdderV3ProWired    uint16 = 0x00B6
	PIDDeathAdderV3ProWireless uint16 = 0x00B7

	DPIMin uint16 = 100
)

// PollingStyle identifies which polling-rate command set a Razer link uses.
type PollingStyle int

const (
	PollingHyperPolling PollingStyle = iota // 0x00/0x40 & 0x00/0xC0 (125..8000 Hz)
	PollingClassic                          // 0x00/0x05 & 0x00/0x85 (125..1000 Hz)
)

// DeviceSpec describes capabilities of a supported Razer mouse/dongle PID.
type DeviceSpec struct {
	ProductID     uint16
	Name          string
	ShortName     string
	Transport     string
	Wireless      bool
	HasDongleLED  bool
	HasBattery    bool
	TransactionID byte
	Polling       PollingStyle
	PollingRates  []uint16
	DPIMax        uint16
	Buttons       []PhysicalButton
}

var (
	ratesHyperPolling = []uint16{125, 250, 500, 1000, 2000, 4000, 8000}
	ratesClassic      = []uint16{125, 500, 1000}
)

// SupportedSpecs lists all Razer PIDs recognized by the DeathAdder V3 Pro module.
var SupportedSpecs = []DeviceSpec{
	{
		ProductID:     PIDHyperPollingDongle,
		Name:          "Razer DeathAdder V3 Pro",
		ShortName:     "DeathAdder V3 Pro",
		Transport:     "HyperPolling Wireless Dongle",
		Wireless:      true,
		HasDongleLED:  true,
		HasBattery:    true,
		TransactionID: TIDMouse,
		Polling:       PollingHyperPolling,
		PollingRates:  ratesHyperPolling,
		DPIMax:        30000,
		Buttons:       DeathAdderV3ProButtons,
	},
	{
		ProductID:     PIDDeathAdderV3ProWireless,
		Name:          "Razer DeathAdder V3 Pro",
		ShortName:     "DeathAdder V3 Pro",
		Transport:     "HyperSpeed 2.4GHz Dongle",
		Wireless:      true,
		HasDongleLED:  false,
		HasBattery:    true,
		TransactionID: TIDMouse,
		Polling:       PollingClassic,
		PollingRates:  ratesClassic,
		DPIMax:        30000,
		Buttons:       DeathAdderV3ProButtons,
	},
	{
		ProductID:     PIDDeathAdderV3ProWired,
		Name:          "Razer DeathAdder V3 Pro",
		ShortName:     "DeathAdder V3 Pro",
		Transport:     "USB Wired",
		Wireless:      false,
		HasDongleLED:  false,
		HasBattery:    true,
		TransactionID: TIDMouse,
		Polling:       PollingClassic,
		PollingRates:  ratesClassic,
		DPIMax:        30000,
		Buttons:       DeathAdderV3ProButtons,
	},
	{
		ProductID:     PIDDeathAdderV3Wired,
		Name:          "Razer DeathAdder V3",
		ShortName:     "DeathAdder V3",
		Transport:     "USB Wired (8K HyperPolling)",
		Wireless:      false,
		HasDongleLED:  false,
		HasBattery:    false,
		TransactionID: TIDMouse,
		Polling:       PollingHyperPolling,
		PollingRates:  ratesHyperPolling,
		DPIMax:        30000,
		Buttons:       DeathAdderV3ProButtons,
	},
}

// SpecForPID returns the DeviceSpec for a supported Razer PID.
func SpecForPID(pid uint16) (DeviceSpec, bool) {
	for _, s := range SupportedSpecs {
		if s.ProductID == pid {
			return s, true
		}
	}
	return DeviceSpec{}, false
}

// PairedModelName returns a friendly name for a mouse PID reported by the
// HyperPolling Wireless Dongle (0x00 0xBF).
func PairedModelName(pid uint16) string {
	switch pid {
	case 0x00B2:
		return "Razer DeathAdder V3"
	case 0x00B7, 0x00B6:
		return "Razer DeathAdder V3 Pro"
	case 0x00A6, 0x00A5:
		return "Razer Viper V2 Pro"
	case 0x00C1, 0x00C0:
		return "Razer Viper V3 Pro"
	case 0x009F, 0x009E:
		return "Razer Viper Mini SE"
	case 0x00AB, 0x00AA:
		return "Razer Basilisk V3 Pro"
	case 0x00B0, 0x00AF:
		return "Razer Cobra Pro"
	case 0x00BF, 0x00BE:
		return "Razer DeathAdder V4 Pro"
	default:
		if pid == 0 {
			return "Razer HyperPolling Wireless Dongle"
		}
		return fmt.Sprintf("Razer Mouse (0x%04X)", pid)
	}
}

// DongleLEDModeName returns a human-readable name for modes 1..3.
func DongleLEDModeName(mode byte) string {
	switch mode {
	case 1:
		return "Connection"
	case 2:
		return "Battery"
	case 3:
		return "Low Warning"
	default:
		return fmt.Sprintf("Mode %d", mode)
	}
}
