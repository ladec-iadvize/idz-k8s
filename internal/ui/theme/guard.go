package theme

import "charm.land/lipgloss/v2"

// CtxProtected is the header chip of a protected context (FR-048): the
// theme's warning color as a block, so it cannot be mistaken for the regular
// context chip. Derived from Warning, it follows the dark and light
// palettes; without color the chip's ⚠ symbol carries the meaning.
func (t Theme) CtxProtected() lipgloss.Style {
	return lipgloss.NewStyle().Foreground(t.Warning.GetForeground()).Reverse(true).Bold(true).Padding(0, 1)
}
