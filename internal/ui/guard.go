package ui

// Context guard (FR-048): protected and read-only contexts.
//
// A context matching `protectedContexts` keeps every action but shows a
// warning chip in the header, and its destructive actions (delete, bulk
// delete, Helm uninstall, scale to 0) only run once the operator has TYPED
// the target's name, or the number of targets for a bulk action. A context
// matching `readOnlyContexts`, or any context under --read-only, refuses
// every action that is not classRead before any API call.
//
// The gate sits where mutations already pass, not in each verb:
//   - guardActions wraps every entry of the 'a' palette (refusal in
//     read-only, and the action's class + target for the modal that follows);
//   - requestConfirm, the value prompts and the edit flow re-check on their
//     own, so a mutation wired around the palette is still refused in
//     read-only and still asks for a typed confirmation (fail closed).

import (
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// actionClass says what an admin action does to the cluster.
type actionClass int

const (
	// classUnknown is an id missing from actionClasses. It is handled as
	// destructive, and TestEveryAdminActionIsClassified fails on it.
	classUnknown actionClass = iota
	// classRead changes nothing in the cluster: allowed in read-only.
	classRead
	// classMutating changes cluster state: refused in read-only, confirmed
	// as before (Enter) on a protected context.
	classMutating
	// classDestructive removes something: refused in read-only, typed
	// confirmation on a protected context.
	classDestructive
)

// actionClasses classifies every id of the 'a' palette. The "-parent" and
// "-marked" variants inherit the class of their base id (classOf).
//
// Adding an admin verb means adding its id here. shell is classMutating: a
// shell changes nothing by itself, but anything can be changed from inside
// it. port-forward is classRead: the tunnel is local, the cluster is not
// modified.
var actionClasses = map[string]actionClass{
	"datadog":      classRead,
	"logs":         classRead,
	"port-forward": classRead,
	"stop-forward": classRead,

	"cordon":   classMutating,
	"uncordon": classMutating,
	"edit":     classMutating,
	"restart":  classMutating,
	"resume":   classMutating,
	"rollback": classMutating,
	"scale":    classMutating, // destructive when the value is 0 (guardPromptAction)
	"shell":    classMutating,
	"suspend":  classMutating,
	"trigger":  classMutating,

	"delete":    classDestructive,
	"uninstall": classDestructive,
}

// baseActionID strips the variant suffix: "delete-marked" → "delete".
func baseActionID(id string) string {
	return strings.TrimSuffix(strings.TrimSuffix(id, "-parent"), "-marked")
}

func classOf(id string) actionClass { return actionClasses[baseActionID(id)] }

// guardState is the guard's share of the model.
type guardState struct {
	readOnly bool // --read-only: the whole session, any context

	// The palette action being run, set by guardActions and dropped when its
	// modal closes. armed=false means the mutation did not come from the
	// palette: it is handled as destructive.
	armed  bool
	id     string
	class  actionClass
	target string // what a typed confirmation expects

	// Typed confirmation (protected context + destructive action).
	typing   bool
	typed    string
	mismatch bool
}

func (g *guardState) disarm() {
	*g = guardState{readOnly: g.readOnly}
}

// WithReadOnly refuses every mutating action for the whole session, whatever
// the context (--read-only).
func WithReadOnly(on bool) Option {
	return func(m *Model) { m.guard.readOnly = on }
}

// contextGuard is what the guard knows about the active context.
type contextGuard struct {
	context   string
	protected bool
	readOnly  bool
	why       string // what makes it read-only: the flag or the matching glob
}

// ctxGuard is computed on every use from the live config, so a hand edit of
// the two lists applies at the next reload without any extra state.
func (m Model) ctxGuard() contextGuard {
	var p contextGuard
	if m.client != nil {
		p.context = m.client.ActiveContext()
	}
	_, p.protected = m.cfg.ProtectedContexts.Match(p.context)
	if m.guard.readOnly {
		p.readOnly, p.why = true, "--read-only"
	} else if glob, ok := m.cfg.ReadOnlyContexts.Match(p.context); ok {
		p.readOnly, p.why = true, "readOnlyContexts: "+glob
	}
	return p
}

// refusal is the message of a refused action: what, why, and that nothing
// happened.
func (p contextGuard) refusal(what string) string {
	return "✗ read-only (" + p.why + "): " + what + " refused — nothing was changed"
}

// guardRefusedMsg reports a refusal from a command (the edit flow).
type guardRefusedMsg string

// showRefusal puts a refusal on the status line. It goes to statusMsg, not
// errMsg: every successful list refresh clears errMsg, and the reason must
// still be readable a few seconds later.
func (m *Model) showRefusal(text string) {
	m.errMsg, m.statusMsg = "", text
}

// ---- header and modals ----

// ctxChip renders the header's context value. A protected context gets the
// warning style AND a symbol, a read-only one a tag: both read without color.
func (m Model) ctxChip(ctx string) string {
	p := m.ctxGuard()
	style := m.theme.CtxVal
	if p.protected {
		ctx = "⚠ " + ctx
		style = m.theme.CtxProtected()
	}
	if p.readOnly {
		ctx += " [read-only]"
	}
	return style.Render(ctx)
}

// contextLine names the context for a confirmation modal or a value prompt;
// ok is false when the context is unknown.
func (m Model) contextLine(inner int) (line string, ok bool) {
	p := m.ctxGuard()
	if p.context == "" {
		return "", false
	}
	if p.protected {
		return m.theme.Warning.Render(padTo("⚠ protected context "+p.context, inner)), true
	}
	return m.theme.Faint.Render(padTo("context "+p.context, inner)), true
}

// withContextLine inserts the context line just above the hint (last) line
// of a confirmation modal or a value prompt. Other input boxes (filters,
// search) are left alone.
func (m Model) withContextLine(lines []string, inner int) []string {
	if len(lines) == 0 || (!m.confirming && m.promptKind == promptNone) {
		return lines
	}
	line, ok := m.contextLine(inner)
	if !ok {
		return lines
	}
	last := len(lines) - 1
	out := append([]string{}, lines[:last]...)
	return append(out, line, lines[last])
}

// typedConfirmModal is the confirmation box of a destructive action on a
// protected context: an input box (real terminal cursor, like every input)
// that only accepts Enter once the expected text is typed. It returns the
// caret column, on row inputCaretRow.
func (m Model) typedConfirmModal() (string, int) {
	inner := m.modalW() - 4
	title := m.confirmTitle
	if !strings.HasPrefix(title, "⚠") {
		title = "⚠ " + title
	}
	typed := []rune(m.guard.typed)
	// Keep the caret on screen when the text is wider than the modal.
	if over := len(typed) + 3 - inner; over > 0 {
		typed = append([]rune("…"), typed[over+1:]...)
	}
	head := "▸ " + string(typed)
	lines := []string{
		m.theme.Error.Render(padTo(title, inner)),
		padTo(head, inner),
	}
	if line, ok := m.contextLine(inner); ok {
		lines = append(lines, line)
	}
	want, what := m.guardExpected()
	hint := "type " + want + " (" + what + ") + Enter · Esc cancel"
	style := m.theme.Faint
	if m.guard.mismatch {
		hint = "✗ no match — " + hint
		style = m.theme.Error
	}
	// The expected text is never truncated: a long name wraps.
	for _, l := range wrapTo(hint, inner) {
		lines = append(lines, style.Render(padTo(l, inner)))
	}
	return m.theme.ModalBorder.Render(strings.Join(lines, "\n")), 2 + len([]rune(head))
}

// ---- the 'a' palette ----

// guardActions wraps the palette entries of the current selection. Called by
// openActions while the selection is still on screen, so the target a typed
// confirmation asks for is the one the action captured.
func (m *Model) guardActions(entries []actionEntry) []actionEntry {
	p := m.ctxGuard()
	out := make([]actionEntry, len(entries))
	for i, e := range entries {
		id, run, class := e.id, e.run, classOf(e.id)
		target := m.guardTarget(id)
		desc := e.desc
		if p.readOnly && class != classRead {
			// The id already names the verb; the reason is what is missing.
			desc = "✗ unavailable: read-only (" + p.why + ")"
		}
		out[i] = e
		out[i].desc = desc
		out[i].run = func(mm *Model) (tea.Model, tea.Cmd) {
			// Checked again at run time: the config may have been reloaded
			// while the palette was open.
			if now := mm.ctxGuard(); now.readOnly && class != classRead {
				mm.guard.disarm()
				mm.showRefusal(now.refusal(id))
				return mm, nil
			}
			mm.guard.disarm()
			mm.guard.armed, mm.guard.id, mm.guard.class, mm.guard.target = true, id, class, target
			mi, cmd := run(mm)
			r := guardModel(mi)
			if !r.confirming && r.promptKind == promptNone {
				r.guard.disarm() // no modal followed: nothing left to guard
			}
			return r, cmd
		}
	}
	return out
}

// guardTarget is what a typed confirmation of this action asks for: the
// number of marked rows for a bulk action, else the name of the object the
// action applies to.
func (m *Model) guardTarget(id string) string {
	switch {
	case strings.HasSuffix(id, "-marked"):
		return strconv.Itoa(len(m.marked))
	case strings.HasSuffix(id, "-parent"):
		return m.drillParent.Name
	}
	switch m.screen {
	case screenHelm:
		if row, ok := m.helmWin.Selected(); ok && len(row) >= 2 {
			return row[1]
		}
	case screenContainers:
		return m.containerPod.Name
	default:
		if obj, ok := m.selectedObject(); ok {
			return obj.Name
		}
	}
	return ""
}

// guardExpected returns the text a typed confirmation expects and what it
// is. Without a known target (a mutation that did not come from the
// palette) it falls back to the context name: still a deliberate gesture.
func (m Model) guardExpected() (want, what string) {
	g := m.guard
	switch {
	case g.armed && g.target != "" && strings.HasSuffix(g.id, "-marked"):
		return g.target, "number of targets"
	case g.armed && g.target != "":
		return g.target, "its name"
	}
	if ctx := m.ctxGuard().context; ctx != "" {
		return ctx, "context name"
	}
	return "yes", "no name is known"
}

// guardModel unwraps what an action returned (Model or *Model).
func guardModel(mi tea.Model) Model {
	switch v := mi.(type) {
	case Model:
		return v
	case *Model:
		return *v
	}
	return Model{}
}

// ---- choke points ----

// guardClass is the class of the mutation in flight; a mutation that did not
// come from the palette is unknown, hence handled as destructive.
func (m Model) guardClass() actionClass {
	if !m.guard.armed {
		return classUnknown
	}
	return m.guard.class
}

// needsTyped reports whether the mutation in flight must be confirmed by
// typing: protected context, destructive (or unclassified) action.
func (m Model) needsTyped() bool {
	c := m.guardClass()
	return m.ctxGuard().protected && (c == classDestructive || c == classUnknown)
}

// guardRefuses is requestConfirm's first step: in read-only the modal never
// opens. what names the action when the palette did not.
func (m *Model) guardRefuses(what string) bool {
	p := m.ctxGuard()
	if !p.readOnly || m.guardClass() == classRead {
		return false
	}
	if m.guard.armed {
		what = m.guard.id
	}
	m.guard.disarm()
	m.showRefusal(p.refusal(what))
	return true
}

// guardOpenConfirm is requestConfirm's last step: decide whether Enter
// alone is enough.
func (m *Model) guardOpenConfirm() {
	m.guard.typing, m.guard.typed, m.guard.mismatch = m.needsTyped(), "", false
}

// guardConfirmKey runs before the confirmation modal's own keys. It returns
// true when it consumed the key: typing, a wrong text, or a refusal. On
// false, Enter and Esc go on to confirm and cancel as before.
func (m *Model) guardConfirmKey(msg tea.KeyPressMsg) bool {
	isEnter, isEsc := msg.Code == tea.KeyEnter, msg.Code == tea.KeyEscape
	if isEsc {
		m.guard.disarm()
		return false
	}
	if isEnter {
		// The config may have been reloaded while the modal was open.
		if p := m.ctxGuard(); p.readOnly && m.guardClass() != classRead {
			what := m.confirmTitle
			if m.guard.armed {
				what = m.guard.id
			}
			m.confirming, m.confirmCmd = false, nil
			m.guard.disarm()
			m.showRefusal(p.refusal(what))
			return true
		}
		if !m.guard.typing && m.needsTyped() {
			m.guard.typing = true
			return true
		}
	}
	if !m.guard.typing {
		if isEnter {
			m.guard.disarm()
		}
		return false
	}
	if isEnter {
		want, _ := m.guardExpected()
		if strings.TrimSpace(m.guard.typed) != want {
			m.guard.mismatch = true
			return true
		}
		m.guard.disarm()
		return false
	}
	if _, changed := editText(&m.guard.typed, msg); changed {
		m.guard.mismatch = false
	}
	return true
}

// guardPromptAction wraps the commit of a value prompt: refused in
// read-only unless the action is classRead (port-forward), and a scale to 0
// becomes destructive — typed confirmation on a protected context.
func (m Model) guardPromptAction() func(*Model, string) (tea.Model, tea.Cmd) {
	action, kind, title := m.promptAction, m.promptKind, m.promptTitle
	if action == nil {
		return nil
	}
	return func(mm *Model, value string) (tea.Model, tea.Cmd) {
		if p := mm.ctxGuard(); p.readOnly && mm.guardClass() != classRead {
			what := title
			if mm.guard.armed {
				what = mm.guard.id
			}
			mm.guard.disarm()
			mm.showRefusal(p.refusal(what))
			return mm, nil
		}
		n, err := strconv.Atoi(value)
		toZero := kind == promptScale && err == nil && n == 0
		if toZero && mm.guard.armed {
			mm.guard.class = classDestructive
		}
		mi, cmd := action(mm, value)
		r := guardModel(mi)
		switch {
		case r.confirming:
			// The action asked for its own confirmation (bulk scale):
			// requestConfirm already decided how.
		case cmd != nil && toZero && r.needsTyped():
			r.statusMsg = ""
			return r.requestConfirm("⚠ "+strings.TrimSuffix(title, " — replicas")+" to 0", cmd)
		default:
			r.guard.disarm()
		}
		return r, cmd
	}
}

// guardSwallowsMouse: while a confirmation modal or a value prompt is open,
// the mouse does nothing. A click on a header chip would otherwise open the
// context picker under the modal, and the modal would end up naming a
// context other than the one its command was built for.
func (m Model) guardSwallowsMouse() bool {
	return m.confirming || m.promptKind != promptNone
}

// guardRefuseCmd gates the edit flow, which has no modal of its own: in
// read-only it returns the command reporting the refusal, else nil.
func (m Model) guardRefuseCmd(what string) tea.Cmd {
	p := m.ctxGuard()
	if !p.readOnly {
		return nil
	}
	return func() tea.Msg { return guardRefusedMsg(p.refusal(what)) }
}
