package ui

// Copy palette contract (FR-041): 'Y' opens one palette whose entries follow
// the screen; what leaves is what the screen shows (filter, sort, marks,
// masked Secret values); nothing leaves truncated; nothing asks to confirm.

import (
	"encoding/csv"
	"fmt"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"

	"github.com/iadvize/idz-k8s/internal/clip"
	"github.com/iadvize/idz-k8s/internal/config"
	"github.com/iadvize/idz-k8s/internal/kube"
	"github.com/iadvize/idz-k8s/internal/model"
)

// recordClipboard swaps the OSC 52 transport for a recorder.
func recordClipboard(m Model) (Model, *[]string) {
	got := &[]string{}
	m.cp.write = func(s string) tea.Cmd {
		return func() tea.Msg { *got = append(*got, s); return nil }
	}
	return m, got
}

// copyIDs lists the entry ids of the open copy palette.
func copyIDs(m Model) []string {
	ids := make([]string, len(m.cp.entries))
	for i, e := range m.cp.entries {
		ids[i] = e.id
	}
	return ids
}

// copyPick opens the palette, selects the entry with that id and runs the
// clipboard command, like 'Y' → move → Enter.
func copyPick(t *testing.T, m Model, id string) Model {
	t.Helper()
	m = pressRune(t, m, 'Y')
	if m.screen != screenPicker || m.pickerKind != pickCopy {
		t.Fatalf("'Y' must open the copy palette (screen=%v kind=%v, status=%q)", m.screen, m.pickerKind, m.statusMsg)
	}
	found := false
	for i, row := range m.pickerWin.rows {
		if strings.HasPrefix(row[0], id+" ") {
			m.pickerWin.cursor, found = i, true
			break
		}
	}
	if !found {
		t.Fatalf("no %q entry in the copy palette: %v", id, copyIDs(m))
	}
	mi, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd != nil {
		cmd()
	}
	return asModel(t, mi)
}

func last(t *testing.T, got *[]string) string {
	t.Helper()
	if len(*got) == 0 {
		t.Fatal("nothing reached the clipboard")
	}
	return (*got)[len(*got)-1]
}

func copyListModel(t *testing.T) Model {
	t.Helper()
	m := New(&kube.Client{Namespace: "demo"}, config.Defaults(), "", WithInitialType(deploymentsType))
	m.width, m.height = 160, 30
	m.layout()
	for _, d := range []struct {
		name     string
		replicas int64
	}{{"back", 3}, {"front", 1}, {"worker", 10}} {
		m.objects = append(m.objects, model.ResourceObject{Type: deploymentsType, Namespace: "demo",
			Name: d.name, Raw: fakeDeployment("demo", d.name, d.replicas)})
	}
	m.applyRows()
	return m
}

// column returns one column of a CSV export by header.
func column(t *testing.T, payload, header string) []string {
	t.Helper()
	recs, err := csv.NewReader(strings.NewReader(payload)).ReadAll()
	if err != nil || len(recs) == 0 {
		t.Fatalf("not CSV: %v\n%s", err, payload)
	}
	for i, h := range recs[0] {
		if h == header {
			out := []string{}
			for _, r := range recs[1:] {
				out = append(out, r[i])
			}
			return out
		}
	}
	t.Fatalf("no %q column in %v", header, recs[0])
	return nil
}

func TestCopyPaletteOnList(t *testing.T) {
	m, got := recordClipboard(copyListModel(t))
	m = pressRune(t, m, 'Y')
	if m.screen != screenPicker || m.pickerKind != pickCopy {
		t.Fatalf("'Y' must open the copy palette (screen=%v kind=%v)", m.screen, m.pickerKind)
	}
	if want := "name ns/name yaml kubectl markdown csv tsv"; strings.Join(copyIDs(m), " ") != want {
		t.Fatalf("entries = %v, want %s", copyIDs(m), want)
	}
	if label := m.pickerLabel(); label != "copy — Deployment/back" {
		t.Errorf("palette title = %q", label)
	}
	// Esc closes it: back on the list, nothing copied.
	m = send(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.screen != screenList || len(*got) != 0 {
		t.Fatalf("Esc must close the palette without copying (screen=%v, copied=%v)", m.screen, *got)
	}

	m = copyPick(t, m, "name")
	if last(t, got) != "back" || m.statusMsg != "✓ copied name back" {
		t.Errorf("name: copied %q, status %q", last(t, got), m.statusMsg)
	}
	// Copying is not a mutation: straight back to the list, no confirmation.
	if m.screen != screenList || m.confirming || m.promptKind != promptNone {
		t.Fatalf("copy must not ask anything (screen=%v confirming=%v)", m.screen, m.confirming)
	}
	m = copyPick(t, m, "ns/name")
	if last(t, got) != "demo/back" {
		t.Errorf("ns/name: copied %q", last(t, got))
	}
	// The fake client has no kubeconfig context: the flag is left out rather
	// than invented (clip's own tests cover the --context form).
	m = copyPick(t, m, "kubectl")
	if want := "kubectl -n demo get deployments.apps back -o yaml"; last(t, got) != want || m.statusMsg != "✓ copied "+want {
		t.Errorf("kubectl: copied %q, status %q", last(t, got), m.statusMsg)
	}
	m = copyPick(t, m, "yaml")
	y := last(t, got)
	if !strings.Contains(y, "kind: Deployment") || !strings.Contains(y, "replicas: 3") || strings.Contains(y, "\x1b") {
		t.Errorf("yaml payload:\n%s", y)
	}
	if !strings.HasPrefix(m.statusMsg, "✓ copied YAML of Deployment/back · ") {
		t.Errorf("status must say what and how much: %q", m.statusMsg)
	}
}

// TestCopyTableIsTheTableOnScreen: visible columns in their order, filter
// and sort applied, only the marked rows when some are marked.
func TestCopyTableIsTheTableOnScreen(t *testing.T) {
	m, got := recordClipboard(copyListModel(t))

	m = copyPick(t, m, "csv")
	var titles []string
	for _, c := range m.columnsForType() {
		titles = append(titles, c.title)
	}
	header := strings.SplitN(last(t, got), "\n", 2)[0]
	if header != strings.Join(titles, ",") {
		t.Fatalf("header %q, want the visible columns %v", header, titles)
	}
	if names := column(t, last(t, got), "NAME"); strings.Join(names, " ") != "back front worker" {
		t.Fatalf("rows = %v", names)
	}
	if m.statusMsg != "✓ copied 3 rows as CSV · "+clip.Size(len(last(t, got))) {
		t.Errorf("status = %q", m.statusMsg)
	}

	// A column arrangement chosen with 'C' is the export's arrangement.
	m.cfg.ViewPrefs = map[string]config.ViewPref{m.curType.Key(): {Columns: []string{"AGE", "NAME"}}}
	m.applyRows()
	m = copyPick(t, m, "tsv")
	if header := strings.SplitN(last(t, got), "\n", 2)[0]; !strings.HasPrefix(header, "AGE\tNAME") {
		t.Fatalf("the export must follow the user's column order, got header %q", header)
	}
	m.cfg.ViewPrefs = nil

	// Sort descending on NAME, then filter.
	for i, c := range m.columnsForType() {
		if c.title == "NAME" {
			m.sortCol, m.sortAsc = i+1, false
		}
	}
	m.applyRows()
	m = copyPick(t, m, "csv")
	if names := column(t, last(t, got), "NAME"); strings.Join(names, " ") != "worker front back" {
		t.Fatalf("the export must follow the sort, got %v", names)
	}
	m.filter.SetValue("front")
	m.applyRows()
	m = copyPick(t, m, "markdown")
	md := last(t, got)
	if strings.Count(md, "\n") != 3 || !strings.Contains(md, "| front |") || strings.Contains(md, "worker") {
		t.Fatalf("the export must follow the filter:\n%s", md)
	}
	if !strings.HasPrefix(m.statusMsg, "✓ copied 1 row as Markdown") {
		t.Errorf("status = %q", m.statusMsg)
	}

	// Marks: only the marked rows go, and their names are one entry away.
	m.filter.SetValue("")
	for _, o := range m.objects {
		if o.Name != "front" {
			m.marked[o.Namespace+"/"+o.Name] = o
		}
	}
	m.applyRows()
	m = copyPick(t, m, "csv")
	if names := column(t, last(t, got), "NAME"); strings.Join(names, " ") != "worker back" {
		t.Fatalf("only the marked rows must be exported, got %v", names)
	}
	if !strings.HasPrefix(m.statusMsg, "✓ copied 2 marked rows as CSV") {
		t.Errorf("status = %q", m.statusMsg)
	}
	m = copyPick(t, m, "marked")
	if last(t, got) != "demo/worker\ndemo/back\n" {
		t.Errorf("marked names = %q", last(t, got))
	}
	// A mark hidden by the filter does not empty the export: it follows
	// what is visible.
	m.filter.SetValue("front")
	m.applyRows()
	m = copyPick(t, m, "csv")
	if names := column(t, last(t, got), "NAME"); strings.Join(names, " ") != "front" {
		t.Fatalf("with no marked row on screen the visible rows go, got %v", names)
	}
}

const secretB64, secretClear = "c3VwZXItc2VjcmV0", "super-secret"

func secretModel(t *testing.T) Model {
	t.Helper()
	secrets := model.ResourceType{Version: "v1", Kind: "Secret", Resource: "secrets", Namespaced: true}
	raw := map[string]any{
		"apiVersion": "v1", "kind": "Secret", "type": "Opaque",
		"metadata": map[string]any{"name": "creds", "namespace": "demo"},
		"data":     map[string]any{"password": secretB64},
	}
	cfg := config.Defaults()
	// A custom column pointed at the value: the list itself shows it.
	cfg.ViewPrefs = map[string]config.ViewPref{secrets.Key(): {Columns: []string{"NAME", "field:.data.password"}}}
	m := New(&kube.Client{Namespace: "demo"}, cfg, "", WithInitialType(secrets))
	m.width, m.height = 120, 30
	m.layout()
	m.objects = []model.ResourceObject{{Type: secrets, Namespace: "demo", Name: "creds", Raw: raw}}
	m.applyRows()
	return m
}

// everyPayload builds every entry the palette offers on the current screen.
func everyPayload(t *testing.T, m Model) map[string]string {
	t.Helper()
	entries, _ := m.copyEntries()
	if len(entries) == 0 {
		t.Fatal("the palette offers nothing here")
	}
	out := map[string]string{}
	for _, e := range entries {
		out[e.id], _ = e.build(&m)
	}
	return out
}

// TestMaskedSecretNeverReachesTheClipboard (invariant 3): whatever entry is
// chosen, a Secret's value leaves masked — until 'x' reveals it on that
// screen, and masked again once the screen is left.
func TestMaskedSecretNeverReachesTheClipboard(t *testing.T) {
	m := secretModel(t)
	leaks := func(where string, payloads map[string]string) {
		t.Helper()
		for id, p := range payloads {
			if strings.Contains(p, secretB64) || strings.Contains(p, secretClear) {
				t.Errorf("%s: entry %q carries the Secret's value:\n%s", where, id, p)
			}
		}
	}

	list := everyPayload(t, m)
	leaks("list", list)
	if !strings.Contains(list["yaml"], "password: "+secretMask) || !strings.HasPrefix(list["yaml"], "# secret values masked\n") {
		t.Errorf("the YAML must carry the masked value and say so:\n%s", list["yaml"])
	}
	if !strings.Contains(list["csv"], "creds,"+secretMask) {
		t.Errorf("a column showing the value must be masked in the export:\n%s", list["csv"])
	}

	// The YAML view, masked by default.
	m = pressRune(t, m, 'y')
	if m.screen != screenDetail {
		t.Fatalf("'y' should open the YAML view, screen=%v", m.screen)
	}
	masked := everyPayload(t, m)
	leaks("masked detail", masked)
	if !strings.Contains(masked["content"], "password: "+secretMask) {
		t.Errorf("the content is what the screen shows:\n%s", masked["content"])
	}

	// 'x' reveals on THAT screen: now, and only now, the value may leave.
	m = pressRune(t, m, 'x')
	revealed := everyPayload(t, m)
	for _, id := range []string{"content", "yaml"} {
		if !strings.Contains(revealed[id], "password: "+secretB64) {
			t.Errorf("revealed with 'x': %q must carry what the screen shows:\n%s", id, revealed[id])
		}
	}

	// A describe that replaces the revealed view (Enter on a finding of an
	// analysis view) keeps the reveal flag and shows no value: the copy
	// follows the screen, not the flag.
	next, _ := m.Update(describeRefMsg{obj: m.detailObj})
	described := asModel(t, next)
	if !described.revealSecret || described.screen != screenDetail {
		t.Fatalf("setup: the describe must sit on the detail screen with the flag still on")
	}
	leaks("describe with the reveal flag still on", everyPayload(t, described))
	if _, ok := everyPayload(t, described)["yaml"]; !ok {
		t.Error("the describe of a Secret still offers its (masked) YAML")
	}

	// Back on the list the reveal is over.
	m = send(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.screen != screenList {
		t.Fatalf("Esc should return to the list, screen=%v", m.screen)
	}
	leaks("list after a reveal", everyPayload(t, m))

	// A reveal flag left on by another path never unmasks a copy made
	// outside the Secret's own YAML view.
	m.revealSecret = true
	leaks("list with a stale reveal flag", everyPayload(t, m))
}

// TestCopyOverTheLimitSendsNothing: a payload the terminal would not take is
// refused whole, with its size — never cut to fit.
func TestCopyOverTheLimitSendsNothing(t *testing.T) {
	pods := model.ResourceType{Version: "v1", Kind: "Pod", Resource: "pods", Namespaced: true}
	m := New(&kube.Client{Namespace: "demo"}, config.Defaults(), "", WithInitialType(pods))
	m.width, m.height = 160, 30
	m.layout()
	const n = 5000
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("web-%04d", i)
		m.objects = append(m.objects, model.ResourceObject{Type: pods, Namespace: "demo", Name: name,
			Raw: map[string]any{"metadata": map[string]any{"name": name, "namespace": "demo"}}})
	}
	m.applyRows()
	m, got := recordClipboard(m)

	start := time.Now()
	m = copyPick(t, m, "csv")
	if len(*got) != 0 {
		t.Fatalf("an oversized payload must not be sent, got %d bytes", len((*got)[0]))
	}
	for _, want := range []string{"not copied", "5000 rows as CSV", "OSC 52", "clipboardMaxBytes", clip.Size(clip.DefaultMaxBytes)} {
		if !strings.Contains(m.errMsg, want) {
			t.Errorf("the refusal must say %q: %q", want, m.errMsg)
		}
	}
	if strings.Contains(m.statusMsg, "✓ copied") {
		t.Errorf("no success message on a refusal: %q", m.statusMsg)
	}

	// With the limit raised in the config the SAME table goes, whole.
	m.cfg.ClipboardMaxBytes = 4 << 20
	m = copyPick(t, m, "csv")
	if rows := strings.Count(last(t, got), "\n") - 1; rows != n {
		t.Fatalf("exported %d rows, want all %d", rows, n)
	}
	if m.errMsg != "" || !strings.HasPrefix(m.statusMsg, "✓ copied 5000 rows as CSV · ") {
		t.Errorf("status %q, error %q", m.statusMsg, m.errMsg)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("exporting %d rows twice took %s", n, d)
	}
}

// TestCopyLogsIsTheBuffer: the whole buffer, not the window — and never the
// folded or shifted rendering.
func TestCopyLogsIsTheBuffer(t *testing.T) {
	var lines []string
	for i := 0; i < 100; i++ {
		lines = append(lines, fmt.Sprintf("line %03d %s", i, strings.Repeat("x", 120)))
	}
	lines = append(lines, logSepPrefix+"15:04:05", "\x1b[32m[web-1]\x1b[0m after the mark")
	m, got := recordClipboard(logsModel(t, lines...))
	m.logx.target = logTarget{namespace: "demo", pod: "web-1", container: "app"}

	m = pressRune(t, m, 'Y')
	if want := "content visible kubectl"; strings.Join(copyIDs(m), " ") != want {
		t.Fatalf("entries = %v, want %s", copyIDs(m), want)
	}
	m = send(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.screen != screenLogs {
		t.Fatalf("Esc must return to the logs, screen=%v", m.screen)
	}

	m = copyPick(t, m, "content")
	full := last(t, got)
	if n := strings.Count(full, "\n"); n != 102 {
		t.Fatalf("copied %d lines, want the 102 buffered", n)
	}
	if !strings.HasPrefix(full, lines[0]+"\n") || !strings.HasSuffix(full, strip(m.renderSeparator(logSepPrefix+"15:04:05", logSaveRuleWidth))+"\n[web-1] after the mark\n") {
		t.Fatalf("the buffer must go whole, unstyled, separator included:\n…%s", full[len(full)-80:])
	}
	if !strings.HasPrefix(m.statusMsg, "✓ copied logs (102 lines) · ") {
		t.Errorf("status = %q", m.statusMsg)
	}

	// Wrapping or shifting the VIEW changes nothing to what is copied.
	m.toggleLogWrap()
	m = copyPick(t, m, "content")
	if last(t, got) != full {
		t.Fatal("wrap ON must not fold the copied lines")
	}
	m.toggleLogWrap()
	m.scrollLogs(logHStep)
	m = copyPick(t, m, "content")
	if last(t, got) != full {
		t.Fatal("a sideways shift must not cut the copied lines")
	}

	m = copyPick(t, m, "visible")
	if n := strings.Count(last(t, got), "\n"); n == 0 || n > m.logsView.Height() {
		t.Fatalf("'visible' copied %d lines for a %d-line window", n, m.logsView.Height())
	}
	m = copyPick(t, m, "kubectl")
	if want := "kubectl -n demo logs web-1 -c app --tail=200 -f"; last(t, got) != want {
		t.Errorf("kubectl logs = %q, want %q", last(t, got), want)
	}

	// The command follows the stream on screen: the previous instance ('p'),
	// the time window ('t'), the timestamps ('T').
	m.logx.previous, m.logx.stamps = true, true
	m = copyPick(t, m, "kubectl")
	if want := "kubectl -n demo logs web-1 -c app --previous --timestamps --tail=5000"; last(t, got) != want {
		t.Errorf("previous instance = %q, want %q", last(t, got), want)
	}
	m.logx.previous, m.logx.stamps, m.logx.window = false, false, 15*time.Minute
	m = copyPick(t, m, "kubectl")
	if want := "kubectl -n demo logs web-1 -c app --since=15m --tail=5000 -f"; last(t, got) != want {
		t.Errorf("time window = %q, want %q", last(t, got), want)
	}
	m.logx.window = 0

	// Over the limit, 'content' is refused whole; 'tail' is the explicit
	// partial copy: the most recent whole lines that fit.
	m.cfg.ClipboardMaxBytes = 1000
	m = pressRune(t, m, 'Y')
	if want := "content visible tail kubectl"; strings.Join(copyIDs(m), " ") != want {
		t.Fatalf("entries over the limit = %v, want %s", copyIDs(m), want)
	}
	m = send(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	sent := len(*got)
	m = copyPick(t, m, "content")
	if len(*got) != sent || !strings.Contains(m.errMsg, "not copied: logs (102 lines)") {
		t.Fatalf("an oversized buffer must be refused, not cut (error %q)", m.errMsg)
	}
	m = copyPick(t, m, "tail")
	tail := last(t, got)
	if len(tail) > 1000 || !strings.HasSuffix(full, tail) || !strings.HasPrefix(tail, "line 0") {
		t.Fatalf("'tail' must be the last whole lines within the limit, got %d bytes: %.40q…", len(tail), tail)
	}
	if want := fmt.Sprintf("✓ copied the last %d of 102 log lines · ", strings.Count(tail, "\n")); !strings.HasPrefix(m.statusMsg, want) {
		t.Errorf("status %q, want prefix %q", m.statusMsg, want)
	}
	if n := strings.Count(tail, "\n"); len(tail)+len(lines[0])+1 <= 1000 || n >= 102 {
		t.Errorf("'tail' must take as many lines as fit (%d lines, %d bytes)", n, len(tail))
	}
	m.cfg.ClipboardMaxBytes = 0

	// An empty buffer has no content to offer — only the command.
	m.logBuf = nil
	m.renderLogs()
	if entries, _ := m.copyEntries(); len(entries) != 1 || entries[0].id != "kubectl" {
		t.Errorf("empty logs must only offer the command, got %d entries", len(entries))
	}
}

// TestOpeningLogsRecordsTheStream: the kubectl command names the stream the
// logs screen was opened on, workload selector included.
func TestOpeningLogsRecordsTheStream(t *testing.T) {
	// The merged stream lists the workload's pods: the fake must know pods.
	raw := fakeDeployment("demo", "back", 3)
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			{Group: "apps", Version: "v1", Resource: "deployments"}: "DeploymentList",
			{Version: "v1", Resource: "pods"}:                       "PodList",
		}, &unstructured.Unstructured{Object: raw})
	m := New(&kube.Client{Namespace: "demo", Dynamic: dyn}, config.Defaults(), "", WithInitialType(deploymentsType))
	m.width, m.height = 120, 30
	m.layout()
	m.objects = []model.ResourceObject{{Type: deploymentsType, Namespace: "demo", Name: "back", Raw: raw}}
	m.applyRows()
	m, got := recordClipboard(m)
	m = pressRune(t, m, 'l')
	if m.screen != screenLogs {
		t.Fatalf("'l' should open the logs, screen=%v (%s)", m.screen, m.statusMsg)
	}
	defer m.logCancel()
	m = copyPick(t, m, "kubectl")
	if want := "kubectl -n demo logs -l app=back --prefix --tail=100 -f"; last(t, got) != want {
		t.Errorf("kubectl logs = %q, want %q", last(t, got), want)
	}
}

// TestCopyContentIsTheWholeView: a YAML longer than the window is copied
// whole; 'visible' is the window.
func TestCopyContentIsTheWholeView(t *testing.T) {
	m := adminModel(t)
	labels := map[string]any{}
	for i := 0; i < 80; i++ {
		labels[fmt.Sprintf("label-%02d", i)] = "v"
	}
	m.objects[0].Raw["metadata"].(map[string]any)["labels"] = labels
	m.applyRows()
	m, got := recordClipboard(m)
	m = pressRune(t, m, 'y')
	if m.screen != screenDetail {
		t.Fatalf("'y' should open the YAML view, screen=%v", m.screen)
	}
	m = pressRune(t, m, 'Y')
	if want := "content visible yaml kubectl name ns/name"; strings.Join(copyIDs(m), " ") != want {
		t.Fatalf("entries = %v, want %s", copyIDs(m), want)
	}
	m = send(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})

	m = copyPick(t, m, "content")
	full := last(t, got)
	if !strings.Contains(full, "label-00: v") || !strings.Contains(full, "label-79: v") || strings.Contains(full, "\x1b") {
		t.Fatalf("the whole YAML must go, unstyled (%d bytes)", len(full))
	}
	if !strings.HasPrefix(m.statusMsg, fmt.Sprintf("✓ copied detail of back (%d lines) · ", strings.Count(full, "\n"))) {
		t.Errorf("status = %q", m.statusMsg)
	}
	m = copyPick(t, m, "visible")
	vis := last(t, got)
	if n := strings.Count(vis, "\n"); n > m.detail.Height() || n >= strings.Count(full, "\n") {
		t.Fatalf("'visible' copied %d lines (window %d, content %d)", n, m.detail.Height(), strings.Count(full, "\n"))
	}
	if m.screen != screenDetail {
		t.Fatalf("the view stays open after a copy, screen=%v", m.screen)
	}
}

// TestCopyHouseTables: usage, sizing, containers, helm releases and events
// export what their table shows, as text.
func TestCopyHouseTables(t *testing.T) {
	t.Run("usage", func(t *testing.T) {
		m, got := recordClipboard(copyListModel(t))
		m.screen = screenTop
		m.usageAllRows = []model.UsageRow{
			{Namespace: "demo", Name: "back", CPU: 0.5, HasCPU: true, Mem: 512 << 20, HasMem: true},
			{Namespace: "demo", Name: "front"},
		}
		m.applyUsageFilter()
		m = pressRune(t, m, 'Y')
		if want := "name ns/name markdown csv tsv"; strings.Join(copyIDs(m), " ") != want {
			t.Fatalf("entries = %v, want %s", copyIDs(m), want)
		}
		m = send(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
		m = copyPick(t, m, "markdown")
		md := last(t, got)
		// The gauge columns are bars: dropped. No data stays an explicit dash.
		if !strings.HasPrefix(md, "| NAME | CPU | MEMORY |\n| --- | ---: | ---: |\n") ||
			strings.ContainsAny(md, "■□·") || !strings.Contains(md, "| front | — | — |") {
			t.Fatalf("usage export:\n%s", md)
		}
		if m.screen != screenTop {
			t.Fatalf("the usage view stays open, screen=%v", m.screen)
		}
	})

	t.Run("sizing", func(t *testing.T) {
		m, got := recordClipboard(sizingModel(t))
		m.screen = screenSizingList
		m.sizingAllRows = []model.SizingAdvice{{Namespace: "demo", Workload: "Deployment/back", Pods: 2,
			CPU:    model.ResourceSizing{HasData: true, Avg: 0.2, Peak: 0.4, Request: 0.5, Verdict: model.SizingOK},
			Memory: model.ResourceSizing{Verdict: model.SizingNoRequest}}}
		m.sizingAllObjs = m.objects
		m.applySizingFilter()
		m = copyPick(t, m, "csv")
		// Repeated titles take their group's name; the gauges are dropped.
		header := strings.SplitN(last(t, got), "\n", 2)[0]
		if want := "WORKLOAD,PODS,CPU AVG,CPU REQ,CPU STATUS,MEMORY AVG,MEMORY REQ,MEMORY STATUS"; header != want {
			t.Fatalf("header %q, want %q", header, want)
		}
		if status := column(t, last(t, got), "MEMORY STATUS"); len(status) != 1 || status[0] != "! no req" {
			t.Errorf("verdicts are copied as shown, unstyled: %q", status)
		}
		m = copyPick(t, m, "ns/name")
		if last(t, got) != "demo/back" {
			t.Errorf("ns/name = %q", last(t, got))
		}
	})

	t.Run("containers", func(t *testing.T) {
		m, got := recordClipboard(oomPodModel(t))
		m.openContainers(m.objects[0])
		m = pressRune(t, m, 'Y')
		if want := "name image pod kubectl markdown csv tsv"; strings.Join(copyIDs(m), " ") != want {
			t.Fatalf("entries = %v, want %s", copyIDs(m), want)
		}
		m = send(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
		m = copyPick(t, m, "image")
		if last(t, got) != "app:1" {
			t.Errorf("image = %q", last(t, got))
		}
		m = copyPick(t, m, "kubectl")
		if want := "kubectl -n demo get pods web-1 -o yaml"; last(t, got) != want {
			t.Errorf("kubectl = %q, want %q", last(t, got), want)
		}
		m = copyPick(t, m, "csv")
		if ready := column(t, last(t, got), "READY"); len(ready) != 1 || ready[0] != "✓" {
			t.Errorf("READY = %q (the symbol carries the meaning without color)", ready)
		}
		if term := column(t, last(t, got), "LAST TERMINATION"); !strings.Contains(term[0], "OOMKilled") {
			t.Errorf("LAST TERMINATION = %q", term)
		}
		if m.screen != screenContainers {
			t.Fatalf("the containers view stays open, screen=%v", m.screen)
		}
	})

	t.Run("helm", func(t *testing.T) {
		m, got := recordClipboard(helmModel(t))
		m.helmSortCol, m.helmSortAsc = 1, false // RELEASE ↓
		m.renderHelm()
		m = copyPick(t, m, "csv")
		if header := strings.SplitN(last(t, got), "\n", 2)[0]; header != "NAMESPACE,RELEASE,CHART,VERSION,REV,STATUS,UPDATED" {
			t.Fatalf("header %q (the sort arrow is not part of a title)", header)
		}
		if names := column(t, last(t, got), "RELEASE"); strings.Join(names, " ") != "front back-api" {
			t.Errorf("rows must follow the sort, got %v", names)
		}
		m = copyPick(t, m, "ns/name")
		if last(t, got) != "demo/front" {
			t.Errorf("ns/name = %q", last(t, got))
		}

		// While the releases load the table holds a placeholder row: it is
		// not a release, and nothing of it may be offered.
		m.helmWin.SetRows([]table.Row{{"", "loading helm releases…", "", "", "", "", ""}})
		m.helmWin.Sync(&m.helmTable)
		if entries, _ := m.copyEntries(); len(entries) != 0 {
			t.Errorf("the loading placeholder must not be copyable, got %d entries", len(entries))
		}
	})

	t.Run("helm values", func(t *testing.T) {
		m, got := recordClipboard(helmDetailModel(t))
		m = copyPick(t, m, "values")
		if last(t, got) != "replicaCount: 2\n" || m.statusMsg != "✓ copied values of back-api · 16 B" {
			t.Errorf("values = %q, status %q", last(t, got), m.statusMsg)
		}
		m = copyPick(t, m, "content")
		if c := last(t, got); !strings.Contains(c, "Helm release — demo/back-api") || !strings.Contains(c, "Upgrade complete") {
			t.Errorf("release detail content:\n%s", c)
		}
	})

	t.Run("events", func(t *testing.T) {
		m, got := recordClipboard(eventsModel(t))
		at := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
		long := "Back-off restarting failed container app in pod api-7c9" + strings.Repeat(", and again", 30)
		m.eventRows = []model.Event{
			{Time: at, Type: "Warning", Reason: "BackOff", ObjKind: "Pod", ObjName: "api-7c9", Namespace: "demo", Count: 7, Message: long},
			{Time: at.Add(-time.Minute), Type: "Normal", Reason: "Pulled", ObjKind: "Pod", ObjName: "api-7c9", Namespace: "demo", Message: "image pulled"},
			{Time: at.Add(-time.Hour), Type: "Normal", Reason: "ScalingReplicaSet", ObjKind: "Deployment", ObjName: "api", Namespace: "demo"},
		}
		m.eventsWarnOnly = true // the export follows the timeline's filters
		m.renderEvents()
		m = copyPick(t, m, "csv")
		recs, err := csv.NewReader(strings.NewReader(last(t, got))).ReadAll()
		if err != nil || len(recs) != 2 {
			t.Fatalf("want the header and the one warning, got %d records (%v)", len(recs), err)
		}
		want := []string{"2026-12-03T10:00:00Z", "Warning", "demo", "Pod/api-7c9", "BackOff", "7", long}
		if strings.Join(recs[1], "|") != strings.Join(want, "|") {
			t.Errorf("event row = %q", recs[1])
		}
		if m.statusMsg != "✓ copied 1 event as CSV · "+clip.Size(len(last(t, got))) {
			t.Errorf("status = %q", m.statusMsg)
		}
		m = copyPick(t, m, "message")
		if last(t, got) != long {
			t.Errorf("the selected event's message must go untruncated, got %d bytes", len(last(t, got)))
		}
	})
}

func hasBinding(list []key.Binding, b key.Binding) int {
	n := 0
	for _, x := range list {
		if x.Help().Key == b.Help().Key && x.Help().Desc == b.Help().Desc {
			n++
		}
	}
	return n
}

// TestCopyIsAdvertisedWhereItWorks: footer and help overlay list 'Y' on
// every screen — except the picker, where 'Y' is text.
func TestCopyIsAdvertisedWhereItWorks(t *testing.T) {
	m := copyListModel(t)
	// Both keymaps: the default one and vim mode, which relabels the keymap
	// and rebuilds the navigation column of the overlay.
	for name, km := range map[string]Model{"default": m, "vim": vimOn(m)} {
		for _, sc := range allScreens() {
			km.screen = sc
			view := km.screenKeymap()
			full := 0
			for _, g := range view.FullHelp() {
				full += hasBinding(g, m.keys.Copy)
				// The copy binding never makes a column taller than the overlay.
				if hasBinding(g, m.keys.Copy) > 0 && len(g) > helpRows {
					t.Errorf("%s, screen %d: the column holding 'Y' has %d rows, the overlay shows %d", name, sc, len(g), helpRows)
				}
			}
			want := 1
			if sc == screenPicker {
				want = 0
			}
			if short := hasBinding(view.ShortHelp(), m.keys.Copy); short != want || full != want {
				t.Errorf("%s, screen %d: copy listed %d× in the footer and %d× in the help, want %d", name, sc, short, full, want)
			}
		}
	}

	// A footer that fits keeps fitting: the logs' own shortcuts fill a
	// 120-column line, so there 'Y' is in the help only — and in the footer
	// as soon as the terminal has the room.
	logs := m
	logs.screen, logs.width = screenLogs, 120
	if line, _ := logs.footerShort(logs.screenKeymap()); lipgloss.Width(line) > logs.width {
		t.Errorf("the logs footer must still fit 120 columns, it is %d wide", lipgloss.Width(line))
	}
	if hasBinding(logs.screenKeymap().ShortHelp(), m.keys.Copy) != 0 {
		t.Error("at 120 columns the logs footer has no room for 'Y'")
	}
	logs.width = 160
	if hasBinding(logs.screenKeymap().ShortHelp(), m.keys.Copy) != 1 {
		t.Error("at 160 columns the logs footer shows 'Y'")
	}
	// On the list it sits with the other actions, well inside 100 columns.
	m.screen, m.width = screenList, 100
	if f := strip(m.footer()); !strings.Contains(f, "Y copy") {
		t.Errorf("the list footer must show the binding at 100 columns: %q", f)
	}
}

// TestCopyInVimMode: 'Y' is no vim motion — it opens the same palette, the
// motions move inside it only with ctrl (it is a typing surface), and the
// copy goes out the same way.
func TestCopyInVimMode(t *testing.T) {
	m, got := recordClipboard(vimOn(copyListModel(t)))
	m = pressRune(t, m, 'Y')
	if m.screen != screenPicker || m.pickerKind != pickCopy {
		t.Fatalf("'Y' must open the copy palette in vim mode (screen=%v kind=%v)", m.screen, m.pickerKind)
	}
	// Letters type into the palette, 'j' and 'l' included.
	for _, r := range "yaml" {
		m = pressRune(t, m, r)
	}
	if m.pickerQuery != "yaml" {
		t.Fatalf("letters must filter the palette, query=%q", m.pickerQuery)
	}
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = asModel(t, next)
	if cmd == nil {
		t.Fatal("Enter must send the copy")
	}
	cmd()
	if m.screen != screenList || !strings.Contains(last(t, got), "kind: Deployment") {
		t.Fatalf("the YAML must be copied and the list restored (screen=%v):\n%s", m.screen, last(t, got))
	}
}

// TestCopyTableCarriesCRDPrinterColumns: the columns a CRD declares are list
// columns like any other — the export has them, values and order as shown,
// and a chooser-only one (priority > 0) only once it is switched on.
func TestCopyTableCarriesCRDPrinterColumns(t *testing.T) {
	m, got := recordClipboard(withAppColumns(t))
	m = copyPick(t, m, "csv")
	csvOut := last(t, got)
	if header := strings.SplitN(csvOut, "\n", 2)[0]; header != "NAMESPACE,NAME,SYNC STATUS,HEALTH STATUS,REPLICAS,SYNCED" {
		t.Fatalf("header = %q", header)
	}
	if sync := column(t, csvOut, "SYNC STATUS"); strings.Join(sync, " ") != "Synced OutOfSync Synced" {
		t.Errorf("SYNC STATUS = %v", sync)
	}
	// No value at the path stays an explicit "-", as on screen.
	if replicas := column(t, csvOut, "REPLICAS"); strings.Join(replicas, " ") != "2 10 -" {
		t.Errorf("REPLICAS = %v", replicas)
	}
	if strings.Contains(csvOut, "abc123") {
		t.Errorf("REVISION is off by default and must not be exported:\n%s", csvOut)
	}

	// The kubectl command names the custom resource with its group.
	copyPick(t, m, "kubectl")
	if want := "kubectl -n argocd get " + appType.Resource + "." + appType.Group + " billing -o yaml"; last(t, got) != want {
		t.Errorf("kubectl = %q, want %q", last(t, got), want)
	}
}

// TestCopyKeyIsTextInTypingModes: 'Y' typed into a filter or a picker is a
// letter, never the palette.
func TestCopyKeyIsTextInTypingModes(t *testing.T) {
	m := copyListModel(t)
	m = pressRune(t, m, '/')
	m = pressRune(t, m, 'Y')
	if m.screen != screenList || m.filter.Value() != "Y" {
		t.Fatalf("'Y' must type into the filter (screen=%v, filter=%q)", m.screen, m.filter.Value())
	}
	m = send(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})

	m = pressRune(t, m, '>')
	m = pressRune(t, m, 'Y')
	if m.pickerKind != pickPalette || m.pickerQuery != "Y" {
		t.Fatalf("'Y' must type into the open palette (kind=%v, query=%q)", m.pickerKind, m.pickerQuery)
	}
	// The copy palette filters as you type, like the others.
	m = send(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	m = pressRune(t, m, 'Y')
	m = typeRunes(t, m, "tsv")
	if len(m.pickerWin.rows) != 1 || !strings.HasPrefix(m.pickerWin.rows[0][0], "tsv ") {
		t.Fatalf("type-to-filter must narrow the entries, got %v", pickerOptions(m))
	}
}

// TestCopyTransportIsOSC52: without an injected transport the command is
// Bubble Tea's own clipboard message, carrying the payload untouched.
func TestCopyTransportIsOSC52(t *testing.T) {
	m := copyListModel(t)
	mi, cmd := m.copyOut("demo/back", "demo/back")
	if cmd == nil {
		t.Fatal("no clipboard command")
	}
	want := tea.SetClipboard("demo/back")()
	if got := cmd(); fmt.Sprintf("%T %v", got, got) != fmt.Sprintf("%T %v", want, want) {
		t.Fatalf("clipboard message = %T %v, want %T %v", got, got, want, want)
	}
	if s := asModel(t, mi).statusMsg; s != "✓ copied demo/back" {
		t.Errorf("status = %q", s)
	}
	// Nothing to send is said, not sent.
	if _, cmd := m.copyOut("", "logs"); cmd != nil {
		t.Fatal("an empty payload must not reach the clipboard")
	}
}

// TestCopyPaletteRowsAreOneLine: an entry describing a multi-line text (an
// event message) still takes ONE row of the palette — a second line would
// shift every row under the mouse — while the payload keeps the text as is.
func TestCopyPaletteRowsAreOneLine(t *testing.T) {
	msg := "Back-off restarting failed container\n  back in pod back-1"
	e := copyText("message", msg, "the message")
	if row := copyOption(e); strings.ContainsAny(row, "\n\r\t") {
		t.Errorf("palette row spans lines: %q", row)
	}
	if payload, _ := e.build(nil); payload != msg {
		t.Errorf("the payload must stay verbatim, got %q", payload)
	}
}

// TestCopyOnEmptyList: with no row there is no selection and no table —
// the status line says so instead of opening an empty palette.
func TestCopyOnEmptyList(t *testing.T) {
	m := copyListModel(t)
	m.objects = nil
	m.applyRows()
	m = pressRune(t, m, 'Y')
	if m.screen != screenList || !strings.Contains(m.statusMsg, "nothing to copy") {
		t.Fatalf("an empty list has nothing to copy (screen=%v, status=%q)", m.screen, m.statusMsg)
	}
}
