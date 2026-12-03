package tui

import (
	"bytes"
	"errors"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/exp/teatest/v2"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8stesting "k8s.io/client-go/testing"

	"github.com/iadvize/idz-k8s/internal/config"
	"github.com/iadvize/idz-k8s/internal/ui"
	"github.com/iadvize/idz-k8s/tests/integration"
)

func application(name, sync, health string) map[string]any {
	return map[string]any{"status": map[string]any{
		"sync":   map[string]any{"status": sync, "revision": "rev-" + name},
		"health": map[string]any{"status": health},
	}}
}

func applicationFixtures() []*unstructured.Unstructured {
	t := integration.ApplicationsType
	return []*unstructured.Unstructured{
		integration.NewCRD(t,
			integration.PrinterColumn("Sync Status", "string", ".status.sync.status", 0),
			integration.PrinterColumn("Health Status", "string", ".status.health.status", 0),
			integration.PrinterColumn("Revision", "string", ".status.sync.revision", 10),
		),
		integration.NewCustomObject(t, "argocd", "billing", application("billing", "Synced", "Healthy")),
		integration.NewCustomObject(t, "argocd", "checkout", application("checkout", "OutOfSync", "Degraded")),
	}
}

// A custom resource lists with the printer columns of its CRD, read through
// the same list flow as the objects (FR-047): priority 0 visible, the
// priority 10 Revision column not shown by default.
func TestCustomResourceListShowsPrinterColumns(t *testing.T) {
	client, _ := integration.NewFakeClient("", applicationFixtures()...)
	m := ui.New(client, config.Defaults(), "", ui.WithInitialType(integration.ApplicationsType))
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(140, 30))

	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return bytes.Contains(b, []byte("SYNC STATUS")) && bytes.Contains(b, []byte("HEALTH STATUS")) &&
			bytes.Contains(b, []byte("OutOfSync")) && bytes.Contains(b, []byte("Degraded")) &&
			!bytes.Contains(b, []byte("REVISION")) && !bytes.Contains(b, []byte("rev-checkout"))
	}, teatest.WithDuration(5*time.Second), teatest.WithCheckInterval(50*time.Millisecond))

	tm.Send(tea.KeyPressMsg{Code: 'q', Text: "q"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

// When the credentials cannot read the CRD, the list still shows the
// objects with the generic columns: nothing is guessed, nothing is lost.
func TestCustomResourceListFallsBackWhenCRDForbidden(t *testing.T) {
	client, dyn := integration.NewFakeClient("", applicationFixtures()...)
	dyn.PrependReactor("get", "customresourcedefinitions", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: "apiextensions.k8s.io", Resource: "customresourcedefinitions"},
			"applications.argoproj.io", errors.New("rbac"))
	})
	m := ui.New(client, config.Defaults(), "", ui.WithInitialType(integration.ApplicationsType))
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(140, 30))

	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return bytes.Contains(b, []byte("checkout")) && bytes.Contains(b, []byte("STATUS")) &&
			bytes.Contains(b, []byte("AGE")) && !bytes.Contains(b, []byte("SYNC STATUS"))
	}, teatest.WithDuration(5*time.Second), teatest.WithCheckInterval(50*time.Millisecond))

	tm.Send(tea.KeyPressMsg{Code: 'q', Text: "q"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}
