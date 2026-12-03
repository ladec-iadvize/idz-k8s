package ui

// Copy palette ('Y', FR-041): the way OUT of the TUI. One modal, same shape
// as the '>' and 'a' palettes, whose entries depend on the screen — the
// selection's name, its YAML, the equivalent kubectl command, the table as
// Markdown/CSV/TSV, a content view's full text. The payload leaves through
// OSC 52 (Bubble Tea's clipboard command), so it also works over SSH.
//
// Two rules hold for every entry:
//   - what is copied is what the screen shows (filter, sort, marks, masked
//     Secret values) — the palette never reads past the display;
//   - nothing is truncated silently: a payload over the OSC 52 limit is
//     refused with its size, and nothing is sent.

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"gopkg.in/yaml.v3"

	"github.com/iadvize/idz-k8s/internal/clip"
	"github.com/iadvize/idz-k8s/internal/model"
)

// copyEntry is one thing the palette can put on the clipboard. build runs
// when the entry is chosen and returns the payload plus what the status line
// calls it ("42 rows as Markdown").
type copyEntry struct {
	id, desc string
	build    func(m *Model) (payload, what string)
}

// copyState is the palette's slice of the model.
type copyState struct {
	entries []copyEntry
	title   string
	write   func(string) tea.Cmd // transport; nil = OSC 52
}

// WithClipboard replaces the clipboard transport (default: OSC 52 through
// Bubble Tea's SetClipboard). Tests use it to read what was copied.
func WithClipboard(write func(string) tea.Cmd) Option {
	return func(m *Model) { m.cp.write = write }
}

// secretMask is what a masked Secret value looks like, on screen and on the
// clipboard alike (maskSecret).
const secretMask = "••••••"

// copyOption is an entry's row in the palette: always ONE line, whatever the
// text it describes (an event message can span several).
func copyOption(e copyEntry) string {
	return fmt.Sprintf("%-14s %s", e.id, strings.Join(strings.Fields(e.desc), " "))
}

// openCopy opens the copy palette for the current screen.
func (m Model) openCopy() (tea.Model, tea.Cmd) {
	entries, title := m.copyEntries()
	if len(entries) == 0 {
		m.statusMsg = "nothing to copy on this view yet"
		return m, nil
	}
	m.cp.entries, m.cp.title = entries, title
	m.pickerKind = pickCopy
	m.pickerReturn = m.screen
	m.pickerQuery = ""
	opts := make([]string, len(entries))
	for i, e := range entries {
		opts[i] = copyOption(e)
	}
	m.pickerOpts = opts
	m.applyPickerRows()
	m.pickerWin.Home()
	m.screen = screenPicker
	m.layout()
	return m, nil
}

// copySelect runs the chosen entry over the screen the palette was opened
// from. Copying is not a mutation: no confirmation.
func (m Model) copySelect(choice string) (tea.Model, tea.Cmd) {
	m.screen = m.pickerReturn
	m.layout()
	for _, e := range m.cp.entries {
		if choice == copyOption(e) {
			payload, what := e.build(&m)
			return m.copyOut(payload, what)
		}
	}
	return m, nil
}

// copyOut sends a payload to the clipboard and says what went and how much —
// or refuses it whole when it is over the limit.
func (m Model) copyOut(payload, what string) (tea.Model, tea.Cmd) {
	if payload == "" {
		m.statusMsg = "nothing to copy: " + what + " is empty"
		return m, nil
	}
	if limit := clip.Limit(m.cfg.ClipboardMaxBytes); !clip.Fits(len(payload), limit) {
		m.errMsg = fmt.Sprintf("not copied: %s is %s, over the %s OSC 52 limit — nothing was sent (narrow it, or raise clipboardMaxBytes)",
			what, clip.Size(len(payload)), clip.Size(limit))
		return m, nil
	}
	m.errMsg = ""
	m.statusMsg = "✓ copied " + what
	if strings.Contains(payload, "\n") {
		m.statusMsg += " · " + clip.Size(len(payload))
	}
	write := m.cp.write
	if write == nil {
		write = tea.SetClipboard
	}
	return m, write(payload)
}

// copyEntries builds the palette for the current screen.
func (m *Model) copyEntries() ([]copyEntry, string) {
	switch m.screen {
	case screenList:
		return m.copyListEntries()
	case screenContainers:
		return m.copyContainerEntries()
	case screenTop:
		var entries []copyEntry
		target := "usage"
		if c := m.usageWin.cursor; c >= 0 && c < len(m.usageRows) {
			r := m.usageRows[c]
			entries = copyNames(r.Namespace, r.Name)
			target = r.Name
		}
		return append(entries, copyTableEntries(copyHouseTable(m, m.usageColumns(), m.usageRows), "rows")...), target
	case screenSizingList:
		var entries []copyEntry
		target := "sizing"
		if c := m.sizingWin.cursor; c >= 0 && c < len(m.sizingObjs) {
			o := m.sizingObjs[c]
			entries = copyNames(o.Namespace, o.Name)
			target = o.Name
		}
		return append(entries, copyTableEntries(copyHouseTable(m, m.sizingColumns(), m.sizingRows), "rows")...), target
	case screenHelm:
		var entries []copyEntry
		target := "helm releases"
		if row, ok := m.helmWin.Selected(); ok && copyIsRelease(row) {
			entries = copyNames(row[0], row[1])
			target = row[1]
		}
		return append(entries, copyTableEntries(m.copyHelmTable(), "rows")...), target
	case screenEvents:
		return m.copyEventEntries()
	}
	if m.copyViewport(m.screen) != nil {
		return m.copyContentEntries()
	}
	return nil, ""
}

// copyText is an entry for a short fixed text; the palette shows the text.
func copyText(id, text, what string) copyEntry {
	return copyEntry{id: id, desc: text, build: func(*Model) (string, string) { return text, what }}
}

// copyNames are the two identity entries every selection gets.
func copyNames(ns, name string) []copyEntry {
	entries := []copyEntry{copyText("name", name, "name "+name)}
	if ns != "" {
		entries = append(entries, copyText("ns/name", ns+"/"+name, ns+"/"+name))
	}
	return entries
}

// copyTableEntries offers one table in the three formats. scope names the
// rows in the status line ("rows", "marked rows").
func copyTableEntries(t clip.Table, scope string) []copyEntry {
	n := len(t.Rows)
	if n == 0 || len(t.Headers) == 0 {
		return nil
	}
	if n == 1 {
		scope = strings.TrimSuffix(scope, "s")
	}
	size := fmt.Sprintf("%d %s × %d columns", n, scope, len(t.Headers))
	entry := func(id, hint string, f clip.Format) copyEntry {
		return copyEntry{id: id, desc: size + " — " + hint, build: func(*Model) (string, string) {
			return t.Encode(f), fmt.Sprintf("%d %s as %s", n, scope, f)
		}}
	}
	return []copyEntry{
		entry("markdown", "Markdown table", clip.Markdown),
		entry("csv", "CSV", clip.CSV),
		entry("tsv", "TSV (spreadsheets)", clip.TSV),
	}
}

// copyListEntries: the selection's identity, YAML and kubectl command, then
// the table as shown.
func (m *Model) copyListEntries() ([]copyEntry, string) {
	var entries []copyEntry
	target := m.curType.Resource
	if obj, ok := m.selectedObject(); ok {
		target = m.curType.Kind + "/" + obj.Name
		entries = append(entries, copyNames(obj.Namespace, obj.Name)...)
		entries = append(entries, m.copyObjectEntries(obj)...)
	}
	if lines := m.copyMarkedNames(); len(lines) > 0 {
		n := len(lines)
		text := strings.Join(lines, "\n") + "\n"
		desc, what := fmt.Sprintf("the %d marked names, one per line", n), fmt.Sprintf("%d marked names", n)
		if n == 1 {
			desc, what = "the marked name", "1 marked name"
		}
		entries = append(entries, copyEntry{id: "marked", desc: desc,
			build: func(*Model) (string, string) { return text, what }})
	}
	t, scope := m.copyListTable()
	return append(entries, copyTableEntries(t, scope)...), target
}

// copyObjectEntries: an object's YAML (as the 'y' view shows it) and the
// kubectl command that prints it.
func (m *Model) copyObjectEntries(obj model.ResourceObject) []copyEntry {
	desc := "the object as the YAML view shows it"
	if m.copyMasks(obj) {
		desc = "the Secret, values masked ('x' on its YAML view reveals)"
	}
	label := m.copyKind(obj) + "/" + obj.Name
	cmd := m.copyKubectlGet(obj)
	return []copyEntry{
		{id: "yaml", desc: desc, build: func(m *Model) (string, string) {
			return m.copyYAML(obj), "YAML of " + label
		}},
		copyText("kubectl", cmd, cmd),
	}
}

// copyKind resolves an object's kind: its own type, its manifest, then the
// list it came from.
func (m *Model) copyKind(obj model.ResourceObject) string {
	if obj.Type.Kind != "" {
		return obj.Type.Kind
	}
	if k, ok := obj.Raw["kind"].(string); ok && k != "" {
		return k
	}
	return m.curType.Kind
}

// copyMasks reports whether the object's values leave masked: a Secret,
// unless its values are on screen right now. Invariant 3.
func (m *Model) copyMasks(obj model.ResourceObject) bool {
	if !strings.EqualFold(m.copyKind(obj), "Secret") {
		return false
	}
	return !m.copyRevealed(obj)
}

// revealedBanner is the first line renderDetail writes above a Secret whose
// values it shows in clear.
const revealedBanner = "# secret values REVEALED"

// copyRevealed reports whether the detail view is showing THIS Secret's
// values in clear. The reveal flag alone is not proof: it outlives the view
// it was set on (a describe opened from an analysis view keeps it, and shows
// no value), so the screen's own content has to say it.
func (m *Model) copyRevealed(obj model.ResourceObject) bool {
	if m.screen != screenDetail || !m.revealSecret || !strings.EqualFold(m.curType.Kind, "Secret") {
		return false
	}
	if obj.Name != m.detailName || obj.Namespace != m.detailNS {
		return false
	}
	for _, line := range strings.Split(clip.Plain(m.vpRaw[screenDetail]), "\n") {
		if strings.HasPrefix(line, revealedBanner) {
			return true
		}
	}
	return false
}

// copyYAML renders an object like the YAML view: bookkeeping stripped,
// Secret values masked unless revealed on screen.
func (m *Model) copyYAML(obj model.ResourceObject) string {
	raw := cleanForDisplay(obj.Raw)
	head := ""
	if m.copyMasks(obj) {
		raw = maskSecret(raw)
		head = "# secret values masked\n"
	}
	out, err := yaml.Marshal(raw)
	if err != nil {
		m.errMsg = err.Error()
		return ""
	}
	return head + string(out)
}

// copyContext is the active kubeconfig context ("" when unknown).
func (m *Model) copyContext() string {
	if m.client == nil {
		return ""
	}
	return m.client.ActiveContext()
}

// copyKubectlGet is the command that prints the object's YAML.
func (m *Model) copyKubectlGet(obj model.ResourceObject) string {
	t := obj.Type
	if t.Resource == "" {
		t = m.curType
	}
	return clip.Get(clip.Object{Context: m.copyContext(), Namespace: obj.Namespace,
		Resource: t.Resource, Group: t.Group, Name: obj.Name})
}

// copyMarkedNames lists the marked rows still on screen, in display order.
func (m *Model) copyMarkedNames() []string {
	if len(m.marked) == 0 {
		return nil
	}
	var out []string
	for _, o := range m.rowObjs {
		if _, ok := m.marked[o.Namespace+"/"+o.Name]; !ok {
			continue
		}
		if o.Namespace == "" {
			out = append(out, o.Name)
		} else {
			out = append(out, o.Namespace+"/"+o.Name)
		}
	}
	return out
}

// copyContainerEntries: the container under the cursor, its pod, the table.
func (m *Model) copyContainerEntries() ([]copyEntry, string) {
	pod := m.containerPod
	target := "Pod/" + pod.Name
	var entries []copyEntry
	if c, ok := m.selectedContainer(); ok {
		target += " › " + c.Name
		entries = append(entries, copyText("name", c.Name, "name "+c.Name))
		if c.Image != "" {
			entries = append(entries, copyText("image", c.Image, "image "+c.Image))
		}
	}
	if pod.Name != "" {
		entries = append(entries, copyText("pod", pod.Namespace+"/"+pod.Name, pod.Namespace+"/"+pod.Name))
		pod.Type = podsType
		cmd := m.copyKubectlGet(pod)
		entries = append(entries, copyText("kubectl", cmd, cmd))
	}
	t := copyHouseTable(m, m.containerColumns(), m.containerRows)
	return append(entries, copyTableEntries(t, "rows")...), target
}

// copyEventEntries: the selected event, the filtered events as a table, the
// timeline as drawn.
func (m *Model) copyEventEntries() ([]copyEntry, string) {
	var entries []copyEntry
	if m.recentSel >= 0 && m.recentSel < len(m.eventsShown) {
		e := m.eventsShown[m.recentSel]
		obj := e.ObjKind + "/" + e.ObjName
		entries = append(entries, copyNames(e.Namespace, e.ObjName)...)
		if e.Message != "" {
			entries = append(entries, copyText("message", e.Message, "the message of "+e.Reason+" on "+obj))
		}
	}
	entries = append(entries, copyTableEntries(m.copyEventsTable(), "events")...)
	text, _ := m.copyContentEntries()
	return append(entries, text...), "events"
}

// copyViewport is the content viewport of a screen: every searchable one,
// plus the events timeline.
func (m *Model) copyViewport(sc screen) *viewport.Model {
	if sc == screenEvents {
		return &m.events
	}
	return m.vpFor(sc)
}

// copyContentEntries: a content view's whole text ('content'), the lines on
// screen when that is less ('visible'), and what identifies its subject.
func (m *Model) copyContentEntries() ([]copyEntry, string) {
	sc := m.screen
	noun := m.copyNoun(sc)
	var entries []copyEntry
	if text := m.copyContent(sc); text != "" {
		entries = append(entries, copyEntry{id: "content",
			desc: fmt.Sprintf("all %d lines, not only the ones on screen", copyLines(text)),
			build: func(m *Model) (string, string) {
				// Rebuilt on selection: log lines keep arriving behind the palette.
				text := m.copyContent(sc)
				return text, fmt.Sprintf("%s (%d lines)", noun, copyLines(text))
			}})
		if vp := m.copyViewport(sc); vp != nil && vp.TotalLineCount() > vp.Height() {
			entries = append(entries, copyEntry{id: "visible",
				desc: "only the lines on screen",
				build: func(m *Model) (string, string) {
					text := m.copyVisible(sc)
					return text, fmt.Sprintf("%d visible lines of %s", copyLines(text), noun)
				}})
		}
	}
	switch sc {
	case screenLogs:
		// A full buffer is often past the limit. The recent lines that fit
		// are offered as their own, explicitly partial entry — never as a
		// quietly shortened 'content'.
		if _, kept, total := m.copyLogTail(); kept > 0 && kept < total {
			entries = append(entries, copyEntry{id: "tail",
				desc: fmt.Sprintf("the last %d lines — what fits the %s limit", kept, clip.Size(clip.Limit(m.cfg.ClipboardMaxBytes))),
				build: func(m *Model) (string, string) {
					text, kept, total := m.copyLogTail()
					return text, fmt.Sprintf("the last %d of %d log lines", kept, total)
				}})
		}
		if cmd := m.copyKubectlLogs(); cmd != "" {
			entries = append(entries, copyText("kubectl", cmd, cmd))
		}
	case screenDetail:
		// detailObj lags behind detailNS/detailName while a describe opened
		// from an analysis view is still loading: only trust a match.
		if obj := m.detailObj; obj.Raw != nil && obj.Name == m.detailName && obj.Namespace == m.detailNS {
			entries = append(entries, m.copyObjectEntries(obj)...)
			entries = append(entries, copyNames(obj.Namespace, obj.Name)...)
		}
	case screenHelmHist:
		if d := m.helmDetail; d.err == nil && d.name != "" {
			if v := d.detail.Values; strings.TrimSpace(v) != "" {
				entries = append(entries, copyEntry{id: "values", desc: "the release's user-supplied values (YAML)",
					build: func(*Model) (string, string) {
						return v, "values of " + d.name
					}})
			}
			entries = append(entries, copyNames(d.ns, d.name)...)
		}
	}
	return entries, noun
}

// copyKubectlLogs is the kubectl command for the stream on screen (m.logx):
// same target, same instance, same time window, same number of lines, and
// the timestamps when the view shows them.
func (m *Model) copyKubectlLogs() string {
	x := m.logx
	t := x.target
	if !t.valid() {
		return ""
	}
	// The line counts are the ones streamLogs asks the API for.
	bounded := x.previous || x.window > 0
	tail := logTailPod
	switch {
	case t.merged() && bounded:
		tail = logTailMergedWindow
	case t.merged():
		tail = logTailMerged
	case bounded:
		tail = logBufMax
	}
	return clip.Logs(clip.LogStream{Context: m.copyContext(), Namespace: t.namespace, Pod: t.pod,
		Selector: t.selector, Container: t.container, Tail: tail,
		Previous: x.previous, Since: x.window, Timestamps: x.stamps})
}

// copyNoun names a content view for the palette title and the status line.
func (m *Model) copyNoun(sc screen) string {
	switch sc {
	case screenDetail:
		if m.detailName != "" {
			return "detail of " + m.detailName
		}
		return "detail"
	case screenLogs:
		return "logs"
	case screenDiag:
		return "failures"
	case screenTopology:
		return "topology"
	case screenEvents:
		return "events timeline"
	case screenHelmHist:
		if m.helmValuesOnly {
			return "helm values of " + m.helmDetail.name
		}
		return "helm release " + m.helmDetail.name
	case screenHelmRes:
		return "helm resource"
	case screenSizing:
		return "sizing"
	case screenPosture:
		return "posture"
	case screenConnectivity:
		return "connectivity"
	case screenAccess:
		return "access"
	case screenDrift:
		return "diff"
	}
	return "view"
}

// copyContent is a content view's full text, styling stripped. Logs come
// from the buffer — never from the rendered view, which is folded or shifted
// sideways by the display toggles — line for line what 'save' writes to a
// file: timestamps when shown, pod prefixes, separators, notes.
func (m *Model) copyContent(sc screen) string {
	if sc == screenLogs {
		if len(m.logBuf) == 0 {
			return ""
		}
		lines := make([]string, len(m.logBuf))
		for i, l := range m.logBuf {
			if strings.HasPrefix(l, logSepPrefix) {
				lines[i] = m.renderSeparator(l, logSaveRuleWidth)
			} else {
				lines[i] = m.logLineView(i)
			}
		}
		return copyTidy(strings.Join(lines, "\n"))
	}
	raw, ok := m.vpRaw[sc]
	if !ok {
		vp := m.copyViewport(sc)
		if vp == nil {
			return ""
		}
		raw = vp.GetContent()
	}
	return copyTidy(raw)
}

// copyLogTail returns the most recent buffered lines that fit the clipboard
// limit, with how many they are out of how many.
func (m *Model) copyLogTail() (text string, kept, total int) {
	full := m.copyContent(screenLogs)
	total = copyLines(full)
	limit := clip.Limit(m.cfg.ClipboardMaxBytes)
	if len(full) <= limit {
		return full, total, total
	}
	// Cut on a line boundary: the first newline at or after the overflow.
	cut := strings.IndexByte(full[len(full)-limit-1:], '\n')
	if cut < 0 {
		return "", 0, total
	}
	text = full[len(full)-limit+cut:]
	return text, copyLines(text), total
}

// copyVisible is what the viewport shows right now.
func (m *Model) copyVisible(sc screen) string {
	vp := m.copyViewport(sc)
	if vp == nil {
		return ""
	}
	return copyTidy(vp.View())
}

// copyTidy turns displayed text into pasteable text: no styling, no padding
// at the end of lines, no blank tail, one final newline.
func copyTidy(s string) string {
	lines := strings.Split(clip.Plain(s), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t\r")
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

func copyLines(text string) int { return strings.Count(text, "\n") }

// withCopyKey advertises the copy binding on every screen it works on: in
// the help overlay, and in the footer next to the actions (or before Esc)
// unless that would push a footer that fits past the terminal's edge.
// The picker is a typing mode — 'Y' is text there.
func (m Model) withCopyKey(km keymapView) keymapView {
	if m.screen == screenPicker {
		return km
	}
	c := m.keys.Copy
	at := len(km.short)
	if i := bindingIndex(km.short, m.keys.Actions); i >= 0 {
		at = i + 1
	} else {
		for _, anchor := range []key.Binding{m.keys.Back, m.keys.Help, m.keys.Quit} {
			if i := bindingIndex(km.short, anchor); i >= 0 {
				at = i
				break
			}
		}
	}
	short := insertBinding(km.short, at, c)
	// A footer that fits must still fit: where the screen's own shortcuts
	// fill the line (the logs at 120 columns), 'Y' stays in the help overlay.
	if m.width > 0 {
		before, _ := m.footerShort(km)
		after, _ := m.footerShort(keymapView{short: short})
		if lipgloss.Width(before) <= m.width && lipgloss.Width(after) > m.width {
			short = km.short
		}
	}
	km.short = short

	full := make([][]key.Binding, len(km.full))
	copy(full, km.full)
	placed := false
	for g := len(full) - 1; g >= 0 && !placed; g-- {
		for _, anchor := range []key.Binding{m.keys.Back, m.keys.Help, m.keys.Quit} {
			// A column of the overlay holds helpRows bindings at most (vim.go).
			if i := bindingIndex(full[g], anchor); i >= 0 && len(full[g]) < helpRows {
				full[g] = insertBinding(full[g], i, c)
				placed = true
				break
			}
		}
	}
	if !placed {
		full = append(full, []key.Binding{c})
	}
	km.full = full
	return km
}

func bindingIndex(list []key.Binding, b key.Binding) int {
	want := b.Help().Key
	for i, x := range list {
		if x.Help().Key == want {
			return i
		}
	}
	return -1
}

func insertBinding(list []key.Binding, at int, b key.Binding) []key.Binding {
	out := make([]key.Binding, 0, len(list)+1)
	out = append(out, list[:at]...)
	out = append(out, b)
	return append(out, list[at:]...)
}
