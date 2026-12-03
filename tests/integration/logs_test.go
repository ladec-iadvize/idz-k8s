package integration

import (
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8sfake "k8s.io/client-go/kubernetes/fake"

	"github.com/iadvize/idz-k8s/internal/kube"
)

// restartedPod is a pod whose container already terminated once: the state
// `previous: true` reads.
func restartedPod(namespace, name, container, reason string, exitCode int64) *unstructured.Unstructured {
	p := NewPod(namespace, name, "Running")
	p.Object["metadata"].(map[string]any)["labels"] = map[string]any{"app": "web"}
	p.Object["status"].(map[string]any)["containerStatuses"] = []any{map[string]any{
		"name":         container,
		"restartCount": int64(1),
		"state":        map[string]any{"running": map[string]any{}},
		"lastState": map[string]any{"terminated": map[string]any{
			"reason":     reason,
			"exitCode":   exitCode,
			"finishedAt": "2026-12-03T10:00:00Z",
		}},
	}}
	return p
}

// steadyPod is a running pod whose container never terminated.
func steadyPod(namespace, name, container string) *unstructured.Unstructured {
	p := NewPod(namespace, name, "Running")
	p.Object["metadata"].(map[string]any)["labels"] = map[string]any{"app": "web"}
	p.Object["status"].(map[string]any)["containerStatuses"] = []any{map[string]any{
		"name":  container,
		"state": map[string]any{"running": map[string]any{}},
	}}
	return p
}

// logRequests returns the options of every pods/log request the fake
// clientset received.
func logRequests(t *testing.T, client *kube.Client) []*corev1.PodLogOptions {
	t.Helper()
	cs, ok := client.Clientset.(*k8sfake.Clientset)
	if !ok {
		t.Fatalf("the harness clientset is not the fake: %T", client.Clientset)
	}
	var out []*corev1.PodLogOptions
	for _, a := range cs.Actions() {
		if a.GetSubresource() != "log" {
			continue
		}
		g, ok := a.(interface{ GetValue() any })
		if !ok {
			t.Fatalf("log action without options: %T", a)
		}
		opts, ok := g.GetValue().(*corev1.PodLogOptions)
		if !ok {
			t.Fatalf("log action value is %T", g.GetValue())
		}
		out = append(out, opts)
	}
	return out
}

func drain(t *testing.T, ch <-chan kube.LogLine) []kube.LogLine {
	t.Helper()
	var lines []kube.LogLine
	timeout := time.After(5 * time.Second)
	for {
		select {
		case l, ok := <-ch:
			if !ok {
				return lines
			}
			lines = append(lines, l)
		case <-timeout:
			t.Fatal("the log stream never ended")
		}
	}
}

// TestLogOptionsReachTheAPI (FR-042): the time window, the timestamps and
// the tail are what the pods/log request carries.
func TestLogOptionsReachTheAPI(t *testing.T) {
	client, _ := NewFakeClient("demo", steadyPod("demo", "web-1", "app"))
	ctx := t.Context()

	lines := drain(t, client.StreamPodLogsWith(ctx, "demo", "web-1", kube.LogOptions{
		Container: "app", TailLines: 500, Follow: true, Timestamps: true, Since: 15 * time.Minute,
	}))
	if len(lines) == 0 || !lines[len(lines)-1].Done {
		t.Fatalf("the stream must end with Done, got %+v", lines)
	}
	reqs := logRequests(t, client)
	if len(reqs) != 1 {
		t.Fatalf("expected one log request, got %d", len(reqs))
	}
	o := reqs[0]
	if o.Container != "app" || !o.Follow || !o.Timestamps || o.Previous {
		t.Fatalf("options not forwarded: %+v", o)
	}
	if o.SinceSeconds == nil || *o.SinceSeconds != 900 {
		t.Fatalf("a 15m window must be sinceSeconds=900, got %v", o.SinceSeconds)
	}
	if o.TailLines == nil || *o.TailLines != 500 {
		t.Fatalf("tailLines=500 expected, got %v", o.TailLines)
	}
	// The fake's body carries no timestamp: the text stays whole and the
	// time stays zero — a stamp is never guessed.
	if lines[0].Text != "fake logs" || !lines[0].Time.IsZero() {
		t.Fatalf("an unstamped line must pass through untouched: %+v", lines[0])
	}

	// No window, no tail: neither bound is sent.
	drain(t, client.StreamPodLogsWith(ctx, "demo", "web-1", kube.LogOptions{}))
	if o := logRequests(t, client)[1]; o.SinceSeconds != nil || o.TailLines != nil || o.Timestamps {
		t.Fatalf("unset options must stay unset: %+v", o)
	}
}

// TestPreviousInstanceLogs (FR-042): the previous instance is read when the
// pod's status says there is one, announced with why it ended, and never
// followed.
func TestPreviousInstanceLogs(t *testing.T) {
	client, _ := NewFakeClient("demo", restartedPod("demo", "web-1", "app", "OOMKilled", 137))
	ctx := t.Context()

	lines := drain(t, client.StreamPodLogsWith(ctx, "demo", "web-1", kube.LogOptions{
		Container: "app", Follow: true, Previous: true,
	}))
	if len(lines) < 3 {
		t.Fatalf("expected instance info, a line and Done, got %+v", lines)
	}
	prev := lines[0].Previous
	if prev == nil || prev.Container != "app" || prev.Reason != "OOMKilled (exit 137)" {
		t.Fatalf("the first line must describe the previous instance, got %+v", lines[0])
	}
	if want := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC); !prev.FinishedAt.Equal(want) {
		t.Fatalf("finishedAt=%v, want %v", prev.FinishedAt, want)
	}
	if lines[1].Text != "fake logs" || !lines[len(lines)-1].Done {
		t.Fatalf("the instance's logs must follow: %+v", lines)
	}
	reqs := logRequests(t, client)
	if len(reqs) != 1 || !reqs[0].Previous {
		t.Fatalf("the request must ask for previous: %+v", reqs)
	}
	if reqs[0].Follow {
		t.Fatal("a terminated instance is never followed")
	}
}

// TestNoPreviousInstance (FR-042): a container that never terminated has no
// previous instance — the stream says so and asks the API for no log.
func TestNoPreviousInstance(t *testing.T) {
	client, _ := NewFakeClient("demo", steadyPod("demo", "web-1", "app"))
	ctx := t.Context()

	// Both the named container and the pod's only container answer.
	for _, container := range []string{"app", ""} {
		lines := drain(t, client.StreamPodLogsWith(ctx, "demo", "web-1", kube.LogOptions{Container: container, Previous: true}))
		if len(lines) != 1 || !lines[0].NoPrevious || !lines[0].Done || lines[0].Text != "" {
			t.Fatalf("container %q: expected a single NoPrevious line, got %+v", container, lines)
		}
	}
	if reqs := logRequests(t, client); len(reqs) != 0 {
		t.Fatalf("no log request may be made for an instance that does not exist, got %d", len(reqs))
	}
}

// TestPreviousInstanceUnknownAsksTheAPI: when the status cannot say (the
// pod is gone, or no container was named on a multi-container pod), the log
// request is made and the API's own answer is what the user gets.
func TestPreviousInstanceUnknownAsksTheAPI(t *testing.T) {
	two := steadyPod("demo", "web-1", "app")
	statuses := two.Object["status"].(map[string]any)["containerStatuses"].([]any)
	two.Object["status"].(map[string]any)["containerStatuses"] = append(statuses, map[string]any{"name": "sidecar"})
	client, _ := NewFakeClient("demo", two)
	ctx := t.Context()

	for _, pod := range []string{"web-1", "gone"} {
		lines := drain(t, client.StreamPodLogsWith(ctx, "demo", pod, kube.LogOptions{Previous: true}))
		for _, l := range lines {
			if l.NoPrevious || l.Previous != nil {
				t.Fatalf("pod %s: nothing may be claimed about the previous instance: %+v", pod, l)
			}
		}
	}
	if reqs := logRequests(t, client); len(reqs) != 2 || !reqs[0].Previous || !reqs[1].Previous {
		t.Fatalf("both streams must ask the API, got %+v", reqs)
	}
}

// TestMergedPreviousInstanceIsPerPod (FR-042): in a workload's merged view
// each pod answers for itself — the restarted one gives its previous logs,
// the steady one is named as having no previous instance.
func TestMergedPreviousInstanceIsPerPod(t *testing.T) {
	client, _ := NewFakeClient("demo",
		restartedPod("demo", "web-1", "app", "Error", 1),
		steadyPod("demo", "web-2", "app"),
	)
	ctx := t.Context()

	lines := drain(t, client.StreamWorkloadLogsWith(ctx, "demo", "app=web", kube.LogOptions{Previous: true, Timestamps: true}))
	var announced, noPrev, text []string
	for _, l := range lines {
		switch {
		case l.Previous != nil:
			announced = append(announced, l.Pod+": "+l.Previous.Reason)
		case l.NoPrevious:
			noPrev = append(noPrev, l.Pod)
		case l.Text != "":
			text = append(text, l.Pod+": "+l.Text)
		}
	}
	if len(announced) != 1 || announced[0] != "web-1: Error (exit 1)" {
		t.Fatalf("web-1's previous instance must be announced, got %v", announced)
	}
	if len(noPrev) != 1 || noPrev[0] != "web-2" {
		t.Fatalf("web-2 must be named as having no previous instance, got %v", noPrev)
	}
	if len(text) != 1 || text[0] != "web-1: fake logs" {
		t.Fatalf("only web-1 has previous logs, got %v", text)
	}
	if !lines[len(lines)-1].Done {
		t.Fatal("the merged stream must signal completion")
	}
	if reqs := logRequests(t, client); len(reqs) != 1 || !reqs[0].Previous || !reqs[0].Timestamps {
		t.Fatalf("one previous log request expected (web-1), got %+v", reqs)
	}
}
