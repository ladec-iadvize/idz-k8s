package kube

import (
	"reflect"
	"testing"

	"github.com/iadvize/idz-k8s/internal/model"
)

// The direct map walk used for plain field chains must return exactly what
// client-go's JSONPath engine returns for the same path and object.
func TestPlainPathWalkMatchesJSONPath(t *testing.T) {
	objects := []map[string]any{
		{},
		{"status": nil},
		{"status": "a string, not an object"},
		{"status": map[string]any{"phase": "Ready", "replicas": int64(3), "ratio": 0.5, "ok": false, "null": nil}},
		{"status": map[string]any{"sync": map[string]any{"status": "Synced"}, "list": []any{"a", "b"}}},
		{"status": []any{map[string]any{"phase": "in a list"}}},
		{"metadata": map[string]any{"labels": map[string]any{"node.kubernetes.io/instance-type": "m7g.large"}}},
	}
	plain := []string{
		".status", ".status.phase", ".status.replicas", ".status.ratio", ".status.ok", ".status.null",
		".status.sync.status", ".status.list", ".status.phase.deeper", ".missing.entirely",
		`.metadata.labels.node\.kubernetes\.io/instance-type`,
	}
	for _, path := range plain {
		ev, err := CompilePrinterColumn(model.PrinterColumn{Name: "x", Type: "string", JSONPath: path})
		if err != nil {
			t.Fatalf("compile %s: %v", path, err)
		}
		if ev.fields == nil {
			t.Errorf("%s should be recognised as a plain chain of fields", path)
			continue
		}
		for _, o := range objects {
			wv, wok := ev.engineValue(o)
			gv, gok := ev.value(o)
			if gok != wok || !reflect.DeepEqual(gv, wv) {
				t.Errorf("%s on %v: walk = %v/%v, jsonpath = %v/%v", path, o, gv, gok, wv, wok)
			}
		}
	}
	// Anything beyond a chain of fields stays with the engine.
	for _, path := range []string{
		`.status.conditions[?(@.type=="Ready")].status`, ".status.list[0]", ".status.*", "..phase",
	} {
		ev, err := CompilePrinterColumn(model.PrinterColumn{Name: "x", Type: "string", JSONPath: path})
		if err != nil {
			t.Fatalf("compile %s: %v", path, err)
		}
		if ev.fields != nil {
			t.Errorf("%s must be evaluated by the JSONPath engine, got fields %v", path, ev.fields)
		}
	}
}

func BenchmarkPrinterColumnValue(b *testing.B) {
	raw := map[string]any{"status": map[string]any{"sync": map[string]any{"status": "Synced"}}}
	ev, _ := CompilePrinterColumn(model.PrinterColumn{Name: "x", Type: "string", JSONPath: ".status.sync.status"})
	b.Run("walk", func(b *testing.B) {
		for b.Loop() {
			ev.value(raw)
		}
	})
	b.Run("jsonpath", func(b *testing.B) {
		for b.Loop() {
			ev.engineValue(raw)
		}
	})
}
