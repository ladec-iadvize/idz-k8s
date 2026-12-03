package ui

// Logs beyond the live tail (FR-042): the previous terminated instance ('p'),
// the API's timestamps shown or hidden at render time ('T'), a time window
// that reloads the stream ('t'), severity colors, and saving the buffer to a
// file (ctrl+s). The stream is described by a logTarget so it can be reloaded
// in place; everything still renders through renderLogs().

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/iadvize/idz-k8s/internal/kube"
	"github.com/iadvize/idz-k8s/internal/model"
	"github.com/iadvize/idz-k8s/internal/ui/theme"
)

const (
	// logsHeaderH is the chip line above the log viewport.
	logsHeaderH = 1

	// Initial backlog per pod. A live tail keeps the short backlogs the view
	// always had. A time window or the previous instance asks for as much as
	// the buffer can show; a merged view shares that buffer between its pods.
	logTailPod          = 200
	logTailMerged       = 100
	logTailMergedWindow = 500

	// Lines are read in batches: rendering the whole buffer once per line
	// made loading a window of thousands of lines quadratic.
	logBatchMax  = 500
	logBatchWait = 20 * time.Millisecond

	// logStampLayout is how a line's API timestamp is shown: local time, to
	// the millisecond, with its offset so a saved file stays unambiguous.
	logStampLayout = "2006-01-02T15:04:05.000Z07:00"

	// logSaveRuleWidth is the width of a separator in a saved file.
	logSaveRuleWidth = 80
)

// logWindows are the time windows 't' cycles through in the logs view, the
// short end of the events timeline's scales. 0 = no time bound.
var logWindows = []time.Duration{5 * time.Minute, 15 * time.Minute, time.Hour, 0}

// logTarget is what a log stream reads: one pod (optionally one container),
// or every pod a workload's selector matches.
type logTarget struct {
	namespace string
	pod       string
	container string
	selector  string // merged view when set
	kind      string // the workload's kind and name, merged view only
	name      string
}

func (t logTarget) merged() bool { return t.selector != "" }

func (t logTarget) valid() bool { return t.pod != "" || t.selector != "" }

func (t logTarget) label() string {
	switch {
	case t.merged():
		return t.kind + "/" + t.name
	case t.pod == "":
		return ""
	case t.container != "":
		return "Pod/" + t.pod + " › " + t.container
	}
	return "Pod/" + t.pod
}

// logMeta is what the view knows about one buffered line besides its text.
// It lives in a slice parallel to logBuf.
type logMeta struct {
	at     time.Time      // the API's timestamp; zero when the line had none
	level  model.LogLevel // the level the line declares
	prefix int            // bytes of the colored pod prefix that opens the line
	note   bool           // written by idz-k8s about the stream, not a log line

	// The line as displayed, kept so a render styles only what is new.
	// viewOf is the buffered line it was built from, viewStamps the
	// timestamp mode: a different line or mode rebuilds it.
	view       string
	viewOf     string
	viewStamps bool
}

// logsExtra is the state of the logs view beyond the buffer itself.
type logsExtra struct {
	target   logTarget
	gen      int // stream generation: a reader of a replaced stream is ignored
	previous bool
	window   time.Duration
	stamps   bool
	meta     []logMeta

	ended   bool // the stream delivered its last line
	trimmed bool // the buffer overflowed and dropped its oldest lines

	// What the stream said about the previous instance.
	noPrev     bool                   // single pod: there is none
	prev       *kube.PreviousInstance // single pod: the one being read
	prevPods   int                    // merged: pods that have one
	noPrevPods int                    // merged: pods that have none

	// Counted by renderLogs.
	lines  int
	oldest time.Time
}

type logBatchMsg struct {
	gen   int
	lines []kube.LogLine
}

// beginLogs opens the stream of a newly selected target: the current
// instance, no time window. Timestamps stay as the user left them.
func (m *Model) beginLogs(ctx context.Context, t logTarget) <-chan kube.LogLine {
	m.logx.target = t
	m.logx.previous, m.logx.window = false, 0
	return m.streamLogs(ctx)
}

// streamLogs starts the stream the current state describes and forgets
// everything the previous one reported.
func (m *Model) streamLogs(ctx context.Context) <-chan kube.LogLine {
	x := &m.logx
	x.gen++
	x.meta, x.ended, x.trimmed = nil, false, false
	x.noPrev, x.prev, x.prevPods, x.noPrevPods = false, nil, 0, 0
	t := x.target
	// Timestamps are always asked for, so 'T' never restarts the stream.
	o := kube.LogOptions{Container: t.container, Follow: true, Previous: x.previous, Timestamps: true, Since: x.window}
	bounded := x.previous || x.window > 0
	switch {
	case t.merged() && bounded:
		o.TailLines = logTailMergedWindow
	case t.merged():
		o.TailLines = logTailMerged
	case bounded:
		o.TailLines = logBufMax
	default:
		o.TailLines = logTailPod
	}
	if t.merged() {
		return m.client.StreamWorkloadLogsWith(ctx, t.namespace, t.selector, o)
	}
	return m.client.StreamPodLogsWith(ctx, t.namespace, t.pod, o)
}

// restartLogs reloads the stream in place after 'p' or 't'.
func (m *Model) restartLogs() tea.Cmd {
	if m.logCancel != nil {
		m.logCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.logCh = m.streamLogs(ctx)
	m.logCancel = cancel
	m.logBuf = nil
	m.logPaused = false
	m.logHOffset = 0
	m.errMsg = ""
	m.renderLogs()
	m.logsView.GotoTop()
	return m.nextLogLine()
}

// nextLogLine reads the next lines of the stream: it waits for one, then
// takes what follows within logBatchWait. The batch carries the generation of
// the stream it read, so lines of a stream that was replaced meanwhile are
// dropped instead of landing in the new buffer.
func (m Model) nextLogLine() tea.Cmd {
	ch, gen := m.logCh, m.logx.gen
	return func() tea.Msg {
		batch := logBatchMsg{gen: gen}
		line, ok := <-ch
		if !ok {
			batch.lines = []kube.LogLine{{Done: true}}
			return batch
		}
		batch.lines = append(batch.lines, line)
		if line.Done {
			return batch
		}
		timer := time.NewTimer(logBatchWait)
		defer timer.Stop()
		for len(batch.lines) < logBatchMax {
			select {
			case line, ok := <-ch:
				if !ok {
					batch.lines = append(batch.lines, kube.LogLine{Done: true})
					return batch
				}
				batch.lines = append(batch.lines, line)
				if line.Done {
					return batch
				}
			case <-timer.C:
				return batch
			}
		}
		return batch
	}
}

// onLogBatch buffers a batch and renders once.
func (m Model) onLogBatch(msg logBatchMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.logx.gen {
		return m, nil
	}
	done := false
	for _, l := range msg.lines {
		m.ingestLogLine(l)
		done = done || l.Done
	}
	if done {
		m.logx.ended = true
	}
	// Re-render from the buffer so the wrap/offset mode applies to lines
	// arriving live too (never append the raw line).
	m.renderLogs()
	if !m.logPaused {
		m.logsView.GotoBottom()
	}
	if done {
		return m, nil
	}
	return m, m.nextLogLine()
}

func (m *Model) ingestLogLine(l kube.LogLine) {
	// Merged multi-pod stream: color-code each pod's prefix so interleaved
	// lines are attributable at a glance.
	prefix := ""
	if l.Pod != "" {
		prefix = theme.PodPrefix(l.Pod).Render("["+l.Pod+"]") + " "
	}
	switch {
	case l.Err != nil:
		m.errMsg = l.Err.Error()
	case l.NoPrevious && l.Pod == "":
		m.logx.noPrev = true
	case l.NoPrevious:
		m.logx.noPrevPods++
		m.appendLog(prefix+"(no previous instance)", logMeta{prefix: len(prefix), note: true})
	case l.Previous != nil && l.Pod == "":
		m.logx.prev = l.Previous
	case l.Previous != nil:
		m.logx.prevPods++
		m.appendLog(prefix+"(previous instance: "+previousLabel(l.Previous)+")", logMeta{prefix: len(prefix), note: true})
	case l.Text != "":
		// Done with a text is the stream's own closing remark ("no pods
		// match the selector"), not a line a container printed.
		m.appendLog(prefix+l.Text, logMeta{
			at: l.Time, level: model.DetectLogLevel(l.Text), prefix: len(prefix), note: l.Done,
		})
	}
}

// previousLabel says why and when a previous instance ended, in the API's
// words.
func previousLabel(p *kube.PreviousInstance) string {
	if p.FinishedAt.IsZero() {
		return p.Reason
	}
	return p.Reason + ", ended " + p.FinishedAt.Local().Format("2006-01-02 15:04:05")
}

// syncLogMeta keeps the meta slice the length of the buffer (the buffer is
// also written by code that knows nothing about meta).
func (m *Model) syncLogMeta() {
	if len(m.logx.meta) > len(m.logBuf) {
		m.logx.meta = m.logx.meta[:len(m.logBuf)]
	}
	for len(m.logx.meta) < len(m.logBuf) {
		m.logx.meta = append(m.logx.meta, logMeta{})
	}
}

// appendLog adds one line to the buffer — NEVER to the viewport's rendered
// View(), which is windowed/padded and destroys the content.
func (m *Model) appendLog(line string, meta logMeta) {
	m.syncLogMeta()
	m.logBuf = append(m.logBuf, line)
	m.logx.meta = append(m.logx.meta, meta)
	if cut := len(m.logBuf) - logBufMax; cut > 0 {
		m.logBuf = m.logBuf[cut:]
		m.logx.meta = m.logx.meta[cut:]
		m.logx.trimmed = true
	}
}

// logLineView renders buffered line i as displayed, before any fold or
// sideways shift: optional timestamp, pod prefix, then the text in the color
// of its level.
func (m *Model) logLineView(i int) string {
	l := m.logBuf[i]
	if i >= len(m.logx.meta) {
		return m.styleLogLine(l, logMeta{})
	}
	meta := &m.logx.meta[i]
	if meta.view == "" || meta.viewOf != l || meta.viewStamps != m.logx.stamps {
		meta.view, meta.viewOf, meta.viewStamps = m.styleLogLine(l, *meta), l, m.logx.stamps
	}
	return meta.view
}

func (m *Model) styleLogLine(l string, meta logMeta) string {
	if meta.prefix > len(l) {
		meta.prefix = 0
	}
	head, body := l[:meta.prefix], l[meta.prefix:]
	if meta.note {
		body = m.theme.LogAside(body)
	} else {
		body = m.theme.LogLine(meta.level, body)
	}
	if !m.logx.stamps {
		return head + body
	}
	if meta.at.IsZero() {
		// No stamp from the API: keep the column so the text stays aligned.
		return strings.Repeat(" ", logStampWidth()+1) + head + body
	}
	return m.theme.LogAside(meta.at.Local().Format(logStampLayout)) + " " + head + body
}

// logStampWidth is the width of the timestamp column in the local zone.
func logStampWidth() int { return len(time.Now().Local().Format(logStampLayout)) }

// logsEmptyNote explains an empty log view (invariant: an empty state says
// why).
func (m *Model) logsEmptyNote() string {
	x := m.logx
	switch {
	case x.previous && x.noPrev:
		return "no previous instance: " + x.target.label() + " has no terminated instance to read — 'p' returns to the current one"
	case x.ended && x.window > 0:
		return "nothing in the last " + windowLabel(x.window) + " — 't' widens the window"
	case x.ended:
		return "nothing to show — the stream has ended"
	case x.window > 0:
		return "waiting for logs… nothing in the last " + windowLabel(x.window) + " so far ('t' widens the window)"
	}
	return "waiting for logs…"
}

// reopenSGR makes every fragment of a folded line carry its own style: the
// style still open at a fold is closed there and reopened on the next
// fragment. Without it a colored line keeps its color only as long as its
// first fragment is on screen.
func reopenSGR(parts []string) []string {
	if len(parts) < 2 {
		return parts
	}
	active := ""
	for i, p := range parts {
		opened := active
		for j := 0; j < len(p); {
			k := strings.Index(p[j:], "\x1b[")
			if k < 0 {
				break
			}
			j += k
			end := j + 2
			for end < len(p) && (p[end] < 0x40 || p[end] > 0x7e) {
				end++
			}
			if end >= len(p) {
				break
			}
			if p[end] == 'm' {
				if seq := p[j : end+1]; seq == "\x1b[m" || seq == "\x1b[0m" {
					active = ""
				} else {
					active += seq
				}
			}
			j = end + 1
		}
		p = opened + p
		if active != "" {
			p += "\x1b[m"
		}
		parts[i] = p
	}
	return parts
}

// logsBody is the logs screen: the chip line, then the viewport.
func (m Model) logsBody() string {
	line, _ := m.logsHeaderLine()
	return line + "\n" + m.logsView.View()
}

// logsHeaderLine renders the chip line and its click zones: which instance
// is shown, the time window, the timestamps, then what is loaded. The chips
// come first so they survive a narrow terminal.
func (m Model) logsHeaderLine() (string, []clickZone) {
	x := m.logx
	var line string
	var zones []clickZone
	chip := func(label, key string) {
		x0 := lipgloss.Width(line)
		line += m.theme.StatusBar.Render(label)
		zones = append(zones, clickZone{x0: x0, x1: lipgloss.Width(line), key: key})
		line += "  "
	}
	instance, stamps := "current", "off"
	if x.previous {
		instance = "previous"
	}
	if x.stamps {
		stamps = "on"
	}
	chip("instance:["+instance+" ▾]", "p")
	chip("window:["+windowLabel(x.window)+" ▾]", "t")
	chip("ts:["+stamps+" ▾]", "T")

	// What is loaded comes first: it is what moves, and what a narrow
	// terminal must not cut.
	count := fmt.Sprintf("%d lines", x.lines)
	if x.trimmed {
		count += ", oldest dropped"
	}
	info := []string{count}
	if !x.oldest.IsZero() {
		info = append(info, "since "+x.oldest.Local().Format("15:04:05"))
	}
	switch {
	case x.ended:
		info = append(info, "ended")
	case m.logPaused:
		info = append(info, "paused")
	case x.target.valid():
		info = append(info, "live")
	}
	switch {
	case !x.previous:
	case x.target.merged():
		if pods := x.prevPods + x.noPrevPods; pods > 0 {
			info = append(info, fmt.Sprintf("%d of %d pods have a previous instance", x.prevPods, pods))
		}
	case x.noPrev:
		info = append(info, "no previous instance")
	case x.prev != nil:
		info = append(info, previousLabel(x.prev))
	}
	if label := x.target.label(); label != "" {
		info = append(info, label)
	}
	line += m.theme.Position.Render(strings.Join(info, " · "))
	// Never wrap: a wrapped line shifts everything below it.
	if m.width > 0 {
		line = xansi.Truncate(line, m.width, "…")
	}
	return line, zones
}

// handleLogsClick makes the chips act like their keys.
func (m Model) handleLogsClick(x, y int) (tea.Model, tea.Cmd) {
	if y != viewportTopY {
		return m, nil
	}
	_, zones := m.logsHeaderLine()
	for _, z := range zones {
		if x >= z.x0 && x < z.x1 {
			return m.handleKey(keyMsgFor(z.key))
		}
	}
	return m, nil
}

// handleLogsPlusKey handles the FR-042 keys of the logs view.
func (m Model) handleLogsPlusKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd, bool) {
	switch {
	case hit(msg, m.keys.Previous):
		if !m.logx.target.valid() {
			m.statusMsg = "no log stream to reload"
			return m, nil, true
		}
		m.logx.previous = !m.logx.previous
		if m.logx.previous {
			m.statusMsg = "previous instance: what the last terminated run printed ('p' returns to the current one)"
		} else {
			m.statusMsg = "current instance: live logs"
		}
		return m, m.restartLogs(), true
	case hit(msg, m.keys.Scale):
		if !m.logx.target.valid() {
			m.statusMsg = "no log stream to reload"
			return m, nil, true
		}
		next := 0
		for i, w := range logWindows {
			if w == m.logx.window {
				next = (i + 1) % len(logWindows)
				break
			}
		}
		m.logx.window = logWindows[next]
		if m.logx.window > 0 {
			m.statusMsg = "time window: " + windowLabel(m.logx.window) + " — the stream reloads from there"
		} else {
			m.statusMsg = "time window: all — the latest lines, without a time bound"
		}
		return m, m.restartLogs(), true
	case hit(msg, m.keys.Timestamps):
		m.logx.stamps = !m.logx.stamps
		if m.logx.stamps {
			m.statusMsg = "timestamps ON — the API's own, in local time ('T' hides them)"
		} else {
			m.statusMsg = "timestamps OFF"
		}
		m.renderLogs()
		return m, nil, true
	case hit(msg, m.keys.SaveLogs):
		m.saveLogs()
		return m, nil, true
	}
	return m, nil, false
}

// saveLogs writes the buffer to a file in the current directory: the lines
// as displayed (timestamps when shown, pod prefixes, separators, notes),
// without ANSI, and whole — the fold and the sideways shift are ways of
// looking at a line, not part of it.
func (m *Model) saveLogs() {
	if len(m.logBuf) == 0 {
		m.statusMsg = "nothing to save — the log buffer is empty"
		return
	}
	var b strings.Builder
	for i, l := range m.logBuf {
		if strings.HasPrefix(l, logSepPrefix) {
			b.WriteString(xansi.Strip(m.renderSeparator(l, logSaveRuleWidth)))
		} else {
			b.WriteString(xansi.Strip(m.logLineView(i)))
		}
		b.WriteByte('\n')
	}
	name, err := writeLogFile(".", logFileName(m.logx.target, time.Now()), b.String())
	if err != nil {
		m.errMsg = "logs NOT saved: " + err.Error()
		return
	}
	m.errMsg = ""
	m.statusMsg = fmt.Sprintf("saved %d lines to ./%s", m.logx.lines, name)
	if dir, err := os.Getwd(); err == nil {
		m.statusMsg += " (in " + dir + ")"
	}
}

// logFileName names a saved buffer after its namespace, object and time.
func logFileName(t logTarget, now time.Time) string {
	var parts []string
	add := func(s string) {
		if s = fileSafe(s); s != "" {
			parts = append(parts, s)
		}
	}
	add(t.namespace)
	if t.merged() {
		add(strings.ToLower(t.kind) + "-" + t.name)
	} else {
		add(t.pod)
		add(t.container)
	}
	if len(parts) == 0 {
		parts = []string{"logs"}
	}
	return strings.Join(parts, "_") + "_" + now.Format("20060102-150405") + ".log"
}

// fileSafe keeps what is safe in a file name on every platform.
func fileSafe(s string) string {
	return strings.Trim(strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-':
			return r
		}
		return '-'
	}, s), "-.")
}

// writeLogFile creates the file and never overwrites one: a second save in
// the same second gets a numbered name. It returns the name it used.
func writeLogFile(dir, name, content string) (string, error) {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for n := 1; ; n++ {
		candidate := name
		if n > 1 {
			candidate = fmt.Sprintf("%s-%d%s", base, n, ext)
		}
		f, err := os.OpenFile(filepath.Join(dir, candidate), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) && n < 100 {
			continue
		}
		if err != nil {
			return "", err
		}
		if _, err = f.WriteString(content); err != nil {
			_ = f.Close()
			return "", err
		}
		return candidate, f.Close()
	}
}
