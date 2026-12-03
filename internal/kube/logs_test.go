package kube

import (
	"testing"
	"time"
)

// TestSplitLogTimestamp (FR-042): the stamp the API prepends is parsed and
// removed from the text; anything else is left alone, never guessed.
func TestSplitLogTimestamp(t *testing.T) {
	at, text := splitLogTimestamp("2026-12-03T10:00:00.123456789Z level=info msg=hello")
	if want := time.Date(2026, 12, 3, 10, 0, 0, 123456789, time.UTC); !at.Equal(want) {
		t.Fatalf("time=%v, want %v", at, want)
	}
	if text != "level=info msg=hello" {
		t.Fatalf("text=%q", text)
	}

	// A stamp with an offset, and a line that is only a stamp (empty line).
	if at, text = splitLogTimestamp("2026-12-03T11:00:00+01:00 x"); at.IsZero() || text != "x" {
		t.Fatalf("offset stamp: %v %q", at, text)
	}
	if at, text = splitLogTimestamp("2026-12-03T10:00:00Z"); at.IsZero() || text != "" {
		t.Fatalf("stamp-only line: %v %q", at, text)
	}
	// Leading spaces of the message survive (only the separator is cut).
	if _, text = splitLogTimestamp("2026-12-03T10:00:00Z   indented"); text != "  indented" {
		t.Fatalf("indentation lost: %q", text)
	}

	for _, line := range []string{"fake logs", "", "10:00:00 not a stamp", "2026-12-03 10:00:00 ERROR x"} {
		if at, text = splitLogTimestamp(line); !at.IsZero() || text != line {
			t.Fatalf("%q must pass through untouched, got %v %q", line, at, text)
		}
	}
}

// TestPodPreviousInstance: status.lastState.terminated is the only source —
// known + nil means "no previous instance", unknown means "ask the API".
func TestPodPreviousInstance(t *testing.T) {
	status := func(name string, terminated bool) map[string]any {
		st := map[string]any{"name": name}
		if terminated {
			st["lastState"] = map[string]any{"terminated": map[string]any{
				"reason": "OOMKilled", "exitCode": int64(137), "finishedAt": "2026-12-03T10:00:00Z",
			}}
		}
		return st
	}
	pod := func(statuses ...any) map[string]any {
		return map[string]any{"status": map[string]any{"containerStatuses": statuses}}
	}

	prev, known := PodPreviousInstance(pod(status("app", true)), "app")
	if !known || prev == nil || prev.Container != "app" || prev.Reason != "OOMKilled (exit 137)" || prev.FinishedAt.IsZero() {
		t.Fatalf("restarted container: prev=%+v known=%v", prev, known)
	}
	// An empty name resolves to the pod's only container.
	if prev, known = PodPreviousInstance(pod(status("app", true)), ""); !known || prev == nil {
		t.Fatalf("single container, no name: prev=%+v known=%v", prev, known)
	}
	if prev, known = PodPreviousInstance(pod(status("app", false)), "app"); !known || prev != nil {
		t.Fatalf("never terminated: prev=%+v known=%v", prev, known)
	}
	// Several containers and no name: the status cannot answer.
	if prev, known = PodPreviousInstance(pod(status("app", true), status("sidecar", false)), ""); known || prev != nil {
		t.Fatalf("ambiguous container: prev=%+v known=%v", prev, known)
	}
	// …but each named container answers for itself.
	if prev, known = PodPreviousInstance(pod(status("app", true), status("sidecar", false)), "sidecar"); !known || prev != nil {
		t.Fatalf("sidecar never terminated: prev=%+v known=%v", prev, known)
	}
	if prev, known = PodPreviousInstance(pod(status("app", true)), "missing"); known || prev != nil {
		t.Fatalf("unknown container: prev=%+v known=%v", prev, known)
	}
	if prev, known = PodPreviousInstance(map[string]any{}, "app"); known || prev != nil {
		t.Fatalf("no status: prev=%+v known=%v", prev, known)
	}
	// Init containers restart too.
	init := map[string]any{"status": map[string]any{"initContainerStatuses": []any{status("migrate", true)}}}
	if prev, known = PodPreviousInstance(init, "migrate"); !known || prev == nil {
		t.Fatalf("init container: prev=%+v known=%v", prev, known)
	}
}
