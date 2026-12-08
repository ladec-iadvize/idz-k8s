package ui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

func paste(t *testing.T, m Model, s string) (Model, tea.Cmd) {
	t.Helper()
	mi, cmd := m.Update(tea.PasteMsg{Content: s})
	return asModel(t, mi), cmd
}

func TestPasteText(t *testing.T) {
	for in, want := range map[string]string{
		"nginx":                "nginx",
		"  back-7f9c4\n":       "back-7f9c4",
		"a\r\nb\tc":            "a b c",
		"\x1b[31mred\x1b[0m":   "red",
		"\n\n":                 "",
		"image:  nginx:1.27  ": "image: nginx:1.27",
	} {
		if got := pasteText(in); got != want {
			t.Errorf("pasteText(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestPasteIntoViewportSearch: a paste lands in the '/' prompt of a content
// view and Enter searches for it.
func TestPasteIntoViewportSearch(t *testing.T) {
	m := detailModel(t)
	m = typeKeys(t, m, "/")
	m, _ = paste(t, m, "nginx\n")
	if m.searchInput != "nginx" {
		t.Fatalf("searchInput = %q, want the pasted text", m.searchInput)
	}
	m = press(t, m, tea.KeyEnter)
	if m.searchQuery != "nginx" || len(m.searchHits) != 1 {
		t.Fatalf("pasted search must run (query=%q hits=%v)", m.searchQuery, m.searchHits)
	}
}

// TestPasteIntoListFilter: a paste lands in the '/' filter of a list and
// filters the rows at once, like typing does.
func TestPasteIntoListFilter(t *testing.T) {
	m := listModelForMouse(t, 6)
	m = typeKeys(t, m, "/")
	m, _ = paste(t, m, "pod-c")
	if m.filter.Value() != "pod-c" {
		t.Fatalf("filter = %q, want the pasted text", m.filter.Value())
	}
	if n := len(m.win.rows); n != 1 {
		t.Fatalf("pasted filter must narrow the rows to 1, got %d", n)
	}
}

// TestPasteOutsideTypingModeIsIgnored: with no input open, a paste is not
// read as keys — a pasted "q" must not quit, "/" must not open a prompt.
func TestPasteOutsideTypingModeIsIgnored(t *testing.T) {
	m := detailModel(t)
	m, cmd := paste(t, m, "q/m")
	if cmd != nil || m.searchTyping || m.screen != screenDetail {
		t.Fatalf("a paste outside a typing mode must do nothing (cmd=%v typing=%v screen=%v)",
			cmd != nil, m.searchTyping, m.screen)
	}
}

// TestPasteSkipsTypedConfirmation: the typed confirmation stays typed.
func TestPasteSkipsTypedConfirmation(t *testing.T) {
	m := detailModel(t)
	m.confirming = true
	m.searchTyping = true // would receive the paste if the guard were missing
	m, _ = paste(t, m, "back")
	if m.searchInput != "" {
		t.Fatalf("a paste must not reach any input while a confirmation is open, got %q", m.searchInput)
	}
}
