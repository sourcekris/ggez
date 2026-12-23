package apex

import (
	"fmt"
	"math"
)

const (
	cmdDeviceNamespace byte = 0x38
	cmdHallThresholds  byte = 0x61
	cmdReleaseMode     byte = 0x62
	cmdRTSensitivity   byte = 0x65
	cmdRapidTapEnable  byte = 0x66
	cmdRapidTapPairs   byte = 0x67
	cmdLoadProfile     byte = 0xB2

	LayerPrimary byte = 0x00
	LayerDual    byte = 0x02

	MinActuationLevel = 1  // 0.1 mm
	MaxActuationLevel = 40 // 4.0 mm
	DefaultActuation  = 18 // 1.8 mm

	MinRTSensitivity     uint8 = 1  // 0.1 mm
	MaxRTSensitivity     uint8 = 20 // 2.0 mm
	DefaultRTSensitivity uint8 = 2  // 0.2 mm

	MaxRapidTapPairs = 10
	MaxProfileSlot   = 4 // Slots 0..4 (Config 1..5)
)

// ReleaseMode selects per-key Hall switch release behavior (0x38 0x62).
type ReleaseMode uint8

const (
	ReleaseModeOff          ReleaseMode = 0x00
	ReleaseModeRapidTrigger ReleaseMode = 0x02
	ReleaseModeAlternate3   ReleaseMode = 0x03 // accepted by firmware, undocumented
	ReleaseModeAlternate4   ReleaseMode = 0x04 // accepted by firmware, undocumented
)

func (m ReleaseMode) String() string {
	switch m {
	case ReleaseModeOff:
		return "Off"
	case ReleaseModeRapidTrigger:
		return "Rapid Trigger"
	case ReleaseModeAlternate3:
		return "Alternate 3"
	case ReleaseModeAlternate4:
		return "Alternate 4"
	default:
		return fmt.Sprintf("0x%02X", uint8(m))
	}
}

// RapidTapPair configures an SOCD pair (0x38 0x67).
type RapidTapPair struct {
	HID1       byte
	HID2       byte
	Mode       uint8 // 0..3
	ReportBoth bool  // sets bit 7 (0x80)
}

type lhPair struct {
	l uint8
	h uint8
}

// levelToLH maps actuation levels 1..40 (0.1..4.0 mm) to raw Hall sensor
// (release=l, actuate=h) thresholds for the wired Apex Pro TKL Gen 3 (1038:1642).
// Protocol reference: Apex Control (github.com/Rikearon/apex-control), CC BY 4.0.
var levelToLH = [40]lhPair{
	{4, 4}, {3, 4}, {4, 5}, {5, 7}, {7, 8}, {8, 10}, {10, 11}, {11, 13}, {13, 15}, {15, 17},
	{17, 19}, {19, 22}, {22, 24}, {24, 27}, {27, 30}, {30, 34}, {34, 37}, {37, 40}, {40, 44}, {44, 49},
	{49, 54}, {54, 59}, {59, 65}, {65, 72}, {72, 79}, {79, 86}, {86, 94}, {94, 103}, {103, 113}, {113, 124},
	{124, 136}, {136, 148}, {148, 164}, {164, 180}, {180, 189}, {189, 199}, {199, 209}, {209, 219}, {211, 219}, {213, 219},
}

// ClampLevel clamps an actuation level into [1..40].
func ClampLevel(level int) int {
	if level < MinActuationLevel {
		return MinActuationLevel
	}
	if level > MaxActuationLevel {
		return MaxActuationLevel
	}
	return level
}

// LevelFromMM converts a millimeter distance (0.1..4.0) to an actuation level (1..40).
func LevelFromMM(mm float64) int {
	return ClampLevel(int(math.Round(mm * 10.0)))
}

// MMFromLevel converts an actuation level (1..40) to millimeters (0.1..4.0).
func MMFromLevel(level int) float64 {
	return float64(ClampLevel(level)) / 10.0
}

// HLForLevel returns raw Hall thresholds (h, l) in wire order (h first, then l).
func HLForLevel(level int) (h, l byte) {
	p := levelToLH[ClampLevel(level)-1]
	return p.h, p.l
}

// LevelFromHL maps a raw (h, l) threshold pair back to an actuation level (1..40).
// Returns (0, false) for disabled sentinels (0xFF,0xFF) or (0x00,0x00).
func LevelFromHL(h, l byte) (int, bool) {
	if (h == 0xFF && l == 0xFF) || (h == 0x00 && l == 0x00) {
		return 0, false
	}
	for i, p := range levelToLH {
		if p.h == h && p.l == l {
			return i + 1, true
		}
	}
	bestIdx := 0
	bestDist := 256
	for i, p := range levelToLH {
		d := int(p.h) - int(h)
		if d < 0 {
			d = -d
		}
		if d < bestDist {
			bestDist = d
			bestIdx = i
		}
	}
	return bestIdx + 1, true
}

// BuildPrimaryActuationReport builds the 645-byte Feature report for primary
// OmniPoint actuation (0x38 0x61 0x44 0x00 [hid, h, l]x68).
func BuildPrimaryActuationReport(perKey map[byte]int, defaultLevel int) []byte {
	rep := make([]byte, FeatureReportSize)
	rep[0] = ReportID
	rep[1] = cmdDeviceNamespace
	rep[2] = cmdHallThresholds
	rep[3] = byte(len(AnalogKeys))
	rep[4] = LayerPrimary

	pos := 5
	defLvl := ClampLevel(defaultLevel)
	for _, code := range AnalogKeys {
		lvl := defLvl
		if perKey != nil {
			if v, ok := perKey[code]; ok && v > 0 {
				lvl = ClampLevel(v)
			}
		}
		h, l := HLForLevel(lvl)
		rep[pos] = code
		rep[pos+1] = h
		rep[pos+2] = l
		pos += 3
	}
	return rep
}

// BuildSecondActuationReport builds the 645-byte Feature report for secondary
// (dual) actuation (0x38 0x61 0x44 0x02 [hid, h, l]x68). Absent or <=0 keys
// encode as disabled (0xFF, 0xFF).
func BuildSecondActuationReport(perKey map[byte]int) []byte {
	rep := make([]byte, FeatureReportSize)
	rep[0] = ReportID
	rep[1] = cmdDeviceNamespace
	rep[2] = cmdHallThresholds
	rep[3] = byte(len(AnalogKeys))
	rep[4] = LayerDual

	pos := 5
	for _, code := range AnalogKeys {
		h, l := byte(0xFF), byte(0xFF)
		if perKey != nil {
			if v, ok := perKey[code]; ok && v > 0 {
				h, l = HLForLevel(v)
			}
		}
		rep[pos] = code
		rep[pos+1] = h
		rep[pos+2] = l
		pos += 3
	}
	return rep
}

// BuildReleaseModeReport builds the 645-byte Feature report for Rapid Trigger /
// release mode (0x38 0x62 0x44 [hid, mode]x68).
func BuildReleaseModeReport(perKey map[byte]ReleaseMode, defaultMode ReleaseMode) []byte {
	rep := make([]byte, FeatureReportSize)
	rep[0] = ReportID
	rep[1] = cmdDeviceNamespace
	rep[2] = cmdReleaseMode
	rep[3] = byte(len(AnalogKeys))

	pos := 4
	for _, code := range AnalogKeys {
		mode := defaultMode
		if perKey != nil {
			if m, ok := perKey[code]; ok {
				mode = m
			}
		}
		rep[pos] = code
		rep[pos+1] = byte(mode)
		pos += 2
	}
	return rep
}

// BuildRTSensitivityReport builds the 645-byte Feature report for Rapid Trigger
// sensitivity in 0.1 mm units (0x38 0x65 0x44 [hid, sens]x68).
func BuildRTSensitivityReport(perKey map[byte]uint8, defaultSens uint8) []byte {
	rep := make([]byte, FeatureReportSize)
	rep[0] = ReportID
	rep[1] = cmdDeviceNamespace
	rep[2] = cmdRTSensitivity
	rep[3] = byte(len(AnalogKeys))

	def := clampSens(defaultSens)
	pos := 4
	for _, code := range AnalogKeys {
		sens := def
		if perKey != nil {
			if s, ok := perKey[code]; ok && s > 0 {
				sens = clampSens(s)
			}
		}
		rep[pos] = code
		rep[pos+1] = sens
		pos += 2
	}
	return rep
}

func clampSens(s uint8) uint8 {
	if s < MinRTSensitivity {
		return MinRTSensitivity
	}
	if s > MaxRTSensitivity {
		return MaxRTSensitivity
	}
	return s
}

// BuildRapidTapPairsPayload builds the Output payload for Rapid Tap / SOCD pairs
// (0x38 0x67 <count> [index, hid1, hid2, mode|flag, 0, 0]xcount).
func BuildRapidTapPairsPayload(pairs []RapidTapPair) ([]byte, error) {
	if len(pairs) > MaxRapidTapPairs {
		return nil, fmt.Errorf("too many Rapid Tap pairs (%d > max %d)", len(pairs), MaxRapidTapPairs)
	}
	payload := make([]byte, 0, 3+len(pairs)*6)
	payload = append(payload, cmdDeviceNamespace, cmdRapidTapPairs, byte(len(pairs)))
	for i, p := range pairs {
		modeByte := p.Mode & 0x03
		if p.ReportBoth {
			modeByte |= 0x80
		}
		payload = append(payload, byte(i), p.HID1, p.HID2, modeByte, 0x00, 0x00)
	}
	return payload, nil
}

// SetPrimaryActuation updates live (RAM-only) primary actuation thresholds for all 68 analog keys.
func (k *Keyboard) SetPrimaryActuation(perKey map[byte]int, defaultLevel int) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	rep := BuildPrimaryActuationReport(perKey, defaultLevel)
	if err := k.tr.SetFeature(rep); err != nil {
		return fmt.Errorf("set primary actuation (0x38 0x61): %w", err)
	}
	return nil
}

// SetSecondActuation updates live (RAM-only) dual-actuation thresholds for all 68 analog keys.
func (k *Keyboard) SetSecondActuation(perKey map[byte]int) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	rep := BuildSecondActuationReport(perKey)
	if err := k.tr.SetFeature(rep); err != nil {
		return fmt.Errorf("set second actuation (0x38 0x61 0x02): %w", err)
	}
	return nil
}

// SetReleaseMode updates live (RAM-only) per-key Rapid Trigger / release mode.
func (k *Keyboard) SetReleaseMode(perKey map[byte]ReleaseMode, defaultMode ReleaseMode) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	rep := BuildReleaseModeReport(perKey, defaultMode)
	if err := k.tr.SetFeature(rep); err != nil {
		return fmt.Errorf("set release mode (0x38 0x62): %w", err)
	}
	return nil
}

// SetRTSensitivity updates live (RAM-only) per-key Rapid Trigger sensitivity (0.1 mm units).
func (k *Keyboard) SetRTSensitivity(perKey map[byte]uint8, defaultSens uint8) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	rep := BuildRTSensitivityReport(perKey, defaultSens)
	if err := k.tr.SetFeature(rep); err != nil {
		return fmt.Errorf("set rapid-trigger sensitivity (0x38 0x65): %w", err)
	}
	return nil
}

// SetRapidTapEnable enables or disables Rapid Tap (SOCD) globally in RAM.
func (k *Keyboard) SetRapidTapEnable(enabled bool) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	var en byte
	if enabled {
		en = 1
	}
	if err := k.writeOutputLocked([]byte{cmdDeviceNamespace, cmdRapidTapEnable, en}); err != nil {
		return fmt.Errorf("set rapid-tap enable (0x38 0x66): %w", err)
	}
	return nil
}

// SetRapidTapPairs configures up to 10 Rapid Tap (SOCD) key pairs in RAM.
func (k *Keyboard) SetRapidTapPairs(pairs []RapidTapPair) error {
	payload, err := BuildRapidTapPairsPayload(pairs)
	if err != nil {
		return err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.writeOutputLocked(payload); err != nil {
		return fmt.Errorf("set rapid-tap pairs (0x38 0x67): %w", err)
	}
	return nil
}

// LoadOnboardProfile switches the active onboard profile slot (0..4 = Config 1..5).
func (k *Keyboard) LoadOnboardProfile(slot uint8) error {
	if slot > MaxProfileSlot {
		return fmt.Errorf("invalid profile slot %d (must be 0..%d)", slot, MaxProfileSlot)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.writeOutputLocked([]byte{cmdLoadProfile, slot}); err != nil {
		return fmt.Errorf("load onboard profile slot %d (0xB2): %w", slot, err)
	}
	return nil
}
