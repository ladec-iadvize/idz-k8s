package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/iadvize/idz-k8s/internal/config"
	"github.com/iadvize/idz-k8s/internal/ui"
	"github.com/iadvize/idz-k8s/tests/integration"
)

// finalFrame quits the program and returns the last frame it would draw.
func finalFrame(t *testing.T, tm *teatest.TestModel) string {
	t.Helper()
	tm.Send(tea.KeyPressMsg{Code: 'q', Text: "q"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
	var frame string
	switch m := tm.FinalModel(t).(type) {
	case ui.Model:
		frame = m.View().Content
	case *ui.Model:
		frame = m.View().Content
	default:
		t.Fatalf("unexpected final model %T", m)
	}
	return xansi.Strip(frame)
}

// TestLogsPreviousInstanceEndToEnd (FR-042): in the running program, 'l'
// then 'p' on a pod that restarted reloads the view on the instance that
// died, and the line above the logs says which instance is shown and why it
// ended.
func TestLogsPreviousInstanceEndToEnd(t *testing.T) {
	pod := integration.NewPod("demo", "web-1", "Running")
	pod.Object["status"].(map[string]any)["containerStatuses"] = []any{map[string]any{
		"name": "app", "ready": true, "restartCount": int64(1),
		"state": map[string]any{"running": map[string]any{}},
		"lastState": map[string]any{"terminated": map[string]any{
			"reason": "OOMKilled", "exitCode": int64(137), "finishedAt": "2026-12-03T10:00:00Z",
		}},
	}}
	client, _ := integration.NewFakeClient("demo", pod)
	m := ui.New(client, config.Defaults(), "", ui.WithInitialType(integration.PodsType))
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(140, 30))

	waitForContains(t, tm, "web-1")
	tm.Send(tea.KeyPressMsg{Code: 'l', Text: "l"})
	waitForAll(t, tm, "fake logs", "instance:[current")
	tm.Send(tea.KeyPressMsg{Code: 'p', Text: "p"})
	waitForContains(t, tm, "exit 137")

	frame := finalFrame(t, tm)
	for _, want := range []string{
		"instance:[previous ▾]", "window:[all ▾]", "ts:[off ▾]",
		"1 lines · ended · OOMKilled (exit 137), ended ", "Pod/web-1",
		"fake logs",
	} {
		if !strings.Contains(frame, want) {
			t.Errorf("the final frame must show %q:\n%s", want, frame)
		}
	}
}

// TestLogsNoPreviousInstanceEndToEnd (FR-042): a pod that never restarted
// has no previous instance, and the running program says so instead of
// showing a blank view or the live instance's lines.
func TestLogsNoPreviousInstanceEndToEnd(t *testing.T) {
	pod := integration.NewPod("demo", "web-1", "Running")
	pod.Object["status"].(map[string]any)["containerStatuses"] = []any{map[string]any{
		"name": "app", "ready": true, "state": map[string]any{"running": map[string]any{}},
	}}
	client, _ := integration.NewFakeClient("demo", pod)
	m := ui.New(client, config.Defaults(), "", ui.WithInitialType(integration.PodsType))
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(140, 30))

	waitForContains(t, tm, "web-1")
	tm.Send(tea.KeyPressMsg{Code: 'l', Text: "l"})
	waitForContains(t, tm, "fake logs")
	tm.Send(tea.KeyPressMsg{Code: 'p', Text: "p"})
	waitForContains(t, tm, "has no terminated instance to read")

	frame := finalFrame(t, tm)
	if !strings.Contains(frame, "instance:[previous ▾]") || !strings.Contains(frame, "0 lines · ended · no previous instance") {
		t.Errorf("the chip line must name the state:\n%s", frame)
	}
	if strings.Contains(frame, "fake logs") {
		t.Errorf("the live instance's line must be gone:\n%s", frame)
	}
}
