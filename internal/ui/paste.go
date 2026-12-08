package ui

import (
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
)

// pasteText turns a bracketed paste into one line of query text: escape
// sequences are stripped, newlines, tabs and other control characters become
// spaces (a space in a filter means AND), and runs of spaces collapse.
func pasteText(s string) string {
	s = xansi.Strip(s)
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// handlePaste appends a paste to the open typing mode, in the same order as
// handleKey checks them. It never goes through handleKey: a pasted "q" or
// "enter" must not be read as a shortcut. With no typing mode open, a paste
// does nothing. The confirmation modal and the value prompts are left out on
// purpose: the typed confirmation exists to be typed.
func (m Model) handlePaste(msg tea.PasteMsg) (tea.Model, tea.Cmd) {
	s := pasteText(msg.Content)
	if s == "" || m.confirming || m.promptKind != promptNone {
		return m, nil
	}
	switch {
	case m.viewNaming:
		m.viewName += s
	case m.fieldNaming:
		m.fieldInput += s
	case m.searchTyping:
		m.searchInput += s
	case m.screen == screenEvents && m.eventsFiltering:
		m.eventsQuery += s
		m.renderEvents()
	case m.screen == screenHelm && m.helmFiltering:
		m.helmQuery += s
		m.renderHelm()
	case m.screen == screenSizingList && m.sizingFiltering:
		m.sizingQuery += s
		m.applySizingFilter()
	case m.screen == screenTop && m.usageTyping:
		m.usageFilterQ += s
		m.applyUsageFilter()
	case m.screen == screenPicker:
		if m.pickerKind != pickColumns {
			m.pickerQuery += s
			m.applyPickerRows()
		}
	case m.filtering:
		var cmd tea.Cmd
		m.filter, cmd = m.filter.Update(tea.PasteMsg{Content: s})
		m.applyRows()
		return m, cmd
	}
	return m, nil
}
