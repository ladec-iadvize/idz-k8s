package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iadvize/idz-k8s/internal/config"
	"github.com/iadvize/idz-k8s/internal/kube"
	"github.com/iadvize/idz-k8s/internal/model"
)

var appType = model.ResourceType{Group: "argoproj.io", Version: "v1alpha1", Kind: "Application", Resource: "applications", Namespaced: true, IsCRD: true}

var appPrinterCols = []model.PrinterColumn{
	{Name: "Sync Status", Type: "string", JSONPath: ".status.sync.status"},
	{Name: "Health Status", Type: "string", JSONPath: ".status.health.status"},
	{Name: "Replicas", Type: "integer", JSONPath: ".spec.replicas"},
	{Name: "Synced", Type: "date", JSONPath: ".status.operationState.finishedAt"},
	{Name: "Revision", Type: "string", JSONPath: ".status.sync.revision", Priority: 10},
}

func appObject(name, sync, health string, replicas int64, syncedAgo time.Duration) model.ResourceObject {
	raw := map[string]interface{}{
		"metadata": map[string]interface{}{"name": name, "namespace": "argocd"},
		"spec":     map[string]interface{}{},
		"status": map[string]interface{}{
			"sync":   map[string]interface{}{"status": sync, "revision": "abc123"},
			"health": map[string]interface{}{"status": health},
		},
	}
	if replicas >= 0 {
		raw["spec"].(map[string]interface{})["replicas"] = replicas
	}
	if syncedAgo > 0 {
		raw["status"].(map[string]interface{})["operationState"] = map[string]interface{}{
			"finishedAt": time.Now().Add(-syncedAgo).UTC().Format(time.RFC3339),
		}
	}
	return model.ResourceObject{Type: appType, Namespace: "argocd", Name: name, Raw: raw}
}

// crdModel is a list of Argo CD Applications whose CRD columns are not known
// yet: the state between a type switch and its first list result.
func crdModel(t *testing.T) Model {
	t.Helper()
	m := New(&kube.Client{Namespace: ""}, config.Defaults(), "", WithInitialType(appType))
	m.types = []model.ResourceType{appType}
	m.width, m.height = 160, 30
	m.layout()
	m.objects = []model.ResourceObject{
		appObject("billing", "Synced", "Healthy", 2, 3*time.Hour),
		appObject("checkout", "OutOfSync", "Degraded", 10, 10*time.Minute),
		appObject("search", "Synced", "Progressing", -1, 0),
	}
	m.applyRows()
	return m
}

func withAppColumns(t *testing.T, cols ...model.PrinterColumn) Model {
	t.Helper()
	m := crdModel(t)
	if cols == nil {
		cols = appPrinterCols
	}
	m.applyPrinterColumns(printerColsUpdate{key: appType.Key(), cols: cols, ok: true})
	m.applyRows()
	return m
}

func rowNames(m Model) []string {
	out := make([]string, len(m.rowObjs))
	for i, o := range m.rowObjs {
		out[i] = o.Name
	}
	return out
}

func sortBy(t *testing.T, m *Model, title string, asc bool) {
	t.Helper()
	i := slices.Index(colTitles(m.columnsForType()), title)
	if i < 0 {
		t.Fatalf("no %s column in %v", title, colTitles(m.columnsForType()))
	}
	m.sortCol, m.sortAsc = i+1, asc
	m.applyRows()
}

// The list of a custom resource shows what `kubectl get` shows: the CRD's
// priority-0 printer columns. Priority > 0 ones and the tool's own STATUS
// and AGE are in the chooser, off.
func TestCRDPrinterColumnsLayout(t *testing.T) {
	m := crdModel(t)
	if got, want := colTitles(m.columnsForType()), []string{"NAMESPACE", "NAME", "STATUS", "AGE"}; !slices.Equal(got, want) {
		t.Fatalf("before the CRD is known: %v, want the generic %v", got, want)
	}

	m = withAppColumns(t)
	want := []string{"NAMESPACE", "NAME", "SYNC STATUS", "HEALTH STATUS", "REPLICAS", "SYNCED"}
	if got := colTitles(m.columnsForType()); !slices.Equal(got, want) {
		t.Fatalf("default columns = %v, want %v", got, want)
	}
	off := map[string]bool{}
	for _, c := range m.columnsBase() {
		off[c.title] = c.off
	}
	for _, title := range []string{"REVISION", "STATUS", "AGE"} {
		if on, known := off[title]; !known || !on {
			t.Errorf("%s should be offered in the chooser, off by default (known=%v off=%v)", title, known, on)
		}
	}

	cells := map[string]string{}
	for _, c := range m.columnsBase() {
		cells[c.title] = c.cell(&m, m.objects[1])
	}
	if cells["SYNC STATUS"] != "OutOfSync" || cells["HEALTH STATUS"] != "Degraded" ||
		cells["REPLICAS"] != "10" || cells["SYNCED"] != "10m" || cells["REVISION"] != "abc123" {
		t.Errorf("cells = %v", cells)
	}
	// No value at the path: an explicit "-", never a zero or an age.
	if got := m.columnsForType()[4].cell(&m, m.objects[2]); got != "-" {
		t.Errorf("missing integer = %q, want -", got)
	}
	if got := m.columnsForType()[5].cell(&m, m.objects[2]); got != "-" {
		t.Errorf("missing date = %q, want -", got)
	}
	if !strings.Contains(m.listView(), "SYNC STATUS") || !strings.Contains(m.listView(), "OutOfSync") {
		t.Errorf("rendered list misses the printer columns:\n%s", m.listView())
	}
}

// `integer`/`number` columns sort by value ("10" after "2"), `date` columns
// by the real instant (the younger first, like AGE); rows without a value
// sort last ascending.
func TestCRDColumnsNumericAndAgeSort(t *testing.T) {
	m := withAppColumns(t)

	sortBy(t, &m, "REPLICAS", true)
	if got, want := rowNames(m), []string{"billing", "checkout", "search"}; !slices.Equal(got, want) {
		t.Errorf("REPLICAS ascending = %v, want %v (2, 10, none)", got, want)
	}
	sortBy(t, &m, "REPLICAS", false)
	if got := rowNames(m); got[0] != "search" || got[1] != "checkout" {
		t.Errorf("REPLICAS descending = %v, want search (none), checkout (10), billing (2)", got)
	}

	sortBy(t, &m, "SYNCED", true)
	if got, want := rowNames(m), []string{"checkout", "billing", "search"}; !slices.Equal(got, want) {
		t.Errorf("SYNCED ascending = %v, want %v (10m, 3h, never)", got, want)
	}
}

// '/' matches the printer cells like any other visible cell.
func TestCRDColumnsAreFilterable(t *testing.T) {
	m := withAppColumns(t)
	m.filter.SetValue("outofsync")
	m.applyRows()
	if got := rowNames(m); !slices.Equal(got, []string{"checkout"}) {
		t.Errorf("filter on a printer cell kept %v, want [checkout]", got)
	}
	m.filter.SetValue("synced progressing")
	m.applyRows()
	if got := rowNames(m); !slices.Equal(got, []string{"search"}) {
		t.Errorf("two terms across two printer columns kept %v, want [search]", got)
	}
}

// A CRD that cannot be read (403, aggregated API) or declares no column
// leaves the generic layout untouched.
func TestCRDColumnsFallbackKeepsGenericColumns(t *testing.T) {
	want := []string{"NAMESPACE", "NAME", "STATUS", "AGE"}
	m := crdModel(t)
	m.applyPrinterColumns(printerColsUpdate{key: appType.Key(), cols: nil, ok: true})
	if got := colTitles(m.columnsForType()); !slices.Equal(got, want) {
		t.Errorf("unreadable CRD: %v, want %v", got, want)
	}
	// A failed read (ok=false) must not wipe columns already learned.
	m = withAppColumns(t)
	m.applyPrinterColumns(printerColsUpdate{})
	if got := colTitles(m.columnsForType()); len(got) != 6 {
		t.Errorf("a failed refresh dropped the known columns: %v", got)
	}
}

// Prefs saved before this version keep their arrangement and custom columns;
// the printer columns are new base columns, so they show up after them.
func TestCRDColumnsWithEarlierPrefs(t *testing.T) {
	m := crdModel(t)
	m.cfg.ViewPrefs = map[string]config.ViewPref{appType.Key(): {
		Columns: []string{"NAME", "NAMESPACE", "STATUS", "label:team", "AGE"},
		Hidden:  []string{"HEALTH STATUS"},
	}}
	m.applyPrinterColumns(printerColsUpdate{key: appType.Key(), cols: appPrinterCols, ok: true})
	want := []string{"NAME", "NAMESPACE", "STATUS", "TEAM", "AGE", "SYNC STATUS", "REPLICAS", "SYNCED"}
	if got := colTitles(m.columnsForType()); !slices.Equal(got, want) {
		t.Errorf("columns = %v, want %v", got, want)
	}
}

// The 'C' chooser offers the wide (priority > 0) printer columns unchecked;
// turning one on stores it by title and it comes back from the prefs.
func TestCRDColumnsInChooser(t *testing.T) {
	m := withAppColumns(t)
	mi, _ := m.openColumnChooser()
	m = asModel(t, mi)
	state := map[string]bool{}
	revision := -1
	for i, it := range m.colItems {
		state[it.title] = it.on
		if it.title == "REVISION" {
			revision = i
		}
	}
	if !state["SYNC STATUS"] || revision < 0 || state["REVISION"] || state["STATUS"] || state["AGE"] {
		t.Fatalf("chooser state = %v", state)
	}
	m.toggleColItem(revision)
	mi, _ = m.applyColumnChoice()
	m = asModel(t, mi)
	want := []string{"NAMESPACE", "NAME", "SYNC STATUS", "HEALTH STATUS", "REPLICAS", "SYNCED", "REVISION"}
	if got := colTitles(m.columnsForType()); !slices.Equal(got, want) {
		t.Errorf("columns after enabling REVISION = %v, want %v", got, want)
	}
	if pref := m.cfg.ViewPrefs[appType.Key()]; !slices.Contains(pref.Columns, "REVISION") || !slices.Contains(pref.Hidden, "STATUS") {
		t.Errorf("pref = %+v, want REVISION stored and STATUS recorded as hidden", pref)
	}
}

// A sort saved on a printer column cannot resolve until the CRD is known
// (applyViewPref runs on the type switch): it is picked up when the columns
// arrive, and a live sort follows its column by title.
func TestCRDColumnsSortFollowsByTitle(t *testing.T) {
	m := crdModel(t)
	m.cfg.ViewPrefs = map[string]config.ViewPref{appType.Key(): {SortCol: "HEALTH STATUS", SortAsc: true}}
	m.applyViewPref()
	if m.sortCol != -1 {
		t.Fatalf("sort resolved against unknown columns: %d", m.sortCol)
	}
	m.applyPrinterColumns(printerColsUpdate{key: appType.Key(), cols: appPrinterCols, ok: true})
	cols := m.columnsForType()
	if m.sortCol < 1 || cols[m.sortCol-1].title != "HEALTH STATUS" || !m.sortAsc {
		t.Fatalf("saved sort not restored: sortCol=%d asc=%v", m.sortCol, m.sortAsc)
	}

	// Live sort on AGE (generic position 4) keeps pointing at AGE... which
	// is off once the printer columns land, so the sort is dropped rather
	// than silently moved to whatever sits at index 4.
	m = crdModel(t)
	sortBy(t, &m, "NAME", false)
	m.applyPrinterColumns(printerColsUpdate{key: appType.Key(), cols: appPrinterCols, ok: true})
	if cols := m.columnsForType(); m.sortCol < 1 || cols[m.sortCol-1].title != "NAME" || m.sortAsc {
		t.Errorf("live sort on NAME lost: sortCol=%d asc=%v", m.sortCol, m.sortAsc)
	}
	m = crdModel(t)
	sortBy(t, &m, "AGE", true)
	m.applyPrinterColumns(printerColsUpdate{key: appType.Key(), cols: appPrinterCols, ok: true})
	if m.sortCol != -1 {
		t.Errorf("sort on a column that is no longer visible must be dropped, got %d", m.sortCol)
	}
}

// Titles identify columns in the prefs: a printer column named like one
// already there is numbered, and a CRD's own Status/Age take those titles
// instead of the tool's.
func TestCRDColumnTitleCollisions(t *testing.T) {
	m := withAppColumns(t,
		model.PrinterColumn{Name: "Name", Type: "string", JSONPath: ".spec.displayName"},
		model.PrinterColumn{Name: "Status", Type: "string", JSONPath: ".status.sync.status"},
		model.PrinterColumn{Name: "Age", Type: "date", JSONPath: ".metadata.creationTimestamp"},
		model.PrinterColumn{Name: "broken", Type: "string", JSONPath: ".spec[unclosed"},
	)
	want := []string{"NAMESPACE", "NAME", "NAME 2", "STATUS", "AGE"}
	if got := colTitles(m.columnsBase()); !slices.Equal(got, want) {
		t.Fatalf("columns = %v, want %v", got, want)
	}
	if got := m.columnsBase()[3].cell(&m, m.objects[1]); got != "OutOfSync" {
		t.Errorf("STATUS must be the CRD's own column, got %q", got)
	}
}

// Kinds with hand-written columns keep them; their printer columns are only
// added to the chooser, and never twice under one title.
func TestCuratedCRDKeepsItsColumns(t *testing.T) {
	claims := model.ResourceType{Group: "karpenter.sh", Version: "v1", Kind: "NodeClaim", Resource: "nodeclaims", IsCRD: true}
	m := New(&kube.Client{Namespace: ""}, config.Defaults(), "", WithInitialType(claims))
	m.applyPrinterColumns(printerColsUpdate{key: claims.Key(), ok: true, cols: []model.PrinterColumn{
		{Name: "Type", Type: "string", JSONPath: `.metadata.labels.node\.kubernetes\.io/instance-type`},
		{Name: "Age", Type: "date", JSONPath: ".metadata.creationTimestamp"},
		{Name: "Drifted", Type: "string", JSONPath: `.status.conditions[?(@.type=="Drifted")].status`, Priority: 1},
	}})
	if got, want := colTitles(m.columnsForType()), []string{"NAME", "STATUS", "AGE", "DRIFTED"}; !slices.Equal(got, want) {
		t.Errorf("default columns = %v, want %v", got, want)
	}
	if got, want := colTitles(m.columnsBase()), []string{"NAME", "STATUS", "AGE", "DRIFTED", "TYPE"}; !slices.Equal(got, want) {
		t.Errorf("chooser columns = %v, want %v", got, want)
	}
	o := model.ResourceObject{Name: "x", Raw: map[string]interface{}{"metadata": map[string]interface{}{
		"labels": map[string]interface{}{"node.kubernetes.io/instance-type": "m7g.large"}}}}
	if got := m.columnsBase()[4].cell(&m, o); got != "m7g.large" {
		t.Errorf("TYPE = %q, want m7g.large", got)
	}
}

// A custom type named like a built-in kind (Knative's Service) lists with its
// own printer columns, not with the built-in kind's.
func TestCRDColumnsWinOverHomonymBuiltin(t *testing.T) {
	ksvc := model.ResourceType{Group: "serving.knative.dev", Version: "v1", Kind: "Service", Resource: "services", Namespaced: true, IsCRD: true}
	m := New(&kube.Client{Namespace: ""}, config.Defaults(), "", WithInitialType(ksvc))
	m.applyPrinterColumns(printerColsUpdate{key: ksvc.Key(), ok: true, cols: []model.PrinterColumn{
		{Name: "URL", Type: "string", JSONPath: ".status.url"},
	}})
	if got, want := colTitles(m.columnsForType()), []string{"NAMESPACE", "NAME", "URL"}; !slices.Equal(got, want) {
		t.Errorf("columns = %v, want %v", got, want)
	}
}

// A multi-line or escape-laden value must stay on one line: a wrapped row
// shifts every mouse coordinate below it.
func TestCleanCell(t *testing.T) {
	for in, want := range map[string]string{
		"plain":                      "plain",
		"line one\nline two":         "line one line two",
		"tab\tsep\r\n  end":          "tab sep end",
		"\x1b[31mred\x1b[0m":         "[31mred [0m",
		"accents é — ✓ stay":         "accents é — ✓ stay",
		"c1 \u009b control is gone!": "c1 control is gone!",
	} {
		if got := cleanCell(in); got != want {
			t.Errorf("cleanCell(%q) = %q, want %q", in, got, want)
		}
	}
	m := withAppColumns(t, model.PrinterColumn{Name: "Message", Type: "string", JSONPath: ".status.message"})
	m.objects[0].Raw["status"].(map[string]interface{})["message"] = "first\nsecond"
	m.applyRows()
	if view := m.listView(); strings.Count(view, "\n") != m.win.height || !strings.Contains(view, "first second") {
		t.Errorf("a multi-line value changed the list geometry:\n%s", view)
	}
}

// Printer cells are evaluated for every row on every refresh: 5,000 custom
// objects with five JSONPath columns must stay a keystroke-fast pass
// (measured ~20 ms of CPU per sorted and filtered pass locally).
func TestCRDColumnsScaleGuard(t *testing.T) {
	m := New(&kube.Client{Namespace: ""}, config.Defaults(), "", WithInitialType(appType))
	m.width, m.height = 160, 40
	m.layout()
	for i := range 5000 {
		m.objects = append(m.objects, appObject(fmt.Sprintf("app-%d", i), "Synced", "Healthy", int64(i%7), time.Duration(i+1)*time.Minute))
	}
	m.applyPrinterColumns(printerColsUpdate{key: appType.Key(), cols: appPrinterCols, ok: true})
	sortBy(t, &m, "REPLICAS", true)
	start := time.Now()
	m.filter.SetValue("synced healthy")
	for range 5 {
		m.applyRows()
	}
	elapsed := time.Since(start)
	t.Logf("5 sorted+filtered passes over 5000 custom objects: %v", elapsed)
	if elapsed > 3*time.Second {
		t.Fatalf("5 applyRows over 5000 custom objects took %v — too slow for a refresh path", elapsed)
	}
}
