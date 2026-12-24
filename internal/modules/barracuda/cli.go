package barracudamod

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/sourcekris/ggez/internal/barracuda"
	"github.com/sourcekris/ggez/internal/hid"
)

// RunCLI executes commands under `ggez barracuda ...` / `ggez headset ...` / `ggez audio ...`.
func (m Module) RunCLI(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Println(m.CLIUsage())
		return nil
	}

	switch strings.ToLower(args[0]) {
	case "info", "status":
		return runInfo()
	case "battery", "batt":
		return runBattery()
	case "eq", "equalizer":
		return runEQ(args[1:])
	case "standby", "idle", "sleep":
		return runStandby(args[1:])
	case "dnd", "do-not-disturb":
		return runDND(args[1:])
	case "poweroff", "power-off", "off":
		return runPowerOff(args[1:])
	default:
		return fmt.Errorf("unknown headset subcommand %q (run `ggez headset help`)", args[0])
	}
}

func openHeadset() (*barracuda.Headset, error) {
	allHID, err := hid.Enumerate(barracuda.VendorID, 0)
	if err != nil {
		return nil, err
	}
	dongles := barracuda.ProbeDongles(allHID)
	if len(dongles) == 0 {
		return nil, fmt.Errorf("no Razer Barracuda X (2022) 2.4 GHz dongle found (VID 0x1532, PID 0x0550/0x0552)")
	}
	return barracuda.Open(dongles[0])
}

func runInfo() error {
	hs, err := openHeadset()
	if err != nil {
		return err
	}
	defer hs.Close()

	snap, err := hs.QueryStatus()
	if err != nil {
		return err
	}

	fmt.Printf("ggez — %s\n", snap.ModelName)
	fmt.Printf("  Dongle:        2.4 GHz (%s, VID=0x%04X PID=0x%04X)\n",
		snap.Bridge.Name(), snap.HID.VendorID, snap.HID.ProductID)
	if !snap.Linked {
		fmt.Printf("  Wireless Link: Offline (%s)\n", snap.OfflineReason)
		return nil
	}
	fmt.Printf("  Wireless Link: Connected\n")
	if snap.Firmware != "" {
		fmt.Printf("  Firmware:      %s\n", snap.Firmware)
	}
	if snap.BatteryPercent >= 0 {
		chg := "on battery"
		if snap.Charging {
			chg = "charging cable connected"
		}
		if snap.VoltageMV > 0 {
			fmt.Printf("  Battery:       %d%% (%d mV, %s)\n", snap.BatteryPercent, snap.VoltageMV, chg)
		} else {
			fmt.Printf("  Battery:       %d%% (%s)\n", snap.BatteryPercent, chg)
		}
	}
	if snap.HasRSSI {
		fmt.Printf("  Signal (RSSI): %d\n", snap.RSSI)
	}
	fmt.Printf("  EQ Preset:     %s\n", snap.EQPreset.String())
	fmt.Printf("  Custom EQ:     %s\n", formatEQBands(snap.CustomEQ))
	fmt.Printf("  Auto Standby:  %s\n", barracuda.FormatStandby(snap.StandbyMin))
	fmt.Printf("  Do Not Disturb:%s\n", onOff(snap.DND))
	fmt.Printf("  Gaming (BT):   %s (read-only over 2.4 GHz)\n", strings.TrimSpace(onOff(snap.GamingMode)))
	return nil
}

func runBattery() error {
	hs, err := openHeadset()
	if err != nil {
		return err
	}
	defer hs.Close()

	snap, err := hs.QueryStatus()
	if err != nil {
		return err
	}
	if !snap.Linked {
		return fmt.Errorf("%s", snap.OfflineReason)
	}
	chg := "on battery"
	if snap.Charging {
		chg = "charging"
	}
	if snap.VoltageMV > 0 {
		fmt.Printf("Battery: %d%% (%d mV, %s)\n", snap.BatteryPercent, snap.VoltageMV, chg)
	} else {
		fmt.Printf("Battery: %d%% (%s)\n", snap.BatteryPercent, chg)
	}
	return nil
}

func runEQ(args []string) error {
	hs, err := openHeadset()
	if err != nil {
		return err
	}
	defer hs.Close()

	if len(args) == 0 || strings.EqualFold(args[0], "get") {
		snap, err := hs.QueryStatus()
		if err != nil {
			return err
		}
		if !snap.Linked {
			return fmt.Errorf("%s", snap.OfflineReason)
		}
		fmt.Printf("EQ Preset: %s\n", snap.EQPreset.String())
		fmt.Printf("Custom EQ: %s\n", formatEQBands(snap.CustomEQ))
		return nil
	}

	sub := strings.ToLower(strings.TrimSpace(args[0]))
	if sub == "flat" || sub == "reset" {
		var flat [barracuda.EQBandCount]int8
		if err := hs.SetCustomEQ(flat, true); err != nil {
			return err
		}
		fmt.Println("Custom EQ flattened (all 10 bands = 0) and activated")
		return nil
	}

	if sub == "custom" && len(args) > 1 {
		if len(args) != 1+barracuda.EQBandCount {
			return fmt.Errorf("usage: ggez headset eq custom <b1> <b2> ... <b10> (10 integers -5..+5 for 31Hz..16kHz)")
		}
		var bands [barracuda.EQBandCount]int8
		for i := 0; i < barracuda.EQBandCount; i++ {
			v, err := strconv.Atoi(strings.TrimSpace(args[i+1]))
			if err != nil || v < barracuda.EQMinGain || v > barracuda.EQMaxGain {
				return fmt.Errorf("invalid band %d (%s Hz) value %q (must be integer -5..+5)",
					i+1, barracuda.EQBandLabels[i], args[i+1])
			}
			bands[i] = int8(v)
		}
		if err := hs.SetCustomEQ(bands, true); err != nil {
			return err
		}
		fmt.Printf("Applied Custom EQ: %s\n", formatEQBands(bands))
		return nil
	}

	preset, ok := barracuda.ParseEQPreset(sub)
	if !ok {
		return fmt.Errorf("unknown EQ preset %q (allowed: default, game, music, movie, custom, flat)", args[0])
	}
	if err := hs.SetEQPreset(preset); err != nil {
		return err
	}
	fmt.Printf("EQ preset set to %s\n", preset.String())
	return nil
}

func runStandby(args []string) error {
	hs, err := openHeadset()
	if err != nil {
		return err
	}
	defer hs.Close()

	if len(args) == 0 || strings.EqualFold(args[0], "get") {
		snap, err := hs.QueryStatus()
		if err != nil {
			return err
		}
		if !snap.Linked {
			return fmt.Errorf("%s", snap.OfflineReason)
		}
		fmt.Printf("Auto Standby: %s\n", barracuda.FormatStandby(snap.StandbyMin))
		return nil
	}

	raw := strings.ToLower(strings.TrimSpace(args[0]))
	var mins uint8
	if raw == "never" || raw == "off" || raw == "0" {
		mins = 0
	} else {
		raw = strings.TrimSuffix(raw, "min")
		raw = strings.TrimSuffix(raw, "m")
		n, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || n < 0 || n > 255 || !barracuda.IsValidStandby(uint8(n)) {
			return fmt.Errorf("invalid standby %q (allowed: never/0, 5, 15, 30, 45, 60)", args[0])
		}
		mins = uint8(n)
	}
	if err := hs.SetStandby(mins); err != nil {
		return err
	}
	fmt.Printf("Auto Standby set to %s\n", barracuda.FormatStandby(mins))
	return nil
}

func runDND(args []string) error {
	hs, err := openHeadset()
	if err != nil {
		return err
	}
	defer hs.Close()

	if len(args) == 0 || strings.EqualFold(args[0], "get") {
		snap, err := hs.QueryStatus()
		if err != nil {
			return err
		}
		if !snap.Linked {
			return fmt.Errorf("%s", snap.OfflineReason)
		}
		fmt.Printf("Do Not Disturb:%s\n", onOff(snap.DND))
		return nil
	}

	switch strings.ToLower(strings.TrimSpace(args[0])) {
	case "on", "1", "true", "enable":
		if err := hs.SetDND(true); err != nil {
			return err
		}
		fmt.Println("Do Not Disturb enabled")
		return nil
	case "off", "0", "false", "disable":
		if err := hs.SetDND(false); err != nil {
			return err
		}
		fmt.Println("Do Not Disturb disabled")
		return nil
	default:
		return fmt.Errorf("usage: ggez headset dnd [get | on | off]")
	}
}

func runPowerOff(args []string) error {
	confirmed := false
	for _, a := range args {
		if a == "--yes" || a == "-y" {
			confirmed = true
		}
	}
	if !confirmed {
		return fmt.Errorf("refusing to power off headset without --yes (run `ggez headset poweroff --yes`)")
	}
	hs, err := openHeadset()
	if err != nil {
		return err
	}
	defer hs.Close()

	if err := hs.PowerOff(); err != nil {
		return err
	}
	fmt.Println("Headset powered off cleanly (use the physical power button to turn it back on)")
	return nil
}

func formatEQBands(bands [barracuda.EQBandCount]int8) string {
	parts := make([]string, barracuda.EQBandCount)
	for i, g := range bands {
		val := fmt.Sprintf("%+d", g)
		if g == 0 {
			val = "0"
		}
		parts[i] = fmt.Sprintf("%s:%s", barracuda.EQBandLabels[i], val)
	}
	return strings.Join(parts, " ")
}

func onOff(b bool) string {
	if b {
		return " On"
	}
	return " Off"
}
