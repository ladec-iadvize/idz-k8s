package ui

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
	k8sfake "k8s.io/client-go/kubernetes/fake"

	"github.com/iadvize/idz-k8s/internal/config"
	"github.com/iadvize/idz-k8s/internal/kube"
	"github.com/iadvize/idz-k8s/internal/model"
	"github.com/iadvize/idz-k8s/internal/ui/keys"
)

// vimOn switches a test model to the vim keymap, as --vim does at startup.
func vimOn(m Model) Model {
	WithVim(true)(&m)
	m.statusMsg = ""
	return m
}

func ctrl(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Mod: tea.ModCtrl} }

func runeKey(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Text: string(r)} }

// allScreens lists every screen of the app.
func allScreens() []screen {
	var out []screen
	for sc := screenList; sc <= screenHelmRes; sc++ {
		out = append(out, sc)
	}
	return out
}

// withLogStream gives the model a fake clientset so opening logs starts a
// harmless stream; the caller stops it with stopLogs.
func withLogStream(t *testing.T, m Model) Model {
	t.Helper()
	m.client.Clientset = k8sfake.NewClientset()
	return m
}

func stopLogs(m Model) {
	if m.logCancel != nil {
		m.logCancel()
	}
}

func helpKeys(km keymapView) map[string]string {
	out := map[string]string{}
	for _, group := range km.full {
		for _, b := range group {
			out[b.Help().Key] = b.Help().Desc
		}
	}
	return out
}

// ---- SC-022: without --vim nothing moves ----

// TestDefaultKeymapUnchangedWithoutVim: a model built without the option
// runs keys.Default() itself, shows the very keymap it showed before vim
// mode existed on every screen, and gives no meaning to the vim-only keys.
func TestDefaultKeymapUnchangedWithoutVim(t *testing.T) {
	m := listModelForMouse(t, 30)
	if m.vim.on {
		t.Fatal("vim mode must be off by default")
	}
	if !reflect.DeepEqual(m.keys, keys.Default()) {
		t.Fatal("without --vim the model must run keys.Default() untouched")
	}
	off := listModelForMouse(t, 30)
	WithVim(false)(&off)
	if !reflect.DeepEqual(off.keys, keys.Default()) || off.statusMsg != "" {
		t.Fatal("WithVim(false) must leave the default keymap and the status line alone")
	}

	for _, sc := range allScreens() {
		m.screen = sc
		if got, want := m.screenKeymap(), m.defaultScreenKeymap(); !reflect.DeepEqual(got, want) {
			t.Fatalf("screen %d: the default mode must show the default screen keymap", sc)
		}
		for label := range helpKeys(m.screenKeymap()) {
			for _, vimLabel := range []string{"gg", "ctrl+d", "ctrl+u", "ctrl+f", "ctrl+b", "h/", "l/", "j/", "k/"} {
				if strings.Contains(label, vimLabel) {
					t.Fatalf("screen %d: default help advertises a vim key: %q", sc, label)
				}
			}
		}
	}
	m.screen = screenList

	// h, gg, G, L and the ctrl motions mean nothing on the list.
	m.win.Move(5)
	for _, msg := range []tea.KeyPressMsg{
		runeKey('h'), runeKey('g'), runeKey('g'), runeKey('G'), runeKey('L'), runeKey('K'),
		ctrl('d'), ctrl('u'), ctrl('f'), ctrl('b'),
	} {
		m = send(t, m, msg)
		if m.screen != screenList || m.win.cursor != 5 {
			t.Fatalf("default mode: %q must do nothing (screen=%d cursor=%d)", msg.String(), m.screen, m.win.cursor)
		}
	}
	// j and k keep moving the selection, as they always did.
	m = send(t, m, runeKey('j'))
	m = send(t, m, runeKey('j'))
	m = send(t, m, runeKey('k'))
	if m.win.cursor != 6 {
		t.Fatalf("default mode: j/k must still move the list (cursor=%d)", m.win.cursor)
	}
	// l is still "logs".
	m = withLogStream(t, m)
	m = send(t, m, runeKey('l'))
	defer stopLogs(m)
	if m.screen != screenLogs {
		t.Fatalf("default mode: 'l' must still open the logs (screen=%d)", m.screen)
	}

	// k is still "kind" in the events view.
	ev := send(t, eventsModel(t), runeKey('k'))
	if ev.screen != screenPicker || ev.pickerKind != pickEventKind {
		t.Fatalf("default mode: 'k' must still open the kind picker in the events view (screen=%d)", ev.screen)
	}
}

// ---- motions ----

func TestVimMotionsOnAList(t *testing.T) {
	m := vimOn(listModelForMouse(t, 26))
	page, half := m.win.height, m.win.height/2
	if page < 4 {
		t.Fatalf("precondition: list too short (%d rows)", page)
	}
	steps := []struct {
		name string
		keys []tea.KeyPressMsg
		want int
	}{
		{"j", []tea.KeyPressMsg{runeKey('j')}, 1},
		{"j", []tea.KeyPressMsg{runeKey('j')}, 2},
		{"k", []tea.KeyPressMsg{runeKey('k')}, 1},
		{"ctrl+d", []tea.KeyPressMsg{ctrl('d')}, 1 + half},
		{"ctrl+u", []tea.KeyPressMsg{ctrl('u')}, 1},
		{"ctrl+f", []tea.KeyPressMsg{ctrl('f')}, 1 + page},
		{"ctrl+b", []tea.KeyPressMsg{ctrl('b')}, 1},
		{"G", []tea.KeyPressMsg{runeKey('G')}, 25},
		{"gg", []tea.KeyPressMsg{runeKey('g'), runeKey('g')}, 0},
		// A terminal speaking the kitty protocol reports G as shift+g.
		{"shift+g", []tea.KeyPressMsg{{Code: 'g', Mod: tea.ModShift, Text: "G"}}, 25},
		// The canonical keys keep working next to the motions.
		{"Home", []tea.KeyPressMsg{{Code: tea.KeyHome}}, 0},
		{"down", []tea.KeyPressMsg{{Code: tea.KeyDown}}, 1},
	}
	for _, s := range steps {
		for _, k := range s.keys {
			m = send(t, m, k)
		}
		if m.screen != screenList || m.win.cursor != s.want {
			t.Fatalf("%s: cursor=%d screen=%d, want cursor %d on the list", s.name, m.win.cursor, m.screen, s.want)
		}
	}
}

// TestVimMotionsOnEveryTable: the same motions drive every windowed table.
func TestVimMotionsOnEveryTable(t *testing.T) {
	rows := func(n int) []model.UsageRow {
		out := make([]model.UsageRow, n)
		for i := range out {
			out[i] = model.UsageRow{Namespace: "demo", Name: fmt.Sprintf("w-%02d", i), Pods: 1}
		}
		return out
	}
	top := vimOn(plainModel(t))
	top.screen = screenTop
	top = asModel(t, func() tea.Model { mi, _ := top.Update(usageTableMsg{rows: rows(40)}); return mi }())

	helm := vimOn(helmModel(t))
	for i := range 40 {
		helm.helmRows = append(helm.helmRows, model.HelmRelease{Namespace: "demo", Name: fmt.Sprintf("rel-%02d", i), Status: "deployed"})
	}
	helm.renderHelm()

	picker := vimOn(nsPickerModel(t))
	for i := range 40 {
		picker.pickerOpts = append(picker.pickerOpts, fmt.Sprintf("ns-%02d", i))
	}
	picker.applyPickerRows()

	cases := []struct {
		name string
		m    Model
		win  func(*Model) *winTable
		// letters says whether hjkl/gg/G are motions there (false: typing).
		letters bool
	}{
		{"top consumers", top, func(m *Model) *winTable { return &m.usageWin }, true},
		{"helm releases", helm, func(m *Model) *winTable { return &m.helmWin }, true},
		{"namespace picker", picker, func(m *Model) *winTable { return &m.pickerWin }, false},
	}
	for _, c := range cases {
		m := c.m
		w := c.win(&m)
		last, half := w.Len()-1, max(1, w.height/2)
		check := func(step string, want int) {
			t.Helper()
			if got := c.win(&m).cursor; got != want {
				t.Fatalf("%s: %s: cursor=%d, want %d", c.name, step, got, want)
			}
		}
		m = send(t, m, ctrl('d'))
		check("ctrl+d", half)
		m = send(t, m, ctrl('u'))
		check("ctrl+u", 0)
		m = send(t, m, ctrl('f'))
		check("ctrl+f", w.height)
		m = send(t, m, ctrl('b'))
		check("ctrl+b", 0)
		if !c.letters {
			continue
		}
		m = send(t, m, runeKey('j'))
		check("j", 1)
		m = send(t, m, runeKey('k'))
		check("k", 0)
		m = send(t, m, runeKey('G'))
		check("G", last)
		m = send(t, m, runeKey('g'))
		m = send(t, m, runeKey('g'))
		check("gg", 0)
	}
}

// TestVimOpenAndBack: l is Enter and h is Esc on a browse surface, and logs
// answer to L since l is taken.
func TestVimOpenAndBack(t *testing.T) {
	enter := send(t, oomPodModel(t), tea.KeyPressMsg{Code: tea.KeyEnter})
	m := send(t, vimOn(oomPodModel(t)), runeKey('l'))
	if m.screen != enter.screen || m.screen != screenContainers {
		t.Fatalf("'l' must open like Enter (got screen %d, Enter gives %d)", m.screen, enter.screen)
	}
	m = send(t, m, runeKey('h'))
	if m.screen != screenList {
		t.Fatalf("'h' must go back like Esc (screen=%d)", m.screen)
	}

	m = withLogStream(t, m)
	m = send(t, m, runeKey('L'))
	defer stopLogs(m)
	if m.screen != screenLogs {
		t.Fatalf("'L' must open the logs in vim mode (screen=%d)", m.screen)
	}
}

// TestVimBackClearsThenLeaves: h follows the clear-then-back contract of Esc (invariant 0).
func TestVimBackClearsThenLeaves(t *testing.T) {
	m := vimOn(detailModel(t))
	m = send(t, m, runeKey('/'))
	m = typeRunes(t, m, "image")
	m = send(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.searchQuery != "image" {
		t.Fatalf("precondition: search not committed (%q)", m.searchQuery)
	}
	m = send(t, m, runeKey('h'))
	if m.searchQuery != "" || m.screen != screenDetail {
		t.Fatalf("first 'h' must clear the search and stay (query=%q screen=%d)", m.searchQuery, m.screen)
	}
	m = send(t, m, runeKey('h'))
	if m.screen != screenList {
		t.Fatalf("second 'h' must leave the view (screen=%d)", m.screen)
	}
}

// TestVimEventsKind: k moves the selection in the events view, so the kind
// picker answers to K there.
func TestVimEventsKind(t *testing.T) {
	m := vimOn(eventsModel(t))
	m = send(t, m, runeKey('j'))
	if m.screen != screenEvents || m.recentSel != 1 {
		t.Fatalf("'j' must select the next event (sel=%d screen=%d)", m.recentSel, m.screen)
	}
	m = send(t, m, runeKey('k'))
	if m.screen != screenEvents || m.recentSel != 0 {
		t.Fatalf("'k' must select the previous event, not open the kind picker (sel=%d screen=%d)", m.recentSel, m.screen)
	}
	m = send(t, m, runeKey('K'))
	if m.screen != screenPicker || m.pickerKind != pickEventKind {
		t.Fatalf("'K' must open the kind picker (screen=%d)", m.screen)
	}
}

// TestVimLogs: in the logs h and l scroll sideways (Esc stays the way out),
// and every upward motion pauses the follow like ↑ does.
func TestVimLogs(t *testing.T) {
	lines := make([]string, 200)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %03d", i)
	}
	lines[0] = strings.Repeat("a", 100) + "NEEDLE-AT-COLUMN-100"
	m := vimOn(logsModel(t, lines...))
	m.logsView.GotoBottom()

	for range 3 {
		m = send(t, m, runeKey('l'))
	}
	if m.screen != screenLogs || m.logHOffset != 3*logHStep {
		t.Fatalf("'l' must scroll right (offset=%d screen=%d)", m.logHOffset, m.screen)
	}
	for range 5 {
		m = send(t, m, runeKey('h'))
	}
	if m.screen != screenLogs || m.logHOffset != 0 {
		t.Fatalf("'h' must scroll left and never leave the logs (offset=%d screen=%d)", m.logHOffset, m.screen)
	}

	bottom := m.logsView.YOffset()
	m = send(t, m, runeKey('k'))
	if !m.logPaused || m.logsView.YOffset() != bottom-1 {
		t.Fatalf("'k' must scroll up one line and pause (paused=%v offset=%d, bottom %d)", m.logPaused, m.logsView.YOffset(), bottom)
	}
	m = send(t, m, runeKey('G'))
	if m.logPaused || !m.logsView.AtBottom() {
		t.Fatal("'G' must resume the follow at the tail, like End")
	}
	m = send(t, m, ctrl('u'))
	if !m.logPaused || m.logsView.YOffset() >= bottom {
		t.Fatalf("ctrl+u must scroll up half a page and pause (paused=%v offset=%d)", m.logPaused, m.logsView.YOffset())
	}
	m = send(t, m, runeKey('G'))
	m = send(t, m, runeKey('g'))
	m = send(t, m, runeKey('g'))
	if !m.logPaused || m.logsView.YOffset() != 0 {
		t.Fatalf("gg must go to the first line and pause (paused=%v offset=%d)", m.logPaused, m.logsView.YOffset())
	}
	m = send(t, m, ctrl('d'))
	if m.logsView.YOffset() == 0 {
		t.Fatal("ctrl+d must scroll down half a page")
	}
	m = send(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.screen == screenLogs {
		t.Fatal("Esc must still leave the logs")
	}
}

// TestVimMotionsOnEveryContentView: j/k, the half and full pages, gg and G
// scroll every content viewport; the screens are discovered like the search
// sweep does, so a new content view is covered without touching this test.
func TestVimMotionsOnEveryContentView(t *testing.T) {
	long := strings.TrimSuffix(strings.Repeat("some content line\n", 300), "\n")
	probe := plainModel(t)
	screens := []screen{screenEvents}
	for _, sc := range allScreens() {
		if probe.vpFor(sc) != nil {
			screens = append(screens, sc)
		}
	}
	if len(screens) < 11 {
		t.Fatalf("only %d content screens discovered — vpFor changed shape?", len(screens))
	}
	for _, sc := range screens {
		m := vimOn(plainModel(t))
		m.screen = sc
		m.vimViewport().SetContent(long)
		at := func() int { return m.vimViewport().YOffset() }
		h := m.vimViewport().Height()

		m = send(t, m, ctrl('d'))
		if at() != h/2 {
			t.Fatalf("screen %d: ctrl+d offset=%d, want %d", sc, at(), h/2)
		}
		m = send(t, m, ctrl('u'))
		if at() != 0 {
			t.Fatalf("screen %d: ctrl+u offset=%d, want 0", sc, at())
		}
		m = send(t, m, ctrl('f'))
		if at() != h {
			t.Fatalf("screen %d: ctrl+f offset=%d, want %d", sc, at(), h)
		}
		m = send(t, m, ctrl('b'))
		if at() != 0 {
			t.Fatalf("screen %d: ctrl+b offset=%d, want 0", sc, at())
		}
		m = send(t, m, runeKey('G'))
		if !m.vimViewport().AtBottom() {
			t.Fatalf("screen %d: G must reach the bottom (offset=%d)", sc, at())
		}
		m = send(t, m, runeKey('g'))
		m = send(t, m, runeKey('g'))
		if at() != 0 || m.screen != sc {
			t.Fatalf("screen %d: gg must reach the top (offset=%d screen=%d)", sc, at(), m.screen)
		}
	}

	// Line by line on a plain content view (the selection-driven ones move
	// their selection on j/k instead).
	m := vimOn(detailModel(t))
	m.setDetailContent(long)
	m = send(t, m, runeKey('j'))
	m = send(t, m, runeKey('j'))
	m = send(t, m, runeKey('k'))
	if m.detail.YOffset() != 1 {
		t.Fatalf("j/k must scroll the detail line by line (offset=%d)", m.detail.YOffset())
	}
}

// ---- the gg chord ----

func TestVimChordTimesOutAndCancels(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	vimClock = func() time.Time { return now }
	t.Cleanup(func() { vimClock = time.Now })

	m := vimOn(listModelForMouse(t, 26))
	m.win.Move(10)

	// A lone g does nothing but arm the chord.
	m = send(t, m, runeKey('g'))
	if m.win.cursor != 10 || m.vim.chordAt.IsZero() {
		t.Fatalf("a lone 'g' must only arm the chord (cursor=%d)", m.win.cursor)
	}
	// Too late: the second g starts a new chord instead of jumping.
	now = now.Add(vimChordTimeout + time.Millisecond)
	m = send(t, m, runeKey('g'))
	if m.win.cursor != 10 {
		t.Fatalf("a 'g' after the timeout must not jump to the top (cursor=%d)", m.win.cursor)
	}
	// In time: top.
	now = now.Add(vimChordTimeout)
	m = send(t, m, runeKey('g'))
	if m.win.cursor != 0 || !m.vim.chordAt.IsZero() {
		t.Fatalf("gg must jump to the top and disarm (cursor=%d)", m.win.cursor)
	}

	// Another key cancels the chord and still does its own job.
	m.win.Move(10)
	m = send(t, m, runeKey('g'))
	m = send(t, m, runeKey('j'))
	if m.win.cursor != 11 || !m.vim.chordAt.IsZero() {
		t.Fatalf("'g' then 'j' must cancel the chord and move down (cursor=%d)", m.win.cursor)
	}
	m = send(t, m, runeKey('g'))
	if m.win.cursor != 11 {
		t.Fatalf("the cancelled chord must not complete on the next 'g' (cursor=%d)", m.win.cursor)
	}

	// A pending g never leaks into a typing mode: '/' cancels it, the g
	// typed in the filter is text, and leaving the filter leaves no chord.
	m = send(t, m, runeKey('/'))
	if !m.filtering || !m.vim.chordAt.IsZero() {
		t.Fatal("'/' must open the filter and cancel the pending chord")
	}
	m = send(t, m, runeKey('g'))
	if m.filter.Value() != "g" {
		t.Fatalf("'g' in the filter must be text (filter=%q)", m.filter.Value())
	}
	m = send(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	before := m.win.cursor
	m = send(t, m, runeKey('g'))
	if m.win.cursor != before || m.filtering {
		t.Fatalf("a 'g' typed in the filter must not count as half a chord (cursor=%d)", m.win.cursor)
	}
}

// ---- typing modes swallow the motions ----

// TestVimTypingModesTypeText: in every typing mode the vim keys are plain
// text. Nothing moves, nothing opens, nothing quits, no chord is armed.
func TestVimTypingModesTypeText(t *testing.T) {
	const typed = "hjklgGgg"
	sizing := plainModel(t)
	sizing.screen = screenSizingList
	usage := plainModel(t)
	usage.screen = screenTop
	naming := listModelForMouse(t, 5)
	naming.viewNaming = true
	field := listModelForMouse(t, 5)
	field.fieldNaming = true
	prompt := listModelForMouse(t, 5)
	prompt.promptKind = promptScale
	typePicker := listModelForMouse(t, 5)
	typePicker.types = []model.ResourceType{
		{Version: "v1", Resource: "pods", Kind: "Pod", Namespaced: true},
		{Group: "apps", Version: "v1", Resource: "deployments", Kind: "Deployment", Namespaced: true},
	}

	cases := []struct {
		name string
		m    Model
		open []tea.KeyPressMsg // keys that enter the typing mode
		text func(Model) string
	}{
		{"list filter", listModelForMouse(t, 5), []tea.KeyPressMsg{runeKey('/')}, func(m Model) string { return m.filter.Value() }},
		{"events filter", eventsModel(t), []tea.KeyPressMsg{runeKey('/')}, func(m Model) string { return m.eventsQuery }},
		{"helm filter", helmModel(t), []tea.KeyPressMsg{runeKey('/')}, func(m Model) string { return m.helmQuery }},
		{"sizing filter", sizing, []tea.KeyPressMsg{runeKey('/')}, func(m Model) string { return m.sizingQuery }},
		{"usage filter", usage, []tea.KeyPressMsg{runeKey('/')}, func(m Model) string { return m.usageFilterQ }},
		{"content search", detailModel(t), []tea.KeyPressMsg{runeKey('/')}, func(m Model) string { return m.searchInput }},
		{"view name", naming, nil, func(m Model) string { return m.viewName }},
		{"custom column", field, nil, func(m Model) string { return m.fieldInput }},
		{"value prompt", prompt, nil, func(m Model) string { return m.promptInput }},
		{"type picker", typePicker, []tea.KeyPressMsg{runeKey(':')}, func(m Model) string { return m.pickerQuery }},
		{"views palette", listModelForMouse(t, 5), []tea.KeyPressMsg{runeKey('>')}, func(m Model) string { return m.pickerQuery }},
		{"namespace picker", nsPickerModel(t), nil, func(m Model) string { return m.pickerQuery }},
		{"actions palette", adminModel(t), []tea.KeyPressMsg{runeKey('a')}, func(m Model) string { return m.pickerQuery }},
		{"kind picker", eventsModel(t), []tea.KeyPressMsg{runeKey('K')}, func(m Model) string { return m.pickerQuery }},
	}
	for _, c := range cases {
		m := vimOn(c.m)
		for _, k := range c.open {
			m = send(t, m, k)
		}
		screenBefore, cursorBefore := m.screen, m.win.cursor
		for _, r := range typed {
			mi, cmd := m.Update(runeKey(r))
			m = asModel(t, mi)
			if cmd != nil {
				if _, quit := cmd().(tea.QuitMsg); quit {
					t.Fatalf("%s: typing %q quit the app", c.name, string(r))
				}
			}
		}
		if got := c.text(m); got != typed {
			t.Errorf("%s: typed %q, the field holds %q", c.name, typed, got)
		}
		if m.screen != screenBefore || m.win.cursor != cursorBefore {
			t.Errorf("%s: typing moved the UI (screen %d→%d, cursor %d→%d)", c.name, screenBefore, m.screen, cursorBefore, m.win.cursor)
		}
		if !m.vim.chordAt.IsZero() {
			t.Errorf("%s: typing 'g' armed the gg chord", c.name)
		}
	}
}

// TestVimNeverConfirmsAMutation (invariant 1): l is "open", not "yes". The
// confirmation modal answers to Enter and Esc only, in vim mode too.
func TestVimNeverConfirmsAMutation(t *testing.T) {
	m := vimOn(adminModel(t))
	m = selectAction(t, m, "delete")
	if !m.confirming {
		t.Fatal("precondition: delete must arm the confirmation modal")
	}
	for _, r := range "lhjkgGLK" {
		mi, cmd := m.Update(runeKey(r))
		m = asModel(t, mi)
		if cmd != nil || !m.confirming {
			t.Fatalf("%q on the confirmation modal must do nothing (confirming=%v cmd=%v)", string(r), m.confirming, cmd != nil)
		}
	}
	for _, msg := range []tea.KeyPressMsg{ctrl('d'), ctrl('u'), ctrl('f'), ctrl('b')} {
		mi, cmd := m.Update(msg)
		m = asModel(t, mi)
		if cmd != nil || !m.confirming {
			t.Fatalf("%s on the confirmation modal must do nothing", msg.String())
		}
	}
}

// TestVimTypedConfirmationTypesText: on a protected context a destructive
// action asks to type its target (FR-048). The vim letters are text in that
// box too, and none of them confirms.
func TestVimTypedConfirmationTypesText(t *testing.T) {
	m, dyn := guardDeployModel(t, guardProdCtx, protectedCfg(), WithVim(true))
	m = selectAction(t, m, "delete")
	m = send(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.confirming || !m.guard.typing {
		t.Fatalf("precondition: delete on a protected context must ask for the typed confirmation (confirming=%v typing=%v)", m.confirming, m.guard.typing)
	}
	const typed = "hjklgGgg"
	for _, r := range typed {
		mi, cmd := m.Update(runeKey(r))
		m = asModel(t, mi)
		if cmd != nil {
			t.Fatalf("typing %q in the confirmation box returned a command", string(r))
		}
	}
	if m.guard.typed != typed || !m.confirming || !m.vim.chordAt.IsZero() {
		t.Fatalf("the vim letters must be text in the confirmation box (typed=%q confirming=%v)", m.guard.typed, m.confirming)
	}
	if n := len(dyn.Actions()); n != 0 {
		t.Fatalf("nothing may reach the cluster while typing, got %d call(s)", n)
	}
}

// TestVimColumnChooser: nothing is typed in the chooser, so the letters are
// motions there: j/k move, h/l reorder like ←/→, gg/G jump.
func TestVimColumnChooser(t *testing.T) {
	m := vimOn(oomPodModel(t))
	m = send(t, m, runeKey('C'))
	if m.screen != screenPicker || m.pickerKind != pickColumns || len(m.colItems) < 4 {
		t.Fatalf("precondition: 'C' must open the column chooser (screen=%d items=%d)", m.screen, len(m.colItems))
	}
	first, second := m.colItems[0].title, m.colItems[1].title

	m = send(t, m, runeKey('j'))
	m = send(t, m, runeKey('j'))
	m = send(t, m, runeKey('k'))
	if m.pickerWin.cursor != 1 {
		t.Fatalf("j/k must move in the chooser (cursor=%d)", m.pickerWin.cursor)
	}
	m = send(t, m, runeKey('h'))
	if m.colItems[0].title != second || m.colItems[1].title != first || m.pickerWin.cursor != 0 {
		t.Fatalf("'h' must move the column left (order=%s,%s cursor=%d)", m.colItems[0].title, m.colItems[1].title, m.pickerWin.cursor)
	}
	m = send(t, m, runeKey('l'))
	if m.colItems[0].title != first || m.pickerWin.cursor != 1 {
		t.Fatalf("'l' must move the column right (first=%s cursor=%d)", m.colItems[0].title, m.pickerWin.cursor)
	}
	m = send(t, m, runeKey('G'))
	if m.pickerWin.cursor != m.pickerWin.Len()-1 {
		t.Fatalf("'G' must reach the last column (cursor=%d)", m.pickerWin.cursor)
	}
	m = send(t, m, runeKey('g'))
	m = send(t, m, runeKey('g'))
	if m.pickerWin.cursor != 0 || m.screen != screenPicker || m.pickerQuery != "" {
		t.Fatalf("gg must reach the first column and type nothing (cursor=%d query=%q)", m.pickerWin.cursor, m.pickerQuery)
	}
}

// ---- help: the ACTIVE keymap ----

// TestVimHelpShowsTheActiveKeymap: on every screen the overlay lists the
// vim motions that are live there, the mouse toggle stays listed, and the
// overlay is exactly as high as the default one (a taller column would push
// a line off the screen).
func TestVimHelpShowsTheActiveKeymap(t *testing.T) {
	def := plainModel(t)
	m := vimOn(plainModel(t))
	for _, sc := range allScreens() {
		def.screen, m.screen = sc, sc
		km := m.screenKeymap()
		help := helpKeys(km)

		nav := km.full[0]
		if len(nav) != helpRows {
			t.Fatalf("screen %d: the navigation column must hold %d rows, got %d", sc, helpRows, len(nav))
		}
		for _, want := range []string{"ctrl+u/d", "ctrl+b/PgUp", "ctrl+f/PgDn"} {
			if _, ok := help[want]; !ok {
				t.Errorf("screen %d: help misses %q", sc, want)
			}
		}
		mouse := 0
		for _, group := range km.full {
			for _, b := range group {
				if b.Help() == m.keys.Mouse.Help() {
					mouse++
				}
			}
		}
		if mouse == 0 {
			t.Errorf("screen %d: the mouse toggle left the help", sc)
		}
		tallest := helpRows
		for _, group := range def.screenKeymap().full {
			tallest = max(tallest, len(group))
		}
		for i, group := range km.full {
			if len(group) > tallest {
				t.Errorf("screen %d: help column %d has %d rows, the overlay shows %d", sc, i, len(group), tallest)
			}
		}
		open := func(m Model) int {
			m.help.ShowAll = true
			m.layout()
			return strings.Count(m.View().Content, "\n")
		}
		if got, want := open(m), open(def); got != want {
			t.Errorf("screen %d: with the overlay open the vim view is %d lines high, the default one %d", sc, got, want)
		}
		// Every advertised binding answers to its first key (footer clicks).
		for _, b := range km.short {
			if !hit(keyMsgFor(b.Keys()[0]), b) {
				t.Errorf("screen %d: clicking %q would not trigger it", sc, b.Help().Key)
			}
		}
	}

	expect := func(sc screen, kind pickerKind, want map[string]string, absent ...string) {
		t.Helper()
		m.screen, m.pickerKind = sc, kind
		help := helpKeys(m.screenKeymap())
		for k, desc := range want {
			if help[k] != desc {
				t.Errorf("screen %d: help %q = %q, want %q (have %v)", sc, k, help[k], desc, help)
			}
		}
		for _, k := range absent {
			if _, ok := help[k]; ok {
				t.Errorf("screen %d: help must not list %q", sc, k)
			}
		}
	}
	expect(screenList, pickType,
		map[string]string{"k/↑": "up", "j/↓": "down", "gg/Home": "top", "G/End": "bottom", "l/Enter": "open", "L": "logs"},
		"l", "↑/k", "Enter")
	expect(screenEvents, pickType, map[string]string{"K": "kind", "k/↑": "up", "h/Esc": "back"}, "k")
	expect(screenLogs, pickType,
		map[string]string{"h/←": "scroll left", "l/→": "scroll right", "Esc": "back", "k/↑": "up", "G/End": "bottom"},
		"h/Esc", "l/Enter")
	expect(screenContainers, pickType, map[string]string{"L": "logs", "l/Enter": "open", "h/Esc": "back"})
	// A type-to-filter picker types its letters: only the ctrl motions show.
	expect(screenPicker, pickType,
		map[string]string{"↑": "up", "↓": "down", "Enter": "open", "Esc": "back", "ctrl+u/d": "½ page up/down"},
		"k/↑", "j/↓", "l/Enter", "h/Esc", "gg/Home")
	// The column chooser does not: letters are motions, h/l reorder.
	expect(screenPicker, pickColumns, map[string]string{"k/↑": "up", "j/↓": "down", "Enter": "open", "Esc": "back"},
		"l/Enter", "h/Esc")

	// The footer line and the '?' overlay render that keymap.
	list := vimOn(listModelForMouse(t, 5))
	list.width = 220
	if foot := xansi.Strip(list.footer()); !strings.Contains(foot, "l/Enter open") || !strings.Contains(foot, "L logs") {
		t.Fatalf("the footer must show the vim keymap:\n%s", foot)
	}
	list = send(t, list, runeKey('?'))
	raw := xansi.Strip(list.footer())
	overlay := strings.Join(strings.Fields(raw), " ") // columns are padded
	for _, want := range []string{"k/↑", "gg/Home", "G/End", "ctrl+u/d", "ctrl+b/PgUp", "ctrl+f/PgDn", "l/Enter", "L logs", "mouse on/off"} {
		if !strings.Contains(overlay, want) {
			t.Fatalf("the help overlay misses %q:\n%s", want, raw)
		}
	}
	// And the default one still renders the default keymap.
	plain := send(t, listModelForMouse(t, 5), runeKey('?'))
	if overlay := strings.Join(strings.Fields(xansi.Strip(plain.footer())), " "); strings.Contains(overlay, "gg") || strings.Contains(overlay, "ctrl+u") || !strings.Contains(overlay, "l logs") {
		t.Fatalf("the default help overlay must not change:\n%s", overlay)
	}
}

// TestVimFooterClickOpens: a click on a footer label is a press of its key,
// in vim mode too (the labels changed, the zones must still map).
func TestVimFooterClickOpens(t *testing.T) {
	m := vimOn(oomPodModel(t))
	for _, z := range m.footerZones() {
		if z.key == "enter" {
			mi, _ := m.handleKey(keyMsgFor(z.key))
			if asModel(t, mi).screen != screenContainers {
				t.Fatal("clicking the 'l/Enter open' label must open the selection")
			}
			return
		}
	}
	t.Fatal("no clickable 'open' label in the vim footer")
}

// TestVimStartupHint: the mode announces itself once, in a line short
// enough for a narrow terminal, and names the key that moved.
func TestVimStartupHint(t *testing.T) {
	m := New(&kube.Client{Namespace: "demo"}, config.Defaults(), "", WithVim(true))
	if !m.vim.on || !strings.Contains(m.statusMsg, "L") || len([]rune(m.statusMsg)) > 60 {
		t.Fatalf("vim mode must say it is on and where logs went, briefly: %q", m.statusMsg)
	}
	if got := m.keys.Logs.Keys(); len(got) != 1 || got[0] != "L" {
		t.Fatalf("vim mode must run the vim keymap (logs=%v)", got)
	}
}
