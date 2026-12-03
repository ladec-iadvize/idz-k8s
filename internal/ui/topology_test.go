package ui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/iadvize/idz-k8s/internal/model"
)

const topoGi = 1024.0 * 1024 * 1024

// bigTopology builds `nodes` nodes of 8 CPU / 32Gi with `podsPer` pods each.
// Node i reserves and uses a growing share, so every heat level is present;
// with observed=false no usage is attached at all.
func bigTopology(nodes, podsPer int, observed bool) []model.TopologyNode {
	out := make([]model.TopologyNode, 0, nodes)
	for i := 0; i < nodes; i++ {
		n := model.TopologyNode{
			Name:   fmt.Sprintf("ip-10-0-%d-%d.eu-central-1.compute.internal", i/250, i%250),
			Status: model.HealthOk, Reason: "Ready", AllocCPU: 8, AllocMem: 32 * topoGi,
		}
		share := float64(i%20) / 20 // 0 … 95% reserved
		for p := 0; p < podsPer; p++ {
			pod := model.TopologyPod{
				Namespace: fmt.Sprintf("ns-%02d", p%20), Name: fmt.Sprintf("pod-%03d-%03d", i, p),
				Status: model.HealthOk,
				CPUReq: 8 * share / float64(podsPer), MemReq: 32 * topoGi * share / float64(podsPer),
			}
			if observed {
				pod.CPUUsed, pod.HasCPUUsed = pod.CPUReq/2, true
				pod.MemUsed, pod.HasMemUsed = pod.MemReq/2, true
				n.UsedCPU += pod.CPUUsed
				n.UsedMem += pod.MemUsed
				n.SampledCPU++
				n.SampledMem++
			}
			n.ReqCPU += pod.CPUReq
			n.ReqMem += pod.MemReq
			n.Pods = append(n.Pods, pod)
		}
		n.HasUsedCPU, n.HasUsedMem = observed, observed
		out = append(out, n)
	}
	return out
}

// topoModel opens the topology on the given nodes.
func topoModel(t *testing.T, w, h int, usage model.TopologyUsage, nodes []model.TopologyNode) Model {
	t.Helper()
	m := plainModel(t)
	m.types = []model.ResourceType{{Version: "v1", Resource: "pods", Kind: "Pod", Namespaced: true}}
	m.width, m.height = w, h
	m.screen = screenTopology
	m.layout()
	m.setTopology(topologyMsg{nodes: nodes, usage: usage})
	return m
}

var observedUsage = model.TopologyUsage{CPU: true, Mem: true}

// frame returns the rendered screen, ANSI stripped, one string per line.
func frame(m Model) []string {
	return strings.Split(strip(m.View().Content), "\n")
}

// frameLine returns the y of the first frame line satisfying match.
func frameLine(t *testing.T, m Model, match func(string) bool) int {
	t.Helper()
	for y, l := range frame(m) {
		if match(l) {
			return y
		}
	}
	t.Fatalf("no such line in:\n%s", strings.Join(frame(m), "\n"))
	return -1
}

func threeNodes() []model.TopologyNode {
	pod := func(ns, name string, cpu float64) model.TopologyPod {
		return model.TopologyPod{Namespace: ns, Name: name, Status: model.HealthOk, CPUReq: cpu,
			CPUUsed: cpu / 4, HasCPUUsed: true, MemUsed: topoGi, HasMemUsed: true}
	}
	node := func(name string, pods ...model.TopologyPod) model.TopologyNode {
		n := model.TopologyNode{Name: name, Status: model.HealthOk, Reason: "Ready", AllocCPU: 8, AllocMem: 32 * topoGi,
			HasUsedCPU: true, HasUsedMem: true, Pods: pods}
		for _, p := range pods {
			n.ReqCPU += p.CPUReq
			n.UsedCPU += p.CPUUsed
			n.UsedMem += p.MemUsed
			n.SampledCPU++
			n.SampledMem++
		}
		return n
	}
	return []model.TopologyNode{
		node("node-calm", pod("demo", "web-1", 1)),
		node("node-hot", pod("prod", "api-7c9", 6), pod("prod", "worker-2", 1.6)),
		node("node-warm", pod("demo", "batch-9", 6)),
	}
}

// TestTopologyCollapsedExpandsSelection: every node is one collapsed row;
// only the selected one shows its capacity lines and its pod table, and the
// expansion follows the selection (FR-013 vNext, direction a).
func TestTopologyCollapsedExpandsSelection(t *testing.T) {
	m := topoModel(t, 120, 30, observedUsage, threeNodes())
	if got := []string{m.topoNodes[0].Name, m.topoNodes[1].Name, m.topoNodes[2].Name}; got[0] != "node-hot" || got[1] != "node-warm" || got[2] != "node-calm" {
		t.Fatalf("default order must be hottest first, got %v", got)
	}
	content := strip(m.vpRaw[screenTopology])
	for _, want := range []string{"node-hot", "node-warm", "node-calm", "prod/api-7c9", "prod/worker-2", "reserved", "used"} {
		if !strings.Contains(content, want) {
			t.Fatalf("missing %q in:\n%s", want, content)
		}
	}
	for _, hidden := range []string{"demo/batch-9", "demo/web-1"} {
		if strings.Contains(content, hidden) {
			t.Fatalf("collapsed node shows its pod %q:\n%s", hidden, content)
		}
	}
	if len(m.topoNodeLines) != 3 || m.topoNodeLines[0] != 0 || m.topoNodeLines[1] != 1+m.topoX.selH {
		t.Fatalf("node lines=%v selH=%d", m.topoNodeLines, m.topoX.selH)
	}

	mi, _ := m.handleKey(tea.KeyPressMsg{Code: tea.KeyDown})
	m = asModel(t, mi)
	content = strip(m.vpRaw[screenTopology])
	if m.topoSel != 1 || !strings.Contains(content, "demo/batch-9") || strings.Contains(content, "prod/api-7c9") {
		t.Fatalf("Down must expand node-warm and collapse node-hot (sel=%d):\n%s", m.topoSel, content)
	}
	if m.topoNodeLines[1] != 1 || m.topoNodeLines[2] != 2+m.topoX.selH {
		t.Fatalf("node lines after move=%v", m.topoNodeLines)
	}

	// Enter still drills to the selected node's pods.
	mi, cmd := m.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = asModel(t, mi)
	if m.screen != screenList || m.drillNode != "node-warm" || cmd == nil {
		t.Fatalf("Enter must drill (screen=%d node=%q)", m.screen, m.drillNode)
	}
}

// TestTopologyShowsReservedAndUsed: the collapsed row carries both gauges
// per metric, the expanded block the absolute values and the pod usage.
func TestTopologyShowsReservedAndUsed(t *testing.T) {
	m := topoModel(t, 140, 30, observedUsage, threeNodes())
	body := strings.Join(frame(m), "\n")
	row := frame(m)[frameLine(t, m, func(l string) bool { return strings.Contains(l, "node-hot") })]
	// node-hot: 7.6/8 CPU reserved (95%), 1.9 used (24%); 2Gi of 32Gi used (6%).
	for _, want := range []string{"95%", "24%", " 0%", " 6%"} {
		if !strings.Contains(row, want) {
			t.Fatalf("row misses %q: %q", want, row)
		}
	}
	for _, want := range []string{"usage observed", "7.60 / 8.00 (95%) · free 400m", "1.90 (24%)", "2.0Gi (6%)",
		"CPU REQ", "CPU USED", "MEM USED", "heat = max(reserved, used)"} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in:\n%s", want, body)
		}
	}
}

// TestTopologyUsageUnavailableIsExplicit: without Prometheus the used
// columns say "unavailable", the heat falls back to what is known (reserved
// requests, node conditions) and no percentage is invented (FR-021).
func TestTopologyUsageUnavailableIsExplicit(t *testing.T) {
	nodes := bigTopology(4, 3, false)
	// A stale value without its Has flag must never be read.
	nodes[0].UsedCPU, nodes[0].UsedMem = 7.9, 31*topoGi
	m := topoModel(t, 140, 30, model.TopologyUsage{Reason: "no Prometheus reachable"}, nodes)
	body := strings.Join(frame(m), "\n")
	for _, want := range []string{"usage unavailable — no Prometheus reachable", "heat = reserved only",
		"used     unavailable — no Prometheus reachable (nothing is estimated)"} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in:\n%s", want, body)
		}
	}
	for i, n := range m.topoNodes {
		row := strip(strings.Split(m.vpRaw[screenTopology], "\n")[m.topoNodeLines[i]])
		if strings.Count(row, "unavailable") != 2 || strings.Count(row, "%") != 2 {
			t.Fatalf("%s: want 2 reserved percentages and 2 explicit unavailable cells, got %q", n.Name, row)
		}
		if p := n.Pressure(); p.Frac > 0.16 || p.Level != model.HealthOk {
			t.Fatalf("%s: pressure %+v must come from reserved requests only", n.Name, p)
		}
	}
	grid := frame(m)[viewportTopY+topoBandHead]
	if strings.ContainsAny(grid, "▒▓█") {
		t.Fatalf("no node reserves 50%%: the grid must stay cool, got %q", grid)
	}

	// Prometheus answered but has no sample for one node's pods: that node
	// says so, the others keep their values.
	nodes = threeNodes()
	nodes[2].HasUsedCPU, nodes[2].HasUsedMem, nodes[2].SampledCPU, nodes[2].SampledMem = false, false, 0, 0
	m = topoModel(t, 140, 30, observedUsage, nodes)
	row := frame(m)[frameLine(t, m, func(l string) bool { return strings.Contains(l, "node-warm") })]
	if strings.Count(row, "no samples") != 2 {
		t.Fatalf("unsampled node must say so twice, got %q", row)
	}
}

// TestTopologyPressureOnlyFromObservation: observed usage heats a node up,
// an unobserved value never does, and a node condition always shows.
func TestTopologyPressureOnlyFromObservation(t *testing.T) {
	n := model.TopologyNode{Name: "n", Status: model.HealthOk, AllocCPU: 10, AllocMem: 10, ReqCPU: 2, ReqMem: 2, UsedCPU: 9.5}
	if p := n.Pressure(); p.Level != model.HealthOk || topoGlyph(n, p) != "░" {
		t.Fatalf("unobserved usage must not heat: %+v %s", p, topoGlyph(n, p))
	}
	n.HasUsedCPU = true
	if p := n.Pressure(); p.Level != model.HealthError || topoGlyph(n, p) != "█" {
		t.Fatalf("observed 95%% must be hot: %+v %s", p, topoGlyph(n, p))
	}
	for frac, want := range map[float64]string{0.1: "░", 0.55: "▒", 0.75: "▓", 0.92: "█"} {
		c := model.TopologyNode{Status: model.HealthOk, AllocCPU: 10, ReqCPU: 10 * frac}
		if got := topoGlyph(c, c.Pressure()); got != want {
			t.Errorf("%.0f%% reserved: glyph %s, want %s", frac*100, got, want)
		}
	}
	notReady := model.TopologyNode{Status: model.HealthError, Reason: "NotReady", AllocCPU: 10}
	if p := notReady.Pressure(); p.Level != model.HealthError || topoGlyph(notReady, p) != "✗" {
		t.Fatalf("NotReady: %+v %s", p, topoGlyph(notReady, p))
	}
	cond := model.TopologyNode{Status: model.HealthWarning, Reason: "MemoryPressure", AllocCPU: 10, ReqCPU: 9.5}
	if p := cond.Pressure(); p.Level != model.HealthError || topoGlyph(cond, p) != "!" {
		t.Fatalf("condition on a saturated node: %+v %s", p, topoGlyph(cond, p))
	}
	noCap := model.TopologyNode{Status: model.HealthOk}
	if p := noCap.Pressure(); p.Known || topoGlyph(noCap, p) != "?" {
		t.Fatalf("no capacity: %+v %s", p, topoGlyph(noCap, p))
	}
}

// TestTopologyGridFitsOneScreenAtScale (SC-023): 120 nodes / 4,800 pods fit
// one screen — every node has its grid cell, the frame keeps its exact
// height, nothing wraps, and the list holds no pod wall.
func TestTopologyGridFitsOneScreenAtScale(t *testing.T) {
	nodes := bigTopology(120, 40, true)
	for _, size := range []struct{ w, h int }{{110, 30}, {80, 24}, {200, 50}} {
		start := time.Now()
		m := topoModel(t, size.w, size.h, observedUsage, nodes)
		lines := strings.Split(m.View().Content, "\n")
		if d := time.Since(start); d > time.Second {
			t.Fatalf("%dx%d: render took %v", size.w, size.h, d)
		}
		list := listModelForMouse(t, 3)
		list.width, list.height = size.w, size.h
		list.layout()
		if want := strings.Count(list.View().Content, "\n") + 1; len(lines) != want {
			t.Fatalf("%dx%d: topology frame has %d lines, the list frame %d", size.w, size.h, len(lines), want)
		}
		for y, l := range lines {
			if w := lipgloss.Width(l); w > size.w {
				t.Fatalf("%dx%d: line %d is %d wide: %q", size.w, size.h, y, w, strip(l))
			}
		}
		g := m.topoGeometry()
		if g.visible != g.rows {
			t.Fatalf("%dx%d: grid windowed (%d of %d rows) at 120 nodes", size.w, size.h, g.visible, g.rows)
		}
		cells := 0
		for _, l := range frame(m)[viewportTopY+topoBandHead : viewportTopY+topoBandHead+g.visible] {
			cells += strings.Count(l, "░") + strings.Count(l, "▒") + strings.Count(l, "▓") + strings.Count(l, "█")
		}
		if cells != 120 {
			t.Fatalf("%dx%d: %d grid cells, want 120", size.w, size.h, cells)
		}
		if got, want := m.topo.TotalLineCount(), 120+m.topoX.selH; got != want {
			t.Fatalf("%dx%d: list has %d lines, want %d (one per node + the selected block)", size.w, size.h, got, want)
		}
		if h := m.topo.Height(); h != m.bodyH-g.bandH || h < 3 {
			t.Fatalf("%dx%d: list height %d, body %d, band %d", size.w, size.h, h, m.bodyH, g.bandH)
		}
	}
}

// TestTopologyGridWindowsPastOneScreen: a cluster too large for the grid's
// third of the screen shows a window of rows that follows the selection.
func TestTopologyGridWindowsPastOneScreen(t *testing.T) {
	m := topoModel(t, 80, 24, observedUsage, bigTopology(600, 1, true))
	g := m.topoGeometry()
	if g.visible >= g.rows || g.first != 0 || g.visible != m.bodyH/3 {
		t.Fatalf("geometry %+v bodyH=%d", g, m.bodyH)
	}
	if !strings.Contains(strings.Join(frame(m), "\n"), fmt.Sprintf("rows 1–%d/%d", g.visible, g.rows)) {
		t.Fatalf("windowed grid must say so:\n%s", strings.Join(frame(m), "\n"))
	}
	m.topoSelect(599)
	g = m.topoGeometry()
	if g.first != g.rows-g.visible {
		t.Fatalf("the window must follow the selection: %+v", g)
	}
	last := frame(m)[viewportTopY+topoBandHead+g.visible-1]
	if !strings.Contains(last, "[") {
		t.Fatalf("selected cell not in the last visible row: %q", last)
	}
}

// TestTopologySortAndPressureFilter: s cycles the sort like every table, S
// reverses it, w keeps the nodes under pressure — and the grid follows.
func TestTopologySortAndPressureFilter(t *testing.T) {
	m := topoModel(t, 120, 30, observedUsage, threeNodes())
	names := func() string {
		var out []string
		for _, n := range m.topoNodes {
			out = append(out, n.Name)
		}
		return strings.Join(out, ",")
	}
	press := func(r rune) {
		t.Helper()
		mi, _ := m.handleKey(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = asModel(t, mi)
	}
	press('s') // → NODE ↑
	if names() != "node-calm,node-hot,node-warm" || !strings.Contains(strip(m.topoHeader()), "NODE ↑") {
		t.Fatalf("sort by name: %s / %q", names(), strip(m.topoHeader()))
	}
	press('S')
	if names() != "node-warm,node-hot,node-calm" || !strings.Contains(strip(m.topoHeader()), "NODE ↓") {
		t.Fatalf("reversed: %s", names())
	}
	press('s') // → PODS ↑
	if names() != "node-calm,node-warm,node-hot" || m.topoSel != 0 {
		t.Fatalf("sort by pods: %s sel=%d", names(), m.topoSel)
	}
	for m.topoX.sort != topoSortPressure {
		press('s')
	}
	if names() != "node-hot,node-warm,node-calm" || m.topoX.sortAsc {
		t.Fatalf("back to pressure, hottest first: %s asc=%v", names(), m.topoX.sortAsc)
	}

	press('w')
	if names() != "node-hot,node-warm" {
		t.Fatalf("pressure only: %s", names())
	}
	if grid := frame(m)[viewportTopY+topoBandHead]; strings.TrimSpace(grid) != "[█] ▓" {
		t.Fatalf("grid must follow the filter: %q", grid)
	}
	press('w')
	if len(m.topoNodes) != 3 {
		t.Fatalf("w again shows every node, got %s", names())
	}

	// Nothing under pressure: the empty list says why.
	m = topoModel(t, 120, 30, observedUsage, threeNodes()[:1])
	press('w')
	if len(m.topoNodes) != 0 || !strings.Contains(strip(m.vpRaw[screenTopology]), "no node under pressure") {
		t.Fatalf("empty state must explain itself: %q", strip(m.vpRaw[screenTopology]))
	}
}

// TestTopologyMouseGeometry: the click targets are read from the RENDERED
// frame — a grid cell selects its node, a column title sorts, a list row
// selects, a double-click drills. Offsets come from topoGeometry and
// topoWidths, never from constants.
func TestTopologyMouseGeometry(t *testing.T) {
	m := topoModel(t, 110, 30, observedUsage, bigTopology(120, 4, true))
	click := func(x, y int) {
		t.Helper()
		mi, _ := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
		m = asModel(t, mi)
	}
	g := m.topoGeometry()
	gridY := frameLine(t, m, func(l string) bool { return strings.HasPrefix(l, "[") })
	if gridY != viewportTopY+topoBandHead {
		t.Fatalf("grid starts at y=%d, geometry says %d", gridY, viewportTopY+topoBandHead)
	}

	// Grid: third row, fifth cell.
	want := 2*g.perRow + 4
	click(4*topoCellW+1, gridY+2)
	if m.topoSel != want {
		t.Fatalf("grid click selected %d, want %d", m.topoSel, want)
	}
	row := frame(m)[gridY+2]
	if got := len([]rune(row[:strings.Index(row, "[")])); got != 4*topoCellW {
		t.Fatalf("selected cell drawn at x=%d, clicked at x=%d: %q", got, 4*topoCellW, row)
	}
	// The list scrolled to it and expanded it.
	name := m.topoNodes[want].Name
	rowY := frameLine(t, m, func(l string) bool { return strings.Contains(l, name[:14]+".") || strings.Contains(l, name) })
	if rowY < viewportTopY+g.bandH {
		t.Fatalf("selected node row not in the list (y=%d)", rowY)
	}
	// Clicking past the last cell of the last row selects nothing.
	click((120%g.perRow)*topoCellW+1, gridY+g.rows-1)
	if m.topoSel != want {
		t.Fatalf("click past the last cell moved the selection to %d", m.topoSel)
	}

	// List: the row right under the selected node's block.
	next := viewportTopY + g.bandH + (m.topoNodeLines[want+1] - m.topo.YOffset())
	if !strings.Contains(frame(m)[next], m.topoNodes[want+1].Name[:12]) {
		t.Fatalf("row %d is not node %d: %q", next, want+1, frame(m)[next])
	}
	click(10, next)
	if m.topoSel != want+1 {
		t.Fatalf("list click selected %d, want %d", m.topoSel, want+1)
	}

	// Column header: MEM USED, then again to reverse.
	headerY := frameLine(t, m, func(l string) bool { return strings.HasPrefix(l, "NODE") })
	if headerY != viewportTopY+g.headerY() {
		t.Fatalf("header at y=%d, geometry says %d", headerY, viewportTopY+g.headerY())
	}
	w := m.topoWidths()
	x := 0
	for i := 0; i < 5; i++ {
		x += w[i] + 1
	}
	if got := strings.Index(frame(m)[headerY], "MEM USED"); len([]rune(frame(m)[headerY][:got])) != x {
		t.Fatalf("MEM USED drawn at %d, widths say %d", got, x)
	}
	click(x+2, headerY)
	if m.topoX.sort != topoSortMemUsed || !m.topoX.sortAsc || m.topoSel != 0 {
		t.Fatalf("header click: sort=%d asc=%v sel=%d", m.topoX.sort, m.topoX.sortAsc, m.topoSel)
	}
	click(x+2, headerY)
	if m.topoX.sortAsc {
		t.Fatal("second header click must reverse the order")
	}

	// Double-click on a cell drills to the node's pods.
	target := m.topoNodes[7].Name
	click(7*topoCellW, gridY)
	click(7*topoCellW, gridY)
	if m.screen != screenList || m.drillNode != target {
		t.Fatalf("double-click must drill to %s (screen=%d node=%q)", target, m.screen, m.drillNode)
	}
}

// TestTopologySearchRevealsPodsOfCollapsedNodes: '/' still answers "which
// node runs this pod" — matching pods show under their collapsed node, the
// grid marks those nodes, n/N walk the hits and Esc restores the list.
func TestTopologySearchRevealsPodsOfCollapsedNodes(t *testing.T) {
	m := topoModel(t, 120, 30, observedUsage, threeNodes())
	key := func(k tea.KeyPressMsg) {
		t.Helper()
		mi, _ := m.handleKey(k)
		m = asModel(t, mi)
	}
	key(tea.KeyPressMsg{Code: '/', Text: "/"})
	for _, r := range "batch" {
		key(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	key(tea.KeyPressMsg{Code: tea.KeyEnter})
	content := strip(m.vpRaw[screenTopology])
	if !strings.Contains(content, "↳ ✓ demo/batch-9") {
		t.Fatalf("matching pod of a collapsed node must be revealed:\n%s", content)
	}
	if len(m.searchHits) != 1 || m.searchHits[0] != m.topoNodeLines[1]+1 {
		t.Fatalf("hits=%v node lines=%v", m.searchHits, m.topoNodeLines)
	}
	if m.topoSel != 0 || !m.topoX.matched[1] || m.topoX.matched[0] || m.topoX.matched[2] {
		t.Fatalf("matched=%v sel=%d", m.topoX.matched, m.topoSel)
	}
	if grid := frame(m)[viewportTopY+topoBandHead]; !strings.HasPrefix(grid, "[█](▓) ░") {
		t.Fatalf("grid must mark the matching node: %q", grid)
	}
	// Moving the selection keeps the reveal consistent with the query.
	key(tea.KeyPressMsg{Code: tea.KeyDown})
	key(tea.KeyPressMsg{Code: tea.KeyDown})
	if content = strip(m.vpRaw[screenTopology]); !strings.Contains(content, "↳ ✓ demo/batch-9") {
		t.Fatalf("reveal lost after a selection move:\n%s", content)
	}
	// A click on the revealed pod selects the node that runs it.
	y := frameLine(t, m, func(l string) bool { return strings.Contains(l, "↳ ✓ demo/batch-9") })
	mi, _ := m.Update(tea.MouseClickMsg{X: 12, Y: y, Button: tea.MouseLeft})
	m = asModel(t, mi)
	if n, _ := m.topoSelected(); n.Name != "node-warm" {
		t.Fatalf("click on a revealed pod selected %q, want node-warm", n.Name)
	}
	// A click under the last node selects nothing.
	mi, _ = m.Update(tea.MouseClickMsg{X: 12, Y: viewportTopY + m.bodyH - 1, Button: tea.MouseLeft})
	m = asModel(t, mi)
	if n, _ := m.topoSelected(); n.Name != "node-warm" {
		t.Fatalf("click on the empty area moved the selection to %q", n.Name)
	}
	key(tea.KeyPressMsg{Code: tea.KeyEscape})
	if content = strip(m.vpRaw[screenTopology]); strings.Contains(content, "↳") || m.screen != screenTopology {
		t.Fatalf("Esc must clear the search and its reveals (screen=%d):\n%s", m.screen, content)
	}

	// A wide match stays bounded: no pod wall under a collapsed node.
	nodes := bigTopology(3, 40, true)
	m = topoModel(t, 120, 30, observedUsage, nodes)
	key(tea.KeyPressMsg{Code: '/', Text: "/"})
	for _, r := range "pod-" {
		key(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	key(tea.KeyPressMsg{Code: tea.KeyEnter})
	content = strip(m.vpRaw[screenTopology])
	if got := strings.Count(content, "↳"); got != 2*(topoRevealMax+1) || !strings.Contains(content, "35 more matching pods") {
		t.Fatalf("reveals=%d:\n%s", got, content)
	}
}

// TestTopologyResizeKeepsFrame: the band is recomputed and the list
// re-rendered on a resize — nothing wraps and the frame keeps its height.
func TestTopologyResizeKeepsFrame(t *testing.T) {
	m := topoModel(t, 160, 40, observedUsage, bigTopology(120, 4, true))
	wide := m.topoGeometry()
	mi, _ := m.Update(tea.WindowSizeMsg{Width: 70, Height: 22})
	m = asModel(t, mi)
	narrow := m.topoGeometry()
	if narrow.perRow >= wide.perRow || narrow.rows <= wide.rows {
		t.Fatalf("geometry did not follow the resize: %+v → %+v", wide, narrow)
	}
	if m.topo.Height() != m.bodyH-narrow.bandH {
		t.Fatalf("list height %d, body %d, band %d", m.topo.Height(), m.bodyH, narrow.bandH)
	}
	for y, l := range strings.Split(m.View().Content, "\n") {
		if w := lipgloss.Width(l); w > 70 {
			t.Fatalf("line %d is %d wide after the resize: %q", y, w, strip(l))
		}
	}
	// Even a terminal too small for the grid keeps a usable list and an
	// intact frame.
	for _, size := range []struct{ w, h int }{{40, 10}, {30, 8}} {
		mi, _ = m.Update(tea.WindowSizeMsg{Width: size.w, Height: size.h})
		m = asModel(t, mi)
		if g := m.topoGeometry(); g.bandH > m.bodyH-1 || m.topo.Height() != m.bodyH-g.bandH || m.topo.Height() < 1 {
			t.Fatalf("%dx%d: %+v bodyH=%d list=%d", size.w, size.h, g, m.bodyH, m.topo.Height())
		}
		list := listModelForMouse(t, 3)
		list.width, list.height = size.w, size.h
		list.layout()
		lines := strings.Split(m.View().Content, "\n")
		if want := strings.Count(list.View().Content, "\n") + 1; len(lines) != want {
			t.Fatalf("%dx%d: topology frame has %d lines, the list frame %d", size.w, size.h, len(lines), want)
		}
		for y, l := range lines[viewportTopY : viewportTopY+m.bodyH] {
			if w := lipgloss.Width(l); w > size.w {
				t.Fatalf("%dx%d: body line %d is %d wide: %q", size.w, size.h, y, w, strip(l))
			}
		}
	}
}

// TestTopologyHelpToggleKeepsSelectionVisible: the help overlay shortens the
// body; the frame still fits the terminal and the selected node stays on
// screen.
func TestTopologyHelpToggleKeepsSelectionVisible(t *testing.T) {
	m := topoModel(t, 110, 30, observedUsage, bigTopology(120, 4, true))
	m.topoSelect(60)
	if m.topo.YOffset() == 0 {
		t.Fatal("selecting node 60 must scroll the list")
	}
	mi, _ := m.handleKey(tea.KeyPressMsg{Code: '?', Text: "?"})
	m = asModel(t, mi)
	if !m.help.ShowAll {
		t.Fatal("'?' must open the help")
	}
	// The help's height follows the longest column of the screen's keymap:
	// the frame must still fit the terminal.
	if got := strings.Count(m.View().Content, "\n") + 1; got > m.height {
		t.Fatalf("frame has %d lines with the help open on a %d-line terminal", got, m.height)
	}
	if h := m.topo.Height(); h != m.bodyH-m.topoGeometry().bandH {
		t.Fatalf("list height %d, body %d", h, m.bodyH)
	}
	line := m.topoNodeLines[m.topoSel]
	if line < m.topo.YOffset() || line >= m.topo.YOffset()+m.topo.Height() {
		t.Fatalf("selected row (line %d) left the list window [%d, %d)", line, m.topo.YOffset(), m.topo.YOffset()+m.topo.Height())
	}
}

// TestTopologyFetchErrorIsNotAnEmptyCluster: a failed fetch says it failed.
// It never reads "no node in this scope", and it keeps a topology that was
// already on screen.
func TestTopologyFetchErrorIsNotAnEmptyCluster(t *testing.T) {
	m := plainModel(t)
	m.screen = screenTopology
	mi, _ := m.Update(topologyMsg{err: fmt.Errorf("nodes is forbidden")})
	m = asModel(t, mi)
	body := strings.Join(frame(m), "\n")
	if m.errMsg != "nodes is forbidden" || !strings.Contains(body, "could not be fetched") ||
		strings.Contains(body, "no node and no pod") || strings.Contains(body, "loading") {
		t.Fatalf("errMsg=%q body:\n%s", m.errMsg, body)
	}

	m = topoModel(t, 120, 30, observedUsage, threeNodes())
	mi, _ = m.Update(topologyMsg{err: fmt.Errorf("marked selection: timeout")})
	m = asModel(t, mi)
	if len(m.topoNodes) != 3 || !m.topoX.usage.Complete() {
		t.Fatalf("a failed fetch must keep the topology on screen: %d nodes, usage %+v", len(m.topoNodes), m.topoX.usage)
	}
	if title := strip(m.topoTitle()); !strings.Contains(title, "last fetch failed") {
		t.Fatalf("title=%q", title)
	}
}

// TestTopologyPartialSamplesAreALowerBound: a node whose pods are not all
// sampled shows its usage as "≥", in the row, in the block and in the title.
func TestTopologyPartialSamplesAreALowerBound(t *testing.T) {
	nodes := threeNodes()
	hot := &nodes[1] // 2 pods, one loses its CPU sample
	hot.Pods[1].HasCPUUsed, hot.Pods[1].CPUUsed = false, 0
	hot.UsedCPU, hot.SampledCPU = hot.Pods[0].CPUUsed, 1
	m := topoModel(t, 140, 30, observedUsage, nodes)
	row := frame(m)[frameLine(t, m, func(l string) bool { return strings.Contains(l, "node-hot") })]
	if strings.Count(row, "≥") != 1 || !strings.Contains(row, "≥19%") {
		t.Fatalf("partial CPU usage must read as a lower bound, memory must not: %q", row)
	}
	body := strings.Join(frame(m), "\n")
	for _, want := range []string{"≥ 1.50 (19%) · only 1 of 2 pods have a sample", "partial on 1 nodes (≥)"} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in:\n%s", want, body)
		}
	}
	other := frame(m)[frameLine(t, m, func(l string) bool { return strings.Contains(l, "node-warm") })]
	if strings.Contains(other, "≥") {
		t.Fatalf("fully sampled node marked partial: %q", other)
	}
}

// TestTopologyMarksScopeTheView: marked nodes narrow the topology to those
// nodes (marks scope the analysis views), and the title says so.
func TestTopologyMarksScopeTheView(t *testing.T) {
	m := plainModel(t)
	nodeType := model.ResourceType{Version: "v1", Kind: "Node", Resource: "nodes"}
	m.marked = map[string]model.ResourceObject{
		"/node-hot": {Type: nodeType, Name: "node-hot"},
	}
	msg := m.topologyObserver()(context.Background(), threeNodes())
	if msg.err != nil || len(msg.nodes) != 1 || msg.nodes[0].Name != "node-hot" || msg.scope != "1 marked" {
		t.Fatalf("marked node must scope the topology: %+v", msg)
	}
	// No Prometheus in this model: usage is explicitly unavailable.
	if msg.usage.Available() || msg.usage.Reason == "" || msg.nodes[0].HasUsedCPU {
		t.Fatalf("usage must be unavailable with a reason: %+v", msg.usage)
	}
	m.screen = screenTopology
	m.setTopology(msg)
	if title := strip(m.topoTitle()); !strings.Contains(title, "1 marked") || !strings.Contains(title, "usage unavailable") {
		t.Fatalf("title=%q", title)
	}

	// Marked pods keep those pods, and the reserved totals follow them.
	podType := model.ResourceType{Version: "v1", Kind: "Pod", Resource: "pods", Namespaced: true}
	m.marked = map[string]model.ResourceObject{
		"prod/worker-2": {Type: podType, Namespace: "prod", Name: "worker-2"},
		"demo/web-1":    {Type: podType, Namespace: "demo", Name: "web-1"},
	}
	msg = m.topologyObserver()(context.Background(), threeNodes())
	if msg.err != nil || len(msg.nodes) != 2 || msg.scope != "2 marked" {
		t.Fatalf("marked pods must scope the topology: %+v", msg)
	}
	for _, n := range msg.nodes {
		if len(n.Pods) != 1 || n.ReqCPU != n.Pods[0].CPUReq {
			t.Fatalf("%s: pods=%d reserved=%v, want the marked pod only", n.Name, len(n.Pods), n.ReqCPU)
		}
	}
}

// TestTopologyInBothKeymaps: after the vim and copy stories, the view keeps
// its frame in both keymaps (footer on one line, help overlay within the
// terminal, 'Y' advertised) and the vim motions drive it: j/k move the
// selection, ctrl+d scrolls the list without moving it, l drills.
func TestTopologyInBothKeymaps(t *testing.T) {
	for _, vim := range []bool{false, true} {
		m := topoModel(t, 110, 30, observedUsage, bigTopology(120, 4, true))
		if vim {
			m = vimOn(m)
			m.layout()
		}
		plain := strings.Count(m.View().Content, "\n") + 1
		if plain > m.height {
			t.Fatalf("vim=%v: frame has %d lines on a %d-line terminal", vim, plain, m.height)
		}
		km := m.screenKeymap()
		if bindingIndex(km.short, m.keys.Copy) < 0 {
			t.Fatalf("vim=%v: the footer must advertise the copy key", vim)
		}
		for i, group := range km.full {
			if len(group) > helpRows {
				t.Fatalf("vim=%v: help column %d has %d bindings, the overlay holds %d", vim, i, len(group), helpRows)
			}
		}
		for _, b := range []struct {
			name string
			idx  int
		}{{"sort", bindingIndex(km.full[1], m.keys.Sort)}, {"pressure only", bindingIndex(km.full[1], m.keys.WarnOnly)}} {
			if b.idx < 0 {
				t.Fatalf("vim=%v: the help must list %s", vim, b.name)
			}
		}

		down, scroll, open := tea.KeyPressMsg{Code: tea.KeyDown}, tea.KeyPressMsg{Code: tea.KeyPgDown}, tea.KeyPressMsg{Code: tea.KeyEnter}
		if vim {
			down, scroll, open = runeKey('j'), ctrl('d'), runeKey('l')
		}
		mi, _ := m.handleKey(down)
		m = asModel(t, mi)
		mi, _ = m.handleKey(down)
		m = asModel(t, mi)
		if m.topoSel != 2 {
			t.Fatalf("vim=%v: two downs selected node %d, want 2", vim, m.topoSel)
		}
		off := m.topo.YOffset()
		mi, _ = m.handleKey(scroll)
		m = asModel(t, mi)
		if m.topo.YOffset() <= off || m.topoSel != 2 {
			t.Fatalf("vim=%v: a page motion must scroll the list and keep the selection (offset %d → %d, sel %d)",
				vim, off, m.topo.YOffset(), m.topoSel)
		}

		mi, _ = m.handleKey(tea.KeyPressMsg{Code: '?', Text: "?"})
		m = asModel(t, mi)
		if got := strings.Count(m.View().Content, "\n") + 1; got > m.height {
			t.Fatalf("vim=%v: frame has %d lines with the help open on a %d-line terminal", vim, got, m.height)
		}
		if h := m.topo.Height(); h != m.bodyH-m.topoGeometry().bandH {
			t.Fatalf("vim=%v: list height %d, body %d", vim, h, m.bodyH)
		}
		mi, _ = m.handleKey(tea.KeyPressMsg{Code: '?', Text: "?"})
		m = asModel(t, mi)

		want := m.topoNodes[2].Name
		mi, _ = m.handleKey(open)
		m = asModel(t, mi)
		if m.screen != screenList || m.drillNode != want {
			t.Fatalf("vim=%v: open must drill to %s (screen=%d node=%q)", vim, want, m.screen, m.drillNode)
		}
	}
}
