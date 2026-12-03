package tui

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/iadvize/idz-k8s/internal/config"
	"github.com/iadvize/idz-k8s/internal/ui"
	"github.com/iadvize/idz-k8s/tests/integration"
)

// osc52 extracts the payload of the first OSC 52 clipboard sequence in a
// terminal output stream ("ESC ] 52 ; c ; <base64> BEL-or-ST").
func osc52(out []byte) (string, bool) {
	_, rest, found := bytes.Cut(out, []byte("\x1b]52;c;"))
	if !found {
		return "", false
	}
	end := bytes.IndexAny(rest, "\x07\x1b")
	if end < 0 {
		return "", false // the sequence is still being written
	}
	payload, err := base64.StdEncoding.DecodeString(string(rest[:end]))
	return string(payload), err == nil
}

// TestCopyPaletteWritesOSC52: end to end through the real program — 'Y',
// pick the YAML of a Secret, and the terminal receives ONE OSC 52 sequence
// whose payload is the masked YAML (FR-041, invariant 3).
func TestCopyPaletteWritesOSC52(t *testing.T) {
	client, _ := integration.NewFakeClient("demo", integration.NewSecret("demo", "creds"))
	m := ui.New(client, config.Defaults(), "", ui.WithInitialType(integration.SecretsType))
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(120, 30))

	waitForContains(t, tm, "creds")
	tm.Send(tea.KeyPressMsg{Code: 'Y', Text: "Y"})
	waitForAll(t, tm, "copy — Secret/creds", "kubectl")

	// Type-to-filter, like every palette, then Enter.
	for _, r := range "yaml" {
		tm.Send(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})

	var payload string
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		p, ok := osc52(b)
		if ok {
			payload = p
		}
		return ok && bytes.Contains(b, []byte("copied YAML of Secret/creds"))
	}, teatest.WithDuration(5*time.Second), teatest.WithCheckInterval(50*time.Millisecond))

	if !strings.Contains(payload, "kind: Secret") || !strings.Contains(payload, "password: ••••••") {
		t.Fatalf("the clipboard must receive the masked YAML, got:\n%s", payload)
	}
	if strings.Contains(payload, "c3VwZXItc2VjcmV0") {
		t.Fatalf("the Secret's value reached the clipboard:\n%s", payload)
	}

	tm.Send(tea.KeyPressMsg{Code: 'q', Text: "q"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}
