package ui

// Logs beyond the live tail (FR-042): previous instance, timestamps, time
// window, severity colors, save to file. The streams run on the fake
// clientset, whose pods/log body is always the single line "fake logs".

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8sfake "k8s.io/client-go/kubernetes/fake"

	"github.com/iadvize/idz-k8s/internal/config"
	"github.com/iadvize/idz-k8s/internal/kube"
	"github.com/iadvize/idz-k8s/internal/model"
	"github.com/iadvize/idz-k8s/internal/ui/theme"
	"github.com/iadvize/idz-k8s/tests/integration"
)

var logsPodType = model.ResourceType{Version: "v1", Kind: "Pod", Resource: "pods", Namespaced: true}

// logsPod builds a pod of the "web" workload with one container, "app".
// A non-empty reason gives it a previous terminated instance.
func logsPod(name, reason string, exitCode int64) *unstructured.Unstructured {
	p := integration.NewPod("demo", name, "Running")
	p.Object["metadata"].(map[string]any)["labels"] = map[string]any{"app": "web"}
	st := map[string]any{"name": "app", "state": map[string]any{"running": map[string]any{}}}
	if reason != "" {
		st["lastState"] = map[string]any{"terminated": map[string]any{
			"reason": reason, "exitCode": exitCode, "finishedAt": "2026-12-03T10:00:00Z",
		}}
	}
	p.Object["status"].(map[string]any)["containerStatuses"] = []any{st}
	return p
}

// logsStreamModel lists the given pods on a fake cluster that holds them.
func logsStreamModel(t *testing.T, pods ...*unstructured.Unstructured) Model {
	t.Helper()
	client, _ := integration.NewFakeClient("demo", pods...)
	m := New(client, config.Defaults(), "", WithInitialType(logsPodType))
	m.width, m.height = 120, 30
	m.layout()
	for _, p := range pods {
		m.objects = append(m.objects, model.ResourceObject{
			Type: logsPodType, Namespace: "demo", Name: p.GetName(), Raw: p.Object,
		})
	}
	m.applyRows()
	return m
}

// logsWorkloadModel lists the Deployment that owns the given pods.
func logsWorkloadModel(t *testing.T, pods ...*unstructured.Unstructured) Model {
	t.Helper()
	client, _ := integration.NewFakeClient("demo", pods...)
	dep := model.ResourceType{Group: "apps", Version: "v1", Resource: "deployments", Kind: "Deployment", Namespaced: true}
	m := New(client, config.Defaults(), "", WithInitialType(dep))
	m.width, m.height = 160, 30
	m.layout()
	m.objects = []model.ResourceObject{{
		Type: dep, Namespace: "demo", Name: "web",
		Raw: map[string]any{
			"apiVersion": "apps/v1", "kind": "Deployment",
			"metadata": map[string]any{"name": "web", "namespace": "demo"},
			"spec":     map[string]any{"selector": map[string]any{"matchLabels": map[string]any{"app": "web"}}},
		},
	}}
	m.applyRows()
	return m
}

// pumpLogs runs the stream's read commands until it ends.
func pumpLogs(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	for i := 0; cmd != nil; i++ {
		if i > 200 {
			t.Fatal("the log stream never ended")
		}
		got := make(chan tea.Msg, 1)
		go func(c tea.Cmd) { got <- c() }(cmd)
		select {
		case msg := <-got:
			var mi tea.Model
			mi, cmd = m.Update(msg)
			m = asModel(t, mi)
		case <-time.After(5 * time.Second):
			t.Fatal("the log reader is blocked")
		}
	}
	return m
}

func pressLogs(t *testing.T, m Model, msg tea.KeyPressMsg) Model {
	t.Helper()
	mi, cmd := m.Update(msg)
	return pumpLogs(t, asModel(t, mi), cmd)
}

// logRequestsOf returns the options of every pods/log request so far.
func logRequestsOf(t *testing.T, m Model) []*corev1.PodLogOptions {
	t.Helper()
	var out []*corev1.PodLogOptions
	for _, a := range m.client.Clientset.(*k8sfake.Clientset).Actions() {
		if a.GetSubresource() != "log" {
			continue
		}
		out = append(out, a.(interface{ GetValue() any }).GetValue().(*corev1.PodLogOptions))
	}
	return out
}

func logsHeaderText(m Model) string {
	line, _ := m.logsHeaderLine()
	return xansi.Strip(line)
}

// TestLogsOpenStreamsCurrentInstance: 'l' keeps its behavior (follow, last
// 200 lines) and now always asks the API for timestamps, hidden by default.
func TestLogsOpenStreamsCurrentInstance(t *testing.T) {
	m := pressLogs(t, logsStreamModel(t, logsPod("web-1", "", 0)), runeKey('l'))
	if m.screen != screenLogs {
		t.Fatalf("'l' must open the logs, screen=%d", m.screen)
	}
	reqs := logRequestsOf(t, m)
	if len(reqs) != 1 {
		t.Fatalf("one log request expected, got %d", len(reqs))
	}
	o := reqs[0]
	if !o.Follow || o.Previous || !o.Timestamps || o.SinceSeconds != nil || o.TailLines == nil || *o.TailLines != logTailPod {
		t.Fatalf("the live tail must follow the last %d lines with timestamps: %+v", logTailPod, o)
	}
	if got := xansi.Strip(m.vpRaw[screenLogs]); got != "fake logs" {
		t.Fatalf("the stream's line must be shown as is, got %q", got)
	}
	head := logsHeaderText(m)
	for _, want := range []string{"instance:[current ▾]", "window:[all ▾]", "ts:[off ▾]", "Pod/web-1", "1 lines", "ended"} {
		if !strings.Contains(head, want) {
			t.Errorf("header must show %q, got %q", want, head)
		}
	}
}

// TestLogsTimestampsToggleIsRenderOnly: 'T' shows and hides the API's
// timestamps without restarting the stream.
func TestLogsTimestampsToggleIsRenderOnly(t *testing.T) {
	m := pressLogs(t, logsStreamModel(t, logsPod("web-1", "", 0)), runeKey('l'))
	at := time.Date(2026, 12, 3, 10, 0, 0, 123_000_000, time.UTC)
	m.logBuf = nil
	mi, _ := m.Update(logBatchMsg{gen: m.logx.gen, lines: []kube.LogLine{
		{Text: "stamped line", Time: at},
		{Text: "line the API did not stamp"},
	}})
	m = asModel(t, mi)
	stamp := at.Local().Format(logStampLayout)
	if strings.Contains(m.vpRaw[screenLogs], stamp) {
		t.Fatal("timestamps are hidden by default")
	}
	gen := m.logx.gen

	mi, cmd := m.Update(runeKey('T'))
	m = asModel(t, mi)
	if cmd != nil || m.logx.gen != gen || len(logRequestsOf(t, m)) != 1 {
		t.Fatal("'T' must not restart the stream")
	}
	lines := strings.Split(xansi.Strip(m.vpRaw[screenLogs]), "\n")
	if lines[0] != stamp+" stamped line" {
		t.Fatalf("the stamp must lead the line, got %q", lines[0])
	}
	// A line without a stamp keeps the column, so the text stays aligned.
	if want := strings.Repeat(" ", len(stamp)+1) + "line the API did not stamp"; lines[1] != want {
		t.Fatalf("an unstamped line must be padded, got %q", lines[1])
	}
	if !strings.Contains(logsHeaderText(m), "ts:[on ▾]") || !strings.Contains(m.statusMsg, "timestamps ON") {
		t.Fatalf("the toggle must be visible: header=%q status=%q", logsHeaderText(m), m.statusMsg)
	}
	// The header dates the oldest line that is loaded.
	if want := "since " + at.Local().Format("15:04:05"); !strings.Contains(logsHeaderText(m), want) {
		t.Fatalf("header must say %q, got %q", want, logsHeaderText(m))
	}
	// The stamp column counts when scrolling sideways.
	if got, want := m.logMaxWidth(), len(stamp)+1+len("line the API did not stamp"); got != want {
		t.Fatalf("logMaxWidth=%d, want %d", got, want)
	}

	mi, _ = m.Update(runeKey('T'))
	m = asModel(t, mi)
	if strings.Contains(m.vpRaw[screenLogs], stamp) || !strings.Contains(m.statusMsg, "timestamps OFF") {
		t.Fatal("a second 'T' hides the timestamps")
	}
}

// TestLogsPreviousInstance: 'p' reloads the view on the previous terminated
// instance, the header says which instance is shown and why it ended, and
// 'p' again returns to the live one.
func TestLogsPreviousInstance(t *testing.T) {
	m := pressLogs(t, logsStreamModel(t, logsPod("web-1", "OOMKilled", 137)), runeKey('l'))
	m = pressLogs(t, m, runeKey('p'))

	reqs := logRequestsOf(t, m)
	if len(reqs) != 2 || !reqs[1].Previous || reqs[1].Follow {
		t.Fatalf("'p' must ask for the previous instance, unfollowed: %+v", reqs)
	}
	if reqs[1].TailLines == nil || *reqs[1].TailLines != logBufMax {
		t.Fatalf("the previous instance loads as much as the buffer shows: %+v", reqs[1])
	}
	head := logsHeaderText(m)
	for _, want := range []string{"instance:[previous ▾]", "OOMKilled (exit 137), ended ", "1 lines", "ended"} {
		if !strings.Contains(head, want) {
			t.Errorf("header must show %q, got %q", want, head)
		}
	}
	if got := xansi.Strip(m.vpRaw[screenLogs]); got != "fake logs" {
		t.Fatalf("the previous instance's lines must be shown, got %q", got)
	}

	m = pressLogs(t, m, runeKey('p'))
	reqs = logRequestsOf(t, m)
	if len(reqs) != 3 || reqs[2].Previous || !reqs[2].Follow {
		t.Fatalf("a second 'p' returns to the live instance: %+v", reqs[len(reqs)-1])
	}
	if !strings.Contains(logsHeaderText(m), "instance:[current ▾]") {
		t.Fatalf("header=%q", logsHeaderText(m))
	}
}

// TestLogsNoPreviousInstanceIsExplicit: a container that never terminated
// has no previous instance — the view says so instead of staying blank.
func TestLogsNoPreviousInstanceIsExplicit(t *testing.T) {
	m := pressLogs(t, logsStreamModel(t, logsPod("web-1", "", 0)), runeKey('l'))
	m = pressLogs(t, m, runeKey('p'))

	body := xansi.Strip(m.logsView.View())
	if !strings.Contains(body, "no previous instance: Pod/web-1 has no terminated instance to read") {
		t.Fatalf("the empty state must explain itself, got:\n%s", body)
	}
	if strings.Contains(body, "fake logs") || len(m.logBuf) != 0 {
		t.Fatal("the live instance's lines must not be passed off as the previous one's")
	}
	if head := logsHeaderText(m); !strings.Contains(head, "instance:[previous ▾]") || !strings.Contains(head, "no previous instance") {
		t.Fatalf("header=%q", head)
	}
	if reqs := logRequestsOf(t, m); len(reqs) != 1 {
		t.Fatalf("no log request for an instance that does not exist, got %d requests", len(reqs))
	}
}

// TestLogsMergedPreviousNamesEveryPod: in a workload's merged view each pod
// answers for itself — previous logs where an instance exists, the others
// named as having none.
func TestLogsMergedPreviousNamesEveryPod(t *testing.T) {
	m := logsWorkloadModel(t, logsPod("web-1", "Error", 1), logsPod("web-2", "", 0), logsPod("web-3", "", 0))
	m = pressLogs(t, m, runeKey('l'))
	if reqs := logRequestsOf(t, m); len(reqs) != 3 || *reqs[0].TailLines != logTailMerged {
		t.Fatalf("the merged tail reads every pod, %d lines each: %+v", logTailMerged, reqs)
	}
	m = pressLogs(t, m, runeKey('p'))

	body := strings.Split(xansi.Strip(m.vpRaw[screenLogs]), "\n")
	has := func(prefix string) bool {
		for _, l := range body {
			if strings.HasPrefix(l, prefix) {
				return true
			}
		}
		return false
	}
	for _, want := range []string{
		"[web-1] (previous instance: Error (exit 1), ended ",
		"[web-1] fake logs",
		"[web-2] (no previous instance)",
		"[web-3] (no previous instance)",
	} {
		if !has(want) {
			t.Errorf("merged previous view must contain %q, got:\n%s", want, strings.Join(body, "\n"))
		}
	}
	if len(body) != 4 {
		t.Fatalf("one note per pod and web-1's line expected, got %d lines", len(body))
	}
	head := logsHeaderText(m)
	for _, want := range []string{"instance:[previous ▾]", "Deployment/web", "1 of 3 pods have a previous instance", "1 lines"} {
		if !strings.Contains(head, want) {
			t.Errorf("header must show %q, got %q", want, head)
		}
	}
	// Only web-1 was asked for logs, with the merged view's larger backlog.
	reqs := logRequestsOf(t, m)
	if len(reqs) != 4 || !reqs[3].Previous || *reqs[3].TailLines != logTailMergedWindow {
		t.Fatalf("one previous request (web-1) expected: %+v", reqs[len(reqs)-1])
	}
}

// TestLogsWindowCyclesAndReloads: 't' cycles 5m/15m/1h/all, each step
// reloading the stream from that point; the header shows the active window.
func TestLogsWindowCyclesAndReloads(t *testing.T) {
	m := pressLogs(t, logsStreamModel(t, logsPod("web-1", "", 0)), runeKey('l'))
	m.logBuf = append(m.logBuf, "left over from the unbounded stream")

	steps := []struct {
		label string
		since int64
	}{{"5m", 300}, {"15m", 900}, {"1h", 3600}, {"all", 0}}
	for i, step := range steps {
		m = pressLogs(t, m, runeKey('t'))
		reqs := logRequestsOf(t, m)
		if len(reqs) != i+2 {
			t.Fatalf("%s: 't' must reload the stream, %d requests", step.label, len(reqs))
		}
		o := reqs[len(reqs)-1]
		switch {
		case step.since == 0 && (o.SinceSeconds != nil || *o.TailLines != logTailPod):
			t.Fatalf("all: no time bound, last %d lines: %+v", logTailPod, o)
		case step.since != 0 && (o.SinceSeconds == nil || *o.SinceSeconds != step.since || *o.TailLines != logBufMax):
			t.Fatalf("%s: sinceSeconds=%d and a full buffer expected: %+v", step.label, step.since, o)
		}
		if !o.Follow || !o.Timestamps {
			t.Fatalf("%s: a window still follows, with timestamps: %+v", step.label, o)
		}
		if head := logsHeaderText(m); !strings.Contains(head, "window:["+step.label+" ▾]") {
			t.Fatalf("header must show the window %s, got %q", step.label, head)
		}
		if !strings.Contains(m.statusMsg, "time window: "+step.label) {
			t.Fatalf("status=%q", m.statusMsg)
		}
		if len(m.logBuf) != 1 || m.logBuf[0] != "fake logs" {
			t.Fatalf("%s: the buffer must hold the reloaded stream only: %v", step.label, m.logBuf)
		}
	}
}

// TestLogsEmptyStatesExplainThemselves: an empty log view says why.
func TestLogsEmptyStatesExplainThemselves(t *testing.T) {
	m := logsModel(t)
	if got := m.logsEmptyNote(); got != "waiting for logs…" {
		t.Fatalf("live stream, nothing yet: %q", got)
	}
	m.logx.window = 5 * time.Minute
	if got := m.logsEmptyNote(); !strings.Contains(got, "nothing in the last 5m so far") || !strings.Contains(got, "'t'") {
		t.Fatalf("open stream, empty window: %q", got)
	}
	m.logx.ended = true
	if got := m.logsEmptyNote(); got != "nothing in the last 5m — 't' widens the window" {
		t.Fatalf("ended stream, empty window: %q", got)
	}
	m.logx.window = 0
	if got := m.logsEmptyNote(); !strings.Contains(got, "the stream has ended") {
		t.Fatalf("ended stream: %q", got)
	}
	// The note is what the viewport shows.
	m.renderLogs()
	if !strings.Contains(xansi.Strip(m.logsView.View()), "the stream has ended") {
		t.Fatal("the note must be rendered")
	}
}

// TestLogsOpenResetsInstanceAndWindow: opening logs always starts on the
// current instance without a time window; the timestamps stay as they were
// (a display preference, like the wrap).
func TestLogsOpenResetsInstanceAndWindow(t *testing.T) {
	m := pressLogs(t, logsStreamModel(t, logsPod("web-1", "Error", 1)), runeKey('l'))
	m = pressLogs(t, m, runeKey('p'))
	m = pressLogs(t, m, runeKey('t'))
	m = pressLogs(t, m, runeKey('T'))
	if !m.logx.previous || m.logx.window == 0 || !m.logx.stamps {
		t.Fatalf("precondition: previous=%v window=%v stamps=%v", m.logx.previous, m.logx.window, m.logx.stamps)
	}
	m = pressLogs(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.screen != screenList {
		t.Fatalf("Esc must return to the list, screen=%d", m.screen)
	}
	m = pressLogs(t, m, runeKey('l'))
	if m.logx.previous || m.logx.window != 0 || !m.logx.stamps {
		t.Fatalf("reopening: previous=%v window=%v stamps=%v", m.logx.previous, m.logx.window, m.logx.stamps)
	}
	reqs := logRequestsOf(t, m)
	if o := reqs[len(reqs)-1]; o.Previous || o.SinceSeconds != nil {
		t.Fatalf("the reopened stream must be the plain live tail: %+v", o)
	}
}

// TestLogsStaleBatchIsDropped: lines read from a stream that was replaced
// meanwhile never land in the new buffer, and their reader stops.
func TestLogsStaleBatchIsDropped(t *testing.T) {
	m := pressLogs(t, logsStreamModel(t, logsPod("web-1", "", 0)), runeKey('l'))
	stale := m.logx.gen
	m = pressLogs(t, m, runeKey('t'))
	if m.logx.gen == stale {
		t.Fatal("a reload must start a new generation")
	}
	before := len(m.logBuf)
	mi, cmd := m.Update(logBatchMsg{gen: stale, lines: []kube.LogLine{{Text: "from the old stream"}}})
	m = asModel(t, mi)
	if len(m.logBuf) != before || cmd != nil {
		t.Fatalf("a stale batch must be ignored: buf=%v cmd=%v", m.logBuf, cmd != nil)
	}
}

// TestLogsBatchReader: lines that arrive together are delivered — and
// rendered — together.
func TestLogsBatchReader(t *testing.T) {
	m := logsModel(t)
	ch := make(chan kube.LogLine, 4)
	for _, text := range []string{"one", "two", "three"} {
		ch <- kube.LogLine{Text: text}
	}
	ch <- kube.LogLine{Done: true}
	m.logCh = ch
	msg, ok := m.nextLogLine()().(logBatchMsg)
	if !ok || len(msg.lines) != 4 || !msg.lines[3].Done || msg.gen != m.logx.gen {
		t.Fatalf("one batch of 3 lines + Done expected, got %+v", msg)
	}
	mi, cmd := m.Update(msg)
	m = asModel(t, mi)
	if cmd != nil || !m.logx.ended {
		t.Fatal("Done ends the reading")
	}
	if got := xansi.Strip(m.vpRaw[screenLogs]); got != "one\ntwo\nthree" {
		t.Fatalf("got %q", got)
	}
	// A closed channel reads as the end of the stream.
	closed := make(chan kube.LogLine)
	close(closed)
	m.logCh = closed
	if msg := m.nextLogLine()().(logBatchMsg); len(msg.lines) != 1 || !msg.lines[0].Done {
		t.Fatalf("closed channel: %+v", msg)
	}
}

// TestLogsSeverityColors: a line that declares a level gets the theme's
// style on its text only; the text itself never changes, so it reads the
// same without color.
func TestLogsSeverityColors(t *testing.T) {
	m := logsModel(t)
	texts := []string{
		`{"level":"error","msg":"boom"}`,
		"2026-12-03 10:00:00 WARN slow query",
		"2026-12-03 10:00:00 INFO upstream answered ERROR",
		"plain line mentioning an ERROR in its payload",
	}
	var batch []kube.LogLine
	for _, text := range texts {
		batch = append(batch, kube.LogLine{Text: text})
	}
	mi, _ := m.Update(logBatchMsg{gen: m.logx.gen, lines: batch})
	m = asModel(t, mi)

	got := strings.Split(m.vpRaw[screenLogs], "\n")
	want := []string{
		m.theme.Error.Render(texts[0]),
		m.theme.Warning.Render(texts[1]),
		texts[2],
		texts[3],
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d: got %q, want %q", i, got[i], want[i])
		}
	}
	if !strings.Contains(got[0], "\x1b[") || strings.Contains(got[2], "\x1b[") {
		t.Fatal("precondition: the error line is styled, the info line is not")
	}
	// Readable without color: the displayed text is the line, untouched.
	if plain := xansi.Strip(m.vpRaw[screenLogs]); plain != strings.Join(texts, "\n") {
		t.Fatalf("styling must never alter the text:\n%s", plain)
	}
}

// TestLogsSeverityKeepsThePodPrefix: in a merged view the pod prefix keeps
// its own color, the level colors the text after it, and both survive the
// fold and the sideways shift.
func TestLogsSeverityKeepsThePodPrefix(t *testing.T) {
	m := logsModel(t)
	text := "ERROR " + strings.Repeat("payload ", 40)
	mi, _ := m.Update(logBatchMsg{gen: m.logx.gen, lines: []kube.LogLine{{Pod: "web-1", Text: text}}})
	m = asModel(t, mi)

	prefix := theme.PodPrefix("web-1").Render("[web-1]")
	if want := prefix + " " + m.theme.Error.Render(text); m.vpRaw[screenLogs] != want {
		t.Fatalf("prefix and text must be styled apart:\n got %q\nwant %q", m.vpRaw[screenLogs], want)
	}

	// Folded: every fragment carries the error style and closes it.
	mi, _ = m.Update(runeKey('w'))
	m = asModel(t, mi)
	open := strings.TrimSuffix(m.theme.Error.Render("x"), "x\x1b[m")
	if open == "" || !strings.HasPrefix(open, "\x1b[") {
		t.Fatalf("precondition: could not isolate the error style's opening sequence: %q", m.theme.Error.Render("x"))
	}
	parts := strings.Split(m.vpRaw[screenLogs], "\n")
	if len(parts) < 3 {
		t.Fatalf("a ~330-cell line must fold, got %d fragments", len(parts))
	}
	for i, p := range parts {
		if !strings.Contains(p, open) {
			t.Errorf("fragment %d lost the error style: %q", i, p)
		}
		if !strings.HasSuffix(p, "\x1b[m") {
			t.Errorf("fragment %d leaves its style open: %q", i, p)
		}
		if i > 0 && !strings.HasPrefix(p, open) {
			t.Errorf("fragment %d must reopen the style: %q", i, p)
		}
		if w := xansi.StringWidth(p); w > m.width {
			t.Errorf("fragment %d exceeds the terminal (%d > %d)", i, w, m.width)
		}
	}
	if !strings.HasPrefix(parts[0], prefix) {
		t.Fatalf("the pod prefix must open the first fragment: %q", parts[0])
	}
	if n := strings.Count(xansi.Strip(m.vpRaw[screenLogs]), "payload"); n != 40 {
		t.Fatalf("folding must not drop content, %d/40 words left", n)
	}

	// Shifted sideways past the prefix: the text keeps its color.
	mi, _ = m.Update(runeKey('w'))
	m = asModel(t, mi)
	mi, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	m = asModel(t, mi)
	shifted := m.vpRaw[screenLogs]
	if strings.Contains(xansi.Strip(shifted), "[web-1]") || !strings.Contains(shifted, open) || !strings.HasSuffix(shifted, "\x1b[m") {
		t.Fatalf("the shifted line must stay styled and closed: %q", shifted)
	}
}

// TestLogsSeverityLeavesColoredLinesAlone: a line the application colored
// itself is displayed as it came.
func TestLogsSeverityLeavesColoredLinesAlone(t *testing.T) {
	m := logsModel(t)
	colored := "\x1b[31mERROR\x1b[0m already colored by the app"
	mi, _ := m.Update(logBatchMsg{gen: m.logx.gen, lines: []kube.LogLine{{Text: colored}}})
	m = asModel(t, mi)
	if m.vpRaw[screenLogs] != colored {
		t.Fatalf("got %q", m.vpRaw[screenLogs])
	}
}

// TestReopenSGR: a fold never leaves a style open on one fragment or
// missing on the next.
func TestReopenSGR(t *testing.T) {
	got := reopenSGR([]string{"\x1b[31mred one", "red two\x1b[m plain", "plain"})
	want := []string{"\x1b[31mred one\x1b[m", "\x1b[31mred two\x1b[m plain", "plain"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("fragment %d: got %q, want %q", i, got[i], want[i])
		}
	}
	// A single fragment is returned as is.
	if one := reopenSGR([]string{"\x1b[31mopen"}); one[0] != "\x1b[31mopen" {
		t.Fatalf("got %q", one[0])
	}
}

// TestLogsSaveToFile: ctrl+s writes the buffer as displayed — timestamps,
// pod prefixes, separators — without ANSI and without the fold, to a file
// named after the namespace, the object and the time.
func TestLogsSaveToFile(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	m := pressLogs(t, logsStreamModel(t, logsPod("web-1", "", 0)), runeKey('l'))
	m.logx.target.container = "app"
	at := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	long := "ERROR " + strings.Repeat("word ", 60)
	m.logBuf = nil
	mi, _ := m.Update(logBatchMsg{gen: m.logx.gen, lines: []kube.LogLine{
		{Text: long, Time: at},
		{Pod: "web-2", Text: "from another pod", Time: at.Add(time.Second)},
	}})
	m = asModel(t, mi)
	for _, k := range []tea.KeyPressMsg{runeKey('M'), runeKey('T'), runeKey('w')} {
		mi, _ = m.Update(k)
		m = asModel(t, mi)
	}

	mi, cmd := m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	m = asModel(t, mi)
	if cmd != nil {
		t.Fatal("saving is synchronous")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.log"))
	if len(files) != 1 {
		t.Fatalf("one file expected in the current directory, got %v (err=%q)", files, m.errMsg)
	}
	name := filepath.Base(files[0])
	if !strings.HasPrefix(name, "demo_web-1_app_") || len(name) != len("demo_web-1_app_20261203-100000.log") {
		t.Fatalf("the file is named after namespace, object and time, got %q", name)
	}
	if !strings.Contains(m.statusMsg, "saved 2 lines to ./"+name) {
		t.Fatalf("the status line must show the path, got %q", m.statusMsg)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	if strings.Contains(content, "\x1b") || strings.Contains(content, logSepPrefix) {
		t.Fatalf("the file must hold no ANSI and no sentinel:\n%q", content)
	}
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("2 lines + 1 separator expected (never folded), got %d:\n%s", len(lines), content)
	}
	if want := at.Local().Format(logStampLayout) + " " + long; lines[0] != want {
		t.Fatalf("line 1: got %q, want %q", lines[0], want)
	}
	if want := at.Add(time.Second).Local().Format(logStampLayout) + " [web-2] from another pod"; lines[1] != want {
		t.Fatalf("line 2: got %q, want %q", lines[1], want)
	}
	if !strings.HasPrefix(lines[2], " ── ") || len([]rune(lines[2])) != logSaveRuleWidth {
		t.Fatalf("the separator must be saved as a rule: %q", lines[2])
	}
	if info, err := os.Stat(files[0]); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("logs can hold sensitive data: the file must be private, got %v", info.Mode().Perm())
	}
}

// TestLogsSaveFailureAndEmptyBuffer: a write failure is an explicit error,
// and an empty buffer writes nothing.
func TestLogsSaveFailureAndEmptyBuffer(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	m := logsModel(t)
	mi, _ := m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	m = asModel(t, mi)
	if !strings.Contains(m.statusMsg, "nothing to save") {
		t.Fatalf("status=%q", m.statusMsg)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 0 {
		t.Fatalf("an empty buffer must write nothing, got %v", files)
	}

	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	m = logsModel(t, "a line")
	mi, _ = m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	m = asModel(t, mi)
	if !strings.Contains(m.errMsg, "logs NOT saved") || strings.Contains(m.statusMsg, "saved") {
		t.Fatalf("a write failure must be explicit: err=%q status=%q", m.errMsg, m.statusMsg)
	}
}

// TestLogFileNaming: names are safe on every platform and a save never
// overwrites an earlier one.
func TestLogFileNaming(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 15, 0, 0, time.Local)
	cases := []struct {
		target logTarget
		want   string
	}{
		{logTarget{namespace: "demo", pod: "web-1"}, "demo_web-1_20261203-101500.log"},
		{logTarget{namespace: "demo", pod: "web-1", container: "app"}, "demo_web-1_app_20261203-101500.log"},
		{logTarget{namespace: "demo", selector: "app=web", kind: "Deployment", name: "web"}, "demo_deployment-web_20261203-101500.log"},
		{logTarget{namespace: "a/b", pod: "../etc"}, "a-b_etc_20261203-101500.log"},
		{logTarget{}, "logs_20261203-101500.log"},
	}
	for _, c := range cases {
		if got := logFileName(c.target, now); got != c.want {
			t.Errorf("logFileName(%+v) = %q, want %q", c.target, got, c.want)
		}
	}

	dir := t.TempDir()
	first, err := writeLogFile(dir, "x.log", "one\n")
	if err != nil || first != "x.log" {
		t.Fatalf("first save: %q %v", first, err)
	}
	second, err := writeLogFile(dir, "x.log", "two\n")
	if err != nil || second != "x-2.log" {
		t.Fatalf("a second save must get its own name: %q %v", second, err)
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "x.log")); string(raw) != "one\n" {
		t.Fatalf("the first file was overwritten: %q", raw)
	}
}

// TestLogsHeaderGeometry: the chip line takes exactly one row of the body,
// never wraps, and its chips act like their keys when clicked.
func TestLogsHeaderGeometry(t *testing.T) {
	m := pressLogs(t, logsStreamModel(t, logsPod("web-1", "", 0)), runeKey('l'))
	for _, width := range []int{120, 60, 30} {
		mi, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
		m = asModel(t, mi)
		body := m.bodyView(screenLogs)
		if h := lipgloss.Height(body); h != m.bodyH {
			t.Fatalf("width %d: the logs body is %d rows, the layout gives it %d", width, h, m.bodyH)
		}
		if w := lipgloss.Width(strings.Split(body, "\n")[0]); w > width {
			t.Fatalf("width %d: the chip line is %d cells wide", width, w)
		}
		// The chip line is taken from the viewport, not added to the frame:
		// the logs frame is as tall as the list's.
		list := m
		list.screen = screenList
		if got, want := lipgloss.Height(m.View().Content), lipgloss.Height(list.View().Content); got != want {
			t.Fatalf("width %d: the logs frame is %d rows, the list frame %d", width, got, want)
		}
	}
	mi, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m = asModel(t, mi)

	_, zones := m.logsHeaderLine()
	if len(zones) != 3 {
		t.Fatalf("three chips expected, got %d", len(zones))
	}
	byKey := map[string]clickZone{}
	for _, z := range zones {
		byKey[z.key] = z
	}
	// The ts chip, on the first body row (y0 header, y1 rule).
	mi, _ = m.Update(click(byKey["T"].x0, viewportTopY))
	m = asModel(t, mi)
	if !m.logx.stamps {
		t.Fatal("clicking the ts chip must toggle the timestamps")
	}
	// The window chip reloads the stream like 't'.
	mi, cmd := m.Update(click(byKey["t"].x1-1, viewportTopY))
	m = pumpLogs(t, asModel(t, mi), cmd)
	if m.logx.window != 5*time.Minute {
		t.Fatalf("clicking the window chip must cycle it, got %v", m.logx.window)
	}
	// The instance chip switches like 'p'.
	mi, cmd = m.Update(click(byKey["p"].x0, viewportTopY))
	m = pumpLogs(t, asModel(t, mi), cmd)
	if !m.logx.previous {
		t.Fatal("clicking the instance chip must switch the instance")
	}
	// A click below the chip line, or between two chips, does nothing (the
	// chips moved: their labels changed).
	_, zones = m.logsHeaderLine()
	gen := m.logx.gen
	mi, _ = m.Update(click(zones[0].x0, viewportTopY+1))
	m = asModel(t, mi)
	mi, _ = m.Update(click(zones[0].x1, viewportTopY))
	m = asModel(t, mi)
	if m.logx.gen != gen {
		t.Fatal("only the chips are clickable")
	}
}

// TestLogsFooterFitsAndSaves: the logs footer shows its shortcuts whole on a
// 120-column terminal, and clicking the save label saves like ctrl+s.
func TestLogsFooterFitsAndSaves(t *testing.T) {
	t.Chdir(t.TempDir())
	m := pressLogs(t, logsStreamModel(t, logsPod("web-1", "", 0)), runeKey('l'))
	line, zones := m.footerShort(m.screenKeymap())
	if w := lipgloss.Width(line); w > m.width {
		t.Fatalf("the logs footer is %d cells wide on a %d-column terminal", w, m.width)
	}
	var save *clickZone
	for i, z := range zones {
		if z.key == "ctrl+s" {
			save = &zones[i]
		}
	}
	if save == nil {
		t.Fatalf("the footer must offer ctrl+s, zones=%+v", zones)
	}
	mi, _ := m.Update(click(save.x0, m.bodyH+4))
	m = asModel(t, mi)
	if !strings.Contains(m.statusMsg, "saved 1 lines to ./demo_web-1_") {
		t.Fatalf("clicking the label must save, status=%q err=%q", m.statusMsg, m.errMsg)
	}
}

// TestLogsKeymapShowsTheNewKeys: the footer and the '?' overlay of the logs
// screen list the FR-042 keys.
func TestLogsKeymapShowsTheNewKeys(t *testing.T) {
	m := logsModel(t)
	km := m.screenKeymap()
	var full []string
	for _, group := range km.FullHelp() {
		for _, b := range group {
			full = append(full, b.Help().Key+" "+b.Help().Desc)
		}
	}
	all := strings.Join(full, "\n")
	for _, want := range []string{"p previous instance", "t time window", "T timestamps", "ctrl+s save logs"} {
		if !strings.Contains(all, want) {
			t.Errorf("the help overlay of the logs screen must list %q", want)
		}
	}
	// What was there stays reachable.
	for _, want := range []string{"w wrap long lines", "ctrl+l clear logs", "M insert separator", "space pause/resume", "/ filter"} {
		if !strings.Contains(all, want) {
			t.Errorf("the help overlay lost %q", want)
		}
	}
}

// TestLogsKeysInVimMode: with --vim the logs open on 'L', and 'p', 't' and
// 'T' keep their meaning there (no motion sits on them); the help overlay of
// the vim keymap lists them too.
func TestLogsKeysInVimMode(t *testing.T) {
	m := logsStreamModel(t, logsPod("web-1", "OOMKilled", 137))
	WithVim(true)(&m)
	m = pressLogs(t, m, runeKey('L'))
	if m.screen != screenLogs {
		t.Fatalf("'L' must open the logs in vim mode, screen=%d", m.screen)
	}
	m = pressLogs(t, m, runeKey('p'))
	if !m.logx.previous {
		t.Fatal("'p' must show the previous instance in vim mode")
	}
	m = pressLogs(t, m, runeKey('t'))
	if m.logx.window != logWindows[0] {
		t.Fatalf("'t' must move to the first time window in vim mode, got %v", m.logx.window)
	}
	m = pressLogs(t, m, runeKey('T'))
	if !m.logx.stamps {
		t.Fatal("'T' must show the timestamps in vim mode")
	}
	var full []string
	for _, group := range m.screenKeymap().FullHelp() {
		if len(group) > helpRows {
			t.Fatalf("a help column of %d rows does not fit the overlay (%d)", len(group), helpRows)
		}
		for _, b := range group {
			full = append(full, b.Help().Key+" "+b.Help().Desc)
		}
	}
	all := strings.Join(full, "\n")
	for _, want := range []string{"p previous instance", "t time window", "T timestamps", "ctrl+s save logs"} {
		if !strings.Contains(all, want) {
			t.Errorf("the vim help overlay of the logs screen must list %q", want)
		}
	}
}

// TestLogsBufferOverflowIsVisible: when the buffer drops its oldest lines
// the header says so, and line metadata stays aligned with the lines.
func TestLogsBufferOverflowIsVisible(t *testing.T) {
	m := logsModel(t)
	at := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	batch := make([]kube.LogLine, 0, logBufMax+10)
	for i := range logBufMax + 10 {
		text := "INFO line"
		if i == logBufMax+9 {
			text = "ERROR last line"
		}
		batch = append(batch, kube.LogLine{Text: text, Time: at.Add(time.Duration(i) * time.Second)})
	}
	mi, _ := m.Update(logBatchMsg{gen: m.logx.gen, lines: batch})
	m = asModel(t, mi)
	if len(m.logBuf) != logBufMax || len(m.logx.meta) != logBufMax {
		t.Fatalf("buffer=%d meta=%d, want %d each", len(m.logBuf), len(m.logx.meta), logBufMax)
	}
	last := logBufMax - 1
	if m.logx.meta[last].level != model.LogLevelError || m.logBuf[last] != "ERROR last line" {
		t.Fatal("metadata must stay aligned with its line after the trim")
	}
	mi, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	m = asModel(t, mi)
	head := logsHeaderText(m)
	if !strings.Contains(head, "5000 lines, oldest dropped") {
		t.Fatalf("header must say lines were dropped, got %q", head)
	}
	if want := "since " + at.Add(10*time.Second).Local().Format("15:04:05"); !strings.Contains(head, want) {
		t.Fatalf("header must date the oldest line still loaded (%s), got %q", want, head)
	}
	// Clearing empties both and forgets the overflow.
	mi, _ = m.Update(tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	m = asModel(t, mi)
	if len(m.logx.meta) != 0 || m.logx.trimmed {
		t.Fatal("ctrl+l must clear the metadata with the buffer")
	}
}

// TestLogsWindowLoadScaleGuard: a full buffer arriving in batches — a time
// window on a chatty pod — renders once per batch, not once per line.
func TestLogsWindowLoadScaleGuard(t *testing.T) {
	m := logsModel(t)
	m.logx.stamps = true
	at := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	texts := []string{
		`{"level":"info","msg":"request served","status":200,"path":"/api/v1/conversations"}`,
		"2026-12-03 10:00:00,123 WARN  [worker-1] c.i.Service - slow query took 1200 ms",
		`time=2026-12-03T10:00:00Z level=error msg="upstream timed out" attempt=3`,
		"plain line without any level, long enough to look like a real one in a container log",
	}
	start := time.Now()
	n := 0
	for range logBufMax / logBatchMax {
		batch := make([]kube.LogLine, 0, logBatchMax)
		for range logBatchMax {
			batch = append(batch, kube.LogLine{Pod: "web-1", Text: texts[n%len(texts)], Time: at.Add(time.Duration(n) * time.Millisecond)})
			n++
		}
		mi, _ := m.Update(logBatchMsg{gen: m.logx.gen, lines: batch})
		m = asModel(t, mi)
	}
	elapsed := time.Since(start)
	if len(m.logBuf) != logBufMax || m.logx.lines != logBufMax {
		t.Fatalf("buffer=%d lines=%d, want %d", len(m.logBuf), m.logx.lines, logBufMax)
	}
	t.Logf("%d lines in batches of %d: %s", logBufMax, logBatchMax, elapsed)
	if elapsed > 3*time.Second {
		t.Fatalf("loading a full buffer took %s (budget 3s)", elapsed)
	}
}
