package keys

// Vim keymap (--vim, FR-038). Two pieces:
//
//   - Motions: the vim keys themselves (hjkl, gg/G, ctrl+d/u/f/b).
//   - Vim(surface): the default KeyMap relabelled so the help shows the
//     motions next to the keys they stand for, with the two actions a motion
//     displaces moved to their shifted letter (logs l → L, events kind k → K).
//
// The motions are kept OUT of KeyMap on purpose. Handlers match KeyMap
// bindings inside typing modes too (a picker commits on Open), so a letter
// bound to Open there would end the typing on "l". The UI resolves a motion
// to the canonical key it stands for only once the typing modes had their
// say (ui/vim.go), and KeyMap bindings keep matching canonical keys only.

import (
	"slices"

	"charm.land/bubbles/v2/key"
)

// Surface says what the letter keys mean where the user is.
type Surface int

const (
	// Browse: lists, tables and content views. h goes back, l opens.
	Browse Surface = iota
	// Sideways: the logs view and the column chooser. h and l move left
	// and right, so back and open stay on Esc and Enter.
	Sideways
	// Typing: type-to-filter pickers. Letters are text; only the ctrl
	// motions apply.
	Typing
)

// Motions are the vim motion keys, each with its help text.
type Motions struct {
	Up           key.Binding
	Down         key.Binding
	Left         key.Binding
	Right        key.Binding
	Open         key.Binding
	Back         key.Binding
	Top          key.Binding // the gg chord: this key pressed twice
	Bottom       key.Binding
	HalfPageUp   key.Binding
	HalfPageDown key.Binding
	PageUp       key.Binding
	PageDown     key.Binding
}

// VimMotions returns every vim motion, all enabled.
func VimMotions() Motions {
	return Motions{
		Up:           key.NewBinding(key.WithKeys("k"), key.WithHelp("k", "up")),
		Down:         key.NewBinding(key.WithKeys("j"), key.WithHelp("j", "down")),
		Left:         key.NewBinding(key.WithKeys("h"), key.WithHelp("h", "scroll left")),
		Right:        key.NewBinding(key.WithKeys("l"), key.WithHelp("l", "scroll right")),
		Open:         key.NewBinding(key.WithKeys("l"), key.WithHelp("l", "open")),
		Back:         key.NewBinding(key.WithKeys("h"), key.WithHelp("h", "back")),
		Top:          key.NewBinding(key.WithKeys("g"), key.WithHelp("gg", "top")),
		Bottom:       key.NewBinding(key.WithKeys("G"), key.WithHelp("G", "bottom")),
		HalfPageUp:   key.NewBinding(key.WithKeys("ctrl+u"), key.WithHelp("ctrl+u", "½ page up")),
		HalfPageDown: key.NewBinding(key.WithKeys("ctrl+d"), key.WithHelp("ctrl+d", "½ page down")),
		PageUp:       key.NewBinding(key.WithKeys("ctrl+b"), key.WithHelp("ctrl+b", "page up")),
		PageDown:     key.NewBinding(key.WithKeys("ctrl+f"), key.WithHelp("ctrl+f", "page down")),
	}
}

// On returns the motions live on a surface. The others come back disabled:
// they never match a key and the help skips them.
func (mo Motions) On(s Surface) Motions {
	off := func(bs ...*key.Binding) {
		for _, b := range bs {
			b.SetEnabled(false)
		}
	}
	switch s {
	case Sideways:
		off(&mo.Open, &mo.Back)
	case Typing:
		off(&mo.Up, &mo.Down, &mo.Left, &mo.Right, &mo.Open, &mo.Back, &mo.Top, &mo.Bottom)
	default:
		off(&mo.Left, &mo.Right)
	}
	return mo
}

// HalfPage is the help row of the two half-page motions. The '?' overlay is
// a fixed number of rows high: the pair shares one.
func (mo Motions) HalfPage() key.Binding {
	b := key.NewBinding(key.WithKeys(slices.Concat(mo.HalfPageUp.Keys(), mo.HalfPageDown.Keys())...),
		key.WithHelp("ctrl+u/d", "½ page up/down"))
	b.SetEnabled(mo.HalfPageUp.Enabled() && mo.HalfPageDown.Enabled())
	return b
}

// Vim returns the keymap of vim mode for a surface. It starts from Default,
// so a binding added there exists in vim mode too; only the help of the keys
// a motion stands for changes, plus the two displaced actions.
func Vim(s Surface) KeyMap {
	k := Default()
	mo := VimMotions().On(s)

	k.Up = relabel(mo.Up, "up", "↑", "up")
	k.Down = relabel(mo.Down, "down", "↓", "down")
	k.PageUp = relabel(mo.PageUp, "pgup", "PgUp", "page up")
	k.PageDown = relabel(mo.PageDown, "pgdown", "PgDn", "page down")
	k.Home = relabel(mo.Top, "home", "Home", "top")
	k.End = relabel(mo.Bottom, "end", "End", "bottom")
	k.Open = relabel(mo.Open, "enter", "Enter", "open")
	k.Back = relabel(mo.Back, "esc", "Esc", "back")
	k.ScrollLeft = relabel(mo.Left, "left", "←", "scroll left")
	k.ScrollRight = relabel(mo.Right, "right", "→", "scroll right")

	// Displaced by l (open) and k (up): same letter, shifted.
	k.Logs = key.NewBinding(key.WithKeys("L"), key.WithHelp("L", "logs"))
	k.Kind = key.NewBinding(key.WithKeys("K"), key.WithHelp("K", "kind"))
	return k
}

// relabel builds a binding that still matches its canonical key only, and
// whose help leads with the motion when that motion is live.
func relabel(motion key.Binding, canonical, label, desc string) key.Binding {
	if motion.Enabled() {
		label = motion.Help().Key + "/" + label
	}
	return key.NewBinding(key.WithKeys(canonical), key.WithHelp(label, desc))
}
