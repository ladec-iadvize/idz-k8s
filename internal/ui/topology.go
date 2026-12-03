package ui

// Topology view (US4, FR-013 vNext): a pressure heat grid of every node, the
// nodes collapsed to one row each (reserved AND observed gauges), and the
// selected node expanded to its pod table.
//
// The body is split in two: a BAND of fixed lines (rule, legend, heat grid,
// column header) rendered at View time, and the m.topo viewport below it for
// the node list. topoGeometry() is the single source of the band's geometry:
// the renderer, the viewport height and the mouse mapping all read it.

import (
	"context"
	"fmt"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/iadvize/idz-k8s/internal/kube"
	"github.com/iadvize/idz-k8s/internal/model"
	"github.com/iadvize/idz-k8s/internal/ui/components"
)

// topoSort is the order of the nodes, in the grid and in the list alike.
type topoSort int

const (
	topoSortPressure topoSort = iota // default: hottest first
	topoSortName
	topoSortPods
	topoSortCPUReq
	topoSortCPUUsed
	topoSortMemReq
	topoSortMemUsed
	topoSortCount
)

// topoTitles are the list's column titles; column i sorts by topoSort(i+1).
var topoTitles = [...]string{"NODE", "PODS", "CPU REQ", "CPU USED", "MEM REQ", "MEM USED"}

const (
	topoCellW     = 3  // one grid cell: "[█]" selected, "(█)" search match, " █ " otherwise
	topoBandHead  = 2  // band lines above the grid: rule + legend
	topoMeterPad  = 7  // a meter cell besides its gauge: "[" "]" " " and "100%"
	topoGaugeW    = 10 // gauge width a meter cell asks for
	topoGaugeMin  = 4  // … shrinks to before node names get truncated
	topoGaugeMax  = 20 // … and never exceeds on a very wide terminal
	topoDetailW   = 12 // gauge width of the expanded node's capacity lines
	topoRevealMax = 5  // matching pods a search reveals under a collapsed node
)

// topoState is the view's own state; the visible nodes, the selection and
// the list's node lines stay in Model.topoNodes/topoSel/topoNodeLines.
type topoState struct {
	all     []model.TopologyNode // as fetched; Model.topoNodes is filtered and sorted
	usage   model.TopologyUsage
	scope   string // "3 marked" when marks narrowed the view
	loaded  bool   // a fetch answered with a topology
	failed  bool   // the last fetch failed: nothing new to show
	partial int    // nodes whose observed usage misses some of their pods
	sort    topoSort
	sortAsc bool
	hotOnly bool   // 'w': nodes under pressure only
	query   string // search query the list was rendered with
	width   int    // terminal width the list was rendered with
	matched []bool // per visible node: the search matches it or one of its pods
	selH    int    // lines of the selected node's expanded block
}

// topoGeom is the band's geometry.
type topoGeom struct {
	perRow  int // grid cells per row
	rows    int // grid rows needed for every node
	visible int // grid rows shown
	first   int // first grid row shown (windowed around the selection)
	bandH   int // lines above the list viewport
}

// headerY is the band line of the column header (≥ bandH when it is cut off).
func (g topoGeom) headerY() int { return topoBandHead + g.visible }

// topoGeometry resolves the band from the terminal size, the node count and
// the selection. The grid takes at most a third of the body and always
// leaves the list a few lines; past that it shows a window of rows that
// follows the selection.
func (m Model) topoGeometry() topoGeom {
	g := topoGeom{perRow: m.width / topoCellW}
	if g.perRow < 1 {
		g.perRow = 1
	}
	g.rows = (len(m.topoNodes) + g.perRow - 1) / g.perRow
	limit := m.bodyH / 3
	if room := m.bodyH - topoBandHead - 1 - 3; limit > room {
		limit = room
	}
	if limit < 0 {
		limit = 0
	}
	g.visible = g.rows
	if g.visible > limit {
		g.visible = limit
	}
	if g.visible > 0 {
		g.first = m.topoSel/g.perRow - g.visible/2
		if g.first > g.rows-g.visible {
			g.first = g.rows - g.visible
		}
		if g.first < 0 {
			g.first = 0
		}
	}
	g.bandH = topoBandHead + g.visible + 1
	if g.bandH > m.bodyH-1 {
		g.bandH = m.bodyH - 1
	}
	if g.bandH < 0 {
		g.bandH = 0
	}
	return g
}

func (m *Model) openTopology() (tea.Model, tea.Cmd) {
	m.screen = screenTopology
	m.topoX.loaded, m.topoX.failed = false, false
	m.topoX.all, m.topoNodes, m.topoNodeLines, m.topoX.matched = nil, nil, nil, nil
	m.setContent(screenTopology, "")
	m.layout()
	return m, m.fetchTopology()
}

// topologyObserver captures what the topology fetch needs besides the
// placement: the marks that scope the view (marked nodes keep those nodes,
// anything else keeps the pods it owns) and the metrics client.
func (m Model) topologyObserver() func(context.Context, []model.TopologyNode) topologyMsg {
	cl, mc, exactNS := m.client, m.metrics, exactNamespace(m.client.Namespace)
	marked := make([]model.ResourceObject, 0, len(m.marked))
	for _, o := range m.marked {
		marked = append(marked, o)
	}
	return func(ctx context.Context, nodes []model.TopologyNode) topologyMsg {
		var msg topologyMsg
		if len(marked) > 0 {
			var keepNodes, keepPods map[string]bool
			var others []model.ResourceObject
			for _, o := range marked {
				if o.Type.Kind == "Node" {
					if keepNodes == nil {
						keepNodes = map[string]bool{}
					}
					keepNodes[o.Name] = true
					continue
				}
				others = append(others, o)
			}
			if len(others) > 0 {
				var err error
				if keepPods, err = kube.ResolveMarkedPods(ctx, cl, others); err != nil {
					// Showing the whole cluster under a marked selection
					// would mislead: fail the fetch instead.
					return topologyMsg{err: fmt.Errorf("marked selection: %w", err)}
				}
			}
			nodes = kube.ScopeTopology(nodes, keepNodes, keepPods)
			msg.scope = fmt.Sprintf("%d marked", len(marked))
		}
		msg.usage = mc.ObserveTopology(ctx, nodes, exactNS)
		msg.nodes = nodes
		return msg
	}
}

// setTopology takes a fetch result in. A failed fetch keeps whatever was
// shown and says so: an error must never read as an empty cluster.
func (m *Model) setTopology(msg topologyMsg) {
	if msg.err != nil {
		m.topoX.failed = true
		m.renderTopologyView()
		return
	}
	m.topoX.usage, m.topoX.scope = msg.usage, msg.scope
	m.renderTopology(msg.nodes)
}

// renderTopology replaces the nodes, keeping the selection on the same node
// when it is still there.
func (m *Model) renderTopology(nodes []model.TopologyNode) {
	keep := ""
	if n, ok := m.topoSelected(); ok {
		keep = n.Name
	}
	m.topoX.all, m.topoX.loaded, m.topoX.failed = nodes, true, false
	m.topoX.partial = 0
	for _, n := range nodes {
		if topoPartial(n.HasUsedCPU, n.SampledCPU, n) || topoPartial(n.HasUsedMem, n.SampledMem, n) {
			m.topoX.partial++
		}
	}
	m.applyTopoView(keep)
}

// applyTopoView rebuilds the visible nodes (pressure-only filter, sort) and
// selects `keep` when it is among them, the first node otherwise.
func (m *Model) applyTopoView(keep string) {
	nodes := make([]model.TopologyNode, 0, len(m.topoX.all))
	for _, n := range m.topoX.all {
		if m.topoX.hotOnly && n.Pressure().Level < model.HealthWarning {
			continue
		}
		nodes = append(nodes, n)
	}
	by, asc := m.topoX.sort, m.topoX.sortAsc
	sort.SliceStable(nodes, func(i, j int) bool {
		c := topoCompare(by, nodes[i], nodes[j])
		if c == 0 {
			return nodes[i].Name < nodes[j].Name
		}
		return (c < 0) == asc
	})
	m.topoNodes, m.topoSel = nodes, 0
	for i, n := range nodes {
		if keep != "" && n.Name == keep {
			m.topoSel = i
			break
		}
	}
	m.renderTopologyView()
	m.topoKeepVisible()
}

// topoCompare orders two nodes by one sort key. Unknown values (no capacity,
// usage not observed) sort below every known one.
func topoCompare(by topoSort, a, b model.TopologyNode) int {
	known := func(v float64, ok bool) float64 {
		if !ok {
			return -1
		}
		return v
	}
	var x, y float64
	switch by {
	case topoSortName:
		return strings.Compare(a.Name, b.Name)
	case topoSortPods:
		x, y = float64(len(a.Pods)), float64(len(b.Pods))
	case topoSortCPUReq:
		x, y = known(a.CPUReserved()), known(b.CPUReserved())
	case topoSortCPUUsed:
		x, y = known(a.CPUUsedFrac()), known(b.CPUUsedFrac())
	case topoSortMemReq:
		x, y = known(a.MemReserved()), known(b.MemReserved())
	case topoSortMemUsed:
		x, y = known(a.MemUsedFrac()), known(b.MemUsedFrac())
	default:
		pa, pb := a.Pressure(), b.Pressure()
		if pa.Level != pb.Level {
			return int(pa.Level) - int(pb.Level)
		}
		x, y = known(pa.Frac, pa.Known), known(pb.Frac, pb.Known)
	}
	switch {
	case x < y:
		return -1
	case x > y:
		return 1
	}
	return 0
}

func (m Model) topoSelected() (model.TopologyNode, bool) {
	if m.topoSel < 0 || m.topoSel >= len(m.topoNodes) {
		return model.TopologyNode{}, false
	}
	return m.topoNodes[m.topoSel], true
}

// topoGlyph is a node's heat mark. It carries the pressure without color:
// shades for the utilization, the house ! and ✗ for a node condition.
func topoGlyph(n model.TopologyNode, p model.TopologyPressure) string {
	switch {
	case n.Status == model.HealthError:
		return "✗"
	case n.Status == model.HealthWarning:
		return "!"
	case !p.Known:
		return "?"
	case p.Frac >= model.TopologyHot:
		return "█"
	case p.Frac >= model.TopologyWarn:
		return "▓"
	case p.Frac >= model.TopologyBusy:
		return "▒"
	default:
		return "░"
	}
}

// topoHeat renders a node's glyph in its pressure color.
func (m Model) topoHeat(n model.TopologyNode) string {
	p := n.Pressure()
	g := topoGlyph(n, p)
	if !p.Known && n.Status == model.HealthOk {
		return m.theme.Faint.Render(g)
	}
	return m.nodeStyle(p.Level).Render(g)
}

// topoLabel is a node's name, with its condition when it is not Ready.
func topoLabel(n model.TopologyNode) string {
	if n.Status == model.HealthOk || n.Reason == "" || n.Reason == "unscheduled" {
		return n.Name
	}
	return n.Name + " · " + n.Reason
}

// topoWidths resolves the list's six columns the house way: content-driven,
// filling the terminal, shrinking proportionally when it is narrow.
func (m Model) topoWidths() []int {
	needs := make([]int, len(topoTitles))
	mins := make([]int, len(topoTitles))
	for i, t := range topoTitles {
		titleW := len([]rune(t))
		if m.topoX.sort == topoSort(i+1) {
			titleW += 2 // sort arrow
		}
		needs[i], mins[i] = titleW, colMin(titleW)
		if i >= 2 && needs[i] < topoGaugeW+topoMeterPad {
			needs[i] = topoGaugeW + topoMeterPad
		}
	}
	for _, n := range m.topoNodes {
		if l := 2 + len([]rune(topoLabel(n))); l > needs[0] {
			needs[0] = l
		}
		if l := len(fmt.Sprint(len(n.Pods))); l > needs[1] {
			needs[1] = l
		}
	}
	if mins[0] < 14 {
		mins[0] = 14
	}
	// A narrow terminal shortens the gauges before it truncates node names.
	avail := m.width - len(needs)
	total := needs[0] + needs[1] + 4*needs[2]
	for total > avail && needs[2] > topoGaugeMin+topoMeterPad {
		for i := 2; i < len(needs); i++ {
			if needs[i] > mins[i] {
				needs[i]--
				total--
			}
		}
	}
	return fitColumns(needs, mins, avail)
}

// topoWhyUnknown words a missing fraction. The three cases must stay apart:
// the metric was not observed at all, the node has no capacity to compare
// with, or its pods have no sample.
func topoWhyUnknown(observed bool, alloc float64) string {
	switch {
	case !observed:
		return "unavailable"
	case alloc <= 0:
		return "—"
	default:
		return "no samples"
	}
}

// topoPartial reports an observed usage that misses some of the node's pods:
// the sum is then a lower bound and is shown as one ("≥").
func topoPartial(has bool, sampled int, n model.TopologyNode) bool {
	return has && sampled < len(n.Pods)
}

// topoUnavailable words the missing usage with its reason.
func topoUnavailable(u model.TopologyUsage) string {
	if u.Reason == "" {
		return "unavailable"
	}
	return "unavailable — " + u.Reason
}

// topoMeter renders one utilization cell: gauge and percentage, or why the
// value is unknown — never a guess. partial marks a lower bound ("≥"), plain
// drops the colors (selected row).
func (m Model) topoMeter(frac float64, ok bool, why string, w int, partial, plain bool) string {
	if !ok {
		cell := padTo(why, w)
		if plain {
			return cell
		}
		return m.theme.Faint.Render(cell)
	}
	pct := int(frac*100 + 0.5)
	if pct > 999 {
		pct = 999
	}
	num := fmt.Sprintf("%3d%%", pct)
	if partial {
		num = fmt.Sprintf("≥%d%%", pct)
	}
	numW := len([]rune(num))
	styled := num
	if !plain {
		styled = m.pctStyle(frac).Render(num)
	}
	gw := w - 3 - numW
	if gw > topoGaugeMax {
		gw = topoGaugeMax
	}
	if gw < topoGaugeMin {
		pad := w - numW
		if pad < 0 {
			pad = 0
		}
		return strings.Repeat(" ", pad) + styled
	}
	if plain {
		return padTo(components.Gauge(frac, gw)+" "+num, w)
	}
	return padTo2(m.coloredGauge(frac, gw)+" "+styled, w)
}

// pctStyle colors a percentage like the gauge next to it.
func (m Model) pctStyle(frac float64) lipgloss.Style {
	switch {
	case frac >= model.TopologyHot:
		return m.theme.Error
	case frac >= model.TopologyWarn:
		return m.theme.Warning
	default:
		return m.theme.Ok
	}
}

// topoRow renders a node's collapsed entry: heat mark, name, pod count and
// the four meters (reserved and used, CPU and memory).
func (m Model) topoRow(n model.TopologyNode, w []int, selected bool) string {
	u := m.topoX.usage
	cells := make([]string, 0, len(w))
	name := padTo(topoLabel(n), w[0]-2)
	switch {
	case selected:
		cells = append(cells, topoGlyph(n, n.Pressure())+" "+name)
	case n.Status != model.HealthOk:
		cells = append(cells, m.topoHeat(n)+" "+m.nodeStyle(n.Status).Render(name))
	default:
		cells = append(cells, m.topoHeat(n)+" "+name)
	}
	cells = append(cells, padLeft(fmt.Sprint(len(n.Pods)), w[1]))
	f, ok := n.CPUReserved()
	cells = append(cells, m.topoMeter(f, ok, "—", w[2], false, selected))
	f, ok = n.CPUUsedFrac()
	cells = append(cells, m.topoMeter(f, ok, topoWhyUnknown(u.CPU, n.AllocCPU), w[3],
		topoPartial(n.HasUsedCPU, n.SampledCPU, n), selected))
	f, ok = n.MemReserved()
	cells = append(cells, m.topoMeter(f, ok, "—", w[4], false, selected))
	f, ok = n.MemUsedFrac()
	cells = append(cells, m.topoMeter(f, ok, topoWhyUnknown(u.Mem, n.AllocMem), w[5],
		topoPartial(n.HasUsedMem, n.SampledMem, n), selected))
	line := strings.Join(cells, " ")
	if selected {
		return m.theme.TableSelected.Render(padTo2(line, m.width))
	}
	return line
}

// topoCapacity renders the two capacity lines of one metric for the expanded
// node: reserved over allocatable, then observed usage, gauges aligned.
func (m Model) topoCapacity(label string, req, alloc, used float64, has, observed bool, sampled, pods int,
	format func(float64) string) []string {
	pct := func(f float64) string { return fmt.Sprintf("%d%%", int(f*100+0.5)) }
	reserved := format(req) + m.theme.Faint.Render(" — no allocatable capacity")
	if alloc > 0 {
		f := req / alloc
		reserved = fmt.Sprintf("%s %s / %s (%s) · free %s", m.coloredGauge(f, topoDetailW),
			format(req), format(alloc), pct(f), format(alloc-req))
	}
	atLeast := ""
	if observed && has && sampled < pods {
		atLeast = "≥ "
	}
	var observedLine string
	switch {
	case !observed:
		observedLine = m.theme.Faint.Render(topoUnavailable(m.topoX.usage) + " (nothing is estimated)")
	case !has:
		observedLine = m.theme.Faint.Render("no samples for its pods (nothing is estimated)")
	case alloc > 0:
		f := used / alloc
		observedLine = fmt.Sprintf("%s %s%s (%s)", m.coloredGauge(f, topoDetailW), atLeast, format(used), pct(f))
	default:
		observedLine = atLeast + format(used)
	}
	if atLeast != "" {
		observedLine += m.theme.Faint.Render(fmt.Sprintf(" · only %d of %d pods have a sample", sampled, pods))
	}
	return []string{
		"    " + label + "  reserved " + reserved,
		"         used     " + observedLine,
	}
}

// topoExpanded renders the selected node's block: capacity lines, then its
// pod table (biggest footprint first, as the data layer ranks them).
func (m Model) topoExpanded(n model.TopologyNode) []string {
	u := m.topoX.usage
	lines := m.topoCapacity("CPU", n.ReqCPU, n.AllocCPU, n.UsedCPU, n.HasUsedCPU, u.CPU, n.SampledCPU, len(n.Pods), components.FormatCPU)
	lines = append(lines, m.topoCapacity("MEM", n.ReqMem, n.AllocMem, n.UsedMem, n.HasUsedMem, u.Mem, n.SampledMem, len(n.Pods), components.FormatMemory)...)
	if len(n.Pods) == 0 {
		return append(lines, m.theme.Faint.Render("    no pod of this scope runs on this node"))
	}

	titles := []string{"POD", "CPU REQ", "CPU USED", "MEM REQ", "MEM USED"}
	needs := []int{5, 13, 9, 13, 9}
	mins := []int{14, 9, 8, 9, 8}
	for _, p := range n.Pods {
		if l := 2 + len([]rune(p.Namespace+"/"+p.Name)); l > needs[0] {
			needs[0] = l
		}
	}
	w := fitColumns(needs, mins, m.width-4-len(needs))
	head := "    " + padTo(titles[0], w[0])
	for i := 1; i < len(titles); i++ {
		head += " " + padLeft(titles[i], w[i])
	}
	lines = append(lines, m.theme.Faint.Render(head))

	// A request cell: the value, then its share of the node (colored like
	// the gauges) — "which pod fills the node".
	reqCell := func(v, alloc float64, cw int, format func(float64) string) string {
		val := "—"
		if v > 0 {
			val = format(v)
		}
		if alloc <= 0 || cw < 10 {
			return padLeft(val, cw)
		}
		return padLeft(val, cw-5) + " " + m.pctCell(v/alloc)
	}
	usedCell := func(v float64, has bool, cw int, format func(float64) string) string {
		if !has {
			return padLeft("—", cw)
		}
		return padLeft(format(v), cw)
	}
	for _, p := range n.Pods {
		lines = append(lines, "    "+p.Status.Symbol()+" "+padTo(p.Namespace+"/"+p.Name, w[0]-2)+
			" "+reqCell(p.CPUReq, n.AllocCPU, w[1], components.FormatCPU)+
			" "+usedCell(p.CPUUsed, p.HasCPUUsed, w[2], components.FormatCPU)+
			" "+reqCell(p.MemReq, n.AllocMem, w[3], components.FormatMemory)+
			" "+usedCell(p.MemUsed, p.HasMemUsed, w[4], components.FormatMemory))
	}
	return lines
}

// topoReveal lists the pods of a collapsed node that match the search, so
// '/' still answers "which node runs this pod" without expanding every node.
func topoReveal(n model.TopologyNode, query string) (lines []string, matched bool) {
	if query == "" {
		return nil, false
	}
	matched = strings.Contains(strings.ToLower(topoLabel(n)), query)
	more := 0
	for _, p := range n.Pods {
		name := p.Namespace + "/" + p.Name
		if !strings.Contains(strings.ToLower(name), query) {
			continue
		}
		matched = true
		if len(lines) == topoRevealMax {
			more++
			continue
		}
		lines = append(lines, "    ↳ "+p.Status.Symbol()+" "+name)
	}
	if more > 0 {
		lines = append(lines, fmt.Sprintf("    ↳ … %d more matching pods — select the node to see them all", more))
	}
	return lines, matched
}

// renderTopologyView renders the node list from state into the viewport
// (selection moves, sort changes, searches and resizes all re-render).
func (m *Model) renderTopologyView() {
	query := ""
	if m.searchScreen == screenTopology {
		query = m.searchQuery
	}
	m.topoX.query, m.topoX.width = query, m.width
	low := strings.ToLower(query)

	w := m.topoWidths()
	lines := make([]string, 0, len(m.topoNodes)+16)
	m.topoNodeLines = make([]int, 0, len(m.topoNodes))
	m.topoX.matched = make([]bool, len(m.topoNodes))
	m.topoX.selH = 0
	for i, n := range m.topoNodes {
		m.topoNodeLines = append(m.topoNodeLines, len(lines))
		lines = append(lines, m.topoRow(n, w, i == m.topoSel))
		reveal, matched := topoReveal(n, low)
		m.topoX.matched[i] = matched
		if i == m.topoSel {
			block := m.topoExpanded(n)
			m.topoX.selH = len(block)
			lines = append(lines, block...)
			continue
		}
		lines = append(lines, reveal...)
	}
	if len(m.topoNodes) == 0 {
		lines = append(lines, m.theme.Faint.Render(" "+m.topoEmptyNote()))
	}
	for i, l := range lines {
		lines[i] = xansi.Truncate(l, m.width, "…") // nothing may wrap
	}

	h := m.bodyH - m.topoGeometry().bandH
	if h < 1 {
		h = 1
	}
	m.topo.SetHeight(h)
	// A re-render under an active search must not jump back to the current
	// hit: the scroll position is the user's.
	off := m.topo.YOffset()
	m.setContent(screenTopology, strings.Join(lines, "\n"))
	m.topo.SetYOffset(off)
}

// topoEmptyNote says why the list has no node (empty states explain
// themselves).
func (m Model) topoEmptyNote() string {
	switch {
	case m.topoX.failed:
		return "the topology could not be fetched (error below) — nothing is shown rather than an empty cluster"
	case !m.topoX.loaded:
		return "loading topology…"
	case m.topoX.hotOnly && len(m.topoX.all) > 0:
		return fmt.Sprintf("no node under pressure: all %d are Ready and below %d%% — 'w' shows them again",
			len(m.topoX.all), int(model.TopologyWarn*100))
	case m.topoX.scope != "":
		return "the marked selection (" + m.topoX.scope + ") has no pod on any node — Esc, then Space changes the marks"
	default:
		return "no node and no pod in this scope"
	}
}

// topoKeepVisible scrolls the list so the selected node shows with as much
// of its expanded block as fits, and the next node under it.
func (m *Model) topoKeepVisible() {
	if m.topoSel < 0 || m.topoSel >= len(m.topoNodeLines) {
		return
	}
	line, h := m.topoNodeLines[m.topoSel], m.topo.Height()
	off := m.topo.YOffset()
	last := line + m.topoX.selH
	if m.topoSel < len(m.topoNodes)-1 {
		last++
	}
	if last >= off+h {
		off = last - h + 1
	}
	if line < off {
		off = line
	}
	m.topo.SetYOffset(off)
}

// topoSyncSearch re-renders the list when the search query changed since the
// last render: the renderer reveals the matching pods of collapsed nodes, so
// the generic viewport search must run on fresh content.
func (m *Model) topoSyncSearch() {
	if m.screen != screenTopology || m.searchScreen != screenTopology || !m.topoX.loaded ||
		m.topoX.query == m.searchQuery {
		return
	}
	m.renderTopologyView()
}

// layoutTopology keeps the list viewport under the band after a layout
// change, re-rendering the list when the width changed.
func (m *Model) layoutTopology() {
	if m.screen == screenTopology && m.topoX.loaded && m.topoX.width != m.width {
		m.renderTopologyView()
		m.topoKeepVisible()
		return
	}
	h := m.bodyH - m.topoGeometry().bandH
	if h < 1 {
		h = 1
	}
	m.topo.SetHeight(h)
	if m.screen == screenTopology && m.topoX.loaded {
		m.topoKeepVisible() // a shorter body must not hide the selection
	}
}

// topoTitle is the rule's title: what is shown, in which scope, and whether
// usage was observed.
func (m Model) topoTitle() string {
	scope := m.client.Namespace
	if scope == "" {
		scope = "all namespaces"
	}
	t := fmt.Sprintf("Topology — %d nodes, pods in %s", countRealNodes(m.topoX.all), scope)
	if m.topoX.scope != "" {
		t += " · " + m.topoX.scope
	}
	if m.topoX.hotOnly {
		t += fmt.Sprintf(" · %d under pressure", len(m.topoNodes))
	}
	if m.topoX.loaded {
		switch u := m.topoX.usage; {
		case u.Complete() && m.topoX.partial > 0:
			t += fmt.Sprintf(" · usage observed, partial on %d nodes (≥)", m.topoX.partial)
		case u.Complete():
			t += " · usage observed"
		case u.Available():
			t += " · usage partly " + topoUnavailable(u)
		default:
			t += " · usage " + topoUnavailable(u)
		}
	}
	if m.topoX.failed {
		t += " · last fetch failed"
	}
	w := m.width - 5
	if w < 0 {
		w = 0
	}
	return truncate(t, w)
}

// topoLegend explains the grid: the glyph scale, what the heat is derived
// from and the current order.
func (m Model) topoLegend() string {
	if !m.topoX.loaded {
		if m.topoX.failed {
			return m.theme.Faint.Render("topology not loaded")
		}
		return m.theme.Faint.Render("loading topology…")
	}
	faint := m.theme.Faint.Render
	warn, hot := int(model.TopologyWarn*100), int(model.TopologyHot*100)
	parts := []string{
		m.theme.Ok.Render("░") + faint(fmt.Sprintf("<%d%%", int(model.TopologyBusy*100))),
		m.theme.Ok.Render("▒") + faint(fmt.Sprintf("<%d%%", warn)),
		m.theme.Warning.Render("▓") + faint(fmt.Sprintf("<%d%%", hot)),
		m.theme.Error.Render("█") + faint(fmt.Sprintf("≥%d%%", hot)),
		m.theme.Warning.Render("!") + faint(" condition"),
		m.theme.Error.Render("✗") + faint(" not ready"),
	}
	basis := "heat = max(reserved, used)"
	if !m.topoX.usage.Available() {
		basis = "heat = reserved only"
	}
	order, arrow := "pressure", "↓"
	if m.topoX.sort != topoSortPressure {
		order = strings.ToLower(topoTitles[m.topoX.sort-1])
	}
	if m.topoX.sortAsc {
		arrow = "↑"
	}
	line := strings.Join(parts, " ")
	if g := m.topoGeometry(); g.visible < g.rows {
		line += fmt.Sprintf("  rows %d–%d/%d", g.first+1, g.first+g.visible, g.rows)
	}
	line += "  sort:[" + order + " " + arrow + "]" + faint(" · "+basis)
	return xansi.Truncate(line, m.width, "…")
}

// topoCell renders one grid cell.
func (m Model) topoCell(i int) string {
	g := m.topoHeat(m.topoNodes[i])
	switch {
	case i == m.topoSel:
		return m.theme.TableHeader.Render("[") + g + m.theme.TableHeader.Render("]")
	case i < len(m.topoX.matched) && m.topoX.matched[i]:
		return m.theme.Highlight.Render("(") + g + m.theme.Highlight.Render(")")
	default:
		return " " + g + " "
	}
}

// topoHeader renders the list's column header, sort arrow included.
func (m Model) topoHeader() string {
	w := m.topoWidths()
	head := ""
	for i, t := range topoTitles {
		title := sortArrowTitle(t, m.topoX.sort == topoSort(i+1), m.topoX.sortAsc)
		if i == 1 {
			head += padLeft(title, w[i]) + " "
			continue
		}
		head += padTo(title, w[i]) + " "
	}
	return m.theme.TableHeader.Render(padTo(head, m.width))
}

// topologyBody renders the screen's body: the band, then the list viewport.
func (m Model) topologyBody() string {
	g := m.topoGeometry()
	lines := make([]string, 0, topoBandHead+g.visible+1)
	lines = append(lines, m.rule(m.topoTitle()), m.topoLegend())
	for r := g.first; r < g.first+g.visible; r++ {
		var b strings.Builder
		for i := r * g.perRow; i < (r+1)*g.perRow && i < len(m.topoNodes); i++ {
			b.WriteString(m.topoCell(i))
		}
		lines = append(lines, b.String())
	}
	lines = append(lines, m.topoHeader())
	if len(lines) > g.bandH {
		lines = lines[:g.bandH]
	}
	return strings.Join(append(lines, m.topo.View()), "\n")
}

// topoNodeAtLine maps a list line to the node it belongs to: its row, its
// expanded block or the pods a search revealed under it. -1 past the end.
func (m Model) topoNodeAtLine(line int) int {
	if line < 0 || line >= m.topo.TotalLineCount() {
		return -1
	}
	return sort.SearchInts(m.topoNodeLines, line+1) - 1
}

// topoSelect moves the selection to node i.
func (m *Model) topoSelect(i int) {
	if i < 0 || i >= len(m.topoNodes) || i == m.topoSel {
		return
	}
	m.topoSel = i
	m.renderTopologyView()
	m.topoKeepVisible()
}

// topoSortBy applies a sort: the hottest (or first) node gets the selection,
// like every sortable table.
func (m *Model) topoSortBy(by topoSort, asc bool) {
	m.topoX.sort, m.topoX.sortAsc = by, asc
	m.applyTopoView("")
}

func (m *Model) handleTopologyKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case hit(msg, m.keys.Open):
		if n, ok := m.topoSelected(); ok {
			return m.drillNodePods(n.Name)
		}
		return m, nil
	case hit(msg, m.keys.Sort):
		by := (m.topoX.sort + 1) % topoSortCount
		m.topoSortBy(by, by != topoSortPressure) // pressure: worst first
		return m, nil
	case hit(msg, m.keys.SortDir):
		m.topoSortBy(m.topoX.sort, !m.topoX.sortAsc)
		return m, nil
	case hit(msg, m.keys.WarnOnly):
		m.topoX.hotOnly = !m.topoX.hotOnly
		m.applyTopoView("")
		return m, nil
	}
	switch msg.Code {
	case tea.KeyUp:
		m.topoSelect(m.topoSel - 1)
		return m, nil
	case tea.KeyDown:
		m.topoSelect(m.topoSel + 1)
		return m, nil
	}
	var cmd tea.Cmd
	m.topo, cmd = m.topo.Update(msg)
	return m, cmd
}

// handleTopologyMouse maps a click to the grid, the column header or the
// list. Every offset comes from topoGeometry(): the band moves with the node
// count and the terminal size.
func (m *Model) handleTopologyMouse(ev tea.Mouse, doubleClick func(int) bool) (tea.Model, tea.Cmd) {
	g := m.topoGeometry()
	y := ev.Y - viewportTopY
	node := -1
	switch {
	case y >= g.bandH:
		node = m.topoNodeAtLine(m.topo.YOffset() + y - g.bandH)
	case y == g.headerY():
		if col, ok := houseColumnAt(m.topoWidths(), ev.X); ok {
			if by := topoSort(col + 1); m.topoX.sort == by {
				m.topoSortBy(by, !m.topoX.sortAsc)
			} else {
				m.topoSortBy(by, true)
			}
		}
	case y >= topoBandHead && y < topoBandHead+g.visible:
		col := ev.X / topoCellW
		if i := (g.first+y-topoBandHead)*g.perRow + col; col < g.perRow && i < len(m.topoNodes) {
			node = i
		}
	}
	if node < 0 {
		return m, nil
	}
	m.topoSelect(node)
	if doubleClick(3000 + node) {
		return m.drillNodePods(m.topoNodes[node].Name)
	}
	return m, nil
}
