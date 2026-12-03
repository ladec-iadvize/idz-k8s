package ui

// Vim mode (--vim, FR-038). The motions (keys.Motions) are resolved in ONE
// place, vimKey, which handleKey calls after every typing mode: a motion
// becomes the canonical key the handlers already know (j → ↓, l → Enter,
// h → Esc, G → End…), so every screen gets the motions without knowing
// about them, and a letter typed in a filter, a picker or a prompt stays
// text. Only what has no canonical key is done here: the gg chord, the half
// pages, and top/bottom on content views.

import (
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"

	"github.com/iadvize/idz-k8s/internal/ui/keys"
)

// vimState is the vim-mode part of the model.
type vimState struct {
	on bool
	// chordAt is when a lone 'g' was pressed; zero when no chord is pending.
	chordAt time.Time
}

// vimChordTimeout is how long a lone 'g' waits for the second one (vim's
// default 'timeoutlen').
const vimChordTimeout = time.Second

// vimClock is the chord's clock, replaced in tests.
var vimClock = time.Now

// WithVim selects the vim keymap (--vim, or vim: true in the config file).
// Off, the model keeps keys.Default() untouched.
func WithVim(on bool) Option {
	return func(m *Model) {
		m.vim.on = on
		if on {
			m.keys = keys.Vim(keys.Browse)
			m.statusMsg = "vim keys on — logs moved to L · ? lists the keys"
		}
	}
}

// vimSurface says what the letter keys mean on the current screen.
func (m Model) vimSurface() keys.Surface {
	switch {
	case m.screen == screenLogs:
		return keys.Sideways
	case m.screen == screenPicker && m.pickerKind == pickColumns:
		return keys.Sideways // no typing in the chooser: h/l reorder
	case m.screen == screenPicker:
		return keys.Typing
	}
	return keys.Browse
}

// vimKey resolves one key press in vim mode. It returns the key to carry on
// with (the canonical one when msg was a motion), or done = true when the
// press was consumed here.
func (m *Model) vimKey(msg tea.KeyPressMsg) (next tea.KeyPressMsg, done bool) {
	mo := keys.VimMotions().On(m.vimSurface())

	// gg: the first 'g' only arms the chord. Any other key disarms it, and
	// so does the timeout: a stale 'g' never turns a later one into "top".
	armed := !m.vim.chordAt.IsZero() && vimClock().Sub(m.vim.chordAt) <= vimChordTimeout
	m.vim.chordAt = time.Time{}
	if hit(msg, mo.Top) {
		if !armed {
			m.vim.chordAt = vimClock()
			return msg, true
		}
		return m.vimEdge(tea.KeyHome)
	}

	switch {
	case hit(msg, mo.Up):
		return tea.KeyPressMsg{Code: tea.KeyUp}, false
	case hit(msg, mo.Down):
		return tea.KeyPressMsg{Code: tea.KeyDown}, false
	case hit(msg, mo.Left):
		return tea.KeyPressMsg{Code: tea.KeyLeft}, false
	case hit(msg, mo.Right):
		return tea.KeyPressMsg{Code: tea.KeyRight}, false
	case hit(msg, mo.Open):
		return tea.KeyPressMsg{Code: tea.KeyEnter}, false
	case hit(msg, mo.Back):
		return tea.KeyPressMsg{Code: tea.KeyEscape}, false
	case hit(msg, mo.PageUp):
		return tea.KeyPressMsg{Code: tea.KeyPgUp}, false
	case hit(msg, mo.PageDown):
		return tea.KeyPressMsg{Code: tea.KeyPgDown}, false
	case hit(msg, mo.Bottom):
		return m.vimEdge(tea.KeyEnd)
	case hit(msg, mo.HalfPageUp):
		m.vimHalfPage(-1)
		return msg, true
	case hit(msg, mo.HalfPageDown):
		m.vimHalfPage(1)
		return msg, true
	}
	return msg, false
}

// vimEdge handles gg (Home) and G (End). Tables already know Home/End, and
// so does the logs view for End (it resumes the follow); a content viewport
// has no key for either, so it is moved here.
func (m *Model) vimEdge(code rune) (tea.KeyPressMsg, bool) {
	canonical := tea.KeyPressMsg{Code: code}
	vp := m.vimViewport()
	if vp == nil || (m.screen == screenLogs && code == tea.KeyEnd) {
		return canonical, false
	}
	if code == tea.KeyHome {
		m.vimPauseLogs()
		vp.GotoTop()
	} else {
		vp.GotoBottom()
	}
	return canonical, true
}

// vimHalfPage moves half a page: the selection in a table, the content in a
// viewport.
func (m *Model) vimHalfPage(dir int) {
	if w := m.vimTable(); w != nil {
		w.Move(dir * max(1, w.height/2))
		if m.screen == screenHelm {
			m.helmWin.Sync(&m.helmTable)
		}
		return
	}
	vp := m.vimViewport()
	switch {
	case vp == nil:
	case dir < 0:
		m.vimPauseLogs()
		vp.HalfPageUp()
	default:
		vp.HalfPageDown()
	}
}

// vimPauseLogs pauses the follow before scrolling the logs up, like ↑ and
// PgUp do: otherwise the next line yanks the view back to the tail.
func (m *Model) vimPauseLogs() {
	if m.screen == screenLogs && !m.logPaused {
		m.logPaused = true
		m.statusMsg = "logs paused — Space or End to resume"
	}
}

// vimTable returns the windowed table the current screen navigates.
func (m *Model) vimTable() *winTable {
	switch m.screen {
	case screenList:
		return &m.win
	case screenPicker:
		return &m.pickerWin
	case screenTop:
		return &m.usageWin
	case screenSizingList:
		return &m.sizingWin
	case screenContainers:
		return &m.containerWin
	case screenHelm:
		return &m.helmWin
	}
	return nil
}

// vimViewport returns the content viewport the current screen scrolls.
func (m *Model) vimViewport() *viewport.Model {
	if m.screen == screenEvents {
		return &m.events
	}
	return m.vpFor(m.screen)
}

// screenKeymap is what the footer and the '?' overlay show: the bindings of
// the current screen in the ACTIVE keymap. In vim mode the labels follow the
// surface (a picker types letters, the logs scroll sideways on h/l) and the
// navigation column lists the half pages.
func (m Model) screenKeymap() keymapView {
	if !m.vim.on {
		return m.defaultScreenKeymap()
	}
	s := m.vimSurface()
	m.keys = keys.Vim(s) // value receiver: only this copy is relabelled
	km := m.defaultScreenKeymap()
	if len(km.full) == 0 || !sameHelp(km.full[0][0], m.keys.Up) {
		return km
	}
	k := m.keys
	// The overlay holds helpRows rows (layout): the half pages take the row
	// of the mouse toggle, which moves to another column.
	nav := []key.Binding{k.Up, k.Down, keys.VimMotions().On(s).HalfPage(), k.PageUp, k.PageDown, k.Home, k.End}
	full := append([][]key.Binding{nav}, km.full[1:]...)
	for _, group := range full[1:] {
		for _, b := range group {
			if sameHelp(b, k.Mouse) {
				return keymapView{short: km.short, full: full}
			}
		}
	}
	if last := len(full) - 1; last > 0 && len(full[last]) < helpRows {
		full[last] = append(append([]key.Binding{}, full[last]...), k.Mouse)
	} else {
		full = append(full, []key.Binding{k.Mouse})
	}
	return keymapView{short: km.short, full: full}
}

// helpRows is the tallest help column that keeps the view within the
// terminal height once the '?' overlay is open (layout's footerH).
const helpRows = 7

func sameHelp(a, b key.Binding) bool { return a.Help() == b.Help() }
