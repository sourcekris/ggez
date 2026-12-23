// Package profilecfg handles human-readable declarative JSON profile files
// for ggez (exporting from onboard flash slots and applying to live RAM or flash).
package profilecfg

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"

	"github.com/sourcekris/ggez/internal/apex"
	"github.com/sourcekris/ggez/internal/oled"
)

const CurrentSchema = 1

// File is a declarative ggez keyboard profile serialized as JSON.
type File struct {
	Schema       int               `json:"schema"`
	Name         string            `json:"name,omitempty"`
	FnKey        string            `json:"fn_key,omitempty"`
	RGB          *RGBConfig        `json:"rgb,omitempty"`
	OLED         *OLEDConfig       `json:"oled,omitempty"`
	Actuation    *ActuationConfig  `json:"actuation,omitempty"`
	RapidTrigger *RTConfig         `json:"rapid_trigger,omitempty"`
	RapidTap     *RapidTapConfig   `json:"rapid_tap,omitempty"`
	Protection   *ProtectionConfig `json:"protection,omitempty"`
	Remaps       *RemapsConfig     `json:"remaps,omitempty"`
}

type RGBConfig struct {
	Mode       string            `json:"mode"` // "onboard", "solid", "per_key"
	Color      string            `json:"color,omitempty"`
	Background string            `json:"background,omitempty"`
	Brightness int               `json:"brightness,omitempty"` // 1..100 (0 treated as 100)
	Keys       map[string]string `json:"keys,omitempty"`
}

type OLEDConfig struct {
	Mode      string `json:"mode"` // "firmware", "banner", "text", "hud", "pattern", "blank", "image"
	Text      string `json:"text,omitempty"`
	Scale     int    `json:"scale,omitempty"`
	ImagePath string `json:"image_path,omitempty"`
	Dither    bool   `json:"dither,omitempty"`
	Threshold uint8  `json:"threshold,omitempty"`
	Invert    bool   `json:"invert,omitempty"`
}

type ActuationConfig struct {
	DefaultMM float64            `json:"default_mm"`
	PerKeyMM  map[string]float64 `json:"per_key_mm,omitempty"`
	DualMM    map[string]float64 `json:"dual_mm,omitempty"`
}

type RTConfig struct {
	DefaultOn     bool               `json:"default_on"`
	DefaultSensMM float64            `json:"default_sens_mm,omitempty"`
	PerKeyOn      []string           `json:"per_key_on,omitempty"`
	PerKeyOff     []string           `json:"per_key_off,omitempty"`
	PerKeySensMM  map[string]float64 `json:"per_key_sens_mm,omitempty"`
}

type RapidTapPairConfig struct {
	Key1       string `json:"key1"`
	Key2       string `json:"key2"`
	Mode       uint8  `json:"mode,omitempty"`
	ReportBoth bool   `json:"report_both,omitempty"`
}

type RapidTapConfig struct {
	Enabled bool                 `json:"enabled"`
	Pairs   []RapidTapPairConfig `json:"pairs,omitempty"`
}

type ProtectionConfig struct {
	DurationMS uint32 `json:"duration_ms"`
	Distance   uint8  `json:"distance"`
}

type RemapsConfig struct {
	Normal map[string]string `json:"normal,omitempty"`
	Fn     map[string]string `json:"fn,omitempty"`
	Dual   map[string]string `json:"dual,omitempty"`
}

// LoadFile reads and parses a declarative JSON profile file.
func LoadFile(path string) (*File, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}
	var f File
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("parse JSON config %q: %w", path, err)
	}
	if f.Schema == 0 {
		f.Schema = CurrentSchema
	}
	if f.Schema != CurrentSchema {
		return nil, fmt.Errorf("unsupported config schema %d (supported: %d)", f.Schema, CurrentSchema)
	}
	return &f, nil
}

// SaveFile writes a pretty-printed declarative JSON profile file.
func SaveFile(path string, f *File) error {
	if f.Schema == 0 {
		f.Schema = CurrentSchema
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}

// Template returns a clean starter profile ("default", "fps", or "typing").
func Template(kind string) (*File, error) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "default":
		return &File{
			Schema: CurrentSchema,
			Name:   "Default",
			FnKey:  "ss",
			RGB:    &RGBConfig{Mode: "onboard"},
			OLED:   &OLEDConfig{Mode: "banner"},
			Actuation: &ActuationConfig{
				DefaultMM: 1.8,
			},
			RapidTrigger: &RTConfig{
				DefaultOn:     false,
				DefaultSensMM: 0.2,
			},
			RapidTap: &RapidTapConfig{
				Enabled: false,
			},
			Protection: &ProtectionConfig{
				DurationMS: 500,
				Distance:   20,
			},
		}, nil

	case "fps", "gaming":
		return &File{
			Schema: CurrentSchema,
			Name:   "FPS Pro",
			FnKey:  "ss",
			RGB: &RGBConfig{
				Mode:       "per_key",
				Background: "#1A0500",
				Brightness: 90,
				Keys: map[string]string{
					"w": "#FF4500", "a": "#FF4500", "s": "#FF4500", "d": "#FF4500",
					"space": "#00D7FF", "lshift": "#00D7FF", "lctrl": "#00D7FF",
				},
			},
			OLED: &OLEDConfig{Mode: "hud"},
			Actuation: &ActuationConfig{
				DefaultMM: 1.8,
				PerKeyMM: map[string]float64{
					"w": 0.4, "a": 0.4, "s": 0.4, "d": 0.4,
				},
			},
			RapidTrigger: &RTConfig{
				DefaultOn:     false,
				DefaultSensMM: 0.2,
				PerKeyOn:      []string{"w", "a", "s", "d"},
			},
			RapidTap: &RapidTapConfig{
				Enabled: true,
				Pairs: []RapidTapPairConfig{
					{Key1: "a", Key2: "d", Mode: 0},
				},
			},
			Protection: &ProtectionConfig{
				DurationMS: 500,
				Distance:   20,
			},
		}, nil

	case "typing", "work":
		return &File{
			Schema: CurrentSchema,
			Name:   "Typing",
			FnKey:  "ss",
			RGB: &RGBConfig{
				Mode:       "solid",
				Color:      "#FFF4E0",
				Brightness: 60,
			},
			OLED: &OLEDConfig{
				Mode: "text",
				Text: "GGEZ|WORK",
			},
			Actuation: &ActuationConfig{
				DefaultMM: 2.2,
			},
			RapidTrigger: &RTConfig{
				DefaultOn:     false,
				DefaultSensMM: 0.3,
			},
			RapidTap: &RapidTapConfig{Enabled: false},
			Protection: &ProtectionConfig{
				DurationMS: 500,
				Distance:   20,
			},
			Remaps: &RemapsConfig{
				Normal: map[string]string{
					"caps": "esc",
				},
			},
		}, nil

	default:
		return nil, fmt.Errorf("unknown template %q (expected default, fps, or typing)", kind)
	}
}

// ExportFromProfile converts a decoded onboard flash profile into a compact,
// human-readable declarative JSON File (collapsing uniform keys into defaults
// and omitting factory self-mappings and stock 0x62 Fn shortcuts).
func ExportFromProfile(p *apex.OnboardProfile) *File {
	f := &File{
		Schema: CurrentSchema,
		Name:   p.Name,
		FnKey:  canonicalKeyToken(p.MetaToggleHID),
	}

	// Primary & Dual Actuation
	baseLvl := mostCommonInt(p.PrimaryActuation, apex.DefaultActuation)
	perKeyMM := make(map[string]float64)
	for _, code := range apex.AnalogKeys {
		if lvl, ok := p.PrimaryActuation[code]; ok && lvl != baseLvl {
			perKeyMM[canonicalKeyToken(code)] = apex.MMFromLevel(lvl)
		}
	}
	dualMM := make(map[string]float64)
	for _, code := range apex.AnalogKeys {
		if lvl, ok := p.SecondActuation[code]; ok && lvl > 0 {
			dualMM[canonicalKeyToken(code)] = apex.MMFromLevel(lvl)
		}
	}
	f.Actuation = &ActuationConfig{
		DefaultMM: apex.MMFromLevel(baseLvl),
		PerKeyMM:  nonEmptyFloatMap(perKeyMM),
		DualMM:    nonEmptyFloatMap(dualMM),
	}

	// Rapid Trigger
	onCount := 0
	for _, code := range apex.AnalogKeys {
		if p.ReleaseModes[code] == apex.ReleaseModeRapidTrigger {
			onCount++
		}
	}
	defaultRTOn := onCount > len(apex.AnalogKeys)/2
	baseSens := mostCommonUint8(p.RTSensitivity, apex.DefaultRTSensitivity)
	var perKeyOn, perKeyOff []string
	perKeySens := make(map[string]float64)
	for _, code := range apex.AnalogKeys {
		isOn := p.ReleaseModes[code] == apex.ReleaseModeRapidTrigger
		if defaultRTOn && !isOn {
			perKeyOff = append(perKeyOff, canonicalKeyToken(code))
		} else if !defaultRTOn && isOn {
			perKeyOn = append(perKeyOn, canonicalKeyToken(code))
		}
		if s, ok := p.RTSensitivity[code]; ok && s > 0 && s != baseSens {
			perKeySens[canonicalKeyToken(code)] = float64(s) / 10.0
		}
	}
	f.RapidTrigger = &RTConfig{
		DefaultOn:     defaultRTOn,
		DefaultSensMM: float64(baseSens) / 10.0,
		PerKeyOn:      perKeyOn,
		PerKeyOff:     perKeyOff,
		PerKeySensMM:  nonEmptyFloatMap(perKeySens),
	}

	// Rapid Tap / SOCD
	rtCfg := &RapidTapConfig{Enabled: p.RapidTapEnabled}
	for _, pair := range p.RapidTapPairs {
		rtCfg.Pairs = append(rtCfg.Pairs, RapidTapPairConfig{
			Key1:       canonicalKeyToken(pair.HID1),
			Key2:       canonicalKeyToken(pair.HID2),
			Mode:       pair.Mode,
			ReportBoth: pair.ReportBoth,
		})
	}
	f.RapidTap = rtCfg

	// Protection Mode
	protDist := mostCommonUint8(p.ProtectionDistance, 20)
	f.Protection = &ProtectionConfig{
		DurationMS: p.ProtectionDurationMS,
		Distance:   protDist,
	}

	// Custom Remaps (excluding factory blanks and stock 0x62 Fn shortcuts)
	remaps := &RemapsConfig{
		Normal: exportLayerRemaps(p, apex.LayerNormal),
		Fn:     exportLayerRemaps(p, apex.LayerMeta),
		Dual:   exportLayerRemaps(p, apex.LayerSecondActuation),
	}
	if len(remaps.Normal) > 0 || len(remaps.Fn) > 0 || len(remaps.Dual) > 0 {
		f.Remaps = remaps
	}

	return f
}

// ApplyLive pushes every section present in f directly to keyboard RAM (zero flash writes).
// Returns a slice of human-readable summary lines describing what was applied.
func ApplyLive(kb *apex.Keyboard, f *File) ([]string, error) {
	var actions []string

	if f.Actuation != nil {
		levels, defLvl, err := resolvePrimaryActuation(f.Actuation)
		if err != nil {
			return actions, fmt.Errorf("actuation: %w", err)
		}
		if err := kb.SetPrimaryActuation(levels, defLvl); err != nil {
			return actions, err
		}
		actions = append(actions, fmt.Sprintf("Actuation (base %.1fmm, %d overrides)", apex.MMFromLevel(defLvl), len(f.Actuation.PerKeyMM)))

		if f.Actuation.DualMM != nil {
			dual, err := resolveDualActuation(f.Actuation.DualMM)
			if err != nil {
				return actions, fmt.Errorf("dual actuation: %w", err)
			}
			if err := kb.SetSecondActuation(dual); err != nil {
				return actions, err
			}
			actions = append(actions, fmt.Sprintf("Dual actuation (%d keys)", len(dual)))
		}
	}

	if f.RapidTrigger != nil {
		modes, defMode, sens, defSens, err := resolveRapidTrigger(f.RapidTrigger)
		if err != nil {
			return actions, fmt.Errorf("rapid_trigger: %w", err)
		}
		if err := kb.SetReleaseMode(modes, defMode); err != nil {
			return actions, err
		}
		if err := kb.SetRTSensitivity(sens, defSens); err != nil {
			return actions, err
		}
		actions = append(actions, fmt.Sprintf("Rapid Trigger (default=%v, sens %.1fmm)", f.RapidTrigger.DefaultOn, float64(defSens)/10.0))
	}

	if f.RapidTap != nil {
		pairs, err := resolveRapidTapPairs(f.RapidTap.Pairs)
		if err != nil {
			return actions, fmt.Errorf("rapid_tap: %w", err)
		}
		if err := kb.SetRapidTapPairs(pairs); err != nil {
			return actions, err
		}
		if err := kb.SetRapidTapEnable(f.RapidTap.Enabled && len(pairs) > 0); err != nil {
			return actions, err
		}
		actions = append(actions, fmt.Sprintf("Rapid Tap (enabled=%v, %d pairs)", f.RapidTap.Enabled, len(pairs)))
	}

	if f.FnKey != "" {
		code, err := apex.ParseKeyHID(f.FnKey)
		if err != nil {
			return actions, fmt.Errorf("fn_key: %w", err)
		}
		if err := kb.SetMetaToggleKey(code); err != nil {
			return actions, err
		}
		actions = append(actions, fmt.Sprintf("Fn key -> %s", apex.KeyName(code)))
	}

	if f.Remaps != nil {
		for _, item := range []struct {
			layer apex.MappingLayer
			m     map[string]string
		}{
			{apex.LayerNormal, f.Remaps.Normal},
			{apex.LayerMeta, f.Remaps.Fn},
			{apex.LayerSecondActuation, f.Remaps.Dual},
		} {
			if len(item.m) == 0 {
				continue
			}
			current, err := kb.ReadMappings(item.layer)
			if err != nil {
				return actions, fmt.Errorf("read %s layer before apply: %w", item.layer, err)
			}
			patch, err := resolveRemapPatch(item.layer, item.m)
			if err != nil {
				return actions, fmt.Errorf("remaps.%s: %w", strings.ToLower(item.layer.String()), err)
			}
			for k, v := range patch {
				current[k] = v
			}
			if err := kb.WriteMappings(item.layer, current); err != nil {
				return actions, err
			}
			actions = append(actions, fmt.Sprintf("Remaps %s (%d keys)", item.layer, len(patch)))
		}
	}

	if f.RGB != nil {
		if err := applyRGBLive(kb, f.RGB); err != nil {
			return actions, fmt.Errorf("rgb: %w", err)
		}
		actions = append(actions, fmt.Sprintf("RGB (%s)", f.RGB.Mode))
	}

	if f.OLED != nil {
		if strings.EqualFold(f.OLED.Mode, "firmware") || strings.EqualFold(f.OLED.Mode, "clear") {
			if err := kb.ClearOLED(); err != nil {
				return actions, err
			}
			actions = append(actions, "OLED (restored firmware)")
		} else {
			bmp, err := renderOLEDConfig(f)
			if err != nil {
				return actions, fmt.Errorf("oled: %w", err)
			}
			if err := kb.SetOLEDLive(bmp); err != nil {
				return actions, err
			}
			actions = append(actions, fmt.Sprintf("OLED (%s)", f.OLED.Mode))
		}
	}

	return actions, nil
}

// PatchProfile applies all flash-persistent sections of f onto an existing
// validated OnboardProfile (strict read-modify-write, preserving untouched fields).
func PatchProfile(prof *apex.OnboardProfile, f *File) ([]string, error) {
	var actions []string

	if strings.TrimSpace(f.Name) != "" {
		prof.SetName(f.Name)
		actions = append(actions, fmt.Sprintf("Name=%q", prof.Name))
	}

	if f.FnKey != "" {
		code, err := apex.ParseKeyHID(f.FnKey)
		if err != nil {
			return actions, fmt.Errorf("fn_key: %w", err)
		}
		prof.SetMetaToggleHID(code)
		actions = append(actions, fmt.Sprintf("FnKey=%s", apex.KeyName(code)))
	}

	if f.Actuation != nil {
		levels, defLvl, err := resolvePrimaryActuation(f.Actuation)
		if err != nil {
			return actions, fmt.Errorf("actuation: %w", err)
		}
		full := make(map[byte]int, len(apex.AnalogKeys))
		for _, k := range apex.AnalogKeys {
			if lvl, ok := levels[k]; ok {
				full[k] = lvl
			} else {
				full[k] = defLvl
			}
		}
		prof.SetPrimaryActuation(full)
		actions = append(actions, fmt.Sprintf("Actuation(base=%.1fmm)", apex.MMFromLevel(defLvl)))

		if f.Actuation.DualMM != nil {
			dual, err := resolveDualActuation(f.Actuation.DualMM)
			if err != nil {
				return actions, fmt.Errorf("dual actuation: %w", err)
			}
			fullDual := make(map[byte]int, len(apex.AnalogKeys))
			for _, k := range apex.AnalogKeys {
				fullDual[k] = dual[k] // 0 disables
			}
			prof.SetSecondActuation(fullDual)
			actions = append(actions, fmt.Sprintf("DualAct(%d keys)", len(dual)))
		}
	}

	if f.RapidTrigger != nil {
		modes, defMode, sens, defSens, err := resolveRapidTrigger(f.RapidTrigger)
		if err != nil {
			return actions, fmt.Errorf("rapid_trigger: %w", err)
		}
		fullModes := make(map[byte]apex.ReleaseMode, len(apex.AnalogKeys))
		fullSens := make(map[byte]uint8, len(apex.AnalogKeys))
		for _, k := range apex.AnalogKeys {
			if m, ok := modes[k]; ok {
				fullModes[k] = m
			} else {
				fullModes[k] = defMode
			}
			if s, ok := sens[k]; ok {
				fullSens[k] = s
			} else {
				fullSens[k] = defSens
			}
		}
		prof.SetReleaseModes(fullModes)
		prof.SetRTSensitivity(fullSens)
		actions = append(actions, "RapidTrigger")
	}

	if f.RapidTap != nil {
		pairs, err := resolveRapidTapPairs(f.RapidTap.Pairs)
		if err != nil {
			return actions, fmt.Errorf("rapid_tap: %w", err)
		}
		prof.SetRapidTap(f.RapidTap.Enabled, pairs)
		actions = append(actions, fmt.Sprintf("RapidTap(enabled=%v)", f.RapidTap.Enabled))
	}

	if f.Protection != nil {
		distMap := make(map[byte]uint8, len(apex.AnalogKeys))
		for _, k := range apex.AnalogKeys {
			distMap[k] = f.Protection.Distance
		}
		prof.SetProtection(f.Protection.DurationMS, distMap)
		actions = append(actions, fmt.Sprintf("Protection(%dms/dist=%d)", f.Protection.DurationMS, f.Protection.Distance))
	}

	if f.Remaps != nil {
		for _, item := range []struct {
			layer apex.MappingLayer
			m     map[string]string
		}{
			{apex.LayerNormal, f.Remaps.Normal},
			{apex.LayerMeta, f.Remaps.Fn},
			{apex.LayerSecondActuation, f.Remaps.Dual},
		} {
			if len(item.m) == 0 {
				continue
			}
			patch, err := resolveRemapPatch(item.layer, item.m)
			if err != nil {
				return actions, fmt.Errorf("remaps.%s: %w", strings.ToLower(item.layer.String()), err)
			}
			prof.SetBindings(item.layer, patch)
			actions = append(actions, fmt.Sprintf("Remaps.%s(%d)", item.layer, len(patch)))
		}
	}

	if f.OLED != nil && !strings.EqualFold(f.OLED.Mode, "firmware") && !strings.EqualFold(f.OLED.Mode, "clear") {
		bmp, err := renderOLEDConfig(f)
		if err != nil {
			return actions, fmt.Errorf("oled: %w", err)
		}
		prof.SetOLED(bmp)
		actions = append(actions, fmt.Sprintf("OLED(%s)", f.OLED.Mode))
	}

	return actions, nil
}

func applyRGBLive(kb *apex.Keyboard, cfg *RGBConfig) error {
	pct := cfg.Brightness
	if pct <= 0 {
		pct = 100
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Mode)) {
	case "", "onboard", "clear":
		return kb.ClearLighting()
	case "solid":
		c, err := apex.ParseColor(cfg.Color)
		if err != nil {
			return err
		}
		return kb.SetSolidColor(c.Scale(pct))
	case "per_key", "per-key", "custom":
		bg := apex.Color{}
		if strings.TrimSpace(cfg.Background) != "" {
			var err error
			bg, err = apex.ParseColor(cfg.Background)
			if err != nil {
				return fmt.Errorf("background: %w", err)
			}
		}
		ov := make(map[byte]apex.Color, len(cfg.Keys))
		for k, v := range cfg.Keys {
			code, err := apex.ParseKeyHID(k)
			if err != nil {
				return err
			}
			c, err := apex.ParseColor(v)
			if err != nil {
				return err
			}
			ov[code] = c.Scale(pct)
		}
		return kb.SetKeyColors(ov, bg.Scale(pct))
	default:
		return fmt.Errorf("unknown rgb.mode %q (expected onboard, solid, or per_key)", cfg.Mode)
	}
}

func renderOLEDConfig(f *File) (*oled.Bitmap, error) {
	cfg := f.OLED
	switch strings.ToLower(strings.TrimSpace(cfg.Mode)) {
	case "banner":
		return oled.Banner(cfg.Invert), nil
	case "text":
		return oled.RenderText(cfg.Text, cfg.Scale, cfg.Invert), nil
	case "pattern":
		return oled.TestPattern(cfg.Invert), nil
	case "blank":
		b := oled.New()
		if cfg.Invert {
			b.Invert()
		}
		return b, nil
	case "image":
		if cfg.ImagePath == "" {
			return nil, fmt.Errorf("oled.image_path is required when mode=image")
		}
		return oled.LoadImageFile(cfg.ImagePath, oled.ImageOptions{
			Threshold: cfg.Threshold,
			Dither:    cfg.Dither,
			Invert:    cfg.Invert,
		})
	case "hud":
		return oled.StatusHUD(buildHUDFromFile(f), cfg.Invert), nil
	default:
		return nil, fmt.Errorf("unknown oled.mode %q (expected firmware, banner, text, hud, pattern, blank, or image)", cfg.Mode)
	}
}

func buildHUDFromFile(f *File) oled.HUDState {
	st := oled.HUDState{ActSummary: "1.8mm", RTSensMM: 0.2}
	if f.Actuation != nil && f.Actuation.DefaultMM > 0 {
		minMM, maxMM := f.Actuation.DefaultMM, f.Actuation.DefaultMM
		for _, v := range f.Actuation.PerKeyMM {
			if v < minMM {
				minMM = v
			}
			if v > maxMM {
				maxMM = v
			}
		}
		if math.Abs(minMM-maxMM) < 0.05 {
			st.ActSummary = fmt.Sprintf("%.1fmm", minMM)
		} else {
			st.ActSummary = fmt.Sprintf("%.1f-%.1f", minMM, maxMM)
		}
	}
	if f.RapidTrigger != nil {
		if f.RapidTrigger.DefaultSensMM > 0 {
			st.RTSensMM = f.RapidTrigger.DefaultSensMM
		}
		if f.RapidTrigger.DefaultOn {
			st.RTEnabled = true
			if len(f.RapidTrigger.PerKeyOff) == 0 {
				st.RTScope = "ALL"
			} else {
				st.RTScope = fmt.Sprintf("%dK", len(apex.AnalogKeys)-len(f.RapidTrigger.PerKeyOff))
			}
		} else if len(f.RapidTrigger.PerKeyOn) > 0 {
			st.RTEnabled = true
			st.RTScope = fmt.Sprintf("%dK", len(f.RapidTrigger.PerKeyOn))
			if len(f.RapidTrigger.PerKeyOn) == 4 {
				st.RTScope = "WASD"
			}
		}
	}
	if f.RapidTap != nil && f.RapidTap.Enabled && len(f.RapidTap.Pairs) > 0 {
		st.SOCDOn = true
		var parts []string
		for _, p := range f.RapidTap.Pairs {
			parts = append(parts, strings.ToUpper(p.Key1)+"+"+strings.ToUpper(p.Key2))
		}
		st.SOCDPairs = strings.Join(parts, " ")
	}
	return st
}

func resolvePrimaryActuation(cfg *ActuationConfig) (map[byte]int, int, error) {
	defLvl := apex.DefaultActuation
	if cfg.DefaultMM > 0 {
		defLvl = apex.LevelFromMM(cfg.DefaultMM)
	}
	perKey := make(map[byte]int, len(cfg.PerKeyMM))
	for k, mm := range cfg.PerKeyMM {
		code, err := apex.ParseKeyHID(k)
		if err != nil {
			return nil, 0, err
		}
		if !apex.IsAnalogKey(code) {
			return nil, 0, fmt.Errorf("key %q is not an OmniPoint analog switch", k)
		}
		perKey[code] = apex.LevelFromMM(mm)
	}
	return perKey, defLvl, nil
}

func resolveDualActuation(m map[string]float64) (map[byte]int, error) {
	out := make(map[byte]int, len(m))
	for k, mm := range m {
		code, err := apex.ParseKeyHID(k)
		if err != nil {
			return nil, err
		}
		if !apex.IsAnalogKey(code) {
			return nil, fmt.Errorf("key %q is not an OmniPoint analog switch", k)
		}
		if mm > 0 {
			out[code] = apex.LevelFromMM(mm)
		}
	}
	return out, nil
}

func resolveRapidTrigger(cfg *RTConfig) (map[byte]apex.ReleaseMode, apex.ReleaseMode, map[byte]uint8, uint8, error) {
	defMode := apex.ReleaseModeOff
	if cfg.DefaultOn {
		defMode = apex.ReleaseModeRapidTrigger
	}
	modes := make(map[byte]apex.ReleaseMode)
	for _, k := range cfg.PerKeyOn {
		code, err := apex.ParseKeyHID(k)
		if err != nil {
			return nil, 0, nil, 0, err
		}
		modes[code] = apex.ReleaseModeRapidTrigger
	}
	for _, k := range cfg.PerKeyOff {
		code, err := apex.ParseKeyHID(k)
		if err != nil {
			return nil, 0, nil, 0, err
		}
		modes[code] = apex.ReleaseModeOff
	}

	defSens := apex.DefaultRTSensitivity
	if cfg.DefaultSensMM > 0 {
		defSens = mmToSens(cfg.DefaultSensMM)
	}
	sens := make(map[byte]uint8, len(cfg.PerKeySensMM))
	for k, mm := range cfg.PerKeySensMM {
		code, err := apex.ParseKeyHID(k)
		if err != nil {
			return nil, 0, nil, 0, err
		}
		sens[code] = mmToSens(mm)
	}
	return modes, defMode, sens, defSens, nil
}

func mmToSens(mm float64) uint8 {
	v := int(math.Round(mm * 10.0))
	if v < int(apex.MinRTSensitivity) {
		v = int(apex.MinRTSensitivity)
	}
	if v > int(apex.MaxRTSensitivity) {
		v = int(apex.MaxRTSensitivity)
	}
	return uint8(v)
}

func resolveRapidTapPairs(in []RapidTapPairConfig) ([]apex.RapidTapPair, error) {
	out := make([]apex.RapidTapPair, 0, len(in))
	for _, p := range in {
		h1, err := apex.ParseKeyHID(p.Key1)
		if err != nil {
			return nil, err
		}
		h2, err := apex.ParseKeyHID(p.Key2)
		if err != nil {
			return nil, err
		}
		out = append(out, apex.RapidTapPair{
			HID1:       h1,
			HID2:       h2,
			Mode:       p.Mode & 0x03,
			ReportBoth: p.ReportBoth,
		})
	}
	return out, nil
}

func resolveRemapPatch(layer apex.MappingLayer, m map[string]string) (map[byte]apex.Binding, error) {
	out := make(map[byte]apex.Binding, len(m))
	for k, target := range m {
		code, err := apex.ParseKeyHID(k)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(layer.HIDOrder(), code) {
			return nil, fmt.Errorf("key %q is not rebindable on %s layer", k, layer)
		}
		if strings.EqualFold(target, "default") || strings.EqualFold(target, "reset") {
			out[code] = layer.BlankBinding(code)
		} else {
			b, err := apex.ParseBindingSpec(target)
			if err != nil {
				return nil, err
			}
			out[code] = b
		}
	}
	return out, nil
}

func exportLayerRemaps(p *apex.OnboardProfile, layer apex.MappingLayer) map[string]string {
	raw := p.ReadBindings(layer)
	out := make(map[string]string)
	for _, code := range layer.HIDOrder() {
		b, ok := raw[code]
		if !ok || b.IsBlankFor(layer, code) {
			continue
		}
		if layer == apex.LayerMeta && b.Function == apex.FnFirmwareMeta {
			continue
		}
		if spec, ok := bindingToSpec(b); ok {
			out[canonicalKeyToken(code)] = spec
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func bindingToSpec(b apex.Binding) (string, bool) {
	switch b.Function {
	case apex.FnKeyboard:
		var parts []string
		for _, u := range b.Codes {
			if u != 0 {
				parts = append(parts, canonicalKeyToken(u))
			}
		}
		if len(parts) == 0 {
			return "disabled", true
		}
		return strings.Join(parts, "+"), true
	case apex.FnConsumer:
		usage := uint16(b.Codes[0]) | uint16(b.Codes[1])<<8
		return fmt.Sprintf("media:0x%04X", usage), true
	case apex.FnMouseButton1, apex.FnMouseButton2, apex.FnMouseButton3, apex.FnMouseButton4,
		apex.FnMouseButton5, apex.FnMouseButton6, apex.FnMouseButton7, apex.FnMouseButton8:
		return fmt.Sprintf("mouse:%d", b.Function), true
	case apex.FnMouseWheelUp:
		return "mouse:wheelup", true
	case apex.FnMouseWheelDown:
		return "mouse:wheeldown", true
	default:
		return "", false
	}
}

func canonicalKeyToken(code byte) string {
	switch code {
	case 0xF0:
		return "ss"
	case 0x2A:
		return "backspace"
	case 0x39:
		return "caps"
	default:
		name := strings.ToLower(apex.KeyName(code))
		if _, err := apex.ParseKeyHID(name); err == nil {
			return name
		}
		return fmt.Sprintf("0x%02X", code)
	}
}

func mostCommonInt(m map[byte]int, fallback int) int {
	if len(m) == 0 {
		return fallback
	}
	counts := make(map[int]int)
	bestVal, bestCnt := fallback, 0
	for _, v := range m {
		counts[v]++
		if counts[v] > bestCnt {
			bestCnt = counts[v]
			bestVal = v
		}
	}
	return bestVal
}

func mostCommonUint8(m map[byte]uint8, fallback uint8) uint8 {
	if len(m) == 0 {
		return fallback
	}
	counts := make(map[uint8]int)
	bestVal, bestCnt := fallback, 0
	for _, v := range m {
		if v == 0 {
			continue
		}
		counts[v]++
		if counts[v] > bestCnt {
			bestCnt = counts[v]
			bestVal = v
		}
	}
	return bestVal
}

func nonEmptyFloatMap(m map[string]float64) map[string]float64 {
	if len(m) == 0 {
		return nil
	}
	return m
}
