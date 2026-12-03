package unit

import (
	"reflect"
	"testing"

	"charm.land/bubbles/v2/key"

	"github.com/iadvize/idz-k8s/internal/ui/keys"
)

// keymaps are the keymaps a user can run with: the default one, and the vim
// one (--vim, FR-038) on each of its surfaces.
func keymaps() map[string]keys.KeyMap {
	return map[string]keys.KeyMap{
		"default":      keys.Default(),
		"vim/browse":   keys.Vim(keys.Browse),
		"vim/sideways": keys.Vim(keys.Sideways),
		"vim/typing":   keys.Vim(keys.Typing),
	}
}

// bindingFields walks every key.Binding field of a keymap struct by
// reflection — the previous hand-written list silently missed 15 bindings
// added since v1, so the "fails on an undiscoverable binding" promise did
// not hold.
func bindingFields(t *testing.T, k any) map[string]key.Binding {
	t.Helper()
	v := reflect.ValueOf(k)
	out := map[string]key.Binding{}
	for i := 0; i < v.NumField(); i++ {
		b, ok := v.Field(i).Interface().(key.Binding)
		if !ok {
			t.Errorf("%s field %s is not a key.Binding — update the guard tests", v.Type().Name(), v.Type().Field(i).Name)
			continue
		}
		out[v.Type().Field(i).Name] = b
	}
	return out
}

// TestEveryBindingHasHelp keeps the help overlay in sync with the keymap:
// a binding without help text would be undiscoverable (FR-010). It covers
// both keymaps (FR-038): the default one, the vim one on every surface, and
// the vim motions themselves.
func TestEveryBindingHasHelp(t *testing.T) {
	sets := map[string]any{"vim motions": keys.VimMotions()}
	for name, k := range keymaps() {
		sets[name] = k
		if n := len(bindingFields(t, k)); n < 25 {
			t.Fatalf("%s: reflection found only %d bindings — KeyMap changed shape?", name, n)
		}
	}
	for set, k := range sets {
		for name, b := range bindingFields(t, k) {
			if len(b.Keys()) == 0 {
				t.Errorf("%s: %s: no key bound", set, name)
			}
			if b.Help().Key == "" || b.Help().Desc == "" {
				t.Errorf("%s: %s: no help text (undiscoverable)", set, name)
			}
		}
	}
}

// TestFullHelpListsEveryBinding: the '?' overlay is the discoverability
// contract — a binding absent from FullHelp is invisible to the user even
// when its help text exists.
func TestFullHelpListsEveryBinding(t *testing.T) {
	for set, k := range keymaps() {
		seen := map[string]bool{}
		for _, group := range k.FullHelp() {
			for _, b := range group {
				seen[b.Help().Key+" "+b.Help().Desc] = true
			}
		}
		for name, b := range bindingFields(t, k) {
			if !seen[b.Help().Key+" "+b.Help().Desc] {
				t.Errorf("%s: %s (%q) missing from FullHelp — invisible in the help overlay", set, name, b.Help().Key)
			}
		}
	}
}
