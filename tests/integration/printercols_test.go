package integration

// CRD printer columns (FR-047): read from the CustomResourceDefinition once
// per type, evaluated with client-go's JSONPath, and never guessed when the
// CRD cannot be read.

import (
	"context"
	"errors"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/iadvize/idz-k8s/internal/kube"
	"github.com/iadvize/idz-k8s/internal/model"
)

func crdGets(dyn *dynamicfake.FakeDynamicClient) int {
	n := 0
	for _, a := range dyn.Actions() {
		if a.GetVerb() == "get" && a.GetResource().Resource == "customresourcedefinitions" {
			n++
		}
	}
	return n
}

func applicationCRD() []map[string]any {
	return []map[string]any{
		PrinterColumn("Sync Status", "string", ".status.sync.status", 0),
		PrinterColumn("Health Status", "string", ".status.health.status", 0),
		PrinterColumn("Revision", "string", ".status.sync.revision", 10),
	}
}

func TestPrinterColumnsReadFromServedVersionOnce(t *testing.T) {
	client, dyn := NewFakeClient("", NewCRD(ApplicationsType, applicationCRD()...))
	ctx := context.Background()

	var got []model.PrinterColumn
	for range 3 {
		var err error
		if got, err = client.PrinterColumns(ctx, ApplicationsType); err != nil {
			t.Fatalf("PrinterColumns: %v", err)
		}
	}
	want := []model.PrinterColumn{
		{Name: "Sync Status", Type: "string", JSONPath: ".status.sync.status"},
		{Name: "Health Status", Type: "string", JSONPath: ".status.health.status"},
		{Name: "Revision", Type: "string", JSONPath: ".status.sync.revision", Priority: 10},
	}
	if len(got) != len(want) {
		t.Fatalf("columns = %+v, want %+v (the v0legacy version's column must not leak)", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("column %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if n := crdGets(dyn); n != 1 {
		t.Errorf("3 calls issued %d CRD GETs, want 1 (cached per type)", n)
	}
}

func TestPrinterColumnsBuiltinTypeAsksNothing(t *testing.T) {
	client, dyn := NewFakeClient("")
	cols, err := client.PrinterColumns(context.Background(), PodsType)
	if err != nil || cols != nil {
		t.Fatalf("built-in type: cols=%v err=%v, want nil/nil", cols, err)
	}
	if n := crdGets(dyn); n != 0 {
		t.Errorf("a built-in type issued %d CRD GETs", n)
	}
}

// A CRD the credentials cannot read, or an aggregated API with no CRD behind
// it, settles on "no columns": the list keeps its generic ones, and the
// answer is remembered instead of being asked on every refresh.
func TestPrinterColumnsUnreadableCRDFallsBack(t *testing.T) {
	ctx := context.Background()

	client, dyn := NewFakeClient("", NewCRD(ApplicationsType, applicationCRD()...))
	dyn.PrependReactor("get", "customresourcedefinitions", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: "apiextensions.k8s.io", Resource: "customresourcedefinitions"}, "applications.argoproj.io", errors.New("rbac"))
	})
	for range 2 {
		cols, err := client.PrinterColumns(ctx, ApplicationsType)
		if err != nil || cols != nil {
			t.Fatalf("forbidden CRD: cols=%v err=%v, want nil/nil", cols, err)
		}
	}
	if n := crdGets(dyn); n != 1 {
		t.Errorf("forbidden CRD asked %d times, want 1", n)
	}

	client, _ = NewFakeClient("") // no CRD object at all
	if cols, err := client.PrinterColumns(ctx, ApplicationsType); err != nil || cols != nil {
		t.Fatalf("missing CRD: cols=%v err=%v, want nil/nil", cols, err)
	}
}

// A transient failure is reported and NOT remembered: the next list retries.
func TestPrinterColumnsTransientErrorRetries(t *testing.T) {
	client, dyn := NewFakeClient("", NewCRD(ApplicationsType, applicationCRD()...))
	failures := 1
	dyn.PrependReactor("get", "customresourcedefinitions", func(k8stesting.Action) (bool, runtime.Object, error) {
		if failures > 0 {
			failures--
			return true, nil, apierrors.NewTimeoutError("apiserver busy", 1)
		}
		return false, nil, nil
	})
	ctx := context.Background()
	if _, err := client.PrinterColumns(ctx, ApplicationsType); err == nil {
		t.Fatal("a timeout must surface as an error, not as 'no columns'")
	}
	cols, err := client.PrinterColumns(ctx, ApplicationsType)
	if err != nil || len(cols) != 3 {
		t.Fatalf("retry after a timeout: cols=%v err=%v, want the 3 columns", cols, err)
	}
}

func TestPrinterColumnEvaluation(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	raw := map[string]any{
		"metadata": map[string]any{"creationTimestamp": "2026-12-01T12:00:00Z"},
		"spec": map[string]any{
			"weight":   int64(10),
			"ratio":    0.25,
			"paused":   true,
			"dnsNames": []any{"a.example.com", "b.example.com"},
			"text":     "ready",
			"notADate": "soon",
		},
		"status": map[string]any{
			"conditions": []any{
				map[string]any{"type": "Ready", "status": "True"},
				map[string]any{"type": "Synced", "status": "False"},
			},
		},
	}
	cases := []struct {
		typ, path, want string
	}{
		{"date", ".metadata.creationTimestamp", "2d"},
		{"date", ".spec.notADate", "soon"}, // not a timestamp: shown as is, never as a made-up age
		{"integer", ".spec.weight", "10"},
		{"number", ".spec.ratio", "0.25"},
		{"boolean", ".spec.paused", "true"},
		{"string", ".spec.text", "ready"},
		{"string", ".spec.dnsNames", `["a.example.com","b.example.com"]`},
		{"string", `.status.conditions[?(@.type=="Ready")].status`, "True"},
		{"string", `.status.conditions[?(@.type == "Synced")].status`, "False"}, // cert-manager spells it with spaces
		{"string", ".status.missing.deeper", ""},
		{"integer", ".spec.absent", ""},
	}
	for _, c := range cases {
		ev, err := kube.CompilePrinterColumn(model.PrinterColumn{Name: "x", Type: c.typ, JSONPath: c.path})
		if err != nil {
			t.Fatalf("compile %s: %v", c.path, err)
		}
		if got := ev.Text(raw, now); got != c.want {
			t.Errorf("%s %s = %q, want %q", c.typ, c.path, got, c.want)
		}
	}

	weight, _ := kube.CompilePrinterColumn(model.PrinterColumn{Name: "w", Type: "integer", JSONPath: ".spec.weight"})
	if v, ok := weight.Number(raw); !ok || v != 10 {
		t.Errorf("Number = %v/%v, want 10/true", v, ok)
	}
	if _, ok := weight.Number(map[string]any{}); ok {
		t.Error("Number on an object without the field must report no value")
	}
	created, _ := kube.CompilePrinterColumn(model.PrinterColumn{Name: "c", Type: "date", JSONPath: ".metadata.creationTimestamp"})
	if ts, ok := created.Time(raw); !ok || !ts.Equal(now.Add(-48*time.Hour)) {
		t.Errorf("Time = %v/%v", ts, ok)
	}
	if _, err := kube.CompilePrinterColumn(model.PrinterColumn{Name: "bad", JSONPath: ".spec[unclosed"}); err == nil {
		t.Error("an unparsable JSONPath must fail to compile")
	}
}
