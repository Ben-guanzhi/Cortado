package theme

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
)

type Token string

const (
	Background Token = "background"
	Foreground Token = "foreground"
	Keyword    Token = "keyword"
	String     Token = "string"
	Comment    Token = "comment"
	Annotation Token = "annotation"
	Success    Token = "success"
	Warning    Token = "warning"
	Error      Token = "error"
	Muted      Token = "muted"
	Selection  Token = "selection"
)

type Theme struct {
	Name   string
	Colors map[Token]tcell.Color
}

func Light() Theme {
	return Theme{Name: "Light", Colors: map[Token]tcell.Color{
		Background: tcell.ColorWhite, Foreground: tcell.ColorBlack,
		Keyword: tcell.ColorBlue, String: tcell.ColorDarkGreen, Comment: tcell.ColorGray,
		Annotation: tcell.ColorDarkGoldenrod, Success: tcell.ColorDarkGreen,
		Warning: tcell.ColorDarkOrange, Error: tcell.ColorRed, Muted: tcell.ColorGray,
		Selection: tcell.ColorLightSkyBlue,
	}}
}

func Dark() Theme {
	return Theme{Name: "Dark", Colors: map[Token]tcell.Color{
		Background: tcell.ColorBlack, Foreground: tcell.ColorWhite,
		Keyword: tcell.ColorSkyblue, String: tcell.ColorLightGreen, Comment: tcell.ColorGray,
		Annotation: tcell.ColorYellow, Success: tcell.ColorLightGreen,
		Warning: tcell.ColorYellow, Error: tcell.ColorRed, Muted: tcell.ColorGray,
		Selection: tcell.ColorDarkSlateGray,
	}}
}

func IDEA() Theme {
	return Theme{Name: "IDEA", Colors: map[Token]tcell.Color{
		Background: tcell.NewRGBColor(43, 43, 43), Foreground: tcell.NewRGBColor(204, 204, 204),
		Keyword: tcell.NewRGBColor(204, 120, 50), String: tcell.NewRGBColor(106, 135, 89),
		Comment: tcell.NewRGBColor(128, 128, 128), Annotation: tcell.NewRGBColor(187, 181, 41),
		Success: tcell.NewRGBColor(98, 151, 85), Warning: tcell.NewRGBColor(255, 198, 109),
		Error: tcell.NewRGBColor(255, 85, 85), Muted: tcell.NewRGBColor(128, 128, 128),
		Selection: tcell.NewRGBColor(33, 66, 31),
	}}
}

func Default() Theme { return Dark() }

func Resolve(name string, overrides map[string]string) (Theme, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "dark":
		return applyOverrides(Dark(), overrides)
	case "light":
		return applyOverrides(Light(), overrides)
	case "idea":
		return applyOverrides(IDEA(), overrides)
	default:
		return Theme{}, fmt.Errorf("unknown theme %q (choose Dark, Light, or IDEA)", name)
	}
}

func applyOverrides(base Theme, overrides map[string]string) (Theme, error) {
	for token, value := range overrides {
		kind := Token(strings.ToLower(token))
		if _, ok := base.Colors[kind]; !ok {
			return Theme{}, fmt.Errorf("unknown theme token %q", token)
		}
		color, err := ParseColor(value)
		if err != nil {
			return Theme{}, fmt.Errorf("theme token %q: %w", token, err)
		}
		base.Colors[kind] = color
	}
	return base, nil
}

func ParseColor(value string) (tcell.Color, error) {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "#") {
		if len(value) != 7 {
			return tcell.ColorDefault, fmt.Errorf("invalid color %q", value)
		}
		for _, char := range value[1:] {
			if !strings.ContainsRune("0123456789abcdefABCDEF", char) {
				return tcell.ColorDefault, fmt.Errorf("invalid color %q", value)
			}
		}
		return tcell.NewHexColor(int32(parseHex(value[1:]))), nil
	}
	color := tcell.GetColor(strings.ToLower(value))
	if color == tcell.ColorDefault {
		return tcell.ColorDefault, fmt.Errorf("invalid color %q", value)
	}
	return color, nil
}

func parseHex(value string) uint32 {
	var result uint32
	for _, char := range value {
		result <<= 4
		switch {
		case char >= '0' && char <= '9':
			result += uint32(char - '0')
		case char >= 'a' && char <= 'f':
			result += uint32(char-'a') + 10
		default:
			result += uint32(char-'A') + 10
		}
	}
	return result
}
