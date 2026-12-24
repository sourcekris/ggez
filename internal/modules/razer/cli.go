package razermod

import (
	"errors"
	"flag"
	"fmt"
	"strconv"
	"strings"

	"github.com/sourcekris/ggez/internal/hid"
	"github.com/sourcekris/ggez/internal/razer"
)

// RunCLI executes module-scoped commands under `ggez mouse ...` / `ggez razer ...`.
func (m Module) RunCLI(args []string) error {
	filter, rest := extractMouseFilter(args)
	if len(rest) == 0 || rest[0] == "help" || rest[0] == "-h" || rest[0] == "--help" {
		fmt.Println(m.CLIUsage())
		return nil
	}

	switch strings.ToLower(rest[0]) {
	case "info", "status":
		return runMouseInfo(filter)
	case "dpi":
		return runMouseDPI(filter, rest[1:])
	case "stages", "stage":
		return runMouseStages(filter, rest[1:])
	case "poll", "polling":
		return runMousePoll(filter, rest[1:])
	case "power", "sleep", "battery":
		return runMousePower(filter, rest[1:])
	case "dongle-led", "led":
		return runMouseDongleLED(filter, rest[1:])
	case "button", "buttons", "hypershift", "remap":
		return runMouseButtons(filter, rest[1:])
	default:
		return fmt.Errorf("unknown mouse subcommand %q (run `ggez mouse help`)", rest[0])
	}
}

// extractMouseFilter strips optional --pid <hex> or --mouse <name> flags from
// anywhere in args so all `ggez mouse ...` subcommands can target a specific mouse.
func extractMouseFilter(args []string) (string, []string) {
	var filter string
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--pid" || a == "-pid" || a == "--mouse" || a == "-mouse":
			if i+1 < len(args) {
				filter = args[i+1]
				i++
			}
		case strings.HasPrefix(a, "--pid="):
			filter = strings.TrimPrefix(a, "--pid=")
		case strings.HasPrefix(a, "--mouse="):
			filter = strings.TrimPrefix(a, "--mouse=")
		default:
			out = append(out, a)
		}
	}
	return filter, out
}

func openMouse(filter string) (*razer.Mouse, error) {
	mouse, err := razer.OpenByFilter(filter)
	if err != nil {
		if errors.Is(err, hid.ErrNotFound) {
			if filter != "" {
				return nil, fmt.Errorf("no Razer mouse matching %q found", filter)
			}
			return nil, fmt.Errorf("Razer DeathAdder V3 / V3 Pro (1532:00B2/00B3/00B6/00B7) not found")
		}
		return nil, err
	}
	return mouse, nil
}

func runMouseInfo(filter string) error {
	if filter == "" {
		// Show every connected supported Razer mouse when no filter is given.
		devs, err := hid.Enumerate(razer.VendorID, 0)
		if err != nil {
			return err
		}
		matches := razer.ProbeHID(devs)
		if len(matches) == 0 {
			return fmt.Errorf("Razer DeathAdder V3 / V3 Pro (1532:00B2/00B3/00B6/00B7) not found")
		}
		seen := make(map[uint16]bool)
		printed := 0
		for _, d := range matches {
			if seen[d.ProductID] {
				continue
			}
			seen[d.ProductID] = true
			mouse, err := razer.OpenDevice(d)
			if err != nil {
				continue
			}
			snap, err := mouse.QueryStatus()
			spec := mouse.Spec()
			_ = mouse.Close()
			if err != nil {
				continue
			}
			if printed > 0 {
				fmt.Println()
			}
			printMouseSnapshot(snap, spec)
			printed++
		}
		if printed == 0 {
			return fmt.Errorf("connected Razer mouse did not answer (asleep or switched off?)")
		}
		return nil
	}

	mouse, err := openMouse(filter)
	if err != nil {
		return err
	}
	defer mouse.Close()

	snap, err := mouse.QueryStatus()
	if err != nil {
		return err
	}
	printMouseSnapshot(snap, mouse.Spec())
	return nil
}

func printMouseSnapshot(snap razer.StatusSnapshot, spec razer.DeviceSpec) {
	fmt.Printf("ggez — %s\n", snap.ModelName)
	fmt.Printf("  Connection:      %s (VID=0x%04X PID=0x%04X)\n", snap.Transport, snap.HID.VendorID, snap.HID.ProductID)
	if snap.Firmware != "" {
		fmt.Printf("  Mouse Firmware:  %s\n", snap.Firmware)
	}
	if snap.DongleFW != "" {
		fmt.Printf("  Dongle Firmware: %s\n", snap.DongleFW)
	}
	if snap.Serial != "" {
		fmt.Printf("  Serial:          %s\n", snap.Serial)
	}
	if len(snap.Paired) > 0 {
		p := snap.Paired[0]
		fmt.Printf("  Paired Mouse:    %s (0x%04X)\n", p.Name, p.ProductID)
	}
	if spec.HasBattery {
		battNote := ""
		if snap.Battery.Charging {
			battNote = " (charging)"
		}
		fmt.Printf("  Battery:         %d%%%s\n", snap.Battery.Percent, battNote)
	}
	if snap.DPI.X == snap.DPI.Y {
		fmt.Printf("  Active DPI:      %d\n", snap.DPI.X)
	} else {
		fmt.Printf("  Active DPI:      %d x %d\n", snap.DPI.X, snap.DPI.Y)
	}
	if len(snap.Stages.Stages) > 0 {
		var parts []string
		for i, st := range snap.Stages.Stages {
			lbl := fmt.Sprintf("%d", st.X)
			if st.X != st.Y {
				lbl = fmt.Sprintf("%dx%d", st.X, st.Y)
			}
			if i+1 == snap.Stages.Active {
				lbl = "[" + lbl + "]"
			}
			parts = append(parts, lbl)
		}
		fmt.Printf("  DPI Stages:      %s (active stage %d/%d)\n", strings.Join(parts, "  "), snap.Stages.Active, len(snap.Stages.Stages))
	}
	if snap.PollingHz > 0 {
		fmt.Printf("  Polling Rate:    %d Hz\n", snap.PollingHz)
	}
	if spec.HasBattery && snap.IdleSeconds > 0 {
		fmt.Printf("  Wireless Sleep:  %s (%d s)\n", formatSleep(snap.IdleSeconds), snap.IdleSeconds)
	}
	if spec.HasBattery && snap.LowBattPct > 0 {
		fmt.Printf("  Low Power Mode:  %d%% threshold (active at <=1000 Hz)\n", snap.LowBattPct)
	}
	if spec.HasDongleLED && snap.DongleLEDMode > 0 {
		fmt.Printf("  Dongle LED:      %s\n", razer.DongleLEDModeName(snap.DongleLEDMode))
	}
}

func runMouseDPI(filter string, args []string) error {
	mouse, err := openMouse(filter)
	if err != nil {
		return err
	}
	defer mouse.Close()

	if len(args) == 0 || strings.EqualFold(args[0], "get") {
		dpi, err := mouse.DPI()
		if err != nil {
			return err
		}
		fmt.Printf("DPI: %d x %d\n", dpi.X, dpi.Y)
		return nil
	}
	if !strings.EqualFold(args[0], "set") {
		return fmt.Errorf("usage: ggez mouse dpi [get | set <x> [y]]")
	}
	vals := args[1:]
	if len(vals) < 1 || len(vals) > 2 {
		return fmt.Errorf("usage: ggez mouse dpi set <x> [y]")
	}
	x, err := parseDPI(vals[0], mouse.Spec().DPIMax)
	if err != nil {
		return err
	}
	y := x
	if len(vals) == 2 {
		y, err = parseDPI(vals[1], mouse.Spec().DPIMax)
		if err != nil {
			return err
		}
	}
	if err := mouse.SetDPI(x, y); err != nil {
		return err
	}
	fmt.Printf("Set active DPI to %d x %d\n", x, y)
	return nil
}

func runMouseStages(filter string, args []string) error {
	mouse, err := openMouse(filter)
	if err != nil {
		return err
	}
	defer mouse.Close()

	if len(args) == 0 || strings.EqualFold(args[0], "get") {
		st, err := mouse.DPIStages()
		if err != nil {
			return err
		}
		fmt.Printf("Active stage: %d/%d\n", st.Active, len(st.Stages))
		for i, p := range st.Stages {
			mark := " "
			if i+1 == st.Active {
				mark = "*"
			}
			fmt.Printf("  %s Stage %d: %d x %d DPI\n", mark, i+1, p.X, p.Y)
		}
		return nil
	}
	if !strings.EqualFold(args[0], "set") {
		return fmt.Errorf("usage: ggez mouse stages [get | set <d1,d2,...> [--active N]]")
	}
	fs := flag.NewFlagSet("mouse stages set", flag.ContinueOnError)
	active := fs.Int("active", 1, "active stage index (1-5)")
	if err := fs.Parse(reorderMouseFlags(args[1:], map[string]bool{"--active": true, "-active": true})); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: ggez mouse stages set 400,800,1600,3200 [--active 2]")
	}
	rawParts := strings.Split(fs.Arg(0), ",")
	if len(rawParts) < 1 || len(rawParts) > 5 {
		return fmt.Errorf("provide between 1 and 5 comma-separated DPI stages")
	}
	var stages []razer.DPIPair
	for _, raw := range rawParts {
		token := strings.TrimSpace(raw)
		if strings.ContainsAny(token, "xX:") {
			sep := "x"
			if strings.Contains(token, "X") {
				sep = "X"
			} else if strings.Contains(token, ":") {
				sep = ":"
			}
			xy := strings.Split(token, sep)
			if len(xy) != 2 {
				return fmt.Errorf("invalid stage %q (use 800 or 800x1200)", raw)
			}
			x, err := parseDPI(xy[0], mouse.Spec().DPIMax)
			if err != nil {
				return err
			}
			y, err := parseDPI(xy[1], mouse.Spec().DPIMax)
			if err != nil {
				return err
			}
			stages = append(stages, razer.DPIPair{X: x, Y: y})
		} else {
			v, err := parseDPI(token, mouse.Spec().DPIMax)
			if err != nil {
				return err
			}
			stages = append(stages, razer.DPIPair{X: v, Y: v})
		}
	}
	if err := mouse.SetDPIStages(*active, stages); err != nil {
		return err
	}
	fmt.Printf("Saved %d DPI stages (active stage %d)\n", len(stages), *active)
	return nil
}

func runMousePoll(filter string, args []string) error {
	mouse, err := openMouse(filter)
	if err != nil {
		return err
	}
	defer mouse.Close()

	if len(args) == 0 || strings.EqualFold(args[0], "get") {
		hz, err := mouse.PollingRate()
		if err != nil {
			return err
		}
		fmt.Printf("Polling rate: %d Hz (supported: %v)\n", hz, mouse.Spec().PollingRates)
		return nil
	}
	if !strings.EqualFold(args[0], "set") || len(args) != 2 {
		return fmt.Errorf("usage: ggez mouse poll [get | set <125|250|500|1000|2000|4000|8000>]")
	}
	raw := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(args[1])), "hz")
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return fmt.Errorf("invalid polling rate %q", args[1])
	}
	if err := mouse.SetPollingRate(uint16(n)); err != nil {
		return err
	}
	fmt.Printf("Polling rate set to %d Hz\n", n)
	return nil
}

func runMousePower(filter string, args []string) error {
	mouse, err := openMouse(filter)
	if err != nil {
		return err
	}
	defer mouse.Close()

	if len(args) == 0 || strings.EqualFold(args[0], "get") {
		batt, _ := mouse.Battery()
		idle, _ := mouse.IdleTime()
		low, _ := mouse.LowBatteryThreshold()
		chg := ""
		if batt.Charging {
			chg = " (charging)"
		}
		fmt.Printf("Battery:        %d%%%s\n", batt.Percent, chg)
		fmt.Printf("Wireless Sleep: %s (%d s)\n", formatSleep(idle), idle)
		fmt.Printf("Low Power Mode: %d%% threshold\n", low)
		return nil
	}

	switch strings.ToLower(args[0]) {
	case "sleep", "idle":
		if len(args) != 2 {
			return fmt.Errorf("usage: ggez mouse power sleep <1m..15m | 60..900>")
		}
		secs, err := parseSleepDuration(args[1])
		if err != nil {
			return err
		}
		if err := mouse.SetIdleTime(secs); err != nil {
			return err
		}
		fmt.Printf("Wireless Power Saving sleep timer set to %s (%d s)\n", formatSleep(secs), secs)
		return nil

	case "low-battery", "low", "low-power":
		if len(args) != 2 {
			return fmt.Errorf("usage: ggez mouse power low-battery <5-100>")
		}
		raw := strings.TrimSuffix(strings.TrimSpace(args[1]), "%")
		pct, err := strconv.Atoi(raw)
		if err != nil || pct < 5 || pct > 100 {
			return fmt.Errorf("low-battery threshold must be 5..100%%, got %q", args[1])
		}
		if err := mouse.SetLowBatteryThreshold(pct); err != nil {
			return err
		}
		fmt.Printf("Low Power Mode threshold set to %d%%\n", pct)
		return nil

	default:
		return fmt.Errorf("usage: ggez mouse power [get | sleep <1m-15m> | low-battery <5-100>]")
	}
}

func runMouseDongleLED(filter string, args []string) error {
	mouse, err := openMouse(filter)
	if err != nil {
		return err
	}
	defer mouse.Close()

	if len(args) == 0 || strings.EqualFold(args[0], "get") {
		mode, err := mouse.DongleLEDMode()
		if err != nil {
			return err
		}
		fmt.Printf("Dongle LED mode: %d (%s)\n", mode, razer.DongleLEDModeName(mode))
		return nil
	}
	if !strings.EqualFold(args[0], "set") || len(args) != 2 {
		return fmt.Errorf("usage: ggez mouse dongle-led [get | set <conn|battery|warn>]")
	}
	var mode byte
	switch strings.ToLower(strings.TrimSpace(args[1])) {
	case "1", "conn", "connection":
		mode = 1
	case "2", "batt", "battery":
		mode = 2
	case "3", "warn", "warning", "low":
		mode = 3
	default:
		return fmt.Errorf("unknown dongle LED mode %q (use: conn, battery, or warn)", args[1])
	}
	if err := mouse.SetDongleLEDMode(mode); err != nil {
		return err
	}
	fmt.Printf("Dongle LED mode set to %s\n", razer.DongleLEDModeName(mode))
	return nil
}

func runMouseButtons(filter string, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: ggez mouse button <list|set|reset> ...")
	}
	mouse, err := openMouse(filter)
	if err != nil {
		return err
	}
	defer mouse.Close()

	switch strings.ToLower(args[0]) {
	case "list", "ls":
		fs := flag.NewFlagSet("mouse button list", flag.ContinueOnError)
		layer := fs.String("layer", "all", "layer: normal, hypershift, or all")
		if err := fs.Parse(reorderMouseFlags(args[1:], map[string]bool{"--layer": true, "-layer": true})); err != nil {
			return err
		}
		showNorm := *layer == "all" || *layer == "normal"
		showHS := *layer == "all" || *layer == "hypershift" || *layer == "hs"
		if !showNorm && !showHS {
			return fmt.Errorf("layer must be normal, hypershift, or all")
		}
		var norm, hs map[byte]razer.ButtonFunction
		if showNorm {
			norm, err = mouse.AllButtons(false)
			if err != nil {
				return err
			}
		}
		if showHS {
			hs, err = mouse.AllButtons(true)
			if err != nil {
				return err
			}
		}
		fmt.Printf("%-12s %-16s", "Button", "Label")
		if showNorm {
			fmt.Printf(" %-20s", "Normal")
		}
		if showHS {
			fmt.Printf(" %-20s", "Hypershift")
		}
		fmt.Println()
		for _, b := range mouse.Spec().Buttons {
			fmt.Printf("%-12s %-16s", b.Name, b.Label)
			if showNorm {
				fmt.Printf(" %-20s", norm[b.Code].Describe())
			}
			if showHS {
				fmt.Printf(" %-20s", hs[b.Code].Describe())
			}
			fmt.Println()
		}
		return nil

	case "set":
		fs := flag.NewFlagSet("mouse button set", flag.ContinueOnError)
		layer := fs.String("layer", "normal", "layer: normal or hypershift")
		if err := fs.Parse(reorderMouseFlags(args[1:], map[string]bool{"--layer": true, "-layer": true})); err != nil {
			return err
		}
		if fs.NArg() != 2 {
			return fmt.Errorf("usage: ggez mouse button set <button> <action> [--layer normal|hypershift]")
		}
		btn, ok := razer.FindButton(fs.Arg(0))
		if !ok {
			return fmt.Errorf("unknown button %q (try: left, right, middle, back, forward, scroll-up, scroll-down, dpi)", fs.Arg(0))
		}
		hs, err := parseLayerFlag(*layer)
		if err != nil {
			return err
		}
		fn, err := razer.ParseButtonAction(fs.Arg(1), btn.Default)
		if err != nil {
			return err
		}
		if hs && fn.IsHypershift() {
			return fmt.Errorf("Hypershift activator must be assigned on the normal layer")
		}
		if err := mouse.SetButton(btn.Code, hs, fn); err != nil {
			return err
		}
		layerLabel := "Normal"
		if hs {
			layerLabel = "Hypershift"
		}
		fmt.Printf("Set %s (%s layer) -> %s\n", btn.Label, layerLabel, fn.Describe())
		return nil

	case "reset":
		fs := flag.NewFlagSet("mouse button reset", flag.ContinueOnError)
		layer := fs.String("layer", "normal", "layer: normal or hypershift")
		if err := fs.Parse(reorderMouseFlags(args[1:], map[string]bool{"--layer": true, "-layer": true})); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return fmt.Errorf("usage: ggez mouse button reset <button|all> [--layer normal|hypershift]")
		}
		hs, err := parseLayerFlag(*layer)
		if err != nil {
			return err
		}
		if strings.EqualFold(fs.Arg(0), "all") {
			for _, b := range mouse.Spec().Buttons {
				if err := mouse.SetButton(b.Code, hs, b.Default); err != nil {
					return err
				}
			}
			fmt.Printf("Reset all %d buttons on %s layer to factory defaults\n", len(mouse.Spec().Buttons), *layer)
			return nil
		}
		btn, ok := razer.FindButton(fs.Arg(0))
		if !ok {
			return fmt.Errorf("unknown button %q", fs.Arg(0))
		}
		if err := mouse.SetButton(btn.Code, hs, btn.Default); err != nil {
			return err
		}
		fmt.Printf("Reset %s (%s layer) to %s\n", btn.Label, *layer, btn.Default.Describe())
		return nil

	default:
		return fmt.Errorf("usage: ggez mouse button <list|set|reset> ...")
	}
}

func parseDPI(raw string, maxDPI uint16) (uint16, error) {
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || v < int(razer.DPIMin) || v > int(maxDPI) {
		return 0, fmt.Errorf("DPI must be %d..%d, got %q", razer.DPIMin, maxDPI, raw)
	}
	return uint16(v), nil
}

func parseSleepDuration(raw string) (uint16, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if strings.HasSuffix(s, "m") {
		m, err := strconv.Atoi(strings.TrimSuffix(s, "m"))
		if err != nil || m < 1 || m > 15 {
			return 0, fmt.Errorf("sleep timeout must be 1m..15m, got %q", raw)
		}
		return uint16(m * 60), nil
	}
	s = strings.TrimSuffix(s, "s")
	secs, err := strconv.Atoi(s)
	if err != nil || secs < 60 || secs > 900 {
		return 0, fmt.Errorf("sleep timeout must be 60..900 seconds (or 1m..15m), got %q", raw)
	}
	return uint16(secs), nil
}

func parseLayerFlag(layer string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(layer)) {
	case "normal", "base", "0":
		return false, nil
	case "hypershift", "hs", "1":
		return true, nil
	default:
		return false, fmt.Errorf("layer must be normal or hypershift, got %q", layer)
	}
}

func reorderMouseFlags(args []string, valueFlags map[string]bool) []string {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") && a != "-" {
			flags = append(flags, a)
			if !strings.Contains(a, "=") && valueFlags[a] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		pos = append(pos, a)
	}
	return append(flags, pos...)
}
