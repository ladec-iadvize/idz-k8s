package unit

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"charm.land/bubbles/v2/key"

	"github.com/iadvize/idz-k8s/internal/ui/keys"
)

// vimKeys are the keys vim mode reserves for its motions.
var vimKeys = []string{"h", "j", "k", "l", "g", "G", "ctrl+d", "ctrl+u", "ctrl+f", "ctrl+b"}

// relabelled are the KeyMap fields the vim keymap may differ on: the keys a
// motion stands for (help only) and the two displaced actions.
var relabelled = []string{
	"Up", "Down", "PageUp", "PageDown", "Home", "End", "Open", "Back",
	"ScrollLeft", "ScrollRight", "Logs", "Kind",
}

// TestDefaultKeymapUntouchedByVim (SC-022): the bindings vim mode builds on
// are exactly what they were before it existed, and none of the keys it
// reserves gained a meaning in the default keymap. A binding added to
// Default by another feature is out of scope here on purpose.
func TestDefaultKeymapUntouchedByVim(t *testing.T) {
	want := map[string]struct {
		keys      []string
		help, dsc string
	}{
		"Up":          {[]string{"up", "k"}, "↑/k", "up"},
		"Down":        {[]string{"down", "j"}, "↓/j", "down"},
		"PageUp":      {[]string{"pgup"}, "PgUp", "page up"},
		"PageDown":    {[]string{"pgdown"}, "PgDn", "page down"},
		"Home":        {[]string{"home"}, "Home", "top"},
		"End":         {[]string{"end"}, "End", "bottom"},
		"Open":        {[]string{"enter"}, "Enter", "open"},
		"Back":        {[]string{"esc"}, "Esc", "back"},
		"ScrollLeft":  {[]string{"left"}, "←", "scroll left"},
		"ScrollRight": {[]string{"right"}, "→", "scroll right"},
		"Logs":        {[]string{"l"}, "l", "logs"},
		"Kind":        {[]string{"k"}, "k", "kind"},
	}
	def := bindingFields(t, keys.Default())
	for name, w := range want {
		b := def[name]
		if !slices.Equal(b.Keys(), w.keys) || b.Help().Key != w.help || b.Help().Desc != w.dsc {
			t.Errorf("default %s = %v %q %q, want %v %q %q — the default keymap must not move",
				name, b.Keys(), b.Help().Key, b.Help().Desc, w.keys, w.help, w.dsc)
		}
	}
	// j, k and l are the only reserved keys the default keymap already used.
	for name, b := range def {
		for _, k := range b.Keys() {
			if slices.Contains(vimKeys, k) && !slices.Contains([]string{"Up", "Down", "Logs", "Kind"}, name) {
				t.Errorf("default %s binds %q, a key reserved for vim mode", name, k)
			}
		}
	}
}

// TestVimKeymapOnlyRelabels: outside the motions and the two displaced
// actions, the vim keymap IS the default one on every surface. Whatever a
// later feature adds to Default is in vim mode too, for free.
func TestVimKeymapOnlyRelabels(t *testing.T) {
	def := bindingFields(t, keys.Default())
	for set, k := range keymaps() {
		for name, b := range bindingFields(t, k) {
			if slices.Contains(relabelled, name) {
				continue
			}
			if !reflect.DeepEqual(b, def[name]) {
				t.Errorf("%s: %s differs from the default keymap: %v %q", set, name, b.Keys(), b.Help().Key)
			}
		}
	}
}

// TestVimLosesNoCapability (SC-022): every default binding still has a key
// in vim mode, and none of those keys is one a motion owns — a binding left
// on such a key would be shadowed by the motion and unreachable. This is the
// test that fails when a feature binds 'g' or 'h' in Default: give it a
// vim-mode key in keys.Vim().
func TestVimLosesNoCapability(t *testing.T) {
	for _, s := range []keys.Surface{keys.Browse, keys.Sideways, keys.Typing} {
		for name, b := range bindingFields(t, keys.Vim(s)) {
			if len(b.Keys()) == 0 {
				t.Errorf("surface %d: %s lost its key in vim mode", s, name)
			}
			for _, k := range b.Keys() {
				if slices.Contains(vimKeys, k) {
					t.Errorf("surface %d: %s is bound to %q, which a vim motion owns — unreachable", s, name, k)
				}
			}
		}
	}
	vim := keys.Vim(keys.Browse)
	if got := vim.Logs.Keys(); !slices.Equal(got, []string{"L"}) {
		t.Errorf("vim logs = %v, want L (displaced by l = open)", got)
	}
	if got := vim.Kind.Keys(); !slices.Equal(got, []string{"K"}) {
		t.Errorf("vim events kind = %v, want K (displaced by k = up)", got)
	}
}

// TestVimMotionsOwnTheReservedKeys: the motions use the reserved keys, all
// of them, and nothing else.
func TestVimMotionsOwnTheReservedKeys(t *testing.T) {
	var got []string
	for _, b := range bindingFields(t, keys.VimMotions()) {
		for _, k := range b.Keys() {
			if !slices.Contains(got, k) {
				got = append(got, k)
			}
		}
	}
	want := slices.Clone(vimKeys)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("motion keys = %v, want %v", got, want)
	}
}

// TestVimSurfaces: what the letters mean depends on where the user is, and
// the help says the same thing as the motions that are live there.
func TestVimSurfaces(t *testing.T) {
	enabled := func(mo keys.Motions) []string {
		var on []string
		for name, b := range bindingFields(t, mo) {
			if b.Enabled() {
				on = append(on, name)
			}
		}
		slices.Sort(on)
		return on
	}
	cases := []struct {
		s    keys.Surface
		live []string
		help map[string]string // KeyMap field → help key
	}{
		{keys.Browse,
			[]string{"Back", "Bottom", "Down", "HalfPageDown", "HalfPageUp", "Open", "PageDown", "PageUp", "Top", "Up"},
			map[string]string{"Up": "k/↑", "Down": "j/↓", "Open": "l/Enter", "Back": "h/Esc", "Home": "gg/Home",
				"End": "G/End", "PageUp": "ctrl+b/PgUp", "PageDown": "ctrl+f/PgDn", "ScrollLeft": "←", "ScrollRight": "→"}},
		{keys.Sideways,
			[]string{"Bottom", "Down", "HalfPageDown", "HalfPageUp", "Left", "PageDown", "PageUp", "Right", "Top", "Up"},
			map[string]string{"Up": "k/↑", "Open": "Enter", "Back": "Esc", "ScrollLeft": "h/←", "ScrollRight": "l/→"}},
		{keys.Typing,
			[]string{"HalfPageDown", "HalfPageUp", "PageDown", "PageUp"},
			map[string]string{"Up": "↑", "Down": "↓", "Open": "Enter", "Back": "Esc", "Home": "Home", "End": "End",
				"PageUp": "ctrl+b/PgUp", "PageDown": "ctrl+f/PgDn"}},
	}
	for _, c := range cases {
		if got := enabled(keys.VimMotions().On(c.s)); !slices.Equal(got, c.live) {
			t.Errorf("surface %d: live motions = %v, want %v", c.s, got, c.live)
		}
		// The half pages are live everywhere and share one help row.
		if hp := keys.VimMotions().On(c.s).HalfPage(); !hp.Enabled() ||
			!slices.Equal(hp.Keys(), []string{"ctrl+u", "ctrl+d"}) || hp.Help().Key != "ctrl+u/d" {
			t.Errorf("surface %d: half-page help row = %v %q enabled=%v", c.s, hp.Keys(), hp.Help().Key, hp.Enabled())
		}
		fields := bindingFields(t, keys.Vim(c.s))
		for name, want := range c.help {
			if got := fields[name].Help().Key; got != want {
				t.Errorf("surface %d: %s help = %q, want %q", c.s, name, got, want)
			}
		}
	}
}

// TestVimBindingsMatchCanonicalKeysOnly: a KeyMap binding never matches a
// motion letter. Handlers match these bindings inside typing modes (a picker
// commits on Open), so "l" must not be one of Open's keys.
func TestVimBindingsMatchCanonicalKeysOnly(t *testing.T) {
	for set, k := range keymaps() {
		if !strings.HasPrefix(set, "vim/") {
			continue
		}
		for _, r := range "hjklgG" {
			for name, b := range bindingFields(t, k) {
				if key.Matches(keyString(string(r)), b) {
					t.Errorf("%s: %s matches %q — it would fire while typing", set, name, string(r))
				}
			}
		}
	}
}

type keyString string

func (k keyString) String() string { return string(k) }
