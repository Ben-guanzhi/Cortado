package syntax

import (
	"fmt"
	"strings"
)

// RGB is a 24-bit colour (0xRRGGBB), for renderers that paint with bytes. It is
// NOT the storage format of a palette: a spec keeps the renderer free to map a
// basic colour name to a terminal palette index instead of truecolour.
type RGB uint32

// Hex returns the spec form "#rrggbb".
func (c RGB) Hex() string { return fmt.Sprintf("#%06x", uint32(c)) }

// Uint32 returns the raw 0xRRGGBB value.
func (c RGB) Uint32() uint32 { return uint32(c) }

// colorNames is the accepted named-colour subset. Values match the W3C/CSS names
// the TUI previously obtained from tcell, so RGBOf agrees with what a terminal
// renders for the same name. Names outside this table are rejected: the
// vocabulary is closed so a typo cannot silently fall back to a default colour.
var colorNames = map[string]RGB{
	"aqua":          RGB(0x00FFFF),
	"black":         RGB(0x000000),
	"blue":          RGB(0x0000FF),
	"cyan":          RGB(0x00FFFF),
	"darkgoldenrod": RGB(0xB8860B),
	"darkgreen":     RGB(0x006400),
	"darkorange":    RGB(0xFF8C00),
	"darkslategray": RGB(0x2F4F4F),
	"fuchsia":       RGB(0xFF00FF),
	"gold":          RGB(0xFFD700),
	"gray":          RGB(0x808080),
	"green":         RGB(0x008000),
	"grey":          RGB(0x808080),
	"lightgreen":    RGB(0x90EE90),
	"lightskyblue":  RGB(0x87CEFA),
	"lime":          RGB(0x00FF00),
	"magenta":       RGB(0xFF00FF),
	"maroon":        RGB(0x800000),
	"navy":          RGB(0x000080),
	"olive":         RGB(0x808000),
	"orange":        RGB(0xFFA500),
	"pink":          RGB(0xFFC0CB),
	"purple":        RGB(0x800080),
	"red":           RGB(0xFF0000),
	"silver":        RGB(0xC0C0C0),
	"skyblue":       RGB(0x87CEEB),
	"teal":          RGB(0x008080),
	"white":         RGB(0xFFFFFF),
	"yellow":        RGB(0xFFFF00),
}

// ParseSpec validates a colour spec and returns it normalized: "#rrggbb" in
// lowercase, or the lowercase colour name.
func ParseSpec(spec string) (string, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return "", fmt.Errorf("invalid color %q", spec)
	}
	if strings.HasPrefix(spec, "#") {
		if len(spec) != 7 {
			return "", fmt.Errorf("invalid color %q", spec)
		}
		for _, char := range spec[1:] {
			if _, ok := hexDigit(char); !ok {
				return "", fmt.Errorf("invalid color %q", spec)
			}
		}
		return strings.ToLower(spec), nil
	}
	name := strings.ToLower(spec)
	if _, ok := colorNames[name]; !ok {
		return "", fmt.Errorf("invalid color %q", spec)
	}
	return name, nil
}

// RGBOf resolves a spec to RGB for renderers that paint with bytes. A TUI that
// wants terminal palette indexes for the 16 basic names must resolve the spec
// itself (tcell.GetColor) instead of calling this.
func RGBOf(spec string) (RGB, error) {
	normalized, err := ParseSpec(spec)
	if err != nil {
		return 0, err
	}
	if strings.HasPrefix(normalized, "#") {
		return parseHex(normalized[1:]), nil
	}
	return colorNames[normalized], nil
}

func parseHex(value string) RGB {
	var result uint32
	for _, char := range value {
		digit, _ := hexDigit(char)
		result = result<<4 | digit
	}
	return RGB(result)
}

func hexDigit(char rune) (uint32, bool) {
	switch {
	case char >= '0' && char <= '9':
		return uint32(char - '0'), true
	case char >= 'a' && char <= 'f':
		return uint32(char-'a') + 10, true
	case char >= 'A' && char <= 'F':
		return uint32(char-'A') + 10, true
	default:
		return 0, false
	}
}
