package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sourcekris/ggez/internal/apex"
	"github.com/sourcekris/ggez/internal/hid"
	_ "github.com/sourcekris/ggez/internal/modules/all"
	"github.com/sourcekris/ggez/internal/modules/apexpro"
	"github.com/sourcekris/ggez/internal/oled"
	"github.com/sourcekris/ggez/internal/peripheral"
	"github.com/sourcekris/ggez/internal/profilecfg"
	"github.com/sourcekris/ggez/internal/tui"
)

var version = "0.9.5"

func init() {
	apexpro.CLIRunner = runApexCLI
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return runTUI(nil)
	}

	switch args[0] {
	case "tui":
		return runTUI(args[1:])
	case "devices", "list", "modules":
		return runDevices()
	case "version", "-v", "--version":
		fmt.Printf("ggez %s (%d peripheral modules loaded)\n", version, len(peripheral.Modules()))
		return nil
	case "help", "-h", "--help":
		printUsage()
		return nil
	}

	// Module-scoped CLI dispatch (e.g. `ggez mouse ...`, `ggez razer ...`, `ggez apex ...`).
	if mod, ok := peripheral.Lookup(args[0]); ok {
		return mod.RunCLI(args[1:])
	}

	// Backwards-compatible top-level SteelSeries Apex Pro commands.
	return runApexCLI(args)
}

func runApexCLI(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		printUsage()
		return nil
	}
	switch args[0] {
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
	case "remap":
		return runRemap(args[1:])
	case "profile", "profiles":
		return runProfile(args[1:])
	case "config", "cfg":
		return runConfig(args[1:])
	case "watch", "events":
		return runWatch(args[1:])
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

func runDevices() error {
	mods := peripheral.Modules()
	fmt.Printf("Registered peripheral modules (%d):\n", len(mods))
	for _, m := range mods {
		fmt.Printf("  %-26s %-10s aliases: %s\n", m.ID(), "["+string(m.Kind())+"]", strings.Join(m.Aliases(), ", "))
	}
	fmt.Println()

	detected, err := peripheral.Discover()
	if err != nil {
		return err
	}
	if len(detected) == 0 {
		fmt.Println("Connected peripherals: none detected")
		return nil
	}
	fmt.Printf("Connected peripherals (%d):\n", len(detected))
	for i, det := range detected {
		name := det.Name
		fw := ""
		transport := det.Transport
		if dev, err := det.Module.Open(det); err == nil {
			info := dev.Info()
			if info.Name != "" {
				name = info.Name
			}
			if info.Firmware != "" {
				fw = "FW " + info.Firmware
			}
			if info.Transport != "" {
				transport = info.Transport
			}
			_ = dev.Close()
		}
		extra := transport
		if fw != "" {
			extra = fw + " • " + transport
		}
		fmt.Printf("  [%d] %-30s (%04X:%04X)  %-10s  %s\n",
			i+1, name, det.VendorID, det.ProductID, "["+string(det.Kind)+"]", extra)
	}
	return nil
}

func runTUI(args []string) error {
	fs := flag.NewFlagSet("tui", flag.ContinueOnError)
	prefer := fs.String("device", "", "preferred peripheral module or alias to focus first (e.g. apex, mouse, razer, logi, headset)")
	if err := fs.Parse(reorderFlags(args, nil)); err != nil {
		return err
	}
	wantPrefer := strings.TrimSpace(*prefer)

	var (
		devMu    sync.Mutex
		openDevs []peripheral.Device
		cleaned  bool
	)
	defer func() {
		devMu.Lock()
		cleaned = true
		devs := openDevs
		openDevs = nil
		devMu.Unlock()
		for _, d := range devs {
			_ = d.Close()
		}
	}()

	return tui.RunLoadingHost(version, func(emit func(tui.DiscoveryUpdate), stop <-chan struct{}) {
		cancelled := func() bool {
			select {
			case <-stop:
				return true
			default:
				return false
			}
		}

		emit(tui.DiscoveryUpdate{
			Stage:   tui.StageScanning,
			Message: "Scanning USB HID bus & wireless receivers...",
		})

		allHID, err := hid.Enumerate(0, 0)
		if err != nil {
			emit(tui.DiscoveryUpdate{Stage: tui.StageDone, Err: fmt.Errorf("enumerate USB HID devices: %w", err)})
			return
		}
		if cancelled() {
			return
		}

		// Probe every registered peripheral module in parallel while preserving
		// deterministic registry order (keyboards, mice, headsets).
		mods := peripheral.Modules()
		perMod := make([][]peripheral.Detected, len(mods))
		var probeWG sync.WaitGroup
		for i, m := range mods {
			probeWG.Add(1)
			go func(idx int, mod peripheral.Module) {
				defer probeWG.Done()
				dets, err := mod.Probe(allHID)
				if err != nil || len(dets) == 0 {
					return
				}
				for j := range dets {
					if dets[j].Module == nil {
						dets[j].Module = mod
					}
					if dets[j].Kind == "" {
						dets[j].Kind = mod.Kind()
					}
					if dets[j].Vendor == "" {
						dets[j].Vendor = mod.Vendor()
					}
				}
				perMod[idx] = dets
			}(i, m)
		}
		probeWG.Wait()
		if cancelled() {
			return
		}

		var detected []peripheral.Detected
		for _, list := range perMod {
			detected = append(detected, list...)
		}
		if len(detected) == 0 {
			emit(tui.DiscoveryUpdate{
				Stage: tui.StageDone,
				Err:   fmt.Errorf("no supported USB peripherals found (run `ggez devices` to see registered modules)"),
			})
			return
		}

		// If --device was specified, move matching peripheral(s) to the front.
		if wantPrefer != "" {
			wantMod, ok := peripheral.Lookup(wantPrefer)
			var front, rest []peripheral.Detected
			for _, d := range detected {
				if (ok && d.Module.ID() == wantMod.ID()) || strings.Contains(strings.ToLower(d.Name), strings.ToLower(wantPrefer)) {
					front = append(front, d)
				} else {
					rest = append(rest, d)
				}
			}
			detected = append(front, rest...)
		}

		items := make([]tui.LoadingDeviceItem, len(detected))
		for i, d := range detected {
			items[i] = tui.LoadingDeviceItem{
				Name:   d.Name,
				Kind:   d.Kind,
				Detail: "Connecting...",
				State:  tui.ItemPending,
			}
		}
		emit(tui.DiscoveryUpdate{
			Stage:   tui.StageDetected,
			Message: fmt.Sprintf("Connecting to %d detected peripheral(s)...", len(detected)),
			Items:   items,
		})

		// Group indices by module ID so distinct peripheral modules open in parallel
		// while devices sharing a single receiver/module open serially without contention.
		type modJob struct {
			indices []int
		}
		jobMap := make(map[string]*modJob)
		var jobs []*modJob
		for i, d := range detected {
			id := d.Module.ID()
			j, ok := jobMap[id]
			if !ok {
				j = &modJob{}
				jobMap[id] = j
				jobs = append(jobs, j)
			}
			j.indices = append(j.indices, i)
		}

		openedMods := make([]peripheral.TUIModule, len(detected))
		openErrs := make([]string, len(detected))
		var openWG sync.WaitGroup
		for _, job := range jobs {
			openWG.Add(1)
			go func(indices []int) {
				defer openWG.Done()
				for _, idx := range indices {
					if cancelled() {
						return
					}
					det := detected[idx]
					emit(tui.DiscoveryUpdate{
						Stage:  tui.StageDeviceOpening,
						Index:  idx,
						Detail: det.Transport,
					})
					dev, err := det.Module.Open(det)
					if err != nil {
						openErrs[idx] = fmt.Sprintf("%s: %v", det.Name, err)
						emit(tui.DiscoveryUpdate{
							Stage:  tui.StageDeviceFailed,
							Index:  idx,
							Detail: err.Error(),
						})
						continue
					}

					devMu.Lock()
					if cleaned {
						devMu.Unlock()
						_ = dev.Close()
						return
					}
					openDevs = append(openDevs, dev)
					devMu.Unlock()

					info := dev.Info()
					detail := info.Transport
					if info.Firmware != "" {
						detail = "FW " + info.Firmware + " • " + detail
					}
					openedMods[idx] = dev.NewTUI()
					emit(tui.DiscoveryUpdate{
						Stage:  tui.StageDeviceReady,
						Index:  idx,
						Name:   info.Name,
						Detail: detail,
					})
				}
			}(job.indices)
		}
		openWG.Wait()
		if cancelled() {
			return
		}

		var tuiMods []peripheral.TUIModule
		var errs []string
		for i := range detected {
			if openedMods[i] != nil {
				tuiMods = append(tuiMods, openedMods[i])
			} else if openErrs[i] != "" {
				errs = append(errs, openErrs[i])
			}
		}
		if len(tuiMods) == 0 {
			emit(tui.DiscoveryUpdate{
				Stage: tui.StageDone,
				Err:   fmt.Errorf("failed to open any detected peripheral: %s", strings.Join(errs, "; ")),
			})
			return
		}
		emit(tui.DiscoveryUpdate{
			Stage: tui.StageDone,
			Mods:  tuiMods,
		})
	})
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

	case "persist":
		return runOLEDPersist(args[1:])

	default:
		return fmt.Errorf("unknown oled subcommand %q (expected banner, hud, text, clock, image, pattern, persist, or clear)", args[0])
	}
}

func runOLEDPersist(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: ggez oled persist <banner|text|image> [args...]")
	}
	boolFlags := map[string]bool{"-invert": true, "--invert": true, "-dither": true, "--dither": true}

	var bmp *oled.Bitmap
	var desc string
	switch args[0] {
	case "banner":
		fs := flag.NewFlagSet("oled persist banner", flag.ContinueOnError)
		invert := fs.Bool("invert", false, "invert pixels")
		if err := fs.Parse(reorderFlags(args[1:], boolFlags)); err != nil {
			return err
		}
		bmp = oled.Banner(*invert)
		desc = "ggez banner"
	case "text":
		fs := flag.NewFlagSet("oled persist text", flag.ContinueOnError)
		scale := fs.Int("scale", 0, "font scale: 0=auto, 1-3")
		invert := fs.Bool("invert", false, "invert pixels")
		if err := fs.Parse(reorderFlags(args[1:], boolFlags)); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			return fmt.Errorf("usage: ggez oled persist text <msg> [--scale 0-3] [--invert]")
		}
		msg := strings.Join(fs.Args(), " ")
		bmp = oled.RenderText(msg, *scale, *invert)
		desc = fmt.Sprintf("text %q", msg)
	case "image":
		fs := flag.NewFlagSet("oled persist image", flag.ContinueOnError)
		dither := fs.Bool("dither", false, "apply Floyd-Steinberg dithering")
		threshold := fs.Int("threshold", 128, "luminance threshold (1-255)")
		invert := fs.Bool("invert", false, "invert pixels")
		if err := fs.Parse(reorderFlags(args[1:], boolFlags)); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return fmt.Errorf("usage: ggez oled persist image <file> [--dither] [--threshold 128] [--invert]")
		}
		var err error
		bmp, err = oled.LoadImageFile(fs.Arg(0), oled.ImageOptions{
			Threshold: uint8(clamp(*threshold, 1, 255)),
			Dither:    *dither,
			Invert:    *invert,
		})
		if err != nil {
			return err
		}
		desc = fmt.Sprintf("image %s", fs.Arg(0))
	default:
		return fmt.Errorf("unknown persist source %q (expected banner, text, or image)", args[0])
	}

	kb, err := openKeyboard()
	if err != nil {
		return err
	}
	defer kb.Close()

	if err := kb.SetOLEDPersist(bmp); err != nil {
		return err
	}
	fmt.Printf("Sent persistent OLED %s (0x38 0x83 0x00)\n", desc)
	return nil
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

func runRemap(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("remap requires a subcommand: list, set, reset, or fn-key")
	}

	boolFlags := map[string]bool{"-all": true, "--all": true}

	switch args[0] {
	case "list":
		fs := flag.NewFlagSet("remap list", flag.ContinueOnError)
		layerStr := fs.String("layer", "normal", "layer: normal, fn, or dual")
		showAll := fs.Bool("all", false, "show all keys including defaults")
		if err := fs.Parse(reorderFlags(args[1:], boolFlags)); err != nil {
			return err
		}
		layer, err := apex.ParseMappingLayer(*layerStr)
		if err != nil {
			return err
		}
		kb, err := openKeyboard()
		if err != nil {
			return err
		}
		defer kb.Close()

		bindings, err := kb.ReadMappings(layer)
		if err != nil {
			return err
		}
		fmt.Printf("Live RAM Bindings — %s Layer (%d keys read via 0xB6)\n", layer, len(bindings))
		custom := 0
		var stockFn []string
		for _, code := range layer.HIDOrder() {
			b := bindings[code]
			if layer == apex.LayerMeta && b.Function == apex.FnFirmwareMeta {
				stockFn = append(stockFn, fmt.Sprintf("%s (%s)", apex.KeyName(code), b.Summary()))
				if !*showAll {
					continue
				}
			}
			if !*showAll && b.IsBlankFor(layer, code) {
				continue
			}
			fmt.Printf("  %-8s (0x%02X)  ->  %s\n", apex.KeyName(code), code, b.Summary())
			custom++
		}
		if custom == 0 && !*showAll {
			fmt.Println("  (no custom remaps — all keys at factory default)")
		}
		if len(stockFn) > 0 && !*showAll {
			fmt.Printf("  Stock 0x62 Fn shortcuts preserved (%d): %s\n", len(stockFn), strings.Join(stockFn, ", "))
		}
		return nil

	case "set":
		fs := flag.NewFlagSet("remap set", flag.ContinueOnError)
		layerStr := fs.String("layer", "normal", "layer: normal, fn, or dual")
		if err := fs.Parse(reorderFlags(args[1:], nil)); err != nil {
			return err
		}
		if fs.NArg() != 2 {
			return fmt.Errorf("usage: ggez remap set <key> <target> [--layer normal|fn|dual]")
		}
		layer, err := apex.ParseMappingLayer(*layerStr)
		if err != nil {
			return err
		}
		srcCode, err := apex.ParseKeyHID(fs.Arg(0))
		if err != nil {
			return err
		}
		if !slices.Contains(layer.HIDOrder(), srcCode) {
			return fmt.Errorf("key %s (0x%02X) is not rebindable on %s layer", apex.KeyName(srcCode), srcCode, layer)
		}
		var bind apex.Binding
		if strings.EqualFold(fs.Arg(1), "default") || strings.EqualFold(fs.Arg(1), "reset") {
			bind = layer.BlankBinding(srcCode)
		} else {
			bind, err = apex.ParseBindingSpec(fs.Arg(1))
			if err != nil {
				return err
			}
		}

		kb, err := openKeyboard()
		if err != nil {
			return err
		}
		defer kb.Close()

		// Always read-modify-write so existing remaps and stock 0x62 Fn shortcuts are preserved.
		current, err := kb.ReadMappings(layer)
		if err != nil {
			return fmt.Errorf("read current %s layer before write: %w", layer, err)
		}
		current[srcCode] = bind
		if err := kb.WriteMappings(layer, current); err != nil {
			return err
		}
		fmt.Printf("Remapped %s -> %s on %s layer (RAM-only 0x36)\n", apex.KeyName(srcCode), bind.Summary(), layer)
		return nil

	case "reset":
		fs := flag.NewFlagSet("remap reset", flag.ContinueOnError)
		layerStr := fs.String("layer", "normal", "layer: normal, fn, or dual")
		if err := fs.Parse(reorderFlags(args[1:], nil)); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return fmt.Errorf("usage: ggez remap reset <key> [--layer normal|fn|dual]")
		}
		layer, err := apex.ParseMappingLayer(*layerStr)
		if err != nil {
			return err
		}
		srcCode, err := apex.ParseKeyHID(fs.Arg(0))
		if err != nil {
			return err
		}
		kb, err := openKeyboard()
		if err != nil {
			return err
		}
		defer kb.Close()

		current, err := kb.ReadMappings(layer)
		if err != nil {
			return err
		}
		current[srcCode] = layer.BlankBinding(srcCode)
		if err := kb.WriteMappings(layer, current); err != nil {
			return err
		}
		fmt.Printf("Reset %s on %s layer back to default (RAM-only 0x36)\n", apex.KeyName(srcCode), layer)
		return nil

	case "fn-key":
		if len(args) != 2 {
			return fmt.Errorf("usage: ggez remap fn-key <key>  (e.g. ss, caps, rwin)")
		}
		code, err := apex.ParseKeyHID(args[1])
		if err != nil {
			return err
		}
		kb, err := openKeyboard()
		if err != nil {
			return err
		}
		defer kb.Close()

		if err := kb.SetMetaToggleKey(code); err != nil {
			return err
		}
		fmt.Printf("Set Fn trigger key to %s (0x%02X, RAM-only 0x35)\n", apex.KeyName(code), code)
		return nil

	default:
		return fmt.Errorf("unknown remap subcommand %q (expected list, set, reset, or fn-key)", args[0])
	}
}

func runProfile(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("profile requires a subcommand: list, show, backup, inspect, save, or restore")
	}

	boolFlags := map[string]bool{
		"-oled": true, "--oled": true,
		"-oled-banner": true, "--oled-banner": true,
		"-both": true, "--both": true,
		"-no-backup": true, "--no-backup": true,
	}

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

	case "save":
		fs := flag.NewFlagSet("profile save", flag.ContinueOnError)
		name := fs.String("name", "", "new profile name (max 23 ASCII chars)")
		actStr := fs.String("act", "", "primary actuation mm (0.1-4.0)")
		keysSpec := fs.String("keys", "all", "target analog keys for --act/--rt: all, wasd, fps, or list")
		rtStr := fs.String("rt", "", "rapid trigger: on or off")
		sensMM := fs.Float64("sens", 0, "rapid trigger sensitivity mm (0.1-2.0)")
		socdStr := fs.String("socd", "", "rapid tap / SOCD: on or off")
		pairsSpec := fs.String("pairs", "a:d", "SOCD pairs when --socd on (e.g. a:d,w:s)")
		socdMode := fs.Int("mode", 0, "SOCD resolution mode (0-3)")
		socdBoth := fs.Bool("both", false, "SOCD report both keys (bit 7)")
		protMS := fs.Int("prot-ms", 0, "Protection Mode duration in ms (e.g. 500)")
		protDist := fs.Int("prot-dist", -1, "Protection Mode per-key distance (0-40, factory 20)")
		remapSpec := fs.String("remap", "", "comma-separated key=target remaps (e.g. caps=esc,rwin=media:play)")
		remapLayerStr := fs.String("remap-layer", "normal", "layer for --remap: normal, fn, or dual")
		fnKeyStr := fs.String("fn-key", "", "Fn trigger key (e.g. ss, caps, rwin)")
		oledBanner := fs.Bool("oled-banner", false, "store built-in ggez banner in profile OLED")
		oledText := fs.String("oled-text", "", "store centered text in profile OLED (use | for 2 lines)")
		oledImage := fs.String("oled-image", "", "store PNG/JPG/GIF image in profile OLED")
		noBackup := fs.Bool("no-backup", false, "skip automatic pre-write backup to backups/")
		if err := fs.Parse(reorderFlags(args[1:], boolFlags)); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return fmt.Errorf("usage: ggez profile save <1-5> [--name ...] [--act 0.4 --keys wasd] [--rt on --sens 0.2] [--socd on --pairs a:d] [--prot-ms 500 --prot-dist 20] [--remap caps=esc] [--oled-banner|--oled-text ...]")
		}
		n, err := strconv.Atoi(fs.Arg(0))
		if err != nil || n < 1 || n > apex.ProfileSlotCount {
			return fmt.Errorf("invalid slot %q (must be 1..%d)", fs.Arg(0), apex.ProfileSlotCount)
		}
		slot := uint8(n - 1)

		kb, err := openKeyboard()
		if err != nil {
			return err
		}
		defer kb.Close()

		// Step 1: Read existing slot fresh (strict read-modify-write).
		prof, err := kb.ReadOnboardProfile(slot)
		if err != nil {
			return fmt.Errorf("pre-write read of slot %d failed: %w", n, err)
		}
		origCRC := prof.StoredCRC

		// Step 2: Automatic pre-write safety backup.
		if !*noBackup {
			if err := os.MkdirAll("backups", 0o755); err != nil {
				return err
			}
			bPath := filepath.Join("backups", fmt.Sprintf("pre-write-slot-%d-%s.bin", n, time.Now().Format("20060102-150405")))
			if err := os.WriteFile(bPath, prof.Raw[:], 0o644); err != nil {
				return fmt.Errorf("save pre-write backup: %w", err)
			}
			fmt.Printf("Saved pre-write backup -> %s (CRC 0x%08X)\n", bPath, origCRC)
		}

		// Step 3: Patch requested fields.
		if *name != "" {
			prof.SetName(*name)
		}
		if *actStr != "" {
			mm, err := parseMM(*actStr, 0.1, 4.0)
			if err != nil {
				return err
			}
			keys, err := apex.ParseAnalogKeySpec(*keysSpec)
			if err != nil {
				return err
			}
			lvl := apex.LevelFromMM(mm)
			patch := make(map[byte]int, len(keys))
			for _, k := range keys {
				patch[k] = lvl
			}
			prof.SetPrimaryActuation(patch)
		}
		if *rtStr != "" {
			var mode apex.ReleaseMode
			switch strings.ToLower(*rtStr) {
			case "on", "true", "1":
				mode = apex.ReleaseModeRapidTrigger
			case "off", "false", "0":
				mode = apex.ReleaseModeOff
			default:
				return fmt.Errorf("invalid --rt %q (expected on or off)", *rtStr)
			}
			keys, err := apex.ParseAnalogKeySpec(*keysSpec)
			if err != nil {
				return err
			}
			mPatch := make(map[byte]apex.ReleaseMode, len(keys))
			for _, k := range keys {
				mPatch[k] = mode
			}
			prof.SetReleaseModes(mPatch)
		}
		if *sensMM > 0 {
			keys, err := apex.ParseAnalogKeySpec(*keysSpec)
			if err != nil {
				return err
			}
			sens := uint8(clamp(int(math.Round(*sensMM*10.0)), int(apex.MinRTSensitivity), int(apex.MaxRTSensitivity)))
			sPatch := make(map[byte]uint8, len(keys))
			for _, k := range keys {
				sPatch[k] = sens
			}
			prof.SetRTSensitivity(sPatch)
		}
		if *socdStr != "" {
			var en bool
			switch strings.ToLower(*socdStr) {
			case "on", "true", "1":
				en = true
			case "off", "false", "0":
				en = false
			default:
				return fmt.Errorf("invalid --socd %q (expected on or off)", *socdStr)
			}
			var pairs []apex.RapidTapPair
			if en {
				for _, tok := range strings.Split(*pairsSpec, ",") {
					tok = strings.TrimSpace(tok)
					if tok == "" {
						continue
					}
					k1, k2, ok := strings.Cut(tok, ":")
					if !ok {
						return fmt.Errorf("invalid SOCD pair %q (expected key1:key2)", tok)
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
						Mode:       uint8(clamp(*socdMode, 0, 3)),
						ReportBoth: *socdBoth,
					})
				}
			}
			prof.SetRapidTap(en, pairs)
		}
		if *protMS > 0 || *protDist >= 0 {
			var distMap map[byte]uint8
			if *protDist >= 0 {
				distMap = make(map[byte]uint8, len(apex.AnalogKeys))
				d := uint8(clamp(*protDist, 0, 40))
				for _, k := range apex.AnalogKeys {
					distMap[k] = d
				}
			}
			prof.SetProtection(uint32(max(*protMS, 0)), distMap)
		}
		if *fnKeyStr != "" {
			code, err := apex.ParseKeyHID(*fnKeyStr)
			if err != nil {
				return err
			}
			prof.SetMetaToggleHID(code)
		}
		if *remapSpec != "" {
			layer, err := apex.ParseMappingLayer(*remapLayerStr)
			if err != nil {
				return err
			}
			patch := make(map[byte]apex.Binding)
			for _, tok := range strings.Split(*remapSpec, ",") {
				tok = strings.TrimSpace(tok)
				if tok == "" {
					continue
				}
				lhs, rhs, ok := strings.Cut(tok, "=")
				if !ok {
					return fmt.Errorf("invalid --remap token %q (expected key=target)", tok)
				}
				srcCode, err := apex.ParseKeyHID(lhs)
				if err != nil {
					return err
				}
				if !slices.Contains(layer.HIDOrder(), srcCode) {
					return fmt.Errorf("key %s not rebindable on %s layer", apex.KeyName(srcCode), layer)
				}
				if strings.EqualFold(rhs, "default") || strings.EqualFold(rhs, "reset") {
					patch[srcCode] = layer.BlankBinding(srcCode)
				} else {
					b, err := apex.ParseBindingSpec(rhs)
					if err != nil {
						return err
					}
					patch[srcCode] = b
				}
			}
			prof.SetBindings(layer, patch)
		}
		switch {
		case *oledBanner:
			prof.SetOLED(oled.Banner(false))
		case *oledText != "":
			prof.SetOLED(oled.RenderText(*oledText, 0, false))
		case *oledImage != "":
			bmp, err := oled.LoadImageFile(*oledImage, oled.ImageOptions{Threshold: 128, Dither: true})
			if err != nil {
				return err
			}
			prof.SetOLED(bmp)
		}

		fmt.Printf("Flashing Slot %d (%q) and verifying byte-for-byte read-back...\n", n, prof.Name)
		if err := kb.WriteOnboardProfile(slot, prof, true); err != nil {
			return err
		}
		fmt.Printf("Flashed & VERIFIED Slot %d (%q) — STM32 CRC-32 0x%08X (12,324/12,324 bytes matched)\n",
			n, prof.Name, prof.StoredCRC)
		return nil

	case "restore":
		fs := flag.NewFlagSet("profile restore", flag.ContinueOnError)
		noBackup := fs.Bool("no-backup", false, "skip automatic pre-restore backup")
		if err := fs.Parse(reorderFlags(args[1:], boolFlags)); err != nil {
			return err
		}
		if fs.NArg() != 2 {
			return fmt.Errorf("usage: ggez profile restore <1-5> <backup.bin> [--no-backup]")
		}
		n, err := strconv.Atoi(fs.Arg(0))
		if err != nil || n < 1 || n > apex.ProfileSlotCount {
			return fmt.Errorf("invalid slot %q (must be 1..%d)", fs.Arg(0), apex.ProfileSlotCount)
		}
		slot := uint8(n - 1)
		data, err := os.ReadFile(fs.Arg(1))
		if err != nil {
			return err
		}
		prof, err := apex.ParseOnboardProfile(slot, data)
		if err != nil {
			return fmt.Errorf("refusing to flash invalid backup %q: %w", fs.Arg(1), err)
		}

		kb, err := openKeyboard()
		if err != nil {
			return err
		}
		defer kb.Close()

		if !*noBackup {
			if existing, err := kb.ReadOnboardProfile(slot); err == nil && existing != nil {
				if err := os.MkdirAll("backups", 0o755); err == nil {
					bPath := filepath.Join("backups", fmt.Sprintf("pre-restore-slot-%d-%s.bin", n, time.Now().Format("20060102-150405")))
					if err := os.WriteFile(bPath, existing.Raw[:], 0o644); err == nil {
						fmt.Printf("Saved pre-restore backup -> %s (CRC 0x%08X)\n", bPath, existing.StoredCRC)
					}
				}
			}
		}

		fmt.Printf("Restoring %q into Slot %d (%q, CRC 0x%08X) and verifying byte-for-byte...\n",
			fs.Arg(1), n, prof.Name, prof.StoredCRC)
		if err := kb.WriteOnboardProfile(slot, prof, true); err != nil {
			return err
		}
		fmt.Printf("Restored & VERIFIED Slot %d (%q) — STM32 CRC-32 0x%08X (12,324/12,324 bytes matched)\n",
			n, prof.Name, prof.StoredCRC)
		return nil

	default:
		return fmt.Errorf("unknown profile subcommand %q (expected list, show, backup, inspect, save, or restore)", args[0])
	}
}

func runConfig(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("config requires a subcommand: init, export, or apply")
	}

	boolFlags := map[string]bool{"-no-backup": true, "--no-backup": true}

	switch args[0] {
	case "init":
		fs := flag.NewFlagSet("config init", flag.ContinueOnError)
		outPath := fs.String("o", "", "output JSON path (default: prints to stdout)")
		if err := fs.Parse(reorderFlags(args[1:], nil)); err != nil {
			return err
		}
		kind := "default"
		if fs.NArg() > 0 {
			kind = fs.Arg(0)
		}
		tmpl, err := profilecfg.Template(kind)
		if err != nil {
			return err
		}
		if *outPath == "" || *outPath == "-" {
			b, err := json.MarshalIndent(tmpl, "", "  ")
			if err != nil {
				return err
			}
			fmt.Println(string(b))
			return nil
		}
		if err := profilecfg.SaveFile(*outPath, tmpl); err != nil {
			return err
		}
		fmt.Printf("Wrote %q template config -> %s\n", kind, *outPath)
		return nil

	case "export":
		fs := flag.NewFlagSet("config export", flag.ContinueOnError)
		outPath := fs.String("o", "", "output JSON file path (default: slot-<N>.json)")
		if err := fs.Parse(reorderFlags(args[1:], nil)); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return fmt.Errorf("usage: ggez config export <1-5> [-o profile.json]")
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

		prof, err := kb.ReadOnboardProfile(uint8(n - 1))
		if err != nil {
			return err
		}
		cfg := profilecfg.ExportFromProfile(prof)
		if *outPath == "-" {
			b, err := json.MarshalIndent(cfg, "", "  ")
			if err != nil {
				return err
			}
			fmt.Println(string(b))
			return nil
		}
		dst := *outPath
		if dst == "" {
			safe := sanitizeSlug(prof.Name)
			if safe == "" {
				safe = fmt.Sprintf("slot-%d", n)
			}
			dst = fmt.Sprintf("slot-%d-%s.json", n, safe)
		}
		if err := profilecfg.SaveFile(dst, cfg); err != nil {
			return err
		}
		fmt.Printf("Exported Slot %d (%q, CRC 0x%08X) -> %s\n", n, prof.Name, prof.StoredCRC, dst)
		return nil

	case "apply":
		fs := flag.NewFlagSet("config apply", flag.ContinueOnError)
		flashSlot := fs.Int("flash", 0, "also persist to onboard flash slot (1-5) via verified read-modify-write")
		noBackup := fs.Bool("no-backup", false, "skip automatic pre-write backup when --flash is used")
		if err := fs.Parse(reorderFlags(args[1:], boolFlags)); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return fmt.Errorf("usage: ggez config apply <profile.json> [--flash 1-5] [--no-backup]")
		}
		cfg, err := profilecfg.LoadFile(fs.Arg(0))
		if err != nil {
			return err
		}

		kb, err := openKeyboard()
		if err != nil {
			return err
		}
		defer kb.Close()

		if *flashSlot > 0 {
			if *flashSlot < 1 || *flashSlot > apex.ProfileSlotCount {
				return fmt.Errorf("invalid --flash slot %d (must be 1..%d)", *flashSlot, apex.ProfileSlotCount)
			}
			slot := uint8(*flashSlot - 1)
			prof, err := kb.ReadOnboardProfile(slot)
			if err != nil {
				return fmt.Errorf("pre-write read slot %d: %w", *flashSlot, err)
			}
			if !*noBackup {
				if err := os.MkdirAll("backups", 0o755); err != nil {
					return err
				}
				bPath := filepath.Join("backups", fmt.Sprintf("pre-write-slot-%d-%s.bin", *flashSlot, time.Now().Format("20060102-150405")))
				if err := os.WriteFile(bPath, prof.Raw[:], 0o644); err != nil {
					return err
				}
				fmt.Printf("Saved pre-write backup -> %s (CRC 0x%08X)\n", bPath, prof.StoredCRC)
			}
			patched, err := profilecfg.PatchProfile(prof, cfg)
			if err != nil {
				return err
			}
			fmt.Printf("Flashing %q to Slot %d (%s)...\n", fs.Arg(0), *flashSlot, strings.Join(patched, ", "))
			if err := kb.WriteOnboardProfile(slot, prof, true); err != nil {
				return err
			}
			fmt.Printf("Flashed & VERIFIED Slot %d (%q) — STM32 CRC-32 0x%08X (12,324/12,324 bytes matched)\n",
				*flashSlot, prof.Name, prof.StoredCRC)
			return nil
		}

		actions, err := profilecfg.ApplyLive(kb, cfg)
		if err != nil {
			return err
		}
		fmt.Printf("Applied %q to live RAM (%d sections): %s\n", fs.Arg(0), len(actions), strings.Join(actions, " | "))
		return nil

	default:
		return fmt.Errorf("unknown config subcommand %q (expected init, export, or apply)", args[0])
	}
}

func runWatch(args []string) error {
	boolFlags := map[string]bool{"-json": true, "--json": true}
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output events as NDJSON")
	timeoutSec := fs.Int("timeout", 0, "optional duration in seconds before exiting (0 = run until Ctrl+C)")
	if err := fs.Parse(reorderFlags(args, boolFlags)); err != nil {
		return err
	}

	ln, err := apex.OpenEvents()
	if err != nil {
		if errors.Is(err, hid.ErrNotFound) {
			return fmt.Errorf("wired Apex Pro TKL Gen 3 notification interface (1038:1642, UsagePage 0xFFC1) not found")
		}
		return err
	}
	defer ln.Close()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if *timeoutSec > 0 {
		var tCancel context.CancelFunc
		ctx, tCancel = context.WithTimeout(ctx, time.Duration(*timeoutSec)*time.Second)
		defer tCancel()
	}

	if !*asJSON {
		info := ln.Info()
		fmt.Printf("Listening on MI_04 (UsagePage 0x%04X, In=%d bytes, read-only) — press Ctrl+C to stop...\n",
			info.UsagePage, info.InputReportLen)
	}

	for {
		ev, err := ln.ReadEvent(ctx)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil
			}
			return err
		}
		if *asJSON {
			b, _ := json.Marshal(ev)
			fmt.Println(string(b))
		} else {
			fmt.Printf("[%s] %-15s %s\n", ev.Timestamp.Format("15:04:05.000"), ev.Kind, ev.Summary)
		}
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
	fmt.Println(`ggez — barebones, zero-bloat modular USB gaming peripheral controller for Windows 11

Usage:
  ggez                                                      Launch interactive multi-device TUI
  ggez tui [--device apex|mouse|razer]                      Launch TUI focused on a specific peripheral
  ggez devices                                              List registered modules & connected peripherals
  ggez version                                              Print version`)

	for _, m := range peripheral.Modules() {
		if u := strings.TrimSpace(m.CLIUsage()); u != "" {
			fmt.Println()
			fmt.Println(u)
		}
	}

	fmt.Println(`
SteelSeries Apex Pro TKL Gen 3 commands (top-level or under 'ggez apex ...'):
  ggez info                                                 Query firmware, layout, and region (read-only)
  ggez rgb solid <color> [--brightness 0-100]               Set all 86 LEDs (e.g. red, #FF0000, off)
  ggez rgb key <k=color>... [--bg <color>]                  Set specific keys (e.g. w=green a=green)
  ggez rgb clear                                            Restore onboard profile lighting
  ggez oled banner|hud|text|clock|image|pattern|persist|clear  Control 128x40 OLED Smart Display
  ggez actuation set|dual ... / rt set ... / socd set ...   Configure OmniPoint 3.0 switches (RAM-only)
  ggez slot <1-5>                                           Load onboard flash profile Config 1-5
  ggez remap list|set|reset|fn-key ...                      3-layer key remapping
  ggez profile list|show|backup|inspect|save|restore ...    Onboard flash profile manager
  ggez config init|export|apply ...                         Declarative JSON profiles
  ggez watch [--json] [--timeout sec]                       Stream live hardware events`)
}
