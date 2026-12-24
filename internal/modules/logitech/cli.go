package logimod

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/sourcekris/ggez/internal/hid"
	"github.com/sourcekris/ggez/internal/logitech"
)

// RunCLI executes commands under `ggez logi ...` / `ggez logitech ...` / `ggez m650 ...`.
func (m Module) RunCLI(args []string) error {
	slotFilter, rest := extractSlotFlag(args)
	if len(rest) == 0 || rest[0] == "help" || rest[0] == "-h" || rest[0] == "--help" {
		fmt.Println(m.CLIUsage())
		return nil
	}

	switch strings.ToLower(rest[0]) {
	case "info", "status":
		return runLogiInfo(slotFilter)
	case "features", "feats":
		return runLogiFeatures(slotFilter)
	case "dpi":
		return runLogiDPI(slotFilter, rest[1:])
	case "button", "buttons", "remap":
		return runLogiButtons(slotFilter, rest[1:])
	case "name", "friendly-name":
		return runLogiName(slotFilter, rest[1:])
	case "wheel":
		return runLogiWheel(slotFilter, rest[1:])
	default:
		return fmt.Errorf("unknown logi subcommand %q (run `ggez logi help`)", rest[0])
	}
}

func extractSlotFlag(args []string) (byte, []string) {
	var slot byte
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--slot" || a == "-slot":
			if i+1 < len(args) {
				if n, err := strconv.Atoi(args[i+1]); err == nil && n >= 1 && n <= 6 {
					slot = byte(n)
				}
				i++
			}
		case strings.HasPrefix(a, "--slot="):
			if n, err := strconv.Atoi(strings.TrimPrefix(a, "--slot=")); err == nil && n >= 1 && n <= 6 {
				slot = byte(n)
			}
		default:
			out = append(out, a)
		}
	}
	return slot, out
}

func openLogiDevice(wantSlot byte) (*logitech.Device, error) {
	allHID, err := hid.Enumerate(logitech.VendorID, 0)
	if err != nil {
		return nil, err
	}
	links := logitech.ProbeReceivers(allHID)
	if len(links) == 0 {
		return nil, fmt.Errorf("no Logitech HID++ 2.0 receiver or device found (VID 0x046D, UsagePage 0xFF00)")
	}

	for _, link := range links {
		ch, err := logitech.OpenReceiverLink(link)
		if err != nil {
			continue
		}
		var slots []logitech.PairedSlot
		if link.Spec.IsBolt {
			slots = ch.BoltPairedSlots()
		}
		if len(slots) == 0 {
			for s := byte(1); s <= link.Spec.MaxSlots; s++ {
				slots = append(slots, logitech.PairedSlot{Slot: s})
			}
		}
		for _, ps := range slots {
			if wantSlot != 0 && ps.Slot != wantSlot {
				continue
			}
			dev, err := logitech.OpenSlot(ch, ps.Slot, ps.WPID)
			if err != nil {
				continue
			}
			_ = ch.Close() // drop initial ref; dev holds its own ref
			return dev, nil
		}
		_ = ch.Close()
	}
	if wantSlot != 0 {
		return nil, fmt.Errorf("no responsive Logitech HID++ 2.0 device on slot %d (is the mouse awake?)", wantSlot)
	}
	return nil, fmt.Errorf("no responsive Logitech HID++ 2.0 device found (move the mouse to wake it)")
}

func runLogiInfo(slot byte) error {
	dev, err := openLogiDevice(slot)
	if err != nil {
		return err
	}
	defer dev.Close()

	snap, err := dev.QueryStatus()
	if err != nil {
		return err
	}

	fmt.Printf("ggez — %s\n", snap.ModelName)
	fmt.Printf("  Connection:    %s (VID=0x%04X PID=0x%04X, Slot %d)\n",
		snap.ReceiverName, snap.HID.VendorID, snap.HID.ProductID, snap.Slot)
	if snap.WPID != 0 {
		fmt.Printf("  Wireless PID:  0x%04X\n", snap.WPID)
	}
	fmt.Printf("  Protocol:      HID++ %d.%d (%d features)\n", snap.ProtoMajor, snap.ProtoMinor, snap.FeatureCount)
	if snap.Firmware != "" {
		fmt.Printf("  Firmware:      %s\n", snap.Firmware)
	}
	if snap.UnitID != "" {
		fmt.Printf("  Unit ID:       %s\n", snap.UnitID)
	}
	if snap.CanFriendlyName {
		fmt.Printf("  Friendly Name: %q (max %d chars)\n", snap.FriendlyName, snap.FriendlyMaxLen)
	}
	if snap.Battery.Supported {
		cell := "non-rechargeable"
		if snap.Battery.Rechargeable {
			cell = "rechargeable"
		}
		fmt.Printf("  Battery:       %d%% (%s, %s, %s)\n",
			snap.Battery.Percent, snap.Battery.Level, snap.Battery.StatusText, cell)
	}
	if snap.DPICaps.Supported {
		if snap.DPICaps.Step > 0 {
			fmt.Printf("  DPI:           %d (default %d; range %d-%d, step %d)\n",
				snap.CurrentDPI, snap.DefaultDPI, snap.DPICaps.Min, snap.DPICaps.Max, snap.DPICaps.Step)
		} else {
			fmt.Printf("  DPI:           %d (default %d; values %v)\n",
				snap.CurrentDPI, snap.DefaultDPI, snap.DPICaps.Values)
		}
	}
	if snap.HiResWheel.Supported {
		fmt.Printf("  Hi-Res Wheel:  mult=%dx hires=%v invert=%v\n",
			snap.HiResWheel.Multiplier, snap.HiResWheel.HiRes, snap.HiResWheel.Invert)
	}
	if snap.ReportRateMs > 0 {
		fmt.Printf("  Polling Rate:  %d Hz (%d ms)\n", 1000/int(snap.ReportRateMs), snap.ReportRateMs)
	}
	return nil
}

func runLogiFeatures(slot byte) error {
	dev, err := openLogiDevice(slot)
	if err != nil {
		return err
	}
	defer dev.Close()

	maj, min := dev.ProtocolVersion()
	feats := dev.Features()
	fmt.Printf("HID++ %d.%d features on Slot %d (%d total):\n", maj, min, dev.Slot(), len(feats))
	for _, f := range feats {
		vis := ""
		if f.Flags&0x40 != 0 {
			vis = " [hidden]"
		} else if f.Flags&0x20 != 0 {
			vis = " [internal]"
		}
		fmt.Printf("  [%02d] 0x%04X  v%-2d  %s%s\n", f.Index, f.ID, f.Version, logitech.FeatureName(f.ID), vis)
	}
	return nil
}

func runLogiDPI(slot byte, args []string) error {
	dev, err := openLogiDevice(slot)
	if err != nil {
		return err
	}
	defer dev.Close()

	caps, err := dev.DPICapabilities()
	if err != nil || !caps.Supported {
		return fmt.Errorf("adjustable DPI (0x2201) not supported on this device")
	}

	if len(args) == 0 || strings.EqualFold(args[0], "get") {
		cur, def, err := dev.DPI()
		if err != nil {
			return err
		}
		fmt.Printf("DPI: %d (default %d; supported %d-%d step %d)\n", cur, def, caps.Min, caps.Max, caps.Step)
		return nil
	}
	switch strings.ToLower(args[0]) {
	case "reset", "default":
		if err := dev.SetDPI(0); err != nil {
			return err
		}
		cur, _, _ := dev.DPI()
		fmt.Printf("Reset DPI to factory default (%d DPI)\n", cur)
		return nil
	case "set":
		if len(args) != 2 {
			return fmt.Errorf("usage: ggez logi dpi set <dpi>")
		}
		v, err := strconv.Atoi(strings.TrimSpace(args[1]))
		if err != nil || v <= 0 || v > 65535 {
			return fmt.Errorf("invalid DPI %q", args[1])
		}
		snapped := caps.ClampAndSnap(uint16(v))
		if err := dev.SetDPI(snapped); err != nil {
			return err
		}
		if snapped != uint16(v) {
			fmt.Printf("Set DPI to %d (snapped from %d to nearest supported step)\n", snapped, v)
		} else {
			fmt.Printf("Set DPI to %d\n", snapped)
		}
		return nil
	default:
		return fmt.Errorf("usage: ggez logi dpi [get | set <dpi> | reset]")
	}
}

func runLogiButtons(slot byte, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: ggez logi button <list|set|reset> ...")
	}
	dev, err := openLogiDevice(slot)
	if err != nil {
		return err
	}
	defer dev.Close()

	ctrls, err := dev.Controls()
	if err != nil || len(ctrls) == 0 {
		return fmt.Errorf("reprogrammable controls (0x1B04) not supported on this device")
	}

	switch strings.ToLower(args[0]) {
	case "list", "ls":
		fmt.Printf("%-10s %-18s %-18s %-12s %s\n", "Key", "Control", "Current Action", "Status", "Allowed Targets")
		for _, c := range ctrls {
			if c.IsVirtual() {
				continue
			}
			status := "fixed"
			var targets []string
			if c.IsRemappable() {
				status = "default"
				if c.IsCustomRemapped() {
					status = "remapped"
				}
				for _, t := range c.AllowedTargets(ctrls) {
					targets = append(targets, logitech.CIDShortKey(t.CID))
				}
			}
			fmt.Printf("%-10s %-18s %-18s %-12s %s\n",
				logitech.CIDShortKey(c.CID),
				logitech.CIDName(c.CID),
				logitech.CIDName(c.EffectiveCID()),
				status,
				strings.Join(targets, ", "),
			)
		}
		return nil

	case "set":
		if len(args) != 3 {
			return fmt.Errorf("usage: ggez logi button set <button> <target> (e.g. ggez logi button set back forward)")
		}
		srcCID, ok := logitech.ParseCID(args[1])
		if !ok {
			return fmt.Errorf("unknown button %q (run `ggez logi button list`)", args[1])
		}
		var srcCtrl *logitech.ControlInfo
		for i := range ctrls {
			if ctrls[i].CID == srcCID {
				srcCtrl = &ctrls[i]
				break
			}
		}
		if srcCtrl == nil {
			return fmt.Errorf("button %q not present on this device", args[1])
		}
		if !srcCtrl.IsRemappable() {
			return fmt.Errorf("%s cannot be hardware-remapped on this device", logitech.CIDName(srcCID))
		}
		if strings.EqualFold(args[2], "default") || strings.EqualFold(args[2], "reset") {
			if err := dev.ResetControl(srcCID); err != nil {
				return err
			}
			fmt.Printf("Reset %s to default\n", logitech.CIDName(srcCID))
			return nil
		}
		dstCID, ok := logitech.ParseCID(args[2])
		if !ok {
			return fmt.Errorf("unknown target %q", args[2])
		}
		allowed := false
		for _, t := range srcCtrl.AllowedTargets(ctrls) {
			if t.CID == dstCID {
				allowed = true
				break
			}
		}
		if !allowed {
			return fmt.Errorf("%s cannot be hardware-remapped to %s on this mouse (check `ggez logi button list`)",
				logitech.CIDName(srcCID), logitech.CIDName(dstCID))
		}
		if err := dev.RemapControl(srcCID, dstCID); err != nil {
			return err
		}
		fmt.Printf("Remapped %s -> %s (hardware)\n", logitech.CIDName(srcCID), logitech.CIDName(dstCID))
		return nil

	case "reset":
		if len(args) != 2 {
			return fmt.Errorf("usage: ggez logi button reset <button|all>")
		}
		if strings.EqualFold(args[1], "all") {
			for _, c := range ctrls {
				if c.IsRemappable() {
					if err := dev.ResetControl(c.CID); err != nil {
						return err
					}
				}
			}
			fmt.Println("Reset all remappable buttons to factory defaults")
			return nil
		}
		cid, ok := logitech.ParseCID(args[1])
		if !ok {
			return fmt.Errorf("unknown button %q", args[1])
		}
		if err := dev.ResetControl(cid); err != nil {
			return err
		}
		fmt.Printf("Reset %s to default\n", logitech.CIDName(cid))
		return nil

	default:
		return fmt.Errorf("usage: ggez logi button <list|set|reset> ...")
	}
}

func runLogiName(slot byte, args []string) error {
	dev, err := openLogiDevice(slot)
	if err != nil {
		return err
	}
	defer dev.Close()

	if len(args) == 0 || strings.EqualFold(args[0], "get") {
		fn, maxLen, err := dev.FriendlyName()
		if err != nil {
			return err
		}
		fmt.Printf("Friendly Name: %q (max %d chars)\n", fn, maxLen)
		return nil
	}
	switch strings.ToLower(args[0]) {
	case "reset", "default":
		if err := dev.ResetFriendlyName(); err != nil {
			return err
		}
		fn, _, _ := dev.FriendlyName()
		fmt.Printf("Reset friendly name to %q\n", fn)
		return nil
	case "set":
		if len(args) < 2 {
			return fmt.Errorf("usage: ggez logi name set <name>")
		}
		newName := strings.Join(args[1:], " ")
		if err := dev.SetFriendlyName(newName); err != nil {
			return err
		}
		fn, _, _ := dev.FriendlyName()
		fmt.Printf("Saved friendly name: %q\n", fn)
		return nil
	default:
		return fmt.Errorf("usage: ggez logi name [get | set <name> | reset]")
	}
}

func runLogiWheel(slot byte, args []string) error {
	dev, err := openLogiDevice(slot)
	if err != nil {
		return err
	}
	defer dev.Close()

	st, err := dev.HiResWheel()
	if err != nil || !st.Supported {
		return fmt.Errorf("hi-res wheel (0x2121) is not supported on this mouse")
	}
	if len(args) == 0 || strings.EqualFold(args[0], "get") {
		fmt.Printf("Hi-Res Wheel: multiplier=%dx hires=%v invert=%v\n", st.Multiplier, st.HiRes, st.Invert)
		return nil
	}
	if strings.EqualFold(args[0], "invert") && len(args) == 2 {
		inv := strings.EqualFold(args[1], "on") || args[1] == "1" || strings.EqualFold(args[1], "true")
		if err := dev.SetHiResWheel(st.HiRes, inv); err != nil {
			return err
		}
		fmt.Printf("Scroll invert set to %v\n", inv)
		return nil
	}
	return fmt.Errorf("usage: ggez logi wheel [get | invert <on|off>]")
}
