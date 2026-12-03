package ui

// Table exports of the copy palette (FR-041): each builder turns a table AS
// IT IS ON SCREEN — visible columns in their order, filter and sort applied —
// into plain cells for the clip encoders. Nothing here re-queries or
// re-derives data: the rows are the ones the view already rendered.

import (
	"strconv"
	"strings"
	"time"

	"github.com/iadvize/idz-k8s/internal/clip"
	"github.com/iadvize/idz-k8s/internal/model"
)

// copyListTable exports the main list. With marks (Space) on screen, only
// the marked rows go; marks hidden by the filter do not count — the export
// follows what is visible.
func (m *Model) copyListTable() (clip.Table, string) {
	cols := m.columnsForType()
	t := clip.Table{Headers: make([]string, len(cols))}
	for i, c := range cols {
		t.Headers[i] = c.title
	}
	isMarked := func(o model.ResourceObject) bool {
		_, ok := m.marked[o.Namespace+"/"+o.Name]
		return ok
	}
	onlyMarked := false
	for _, o := range m.rowObjs {
		if isMarked(o) {
			onlyMarked = true
			break
		}
	}
	secrets := strings.EqualFold(m.curType.Kind, "Secret")
	for i, row := range m.win.rows {
		if i >= len(m.rowObjs) {
			break // rows and objects are built together: nothing identifies the rest
		}
		if len(row) == 0 {
			continue
		}
		o := m.rowObjs[i]
		if onlyMarked && !isMarked(o) {
			continue
		}
		cells := append([]string(nil), row[1:]...) // row[0] is the mark column
		if secrets {
			copyMaskSecretCells(o, cells)
		}
		t.Rows = append(t.Rows, cells)
	}
	if onlyMarked {
		return t, "marked rows"
	}
	return t, "rows"
}

// copyMaskSecretCells masks any cell that IS one of the Secret's values: a
// custom column pointed at .data.<key> shows the value in the list, and a
// table export must never carry a Secret value out (invariant 3).
func copyMaskSecretCells(o model.ResourceObject, cells []string) {
	values := map[string]bool{}
	for _, field := range []string{"data", "stringData"} {
		data, _ := o.Raw[field].(map[string]interface{})
		for _, v := range data {
			if s, ok := v.(string); ok && s != "" {
				values[s] = true
			}
		}
	}
	if len(values) == 0 {
		return
	}
	for i, c := range cells {
		if values[strings.TrimSpace(c)] {
			cells[i] = secretMask
		}
	}
}

// copyHouseTable exports a house-style table (usage, sizing, containers)
// from the rows on screen. Two adjustments make it readable as text:
//   - a column that only draws bars is dropped — a gauge has no meaning once
//     pasted, and the figures it pictures sit in the columns next to it;
//   - a repeated title takes the name of its group (AVG → "CPU AVG",
//     "MEMORY AVG"), since a header must identify its column on its own.
func copyHouseTable[R any](m *Model, cols []houseColumn[R], rows []R) clip.Table {
	seen := map[string]int{}
	for _, c := range cols {
		seen[c.title]++
	}
	headers := make([]string, len(cols))
	group := ""
	for i, c := range cols {
		headers[i] = c.title
		switch {
		case c.title == "":
		case seen[c.title] == 1:
			group = c.title
		case group != "":
			headers[i] = group + " " + c.title
		}
	}
	cells := make([][]string, len(rows))
	for i, r := range rows {
		cells[i] = make([]string, len(cols))
		for j, c := range cols {
			cells[i][j] = strings.TrimSpace(clip.Plain(c.cell(m, r)))
		}
	}
	var t clip.Table
	for j, c := range cols {
		bars := len(rows) > 0
		for i := range cells {
			if !copyIsBar(cells[i][j]) {
				bars = false
				break
			}
		}
		if bars {
			continue
		}
		t.Headers = append(t.Headers, headers[j])
		t.Right = append(t.Right, c.right)
		for i := range cells {
			if len(t.Rows) <= i {
				t.Rows = append(t.Rows, nil)
			}
			t.Rows[i] = append(t.Rows[i], cells[i][j])
		}
	}
	return t
}

// copyIsBar reports a cell that is only a gauge: "[■■■□□]", or the dotted
// placeholder drawn when there is no data.
func copyIsBar(cell string) bool {
	if cell == "" {
		return false
	}
	if inner, ok := strings.CutPrefix(cell, "["); ok {
		inner, ok = strings.CutSuffix(inner, "]")
		return ok && strings.Trim(inner, "■□") == ""
	}
	return strings.Trim(cell, "·") == ""
}

// copyHelmTable exports the helm releases as listed (filter and sort
// applied). The titles come from the table itself, minus the sort arrow.
func (m *Model) copyHelmTable() clip.Table {
	var t clip.Table
	for _, c := range m.helmTable.Columns() {
		title := strings.TrimSuffix(strings.TrimSuffix(c.Title, " ↑"), " ↓")
		t.Headers = append(t.Headers, title)
	}
	for _, r := range m.helmWin.rows {
		if copyIsRelease(r) {
			t.Rows = append(t.Rows, append([]string(nil), r...))
		}
	}
	return t
}

// copyIsRelease tells a release from the "loading…" placeholder the table
// holds until the releases arrive: a release always has a namespace.
func copyIsRelease(row []string) bool {
	return len(row) >= 2 && row[0] != "" && row[1] != ""
}

// copyEventsTable exports the events the timeline currently shows (scale,
// kind, severity and '/' filters applied), most recent first. Unlike the
// on-screen rows it carries the absolute time and the full message: an age
// like "5m" means nothing once pasted into a ticket.
func (m *Model) copyEventsTable() clip.Table {
	t := clip.Table{
		Headers: []string{"TIME", "TYPE", "NAMESPACE", "OBJECT", "REASON", "COUNT", "MESSAGE"},
		Right:   []bool{false, false, false, false, false, true, false},
	}
	for _, e := range m.eventsShown {
		count := e.Count
		if count < 1 {
			count = 1
		}
		t.Rows = append(t.Rows, []string{
			e.Time.UTC().Format(time.RFC3339), e.Type, e.Namespace,
			e.ObjKind + "/" + e.ObjName, e.Reason, strconv.Itoa(count), e.Message,
		})
	}
	return t
}
