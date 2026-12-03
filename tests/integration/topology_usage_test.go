package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/iadvize/idz-k8s/internal/kube"
	"github.com/iadvize/idz-k8s/internal/metrics"
	"github.com/iadvize/idz-k8s/internal/model"
)

// stubPodUsage serves the two per-pod usage queries of the topology view:
// cpu and mem map "namespace/pod" to a value. A nil map answers HTTP 500 for
// that metric, an empty one an empty vector. queries counts the requests.
func stubPodUsage(t *testing.T, cpu, mem map[string]float64, queries *atomic.Int32) *httptest.Server {
	t.Helper()
	vector := func(samples map[string]float64) []byte {
		type sample struct {
			Metric map[string]string `json:"metric"`
			Value  [2]any            `json:"value"`
		}
		result := make([]sample, 0, len(samples))
		for key, v := range samples {
			ns, pod, _ := strings.Cut(key, "/")
			result = append(result, sample{
				Metric: map[string]string{"namespace": ns, "pod": pod},
				Value:  [2]any{1700000000, strconv.FormatFloat(v, 'f', -1, 64)},
			})
		}
		body, err := json.Marshal(map[string]any{"status": "success",
			"data": map[string]any{"resultType": "vector", "result": result}})
		if err != nil {
			t.Error(err)
		}
		return body
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/query", func(w http.ResponseWriter, r *http.Request) {
		if queries != nil {
			queries.Add(1)
		}
		samples := cpu
		if strings.Contains(r.FormValue("query"), "container_memory_working_set_bytes") {
			samples = mem
		}
		if samples == nil {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(vector(samples))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func usageTopology(t *testing.T) []model.TopologyNode {
	t.Helper()
	client, _ := NewFakeClient("",
		NewNode("node-a", true), NewNode("node-b", true), NewNode("node-c", true),
		podReq("demo", "web-1", "node-a", "500m", "256Mi"),
		podReq("demo", "web-2", "node-a", "500m", "256Mi"),
		podReq("demo", "new-0", "node-a", "500m", "256Mi"), // no sample yet
		podReq("prod", "api-0", "node-b", "1", "1Gi"),      // no sample at all on node-b
	)
	nodes, err := client.Topology(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	return nodes
}

func nodeNamed(t *testing.T, nodes []model.TopologyNode, name string) model.TopologyNode {
	t.Helper()
	for _, n := range nodes {
		if n.Name == name {
			return n
		}
	}
	t.Fatalf("node %s not in topology", name)
	return model.TopologyNode{}
}

// TestObserveTopologyFillsObservedUsage (T109): per-pod samples land on the
// pods, a node's usage is the sum over ITS pods, and the whole observation
// costs two queries whatever the node count.
func TestObserveTopologyFillsObservedUsage(t *testing.T) {
	const mi = 1024.0 * 1024
	var queries atomic.Int32
	srv := stubPodUsage(t,
		map[string]float64{"demo/web-1": 0.25, "demo/web-2": 0.5, "other/ghost": 9},
		map[string]float64{"demo/web-1": 100 * mi, "demo/web-2": 300 * mi}, &queries)
	c, err := metrics.NewClient(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	nodes := usageTopology(t)
	usage := c.ObserveTopology(context.Background(), nodes, "")
	if !usage.Complete() || usage.Reason != "" {
		t.Fatalf("usage=%+v, want both metrics observed", usage)
	}
	if got := queries.Load(); got != 2 {
		t.Fatalf("%d queries, want 2 (one per metric)", got)
	}

	a := nodeNamed(t, nodes, "node-a")
	if !a.HasUsedCPU || a.UsedCPU != 0.75 || a.SampledCPU != 2 || !a.HasUsedMem || a.UsedMem != 400*mi || a.SampledMem != 2 {
		t.Errorf("node-a: %+v", a)
	}
	if f, ok := a.CPUUsedFrac(); ok {
		t.Errorf("node-a has no allocatable in this fixture: fraction %v must be unknown", f)
	}
	for _, p := range a.Pods {
		switch p.Name {
		case "web-1":
			if !p.HasCPUUsed || p.CPUUsed != 0.25 || !p.HasMemUsed || p.MemUsed != 100*mi {
				t.Errorf("web-1: %+v", p)
			}
		case "new-0":
			if p.HasCPUUsed || p.HasMemUsed || p.CPUUsed != 0 {
				t.Errorf("a pod without a sample must stay unobserved: %+v", p)
			}
		}
	}
	// Pods without any sample: the node is NOT observed (never zero).
	if b := nodeNamed(t, nodes, "node-b"); b.HasUsedCPU || b.HasUsedMem || b.SampledCPU != 0 {
		t.Errorf("node-b: %+v", b)
	}
	// An empty node is observed at zero.
	if c := nodeNamed(t, nodes, "node-c"); !c.HasUsedCPU || c.UsedCPU != 0 || !c.HasUsedMem {
		t.Errorf("node-c: %+v", c)
	}
}

// TestObserveTopologyUnavailable (T111): no Prometheus, a failing query or
// an empty answer all yield an explicit unavailable state with its reason —
// and clear any earlier observation instead of leaving it to be read.
func TestObserveTopologyUnavailable(t *testing.T) {
	disabled, _ := metrics.NewClient("")
	failing, _ := metrics.NewClient(stubPodUsage(t, nil, nil, nil).URL)
	empty, _ := metrics.NewClient(stubPodUsage(t, map[string]float64{}, map[string]float64{}, nil).URL)
	cpuOnly, _ := metrics.NewClient(stubPodUsage(t, map[string]float64{"demo/web-1": 0.25}, nil, nil).URL)

	for name, tc := range map[string]struct {
		client *metrics.Client
		cpu    bool
		reason string
	}{
		"disabled":   {client: disabled, reason: "no Prometheus reachable"},
		"nil client": {client: nil, reason: "no Prometheus reachable"},
		"failing":    {client: failing, reason: "Prometheus usage query failed"},
		"empty":      {client: empty, reason: "Prometheus has no container usage samples for this scope"},
		"cpu only":   {client: cpuOnly, cpu: true, reason: "Prometheus memory usage query failed"},
	} {
		nodes := usageTopology(t)
		for i := range nodes { // a previous observation
			nodes[i].UsedCPU, nodes[i].HasUsedCPU, nodes[i].UsedMem, nodes[i].HasUsedMem = 3, true, 3, true
		}
		usage := tc.client.ObserveTopology(context.Background(), nodes, "")
		if usage.CPU != tc.cpu || usage.Mem || usage.Reason != tc.reason {
			t.Errorf("%s: usage=%+v, want cpu=%v reason=%q", name, usage, tc.cpu, tc.reason)
		}
		for _, n := range nodes {
			if n.HasUsedMem || n.UsedMem != 0 || (!tc.cpu && (n.HasUsedCPU || n.UsedCPU != 0)) {
				t.Errorf("%s: %s keeps a usage that was not observed: %+v", name, n.Name, n)
			}
			if _, ok := n.MemUsedFrac(); ok {
				t.Errorf("%s: %s exposes a memory fraction without observation", name, n.Name)
			}
		}
	}
}

// TestObserveTopologyScopesQueriesToNamespace: an exact namespace scope is
// pushed down into the queries (bounded, research D5).
func TestObserveTopologyScopesQueriesToNamespace(t *testing.T) {
	var (
		mu   sync.Mutex
		seen []string
	)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/query", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.FormValue("query"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c, _ := metrics.NewClient(srv.URL)
	c.ObserveTopology(context.Background(), nil, "demo")
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || !strings.Contains(seen[0], `namespace="demo"`) || !strings.Contains(seen[1], `namespace="demo"`) {
		t.Fatalf("queries=%v", seen)
	}
}

// TestScopeTopology: marks narrow the topology to nodes and/or pods, and the
// reserved totals follow the pods kept.
func TestScopeTopology(t *testing.T) {
	nodes := usageTopology(t)
	if got := kube.ScopeTopology(nodes, nil, nil); len(got) != len(nodes) {
		t.Fatalf("no restriction must keep everything, got %d nodes", len(got))
	}
	byNode := kube.ScopeTopology(nodes, map[string]bool{"node-b": true}, nil)
	if len(byNode) != 1 || byNode[0].Name != "node-b" || len(byNode[0].Pods) != 1 {
		t.Fatalf("node restriction: %+v", byNode)
	}
	byPod := kube.ScopeTopology(nodes, nil, map[string]bool{"demo/web-1": true, "demo/web-2": true})
	if len(byPod) != 1 || byPod[0].Name != "node-a" || len(byPod[0].Pods) != 2 {
		t.Fatalf("pod restriction: %+v", byPod)
	}
	if byPod[0].ReqCPU != 1 || byPod[0].ReqMem != 512*1024*1024 {
		t.Fatalf("reserved totals must follow the pods kept: cpu=%v mem=%v", byPod[0].ReqCPU, byPod[0].ReqMem)
	}
	if a := nodeNamed(t, nodes, "node-a"); len(a.Pods) != 3 || a.ReqCPU != 1.5 {
		t.Fatalf("the source topology must not be modified: %+v", a)
	}
	if got := kube.ScopeTopology(nodes, nil, map[string]bool{}); len(got) != 0 {
		t.Fatalf("an empty pod selection keeps no node, got %+v", got)
	}
}
