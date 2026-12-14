package tui

import (
	"fmt"
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Tokyo Night colors are assigned by meaning, with text labels in monochrome.
type theme struct {
	text, muted, accent, blue, good, warn, bad, purple, border, selected lipgloss.Style
	color                                                                bool
}

func newTheme(color bool) theme {
	style := func(hex string) lipgloss.Style {
		s := lipgloss.NewStyle()
		if color {
			s = s.Foreground(lipgloss.Color(hex))
		}
		return s
	}
	t := theme{
		text: style("#c0caf5"), muted: style("#737aa2"), accent: style("#7dcfff"),
		blue: style("#7aa2f7"), good: style("#9ece6a"), warn: style("#e0af68"),
		bad: style("#f7768e"), purple: style("#bb9af7"), border: style("#3b4261"),
		selected: style("#c0caf5"), color: color,
	}
	if color {
		t.selected = t.selected.Background(lipgloss.Color("#292e42"))
	}
	return t
}

// clean keeps scenario strings from injecting terminal commands or extra rows.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return -1
		}
		return r
	}, ansi.Strip(s))
}

func fit(s string, width int) string {
	if width <= 0 {
		return ""
	}
	s = ansi.Truncate(s, width, "~")
	return s + strings.Repeat(" ", max(0, width-ansi.StringWidth(s)))
}

func compact(n float64) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.1fG", n/1_000_000_000)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", n/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", n/1_000)
	default:
		return fmt.Sprintf("%.0f", n)
	}
}

func clock(seconds float64) string {
	seconds = max(0, seconds)
	return fmt.Sprintf("%02d:%02d", int(seconds)/60, int(seconds)%60)
}
