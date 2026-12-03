package ui

// CRD printer columns (FR-047): a custom resource lists with the columns its
// CustomResourceDefinition declares, like `kubectl get`. Priority 0 columns
// show by default, the others (kubectl's `-o wide` ones) wait in the 'C'
// chooser. The definition travels with the list result and is compiled once
// per type; rendering a frame never touches the API.

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iadvize/idz-k8s/internal/kube"
	"github.com/iadvize/idz-k8s/internal/model"
)

// printerColsUpdate carries a type's printer columns from the list command
// to the model. ok=false means "nothing learned" (not a CRD, or the read
// failed and will be retried): the model keeps what it has.
type printerColsUpdate struct {
	key  string
	cols []model.PrinterColumn
	ok   bool
}

// printerColSet is one type's compiled printer columns.
type printerColSet struct {
	src   []model.PrinterColumn
	evals []*kube.PrinterColumnEval
}

// curatedCRDKinds keep their hand-written columns; their printer columns are
// only offered in the chooser.
var curatedCRDKinds = map[string]bool{"NodeClaim": true}

// fetchPrinterColumns reads a custom type's printer columns for the list
// command. The client caches them, so only the first list of a type pays
// the GET; its own short timeout keeps a slow CRD read from holding the list.
func fetchPrinterColumns(ctx context.Context, c *kube.Client, t model.ResourceType) printerColsUpdate {
	if !t.IsCRD {
		return printerColsUpdate{}
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cols, err := c.PrinterColumns(ctx, t)
	if err != nil {
		return printerColsUpdate{}
	}
	return printerColsUpdate{key: t.Key(), cols: cols, ok: true}
}

// applyPrinterColumns stores a type's printer columns when they changed.
// The columns of the current list may change under a sort that was resolved
// against the generic ones, so the sorted column is followed by title.
func (m *Model) applyPrinterColumns(p printerColsUpdate) {
	if !p.ok {
		return
	}
	if cur, known := m.printerCols[p.key]; known && slices.Equal(cur.src, p.cols) {
		return
	}
	current := p.key == m.curType.Key()
	sortTitle, sortAsc := "", m.sortAsc
	if current {
		if cols := m.columnsForType(); m.sortCol >= 1 && m.sortCol <= len(cols) {
			sortTitle = cols[m.sortCol-1].title
		} else if pref := m.cfg.ViewPrefs[p.key]; pref.SortCol != "" {
			sortTitle, sortAsc = pref.SortCol, pref.SortAsc
		}
	}
	set := printerColSet{src: p.cols}
	for _, pc := range p.cols {
		// A path the parser rejects is skipped: the API server would not
		// have accepted it either.
		if ev, err := kube.CompilePrinterColumn(pc); err == nil {
			set.evals = append(set.evals, ev)
		}
	}
	if m.printerCols == nil {
		m.printerCols = map[string]printerColSet{}
	}
	m.printerCols[p.key] = set
	if !current {
		return
	}
	m.sortCol = -1
	for i, c := range m.columnsForType() {
		if sortTitle != "" && c.title == sortTitle {
			m.sortCol, m.sortAsc = i+1, sortAsc
			break
		}
	}
}

// crdColumns is the layout of a custom resource that declares printer
// columns: NAMESPACE and NAME, the declared columns in their order, then the
// tool's own STATUS and AGE as chooser-only extras unless the CRD already
// prints a column of that name. ok=false keeps the generic columns: no
// printer columns known (none declared, CRD unreadable) or a curated kind.
func (m *Model) crdColumns(ns, name, status, age listColumn) ([]listColumn, bool) {
	set := m.printerCols[m.curType.Key()]
	if len(set.evals) == 0 || curatedCRDKinds[m.curType.Kind] {
		return nil, false
	}
	cols := make([]listColumn, 0, len(set.evals)+4)
	if m.curType.Namespaced {
		cols = append(cols, ns)
	}
	cols = append(cols, name)
	for _, ev := range set.evals {
		c := printerListColumn(ev)
		// Titles identify columns in the saved prefs: a second column of
		// the same name is numbered instead of dropped.
		base := c.title
		for n := 2; hasTitle(cols, c.title); n++ {
			c.title = base + " " + strconv.Itoa(n)
		}
		cols = append(cols, c)
	}
	for _, extra := range []listColumn{status, age} {
		if !hasTitle(cols, extra.title) {
			extra.off = true
			cols = append(cols, extra)
		}
	}
	return cols, true
}

// withPrinterExtras appends, chooser-only, the printer columns a curated
// kind does not already cover under the same title.
func (m *Model) withPrinterExtras(cols []listColumn) []listColumn {
	for _, ev := range m.printerCols[m.curType.Key()].evals {
		c := printerListColumn(ev)
		if hasTitle(cols, c.title) {
			continue
		}
		c.off = true
		cols = append(cols, c)
	}
	return cols
}

// printerListColumn turns one compiled printer column into a list column:
// kubectl's upper-cased header, an age for `date`, and a sort by the real
// value for `date`, `integer` and `number` (objects without a value sort
// last ascending, like every other column).
func printerListColumn(ev *kube.PrinterColumnEval) listColumn {
	pc := ev.Column()
	col := listColumn{
		title: strings.ToUpper(pc.Name),
		off:   pc.Priority > 0,
		cell: func(m *Model, o model.ResourceObject) string {
			return orDash(cleanCell(ev.Text(o.Raw, m.now())))
		},
	}
	switch pc.Type {
	case "integer", "number":
		col.less = func(a, b model.ResourceObject) bool {
			va, oka := ev.Number(a.Raw)
			vb, okb := ev.Number(b.Raw)
			if oka != okb {
				return oka
			}
			if va != vb {
				return va < vb
			}
			return a.Name < b.Name
		}
	case "date":
		// Ascending age = most recent first, the order of the AGE column.
		col.less = func(a, b model.ResourceObject) bool {
			ta, oka := ev.Time(a.Raw)
			tb, okb := ev.Time(b.Raw)
			return ageLess(ta, oka, tb, okb, a.Name, b.Name)
		}
	}
	return col
}

// ageLess orders two timestamps as ages (the younger first), value-less
// rows last, names breaking ties.
func ageLess(ta time.Time, oka bool, tb time.Time, okb bool, nameA, nameB string) bool {
	if oka != okb {
		return oka
	}
	if !ta.Equal(tb) {
		return ta.After(tb)
	}
	return nameA < nameB
}

func hasTitle(cols []listColumn, title string) bool {
	for _, c := range cols {
		if c.title == title {
			return true
		}
	}
	return false
}

// cleanCell makes a free-text value safe for a one-line table cell: control
// characters (newlines, tabs, escape sequences smuggled in a status message)
// become spaces. A raw newline would wrap the row and shift every mouse
// coordinate below it.
func cleanCell(s string) string {
	if strings.IndexFunc(s, isControl) < 0 {
		return s
	}
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if isControl(r) {
			return ' '
		}
		return r
	}, s)), " ")
}

func isControl(r rune) bool { return r < 0x20 || (r >= 0x7f && r <= 0x9f) }
