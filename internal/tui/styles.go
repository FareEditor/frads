package tui

import (
	"image/color"
	"math"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// Charmbracelet / Tokyo-Night inspired Bubble Tea v2 palette.
var (
	colorPink     = lipgloss.Color("#FF6AC1") // primary Charm accent
	colorMagenta  = lipgloss.Color("#F472B6") // soft rose pink
	colorViolet   = lipgloss.Color("#BB9AF7") // iris / lavender
	colorIndigo   = lipgloss.Color("#7AA2F7") // bright periwinkle
	colorCyan     = lipgloss.Color("#2AC3DE") // electric cyan
	colorMint     = lipgloss.Color("#73DACA") // soft mint success
	colorMintDim  = lipgloss.Color("#3D8F82") // breathing dim mint
	colorAmber    = lipgloss.Color("#E0AF68") // warm amber warning
	colorCoral    = lipgloss.Color("#F7768E") // coral red error
	colorRedHot   = lipgloss.Color("#FF3B5C") // vivid alert red
	colorCrimson  = lipgloss.Color("#E11D48") // deep crimson
	colorRedDim   = lipgloss.Color("#7F1D2D") // dark blood-red rail
	colorText     = lipgloss.Color("#ECEFF4") // crisp foreground
	colorSubtext  = lipgloss.Color("#A9B1D6") // secondary text
	colorMuted    = lipgloss.Color("#565F89") // dim labels / placeholders
	colorRail     = lipgloss.Color("#2F3549") // subtle vertical rail
	colorChipBg   = lipgloss.Color("#1F2335") // soft pill background
	colorDarkText = lipgloss.Color("#1A1B26") // text on bright pill buttons
	colorButtonBg = lipgloss.Color("#24283B") // unfocused button bg
	colorLogDim   = lipgloss.Color("#787C99") // log line text

	// Precomputed cyclic CIELAB shimmer palette (64 smooth steps wrapping seamlessly).
	shimmerCycle = lipgloss.Blend1D(64, colorPink, colorViolet, colorIndigo, colorCyan, colorMint, colorViolet, colorPink)

	// Breathing mint palette for the live panel indicator dot.
	mintPulseCycle = lipgloss.Blend1D(32, colorMint, colorCyan, colorMintDim, colorMint)

	// Active focus rail & CTA button breathing cycle.
	focusPulseCycle = lipgloss.Blend1D(40, colorPink, colorMagenta, colorViolet, colorCyan, colorViolet, colorPink)

	// Crimson alert cycle used when an error occurs.
	errorShimmerCycle = lipgloss.Blend1D(48, colorRedHot, colorCoral, colorCrimson, colorRedHot, colorCoral, colorRedHot)

	// Canvas wraps the entire screen with airy margins and zero enclosing boxes.
	canvasStyle = lipgloss.NewStyle().
			Padding(1, 3)

	versionTagStyle = lipgloss.NewStyle().
			Foreground(colorViolet).
			Background(colorChipBg).
			Padding(0, 1)

	chipSpaceStyle = lipgloss.NewStyle().
			Background(colorChipBg)

	chipKeyStyle = lipgloss.NewStyle().
			Foreground(colorMuted)

	chipValStyle = lipgloss.NewStyle().
			Foreground(colorText).
			Bold(true)

	pillKeyStyle = lipgloss.NewStyle().
			Foreground(colorMuted).
			Background(colorChipBg)

	pillValStyle = lipgloss.NewStyle().
			Foreground(colorText).
			Background(colorChipBg).
			Bold(true)

	sectionStyle = lipgloss.NewStyle().
			Foreground(colorViolet).
			Bold(true)

	// Borderless left-rail field rows (inspired by Charm Huh / Bubble Tea v2 demos).
	rowBlurredStyle = lipgloss.NewStyle().
			Border(lipgloss.NormalBorder(), false, false, false, true).
			BorderForeground(colorRail).
			PaddingLeft(2)

	labelStyle = lipgloss.NewStyle().
			Foreground(colorMuted).
			Width(17)

	requiredStarStyle = lipgloss.NewStyle().
				Foreground(colorCoral)

	toggleOnStyle  = lipgloss.NewStyle().Foreground(colorMint).Bold(true)
	toggleOffStyle = lipgloss.NewStyle().Foreground(colorMuted)
	toggleTxtStyle = lipgloss.NewStyle().Foreground(colorSubtext)
	toggleFocStyle = lipgloss.NewStyle().Foreground(colorText).Bold(true)

	buttonStyle = lipgloss.NewStyle().
			Foreground(colorSubtext).
			Background(colorButtonBg).
			Padding(0, 3).
			Bold(true)

	logRailStyle = lipgloss.NewStyle().
			Border(lipgloss.NormalBorder(), false, false, false, true).
			BorderForeground(colorCyan).
			PaddingLeft(2)

	logRailErrorStyle = lipgloss.NewStyle().
				Border(lipgloss.NormalBorder(), false, false, false, true).
				BorderForeground(colorRedHot).
				PaddingLeft(2)

	versionTagErrorStyle = lipgloss.NewStyle().
				Foreground(colorRedHot).
				Background(colorChipBg).
				Padding(0, 1).
				Bold(true)

	stepDoneStyle    = lipgloss.NewStyle().Foreground(colorMint).Bold(true)
	stepRunStyle     = lipgloss.NewStyle().Foreground(colorCyan).Bold(true)
	stepFailStyle    = lipgloss.NewStyle().Foreground(colorCoral).Bold(true)
	stepSkipStyle    = lipgloss.NewStyle().Foreground(colorAmber)
	stepPendingStyle = lipgloss.NewStyle().Foreground(colorMuted)

	helpKeyStyle  = lipgloss.NewStyle().Foreground(colorSubtext).Bold(true)
	helpDescStyle = lipgloss.NewStyle().Foreground(colorMuted)
	helpSepStyle  = lipgloss.NewStyle().Foreground(colorRail)

	diamondFrames = []string{"◆", "◈", "◇", "◈"}
	sparkleFrames = []string{"✦", "✧", "⋆", "✧"}
	waveFrames    = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
)

// newInputStyles returns custom Bubble Tea v2 textinput styles matching the theme.
func newInputStyles() textinput.Styles {
	s := textinput.DefaultDarkStyles()
	s.Focused.Text = lipgloss.NewStyle().Foreground(colorText).Bold(true)
	s.Focused.Placeholder = lipgloss.NewStyle().Foreground(colorMuted)
	s.Focused.Prompt = lipgloss.NewStyle().Foreground(colorPink)
	s.Blurred.Text = lipgloss.NewStyle().Foreground(colorSubtext)
	s.Blurred.Placeholder = lipgloss.NewStyle().Foreground(colorMuted)
	s.Blurred.Prompt = lipgloss.NewStyle().Foreground(colorMuted)
	s.Cursor.Color = colorPink
	s.Cursor.Shape = tea.CursorBar
	s.Cursor.Blink = true
	return s
}

func cycleColor(palette []color.Color, idx int) color.Color {
	n := len(palette)
	if n == 0 {
		return colorPink
	}
	i := ((idx % n) + n) % n
	return palette[i]
}

// shimmerText renders text with a smoothly flowing CIELAB color wave.
func shimmerText(text string, frame int, bold bool) string {
	runes := []rune(text)
	if len(runes) == 0 {
		return ""
	}
	var b strings.Builder
	for i, r := range runes {
		c := cycleColor(shimmerCycle, i*3-frame)
		st := lipgloss.NewStyle().Foreground(c)
		if bold {
			st = st.Bold(true)
		}
		b.WriteString(st.Render(string(r)))
	}
	return b.String()
}

// animatedRule renders a sleek horizontal divider with a gentle traveling highlight.
func animatedRule(width, frame int) string {
	if width < 12 {
		width = 12
	}
	// Smooth highlight position gliding back and forth via sine wave.
	pos := (math.Sin(float64(frame)*0.07) + 1) * 0.5 * float64(width-1)
	var b strings.Builder
	for i := 0; i < width; i++ {
		dist := math.Abs(float64(i) - pos)
		var ch string
		var col color.Color
		switch {
		case dist < 2.2:
			ch = "━"
			col = cycleColor(shimmerCycle, frame+i)
		case dist < 6.0:
			ch = "━"
			col = colorViolet
		case dist < 11.0:
			ch = "─"
			col = colorMuted
		default:
			ch = "─"
			col = colorRail
		}
		b.WriteString(lipgloss.NewStyle().Foreground(col).Render(ch))
	}
	return b.String()
}

// shimmerErrorText renders text with a pulsing crimson/red alert wave.
func shimmerErrorText(text string, frame int, bold bool) string {
	runes := []rune(text)
	if len(runes) == 0 {
		return ""
	}
	var b strings.Builder
	for i, r := range runes {
		c := cycleColor(errorShimmerCycle, i*3-frame)
		st := lipgloss.NewStyle().Foreground(c)
		if bold {
			st = st.Bold(true)
		}
		b.WriteString(st.Render(string(r)))
	}
	return b.String()
}

// animatedErrorRule fills the entire top divider bar solid red with a pulsing hot-red shimmer.
func animatedErrorRule(width, frame int) string {
	if width < 12 {
		width = 12
	}
	var b strings.Builder
	for i := 0; i < width; i++ {
		c := cycleColor(errorShimmerCycle, i*2-frame)
		b.WriteString(lipgloss.NewStyle().Foreground(c).Render("━"))
	}
	return b.String()
}

// animatedErrorDot renders a pulsing red status dot for the panel chip in error state.
func animatedErrorDot(frame int) string {
	c := cycleColor(errorShimmerCycle, frame)
	return lipgloss.NewStyle().Foreground(c).Background(colorChipBg).Bold(true).Render("●")
}

// animatedErrorNotice renders an error card with a pulsing crimson thick left border.
func animatedErrorNotice(content string, frame int) string {
	c := cycleColor(errorShimmerCycle, frame)
	return lipgloss.NewStyle().
		Border(lipgloss.ThickBorder(), false, false, false, true).
		BorderForeground(c).
		Foreground(colorCoral).
		PaddingLeft(2).
		Render(content)
}

// animatedErrorProgressBar fills the progress bar in vivid red/crimson on failure.
func animatedErrorProgressBar(ratio float64, width, frame int) string {
	if width <= 0 {
		return ""
	}
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	filled := int(math.Round(ratio * float64(width)))
	if filled == 0 {
		filled = 1
	}
	if filled > width {
		filled = width
	}
	var b strings.Builder
	for i := 0; i < filled; i++ {
		c := cycleColor(errorShimmerCycle, i*2-frame)
		b.WriteString(lipgloss.NewStyle().Foreground(c).Render("━"))
	}
	if filled < width {
		b.WriteString(lipgloss.NewStyle().Foreground(colorRedDim).Render(strings.Repeat("━", width-filled)))
	}
	return b.String()
}

// animatedFocusedRow renders the currently focused row with a gently breathing thick left border.
func animatedFocusedRow(content string, frame int, errMode bool) string {
	accent := cycleColor(focusPulseCycle, frame/2)
	if errMode {
		accent = cycleColor(errorShimmerCycle, frame)
	}
	return lipgloss.NewStyle().
		Border(lipgloss.ThickBorder(), false, false, false, true).
		BorderForeground(accent).
		PaddingLeft(2).
		Render(content)
}

// animatedFocusedLabel renders the active label in sync with the focus pulse.
func animatedFocusedLabel(text string, frame int, errMode bool) string {
	accent := cycleColor(focusPulseCycle, frame/2)
	if errMode {
		accent = cycleColor(errorShimmerCycle, frame)
	}
	return lipgloss.NewStyle().
		Foreground(accent).
		Bold(true).
		Width(17).
		Render(text)
}

// animatedButton renders the focused deploy CTA button with a subtle breathing accent & animated arrow.
func animatedButton(frame int, errMode bool) string {
	accent := cycleColor(focusPulseCycle, frame/2)
	if errMode {
		accent = cycleColor(errorShimmerCycle, frame)
	}
	arrows := []string{"▸", "▶", "▸", "▶"}
	arrow := arrows[(frame/4)%len(arrows)]
	return lipgloss.NewStyle().
		Foreground(colorDarkText).
		Background(accent).
		Padding(0, 3).
		Bold(true).
		Render(arrow + "  Deploy Node")
}

// animatedLiveDot renders a breathing mint indicator dot for the panel status chip.
func animatedLiveDot(frame int) string {
	c := cycleColor(mintPulseCycle, frame/2)
	return lipgloss.NewStyle().Foreground(c).Background(colorChipBg).Bold(true).Render("●")
}

// renderPill joins pre-styled segments inside a solid, unbroken background pill.
func renderPill(parts ...string) string {
	pad := chipSpaceStyle.Render(" ")
	return pad + strings.Join(parts, "") + pad
}

// animatedProgressBar renders a smooth interpolated gradient progress bar with a moving sheen.
func animatedProgressBar(ratio float64, width, frame int, running bool) string {
	if width <= 0 {
		return ""
	}
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	filled := int(math.Round(ratio * float64(width)))
	if running && filled == 0 {
		filled = 1
	}
	if filled > width {
		filled = width
	}

	var b strings.Builder
	for i := 0; i < filled; i++ {
		c := cycleColor(shimmerCycle, i*2-frame*2)
		b.WriteString(lipgloss.NewStyle().Foreground(c).Render("━"))
	}
	if filled < width {
		// Subtle pulsing runner head while actively deploying.
		start := filled
		if running && start < width {
			headCol := cycleColor(focusPulseCycle, frame)
			b.WriteString(lipgloss.NewStyle().Foreground(headCol).Render("╸"))
			start++
		}
		if start < width {
			b.WriteString(lipgloss.NewStyle().Foreground(colorRail).Render(strings.Repeat("─", width-start)))
		}
	}
	return b.String()
}

// animatedSuccessNotice renders the completion card with a breathing mint/cyan left accent.
func animatedSuccessNotice(content string, frame int) string {
	c := cycleColor(mintPulseCycle, frame/2)
	return lipgloss.NewStyle().
		Border(lipgloss.ThickBorder(), false, false, false, true).
		BorderForeground(c).
		Foreground(colorText).
		PaddingLeft(2).
		Render(content)
}

// renderHelp formats minimal Charm-style keybinding hints.
func renderHelp(pairs ...string) string {
	parts := make([]string, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		parts = append(parts, helpKeyStyle.Render(pairs[i])+" "+helpDescStyle.Render(pairs[i+1]))
	}
	return strings.Join(parts, helpSepStyle.Render("  ·  "))
}
