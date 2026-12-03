package kube

// CRD printer columns (FR-047): the `additionalPrinterColumns` a
// CustomResourceDefinition declares for its served version, read once per
// type and evaluated client-side against the objects the list already holds,
// the way the API server builds the table `kubectl get` prints.

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"strconv"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/util/jsonpath"

	"github.com/iadvize/idz-k8s/internal/model"
)

var crdGVR = schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}

// PrinterColumns returns the printer columns of a custom resource type, nil
// when it declares none. The CRD is read with one GET per type and per
// client, then served from memory. A CRD that cannot be read for good
// (forbidden, or no CRD behind an aggregated API) is remembered as "no
// columns" so the caller keeps its generic ones; any other error is returned
// and NOT remembered, so the next call retries.
func (c *Client) PrinterColumns(ctx context.Context, t model.ResourceType) ([]model.PrinterColumn, error) {
	if c == nil || c.Dynamic == nil || !t.IsCRD || t.Group == "" {
		return nil, nil
	}
	key := t.Key()
	c.pcMu.Lock()
	cols, known := c.printerCols[key]
	c.pcMu.Unlock()
	if known {
		return cols, nil
	}
	crd, err := c.Dynamic.Resource(crdGVR).Get(ctx, t.Resource+"."+t.Group, metav1.GetOptions{})
	switch {
	case err == nil:
		cols = ParsePrinterColumns(crd.Object, t.Version)
	case apierrors.IsForbidden(err), apierrors.IsNotFound(err):
		cols = nil
	default:
		return nil, err
	}
	c.pcMu.Lock()
	if c.printerCols == nil {
		c.printerCols = map[string][]model.PrinterColumn{}
	}
	c.printerCols[key] = cols
	c.pcMu.Unlock()
	return cols, nil
}

// ParsePrinterColumns extracts the printer columns one version of a CRD
// declares. Pure, so the parsing is testable without a client.
func ParsePrinterColumns(crd map[string]any, version string) []model.PrinterColumn {
	versions, _, _ := unstructured.NestedSlice(crd, "spec", "versions")
	for _, v := range versions {
		vm, ok := v.(map[string]any)
		if !ok {
			continue
		}
		if name, _ := vm["name"].(string); name != version {
			continue
		}
		raw, _ := vm["additionalPrinterColumns"].([]any)
		out := make([]model.PrinterColumn, 0, len(raw))
		for _, rc := range raw {
			cm, ok := rc.(map[string]any)
			if !ok {
				continue
			}
			col := model.PrinterColumn{}
			col.Name, _ = cm["name"].(string)
			col.Type, _ = cm["type"].(string)
			col.JSONPath, _ = cm["jsonPath"].(string)
			if p, ok := asInt64(cm["priority"]); ok {
				col.Priority = int(p)
			}
			if col.Name == "" || col.JSONPath == "" {
				continue
			}
			out = append(out, col)
		}
		return out
	}
	return nil
}

// PrinterColumnEval evaluates one printer column against objects. The
// JSONPath is parsed once; an evaluator is not safe for concurrent use.
type PrinterColumnEval struct {
	col  model.PrinterColumn
	path *jsonpath.JSONPath
	// fields is set when the parsed path is a plain chain of fields
	// (.status.sync.status, nearly every printer column): the value is then
	// read with a direct map walk, which gives what the JSONPath engine
	// gives for such a path (TestPlainPathWalkMatchesJSONPath) in ~150 ns
	// instead of ~2 µs (BenchmarkPrinterColumnValue). The list evaluates
	// every cell of every row on each refresh, and a sort evaluates two
	// per comparison.
	fields []string
}

// CompilePrinterColumn parses the column's JSONPath with client-go's own
// implementation, the one the API server uses for the same columns.
func CompilePrinterColumn(col model.PrinterColumn) (*PrinterColumnEval, error) {
	expr := "{" + col.JSONPath + "}"
	path := jsonpath.New(col.Name).AllowMissingKeys(true)
	if err := path.Parse(expr); err != nil {
		return nil, fmt.Errorf("printer column %s: %w", col.Name, err)
	}
	return &PrinterColumnEval{col: col, path: path, fields: plainFields(expr)}, nil
}

// plainFields returns the field names of a path the parser reads as a plain
// chain of fields, nil for anything else (filters, indexes, wildcards…).
func plainFields(expr string) []string {
	p, err := jsonpath.Parse("", expr)
	if err != nil || len(p.Root.Nodes) != 1 {
		return nil
	}
	list, ok := p.Root.Nodes[0].(*jsonpath.ListNode)
	if !ok || len(list.Nodes) == 0 {
		return nil
	}
	fields := make([]string, 0, len(list.Nodes))
	for _, n := range list.Nodes {
		f, ok := n.(*jsonpath.FieldNode)
		if !ok || f.Value == "" {
			return nil
		}
		fields = append(fields, f.Value)
	}
	return fields
}

// Column returns the definition this evaluator was compiled from.
func (e *PrinterColumnEval) Column() model.PrinterColumn { return e.col }

// value returns the first result of the JSONPath (the API server reads the
// same one); found=false when the path matches nothing or a null.
func (e *PrinterColumnEval) value(raw map[string]any) (any, bool) {
	if e.fields != nil {
		var cur any = raw
		for _, f := range e.fields {
			m, ok := cur.(map[string]any)
			if !ok {
				return nil, false
			}
			if cur, ok = m[f]; !ok {
				return nil, false
			}
		}
		return cur, cur != nil
	}
	return e.engineValue(raw)
}

func (e *PrinterColumnEval) engineValue(raw map[string]any) (any, bool) {
	results, err := e.path.FindResults(raw)
	if err != nil || len(results) == 0 || len(results[0]) == 0 {
		return nil, false
	}
	r := results[0][0]
	if !r.IsValid() || !r.CanInterface() {
		return nil, false
	}
	v := r.Interface()
	return v, v != nil
}

// Text renders the cell: a `date` as an age, numbers and booleans as such,
// anything else the way jsonpath prints it (lists and maps as JSON). It
// returns "" when the object has no value at that path.
func (e *PrinterColumnEval) Text(raw map[string]any, now time.Time) string {
	v, ok := e.value(raw)
	if !ok {
		return ""
	}
	switch e.col.Type {
	case "date":
		if t, ok := parseTime(v); ok {
			return Age(t, now)
		}
	case "integer":
		if i, ok := asInt64(v); ok {
			return strconv.FormatInt(i, 10)
		}
	case "number":
		if f, ok := asFloat64(v); ok {
			return strconv.FormatFloat(f, 'g', -1, 64)
		}
	}
	if s, ok := v.(string); ok {
		return s
	}
	var buf bytes.Buffer
	if err := e.path.PrintResults(&buf, []reflect.Value{reflect.ValueOf(v)}); err != nil {
		return ""
	}
	return buf.String()
}

// Number returns the cell as a number, for sorting `integer` and `number`
// columns by value.
func (e *PrinterColumnEval) Number(raw map[string]any) (float64, bool) {
	v, ok := e.value(raw)
	if !ok {
		return 0, false
	}
	return asFloat64(v)
}

// Time returns the cell as a timestamp, for sorting `date` columns by the
// real instant instead of the rendered age.
func (e *PrinterColumnEval) Time(raw map[string]any) (time.Time, bool) {
	v, ok := e.value(raw)
	if !ok {
		return time.Time{}, false
	}
	return parseTime(v)
}

func parseTime(v any) (time.Time, bool) {
	s, ok := v.(string)
	if !ok {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, s)
	return t, err == nil
}

func asInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case int:
		return int64(n), true
	case int32:
		return int64(n), true
	case float64:
		return int64(n), true
	}
	return 0, false
}

func asFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int64:
		return float64(n), true
	case int:
		return float64(n), true
	case int32:
		return float64(n), true
	}
	return 0, false
}
