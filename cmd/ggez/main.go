package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sourcekris/ggez/internal/apex"
	"github.com/sourcekris/ggez/internal/hid"
	"github.com/sourcekris/ggez/internal/oled"
	"github.com/sourcekris/ggez/internal/tui"
)

var version = "0.1.0"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return runTUI()
	}

	switch args[0] {
	case "tui":
		return runTUI()
	case "info":
		return runInfo()
	case "rgb":
		return runRGB(args[1:])
	case "oled":
		return runOLED(args[1:])
	case "actuation", "act":
		return runActuation(args[1:])
	case "rt", "rapid-trigger":
		return runRapidTrigger(args[1:])
	case "socd", "rapid-tap":
		return runSOCD(args[1:])
	case "slot":
		return runSlot(args[1:])
	case "profile", "profiles":
		return runProfile(args[1:])
	case "version", "-v", "--version":
		fmt.Printf("ggez %s (SteelSeries Apex Pro TKL Gen 3 1038:1642)\n", version)
		return nil
	case "help", "-h", "--help":
		printUsage()
		return nil
	default:
		printUsage()
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func openKeyboard() (*apex.Keyboard, error) {
	kb, err := apex.Open()
	if err != nil {
		if errors.Is(err, hid.ErrNotFound) {
			return nil, fmt.Errorf("wired SteelSeries Apex Pro TKL Gen 3 (1038:1642, UsagePage 0xFFC0) not found")
		}
		return nil, err
	}
	return kb, nil
}

func runTUI() error {
	kb, err := openKeyboard()
	if err != nil {
		return err
	}
	defer kb.Close()

	st, err := kb.QueryStatus()
	if err != nil {
		st = apex.Status{HID: kb.HIDInfo()}
	}
	return tui.Run(kb, st)
}

func runInfo() error {
	kb, err := openKeyboard()
	if err != nil {
		return err
	}
	defer kb.Close()

	st, err := kb.QueryStatus()
	if err != nil {
		return err
	}

	fmt.Println("ggez — SteelSeries Apex Pro TKL Gen 3 (Wired)")
	fmt.Printf("  Product:       %s (%s)\n", fallbackStr(st.HID.Product, "n/a"), fallbackStr(st.HID.Manufacturer, "SteelSeries"))
	fmt.Printf("  USB IDs:       VID=0x%04X PID=0x%04X Ver=0x%04X\n", st.HID.VendorID, st.HID.ProductID, st.HID.VersionNumber)
	fmt.Printf("  HID Interface: UsagePage=0x%04X Usage=0x%04X (In=%d Out=%d Feat=%d)\n",
		st.HID.UsagePage, st.HID.Usage, st.HID.InputReportLen, st.HID.OutputReportLen, st.HID.FeatureReportLen)
	fmt.Printf("  Firmware:      %s\n", fallbackStr(st.Firmware, "n/a"))
	fmt.Printf("  Layout:        %s (0x%02X)\n", fallbackStr(st.LayoutName, "n/a"), st.LayoutID)
	fmt.Printf("  Region:        %s (%d)\n", fallbackStr(st.RegionName, "n/a"), st.RegionID)
	fmt.Printf("  Switches:      %d OmniPoint 3.0 analog (0.1-4.0 mm)\n", len(apex.AnalogKeys))
	fmt.Printf("  LEDs:          %d addressable\n", len(apex.AddressableLEDs))
	fmt.Printf("  OLED:          %dx%d 1-bpp monochrome (%d bytes SSD1306)\n", oled.Width, oled.Height, oled.PackedSize)
	return nil
}

func runRGB(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("rgb requires a subcommand: solid, key, or clear")
	}

	switch args[0] {
	case "solid":
		fs := flag.NewFlagSet("rgb solid", flag.ContinueOnError)
		brightness := fs.Int("brightness", 100, "brightness percentage (0-100)")
		if err := fs.Parse(reorderFlags(args[1:], nil)); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return fmt.Errorf("usage: ggez rgb solid <#RRGGBB|red|green|blue|white|off> [--brightness 0-100]")
		}
		c, err := apex.ParseColor(fs.Arg(0))
		if err != nil {
			return err
		}
		scaled := c.Scale(*brightness)

		kb, err := openKeyboard()
		if err != nil {
			return err
		}
		defer kb.Close()

		if err := kb.SetSolidColor(scaled); err != nil {
			return err
		}
		fmt.Printf("Set all %d LEDs to %s (brightness %d%%, RAM-only)\n",
			len(apex.AddressableLEDs), scaled.Hex(), clamp(*brightness, 0, 100))
		return nil

	case "key":
		fs := flag.NewFlagSet("rgb key", flag.ContinueOnError)
		bgStr := fs.String("bg", "#000000", "background color for unspecified keys")
		brightness := fs.Int("brightness", 100, "brightness percentage (0-100)")
		if err := fs.Parse(reorderFlags(args[1:], nil)); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			return fmt.Errorf("usage: ggez rgb key <key=color>... [--bg #000000] [--brightness 0-100]")
		}
		bg, err := apex.ParseColor(*bgStr)
		if err != nil {
			return fmt.Errorf("invalid --bg: %w", err)
		}
		bg = bg.Scale(*brightness)

		overrides := make(map[byte]apex.Color, fs.NArg())
		for _, pair := range fs.Args() {
			k, v, ok := strings.Cut(pair, "=")
			if !ok {
				return fmt.Errorf("invalid key assignment %q (expected key=color, e.g. w=red)", pair)
			}
			hidCode, err := apex.ParseKeyHID(k)
			if err != nil {
				return err
			}
			c, err := apex.ParseColor(v)
			if err != nil {
				return err
			}
			overrides[hidCode] = c.Scale(*brightness)
		}

		kb, err := openKeyboard()
		if err != nil {
			return err
		}
		defer kb.Close()

		if err := kb.SetKeyColors(overrides, bg); err != nil {
			return err
		}
		fmt.Printf("Updated %d custom key(s) with background %s (RAM-only)\n", len(overrides), bg.Hex())
		return nil

	case "clear":
		kb, err := openKeyboard()
		if err != nil {
			return err
		}
		defer kb.Close()

		if err := kb.ClearLighting(); err != nil {
			return err
		}
		fmt.Println("Restored onboard keyboard lighting (0x41)")
		return nil

	default:
		return fmt.Errorf("unknown rgb subcommand %q (expected solid, key, or clear)", args[0])
	}
}

func runOLED(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("oled requires a subcommand: banner, hud, text, clock, image, pattern, or clear")
	}

	boolFlags := map[string]bool{
		"-invert": true, "--invert": true,
		"-live": true, "--live": true,
		"-dither": true, "--dither": true,
		"-preview": true, "--preview": true,
	}

	switch args[0] {
	case "banner":
		fs := flag.NewFlagSet("oled banner", flag.ContinueOnError)
		invert := fs.Bool("invert", false, "invert pixels")
		preview := fs.Bool("preview", false, "print Unicode Braille preview")
		if err := fs.Parse(reorderFlags(args[1:], boolFlags)); err != nil {
			return err
		}
		return sendOLEDFrame(oled.Banner(*invert), "ggez banner", *preview)

	case "hud":
		fs := flag.NewFlagSet("oled hud", flag.ContinueOnError)
		act := fs.String("act", "1.8mm", "actuation label (e.g. 1.8mm or 0.4-1.8)")
		rtOn := fs.String("rt", "off", "rapid trigger state (on/off)")
		sens := fs.Float64("sens", 0.2, "rapid trigger sensitivity in mm")
		rtScope := fs.String("rt-scope", "ALL", "rapid trigger scope label (e.g. ALL, WASD, 4K)")
		socd := fs.String("socd", "off", "SOCD pairs (off, A+D, A+D W+S)")
		invert := fs.Bool("invert", false, "invert pixels")
		preview := fs.Bool("preview", false, "print Unicode Braille preview")
		if err := fs.Parse(reorderFlags(args[1:], boolFlags)); err != nil {
			return err
		}
		rtEnabled := strings.EqualFold(*rtOn, "on") || *rtOn == "1" || strings.EqualFold(*rtOn, "true")
		socdClean := strings.TrimSpace(*socd)
		socdEnabled := socdClean != "" && !strings.EqualFold(socdClean, "off") && socdClean != "0"
		bmp := oled.StatusHUD(oled.HUDState{
			ActSummary: *act,
			RTEnabled:  rtEnabled,
			RTSensMM:   *sens,
			RTScope:    strings.ToUpper(*rtScope),
			SOCDOn:     socdEnabled,
			SOCDPairs:  strings.ToUpper(socdClean),
		}, *invert)
		return sendOLEDFrame(bmp, "Status HUD", *preview)

	case "pattern":
		fs := flag.NewFlagSet("oled pattern", flag.ContinueOnError)
		invert := fs.Bool("invert", false, "invert pixels")
		preview := fs.Bool("preview", false, "print Unicode Braille preview")
		if err := fs.Parse(reorderFlags(args[1:], boolFlags)); err != nil {
			return err
		}
		return sendOLEDFrame(oled.TestPattern(*invert), "128x40 alignment pattern", *preview)

	case "text":
		fs := flag.NewFlagSet("oled text", flag.ContinueOnError)
		scale := fs.Int("scale", 0, "font scale: 0=auto, 1, 2, or 3")
		invert := fs.Bool("invert", false, "invert pixels")
		preview := fs.Bool("preview", false, "print Unicode Braille preview")
		if err := fs.Parse(reorderFlags(args[1:], boolFlags)); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			return fmt.Errorf("usage: ggez oled text <text> [--scale 0|1|2|3] [--invert] [--preview]")
		}
		msg := strings.Join(fs.Args(), " ")
		return sendOLEDFrame(oled.RenderText(msg, *scale, *invert), fmt.Sprintf("text %q", msg), *preview)

	case "image":
		fs := flag.NewFlagSet("oled image", flag.ContinueOnError)
		dither := fs.Bool("dither", false, "apply Floyd-Steinberg dithering")
		threshold := fs.Int("threshold", 128, "luminance threshold (1-255)")
		invert := fs.Bool("invert", false, "invert pixels")
		preview := fs.Bool("preview", false, "print Unicode Braille preview")
		if err := fs.Parse(reorderFlags(args[1:], boolFlags)); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return fmt.Errorf("usage: ggez oled image <path.png|jpg|gif> [--dither] [--threshold 128] [--invert] [--preview]")
		}
		bmp, err := oled.LoadImageFile(fs.Arg(0), oled.ImageOptions{
			Threshold: uint8(clamp(*threshold, 1, 255)),
			Dither:    *dither,
			Invert:    *invert,
		})
		if err != nil {
			return err
		}
		return sendOLEDFrame(bmp, fmt.Sprintf("image %s", fs.Arg(0)), *preview)

	case "clock":
		fs := flag.NewFlagSet("oled clock", flag.ContinueOnError)
		live := fs.Bool("live", false, "keep updating every second until Ctrl+C")
		invert := fs.Bool("invert", false, "invert pixels")
		preview := fs.Bool("preview", false, "print Unicode Braille preview")
		if err := fs.Parse(reorderFlags(args[1:], boolFlags)); err != nil {
			return err
		}
		if !*live {
			return sendOLEDFrame(oled.Clock(time.Now(), *invert), "clock snapshot", *preview)
		}

		kb, err := openKeyboard()
		if err != nil {
			return err
		}
		defer kb.Close()

		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt)
		defer signal.Stop(sigCh)

		fmt.Println("Streaming live OLED clock (RAM-only, 1 Hz) — press Ctrl+C to stop and restore...")
		if err := kb.SetOLEDLive(oled.Clock(time.Now(), *invert)); err != nil {
			return err
		}
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-sigCh:
				_ = kb.ClearOLED()
				fmt.Println("\nRestored firmware OLED display (0x1F 0x82)")
				return nil
			case now := <-ticker.C:
				if err := kb.SetOLEDLive(oled.Clock(now, *invert)); err != nil {
					return err
				}
			}
		}

	case "clear":
		kb, err := openKeyboard()
		if err != nil {
			return err
		}
		defer kb.Close()

		if err := kb.ClearOLED(); err != nil {
			return err
		}
		fmt.Println("Restored firmware OLED display (0x1F 0x82)")
		return nil

	default:
		return fmt.Errorf("unknown oled subcommand %q (expected banner, hud, text, clock, image, pattern, or clear)", args[0])
	}
}

func runActuation(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("actuation requires a subcommand: set or dual")
	}

	switch args[0] {
	case "set":
		fs := flag.NewFlagSet("actuation set", flag.ContinueOnError)
		keysSpec := fs.String("keys", "all", "target keys: all, wasd, fps, or comma list (e.g. w,a,s,d)")
		defaultMM := fs.Float64("default", 1.8, "actuation mm for unselected analog keys (0.1-4.0)")
		if err := fs.Parse(reorderFlags(args[1:], nil)); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return fmt.Errorf("usage: ggez actuation set <0.1-4.0> [--keys all|wasd|fps|w,a,s,d] [--default 1.8]")
		}
		mm, err := parseMM(fs.Arg(0), 0.1, 4.0)
		if err != nil {
			return err
		}
		keys, err := apex.ParseAnalogKeySpec(*keysSpec)
		if err != nil {
			return err
		}
		lvl := apex.LevelFromMM(mm)
		defLvl := apex.LevelFromMM(*defaultMM)
		perKey := make(map[byte]int, len(keys))
		for _, k := range keys {
			perKey[k] = lvl
		}

		kb, err := openKeyboard()
		if err != nil {
			return err
		}
		defer kb.Close()

		if err := kb.SetPrimaryActuation(perKey, defLvl); err != nil {
			return err
		}
		fmt.Printf("Set primary actuation to %.1f mm on %d analog key(s) (others %.1f mm, RAM-only 0x38 0x61)\n",
			apex.MMFromLevel(lvl), len(keys), apex.MMFromLevel(defLvl))
		return nil

	case "dual":
		fs := flag.NewFlagSet("actuation dual", flag.ContinueOnError)
		keysSpec := fs.String("keys", "wasd", "target keys: all, wasd, fps, or comma list")
		if err := fs.Parse(reorderFlags(args[1:], nil)); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return fmt.Errorf("usage: ggez actuation dual <0.1-4.0|off> [--keys wasd|w,a,s,d]")
		}

		kb, err := openKeyboard()
		if err != nil {
			return err
		}
		defer kb.Close()

		if strings.EqualFold(fs.Arg(0), "off") {
			if err := kb.SetSecondActuation(nil); err != nil {
				return err
			}
			fmt.Println("Disabled secondary (dual) actuation on all 68 analog keys (RAM-only 0x38 0x61 0x02)")
			return nil
		}

		mm, err := parseMM(fs.Arg(0), 0.1, 4.0)
		if err != nil {
			return err
		}
		keys, err := apex.ParseAnalogKeySpec(*keysSpec)
		if err != nil {
			return err
		}
		lvl := apex.LevelFromMM(mm)
		perKey := make(map[byte]int, len(keys))
		for _, k := range keys {
			perKey[k] = lvl
		}
		if err := kb.SetSecondActuation(perKey); err != nil {
			return err
		}
		fmt.Printf("Set secondary actuation to %.1f mm on %d analog key(s) (RAM-only 0x38 0x61 0x02)\n",
			apex.MMFromLevel(lvl), len(keys))
		return nil

	default:
		return fmt.Errorf("unknown actuation subcommand %q (expected set or dual)", args[0])
	}
}

func runRapidTrigger(args []string) error {
	if len(args) == 0 || args[0] != "set" {
		return fmt.Errorf("usage: ggez rt set <on|off> [--keys all|wasd|fps|w,a,s,d] [--sens 0.2]")
	}
	fs := flag.NewFlagSet("rt set", flag.ContinueOnError)
	keysSpec := fs.String("keys", "all", "target keys: all, wasd, fps, or comma list")
	sensMM := fs.Float64("sens", 0.2, "rapid-trigger sensitivity in mm (0.1-2.0)")
	if err := fs.Parse(reorderFlags(args[1:], nil)); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: ggez rt set <on|off> [--keys all|wasd|fps|w,a,s,d] [--sens 0.2]")
	}

	var mode apex.ReleaseMode
	switch strings.ToLower(fs.Arg(0)) {
	case "on", "true", "1":
		mode = apex.ReleaseModeRapidTrigger
	case "off", "false", "0":
		mode = apex.ReleaseModeOff
	default:
		return fmt.Errorf("expected 'on' or 'off', got %q", fs.Arg(0))
	}

	keys, err := apex.ParseAnalogKeySpec(*keysSpec)
	if err != nil {
		return err
	}
	sens := uint8(clamp(int(math.Round(*sensMM*10.0)), int(apex.MinRTSensitivity), int(apex.MaxRTSensitivity)))

	perMode := make(map[byte]apex.ReleaseMode, len(keys))
	perSens := make(map[byte]uint8, len(keys))
	for _, k := range keys {
		perMode[k] = mode
		perSens[k] = sens
	}

	kb, err := openKeyboard()
	if err != nil {
		return err
	}
	defer kb.Close()

	if err := kb.SetReleaseMode(perMode, apex.ReleaseModeOff); err != nil {
		return err
	}
	if mode == apex.ReleaseModeRapidTrigger {
		if err := kb.SetRTSensitivity(perSens, apex.DefaultRTSensitivity); err != nil {
			return err
		}
		fmt.Printf("Enabled Rapid Trigger (%.1f mm sensitivity) on %d analog key(s) (RAM-only)\n",
			float64(sens)/10.0, len(keys))
	} else {
		fmt.Println("Disabled Rapid Trigger on all 68 analog keys (RAM-only)")
	}
	return nil
}

func runSOCD(args []string) error {
	if len(args) == 0 || args[0] != "set" {
		return fmt.Errorf("usage: ggez socd set <on|off> [--pairs a:d,w:s] [--mode 0] [--both]")
	}
	boolFlags := map[string]bool{"-both": true, "--both": true}
	fs := flag.NewFlagSet("socd set", flag.ContinueOnError)
	pairsSpec := fs.String("pairs", "a:d", "comma-separated key pairs (e.g. a:d,w:s)")
	mode := fs.Int("mode", 0, "resolution mode (0-3)")
	both := fs.Bool("both", false, "report both keys on full press (bit 7)")
	if err := fs.Parse(reorderFlags(args[1:], boolFlags)); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: ggez socd set <on|off> [--pairs a:d,w:s] [--mode 0] [--both]")
	}

	var enabled bool
	switch strings.ToLower(fs.Arg(0)) {
	case "on", "true", "1":
		enabled = true
	case "off", "false", "0":
		enabled = false
	default:
		return fmt.Errorf("expected 'on' or 'off', got %q", fs.Arg(0))
	}

	var pairs []apex.RapidTapPair
	if enabled && strings.TrimSpace(*pairsSpec) != "" {
		for _, tok := range strings.Split(*pairsSpec, ",") {
			tok = strings.TrimSpace(tok)
			if tok == "" {
				continue
			}
			k1, k2, ok := strings.Cut(tok, ":")
			if !ok {
				return fmt.Errorf("invalid SOCD pair %q (expected key1:key2, e.g. a:d)", tok)
			}
			h1, err := apex.ParseKeyHID(k1)
			if err != nil {
				return err
			}
			h2, err := apex.ParseKeyHID(k2)
			if err != nil {
				return err
			}
			pairs = append(pairs, apex.RapidTapPair{
				HID1:       h1,
				HID2:       h2,
				Mode:       uint8(clamp(*mode, 0, 3)),
				ReportBoth: *both,
			})
		}
	}

	kb, err := openKeyboard()
	if err != nil {
		return err
	}
	defer kb.Close()

	if err := kb.SetRapidTapPairs(pairs); err != nil {
		return err
	}
	if err := kb.SetRapidTapEnable(enabled); err != nil {
		return err
	}
	if enabled {
		fmt.Printf("Enabled Rapid Tap (SOCD) with %d pair(s) (RAM-only 0x38 0x66/67)\n", len(pairs))
	} else {
		fmt.Println("Disabled Rapid Tap (SOCD) (RAM-only 0x38 0x66)")
	}
	return nil
}

func runSlot(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: ggez slot <1-5>")
	}
	n, err := strconv.Atoi(args[0])
	if err != nil || n < 1 || n > 5 {
		return fmt.Errorf("invalid slot %q (must be 1..5)", args[0])
	}

	kb, err := openKeyboard()
	if err != nil {
		return err
	}
	defer kb.Close()

	if err := kb.LoadOnboardProfile(uint8(n - 1)); err != nil {
		return err
	}
	fmt.Printf("Loaded onboard profile Config %d (slot %d, 0xB2 0x%02X)\n", n, n-1, n-1)
	return nil
}

func runProfile(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("profile requires a subcommand: list, show, backup, or inspect")
	}

	boolFlags := map[string]bool{"-oled": true, "--oled": true}

	switch args[0] {
	case "list":
		kb, err := openKeyboard()
		if err != nil {
			return err
		}
		defer kb.Close()

		fmt.Println("SLOT  NAME                  SCHEMA  CRC-32             ACTUATION   RAPID TRIGGER   RAPID TAP (SOCD)")
		fmt.Println("----  --------------------  ------  -----------------  ----------  --------------  ----------------")
		for slot := uint8(0); slot < apex.ProfileSlotCount; slot++ {
			p, readErr := kb.ReadOnboardProfile(slot)
			if p == nil {
				fmt.Printf("%-4d  ERROR: %v\n", slot+1, readErr)
				continue
			}
			crcStatus := fmt.Sprintf("0x%08X OK", p.StoredCRC)
			if !p.Valid() {
				crcStatus = fmt.Sprintf("0x%08X BAD", p.StoredCRC)
			}
			fmt.Printf("%-4d  %-20s  %d/%-4d  %-17s  %-10s  %-14s  %s\n",
				slot+1, fallbackStr(p.Name, "(unnamed)"),
				p.Schema, p.DeviceSchema,
				crcStatus,
				p.ActuationSummary(),
				p.RapidTriggerSummary(),
				p.RapidTapSummary(),
			)
		}
		return nil

	case "show":
		fs := flag.NewFlagSet("profile show", flag.ContinueOnError)
		showOLED := fs.Bool("oled", false, "print 64x10 Unicode Braille preview of stored OLED bitmap")
		if err := fs.Parse(reorderFlags(args[1:], boolFlags)); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return fmt.Errorf("usage: ggez profile show <1-5> [--oled]")
		}
		n, err := strconv.Atoi(fs.Arg(0))
		if err != nil || n < 1 || n > apex.ProfileSlotCount {
			return fmt.Errorf("invalid slot %q (must be 1..%d)", fs.Arg(0), apex.ProfileSlotCount)
		}
		kb, err := openKeyboard()
		if err != nil {
			return err
		}
		defer kb.Close()

		p, readErr := kb.ReadOnboardProfile(uint8(n - 1))
		if p == nil {
			return readErr
		}
		printProfileDetail(p, *showOLED)
		if readErr != nil {
			fmt.Fprintf(os.Stderr, "warning: %v\n", readErr)
		}
		return nil

	case "backup":
		fs := flag.NewFlagSet("profile backup", flag.ContinueOnError)
		dir := fs.String("dir", "backups", "output directory for .bin profile images")
		if err := fs.Parse(reorderFlags(args[1:], nil)); err != nil {
			return err
		}

		var slots []uint8
		if fs.NArg() == 0 || strings.EqualFold(fs.Arg(0), "all") {
			for s := uint8(0); s < apex.ProfileSlotCount; s++ {
				slots = append(slots, s)
			}
		} else {
			n, err := strconv.Atoi(fs.Arg(0))
			if err != nil || n < 1 || n > apex.ProfileSlotCount {
				return fmt.Errorf("invalid slot %q (expected 1..%d or 'all')", fs.Arg(0), apex.ProfileSlotCount)
			}
			slots = []uint8{uint8(n - 1)}
		}

		kb, err := openKeyboard()
		if err != nil {
			return err
		}
		defer kb.Close()

		if err := os.MkdirAll(*dir, 0o755); err != nil {
			return fmt.Errorf("create backup dir %q: %w", *dir, err)
		}

		stamp := time.Now().Format("20060102-150405")
		for _, slot := range slots {
			p, readErr := kb.ReadOnboardProfile(slot)
			if p == nil {
				return fmt.Errorf("read slot %d: %w", slot+1, readErr)
			}
			safe := sanitizeSlug(p.Name)
			if safe == "" {
				safe = fmt.Sprintf("slot%d", slot+1)
			}
			outPath := filepath.Join(*dir, fmt.Sprintf("slot-%d-%s-%s.bin", slot+1, safe, stamp))
			if err := os.WriteFile(outPath, p.Raw[:], 0o644); err != nil {
				return err
			}
			sum := sha256.Sum256(p.Raw[:])
			status := "CRC VALID"
			if !p.Valid() {
				status = fmt.Sprintf("INVALID (%v)", readErr)
			}
			fmt.Printf("Saved slot %d (%q) -> %s  [%d bytes, %s, sha256=%s]\n",
				slot+1, p.Name, outPath, len(p.Raw), status, hex.EncodeToString(sum[:6]))
		}
		return nil

	case "inspect":
		fs := flag.NewFlagSet("profile inspect", flag.ContinueOnError)
		showOLED := fs.Bool("oled", false, "print 64x10 Unicode Braille preview of stored OLED bitmap")
		if err := fs.Parse(reorderFlags(args[1:], boolFlags)); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return fmt.Errorf("usage: ggez profile inspect <backup.bin> [--oled]")
		}
		data, err := os.ReadFile(fs.Arg(0))
		if err != nil {
			return err
		}
		p, parseErr := apex.ParseOnboardProfile(0, data)
		if p == nil {
			return parseErr
		}
		printProfileDetail(p, *showOLED)
		if parseErr != nil {
			fmt.Fprintf(os.Stderr, "warning: %v\n", parseErr)
		}
		return nil

	default:
		return fmt.Errorf("unknown profile subcommand %q (expected list, show, backup, or inspect)", args[0])
	}
}

func printProfileDetail(p *apex.OnboardProfile, showOLED bool) {
	crcState := "VALID"
	if !p.ValidCRC() {
		crcState = fmt.Sprintf("MISMATCH (computed 0x%08X)", p.ComputedCRC)
	}
	fmt.Printf("Onboard Profile — Slot %d (%q)\n", p.Slot+1, fallbackStr(p.Name, "(unnamed)"))
	fmt.Printf("  Schema:           profile=%d, device=%d\n", p.Schema, p.DeviceSchema)
	fmt.Printf("  STM32 CRC-32:     0x%08X (%s)\n", p.StoredCRC, crcState)
	fmt.Printf("  GUID:             %s\n", hex.EncodeToString(p.GUID[:]))
	fmt.Printf("  Fn Trigger Key:   %s (0x%02X)\n", apex.KeyName(p.MetaToggleHID), p.MetaToggleHID)
	fmt.Printf("  Actuation:        %s (%d analog keys decoded)\n", p.ActuationSummary(), len(p.PrimaryActuation))
	fmt.Printf("  Dual Actuation:   %d key(s) configured\n", len(p.SecondActuation))
	fmt.Printf("  Rapid Trigger:    %s\n", p.RapidTriggerSummary())
	fmt.Printf("  Rapid Tap (SOCD): %s\n", p.RapidTapSummary())
	protDist := p.ProtectionDistance[0x1A]
	fmt.Printf("  Protection Mode:  duration=%d ms, distance=%d\n", p.ProtectionDurationMS, protDist)
	fmt.Printf("  Key Bindings:     %d custom normal, %d custom Fn (%d stock 0x62 preserved), %d dual-act\n",
		p.NormalCustomCount, p.MetaCustomCount, p.MetaFnActionCount, p.SecondBindCount)

	// Print per-key actuation differences when keys aren't all uniform.
	counts := make(map[int]int)
	for _, lvl := range p.PrimaryActuation {
		counts[lvl]++
	}
	if len(counts) > 1 {
		modeLvl, modeCnt := 0, 0
		for lvl, c := range counts {
			if c > modeCnt {
				modeLvl, modeCnt = lvl, c
			}
		}
		var custom []string
		for _, code := range apex.AnalogKeys {
			if lvl := p.PrimaryActuation[code]; lvl != modeLvl {
				custom = append(custom, fmt.Sprintf("%s=%.1fmm", apex.KeyName(code), apex.MMFromLevel(lvl)))
			}
		}
		fmt.Printf("  Per-Key Overrides (vs %.1fmm base): %s\n", apex.MMFromLevel(modeLvl), strings.Join(custom, ", "))
	}

	if showOLED {
		fmt.Println("  Stored Onboard OLED Bitmap (offset 2010):")
		fmt.Println(p.OLEDBitmap().RenderBraille())
	}
}

func sanitizeSlug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == ' ' || r == '-' || r == '_':
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

func parseMM(s string, minMM, maxMM float64) (float64, error) {
	cleaned := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), "mm")
	v, err := strconv.ParseFloat(cleaned, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid distance %q: %w", s, err)
	}
	if v < minMM-1e-9 || v > maxMM+1e-9 {
		return 0, fmt.Errorf("distance %.2f mm out of range [%.1f..%.1f]", v, minMM, maxMM)
	}
	return v, nil
}

func sendOLEDFrame(bmp *oled.Bitmap, desc string, showPreview bool) error {
	kb, err := openKeyboard()
	if err != nil {
		return err
	}
	defer kb.Close()

	if err := kb.SetOLEDLive(bmp); err != nil {
		return err
	}
	fmt.Printf("Sent OLED %s (128x40, RAM-only 0x1F 0x81)\n", desc)
	if showPreview {
		fmt.Println(bmp.RenderBraille())
	}
	return nil
}

func fallbackStr(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// reorderFlags moves -flag / --flag tokens (and their values, unless listed in
// boolFlags) ahead of positional arguments so stdlib flag accepts flags anywhere.
func reorderFlags(args []string, boolFlags map[string]bool) []string {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			flags = append(flags, a)
			if !strings.Contains(a, "=") && !boolFlags[a] && i+1 < len(args) {
				flags = append(flags, args[i+1])
				i++
			}
			continue
		}
		pos = append(pos, a)
	}
	return append(flags, pos...)
}

func printUsage() {
	fmt.Println(`ggez — barebones, zero-bloat Windows 11 controller for SteelSeries Apex Pro TKL Gen 3 (1038:1642)

Usage:
  ggez                                                      Launch interactive TUI (RGB + OLED + Actuation)
  ggez info                                                 Query firmware, layout, and region (read-only)

  ggez rgb solid <color> [--brightness 0-100]               Set all 86 LEDs (e.g. red, #FF0000, off)
  ggez rgb key <k=color>... [--bg <color>]                  Set specific keys (e.g. w=green a=green)
  ggez rgb clear                                            Restore onboard profile lighting (0x41)

  ggez oled banner [--invert] [--preview]                   Show built-in ggez OLED banner
  ggez oled hud [--act 1.8mm] [--rt on] [--socd A+D]        Show live Actuation / RT / SOCD Status HUD
  ggez oled text <msg> [--scale 0-3] [--invert]             Show custom text (use | for 2 lines)
  ggez oled clock [--live] [--invert]                       Show digital clock (--live streams at 1 Hz)
  ggez oled image <file> [--dither] [--threshold 128]       Render PNG/JPG/GIF onto 128x40 OLED
  ggez oled pattern [--invert] [--preview]                  Show 128x40 alignment test pattern
  ggez oled clear                                           Restore firmware OLED display (0x1F 0x82)

  ggez actuation set <0.1-4.0> [--keys all|wasd|fps|w,a..]  Set primary OmniPoint actuation (RAM-only)
  ggez actuation dual <0.1-4.0|off> [--keys wasd|...]       Set or disable dual actuation (RAM-only)
  ggez rt set <on|off> [--keys all|wasd|...] [--sens 0.2]   Configure Rapid Trigger & sensitivity (RAM-only)
  ggez socd set <on|off> [--pairs a:d,w:s] [--both]         Configure Rapid Tap / SOCD pairs (RAM-only)
  ggez slot <1-5>                                           Load onboard flash profile Config 1-5 (0xB2)

  ggez profile list                                         Read & verify all 5 flash slots (read-only)
  ggez profile show <1-5> [--oled]                          Inspect decoded flash slot (+ stored OLED)
  ggez profile backup [1-5|all] [--dir backups]             Save verified 12,324-byte .bin flash backups
  ggez profile inspect <file.bin> [--oled]                  Decode an offline .bin profile backup

  ggez version                                              Print version`)
}
