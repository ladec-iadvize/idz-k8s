package ui

// Context guard (FR-048): a protected context asks for a typed confirmation
// before a destructive action, a read-only context (or --read-only) refuses
// every mutation before any API call, and no admin action can ship without
// a class.

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"helm.sh/helm/v3/pkg/action"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"

	"github.com/iadvize/idz-k8s/internal/config"
	"github.com/iadvize/idz-k8s/internal/helm"
	"github.com/iadvize/idz-k8s/internal/kube"
	"github.com/iadvize/idz-k8s/internal/model"
)

const (
	guardDevCtx  = "dev-main-eks-workloads"
	guardProdCtx = "prod-main-eks-workloads"
)

const guardKubeconfig = `apiVersion: v1
kind: Config
current-context: ` + guardDevCtx + `
clusters:
- name: c1
  cluster:
    server: https://127.0.0.1:6443
contexts:
- name: ` + guardDevCtx + `
  context:
    cluster: c1
    user: u1
- name: ` + guardProdCtx + `
  context:
    cluster: c1
    user: u1
users:
- name: u1
  user:
    token: fake-token
`

var guardPodsType = model.ResourceType{Version: "v1", Kind: "Pod", Resource: "pods", Namespaced: true}

func protectedCfg() config.Config {
	cfg := config.Defaults()
	cfg.ProtectedContexts = config.ContextGlobs{"prod-*"}
	return cfg
}

// guardClient is a client on a NAMED context (the guard decides on the
// context name) whose dynamic client is the fake: nothing leaves the test.
func guardClient(t *testing.T, ctx string, objs ...runtime.Object) (*kube.Client, *dynamicfake.FakeDynamicClient) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(path, []byte(guardKubeconfig), 0o600); err != nil {
		t.Fatal(err)
	}
	cl, err := kube.NewClient(kube.Options{KubeconfigPath: path, Context: ctx, Namespace: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			{Group: "apps", Version: "v1", Resource: "deployments"}: "DeploymentList",
			{Version: "v1", Resource: "pods"}:                       "PodList",
		}, objs...)
	cl.Dynamic = dyn
	return cl, dyn
}

// guardDeployModel lists one Deployment (demo/back, 3 replicas) on ctx.
func guardDeployModel(t *testing.T, ctx string, cfg config.Config, opts ...Option) (Model, *dynamicfake.FakeDynamicClient) {
	t.Helper()
	raw := fakeDeployment("demo", "back", 3)
	cl, dyn := guardClient(t, ctx, &unstructured.Unstructured{Object: raw})
	m := New(cl, cfg, "", append([]Option{WithInitialType(deploymentsType)}, opts...)...)
	m.width, m.height = 120, 30
	m.layout()
	m.objects = []model.ResourceObject{{Type: deploymentsType, Namespace: "demo", Name: "back", Raw: raw}}
	m.applyRows()
	return m, dyn
}

// guardPodsModel lists three pods on ctx, the first two marked.
func guardPodsModel(t *testing.T, ctx string, cfg config.Config) (Model, *dynamicfake.FakeDynamicClient) {
	t.Helper()
	mk := func(name string) map[string]any {
		return map[string]any{"apiVersion": "v1", "kind": "Pod",
			"metadata": map[string]any{"name": name, "namespace": "demo"}}
	}
	names := []string{"web-1", "web-2", "web-3"}
	var objs []runtime.Object
	for _, n := range names {
		objs = append(objs, &unstructured.Unstructured{Object: mk(n)})
	}
	cl, dyn := guardClient(t, ctx, objs...)
	m := New(cl, cfg, "", WithInitialType(guardPodsType))
	m.width, m.height = 120, 30
	m.layout()
	for _, n := range names {
		m.objects = append(m.objects, model.ResourceObject{Type: guardPodsType, Namespace: "demo", Name: n, Raw: mk(n)})
	}
	m.applyRows()
	m = pressRune(t, m, ' ')
	m.win.Move(1)
	m = pressRune(t, m, ' ')
	if len(m.marked) != 2 {
		t.Fatalf("expected 2 marked pods, got %d", len(m.marked))
	}
	return m, dyn
}

// mutations counts what the fake dynamic client was asked to change.
func mutations(dyn *dynamicfake.FakeDynamicClient) []string {
	var out []string
	for _, a := range dyn.Actions() {
		switch a.GetVerb() {
		case "get", "list", "watch":
		default:
			out = append(out, a.GetVerb()+" "+a.GetResource().Resource)
		}
	}
	return out
}

func pressKey(t *testing.T, m Model, code rune) (Model, tea.Cmd) {
	t.Helper()
	mi, cmd := m.Update(tea.KeyPressMsg{Code: code})
	return asModel(t, mi), cmd
}

func modalText(m Model) string { return xansi.Strip(m.View().Content) }

// first keeps the model of an Update result.
func first(mi tea.Model, _ tea.Cmd) tea.Model { return mi }

// ---- protected context: typed confirmation ----

func TestProtectedDeleteRequiresTypingTheName(t *testing.T) {
	m, dyn := guardDeployModel(t, guardProdCtx, protectedCfg())
	m = selectAction(t, m, "delete")
	if !m.confirming || !m.guard.typing {
		t.Fatalf("delete on a protected context must ask for a typed confirmation (confirming=%v typing=%v)", m.confirming, m.guard.typing)
	}
	view := modalText(m)
	for _, want := range []string{"DELETE Deployment/back", "⚠ protected context " + guardProdCtx, "type back (its name)"} {
		if !strings.Contains(view, want) {
			t.Fatalf("typed confirmation modal must show %q:\n%s", want, view)
		}
	}
	if m.View().Cursor == nil {
		t.Fatal("the typed confirmation is an input box: it must place the real terminal cursor")
	}

	// Enter on an empty field: refused, nothing runs.
	m, cmd := pressKey(t, m, tea.KeyEnter)
	if cmd != nil || !m.confirming {
		t.Fatal("Enter without the name must not run the mutation")
	}

	// Wrong text: refused and said so. 'q' is text here, never the quit key.
	m = typeRunes(t, m, "baq")
	m, cmd = pressKey(t, m, tea.KeyEnter)
	if cmd != nil || !m.confirming || !m.guard.mismatch {
		t.Fatalf("a wrong name must keep the modal open (cmd=%v confirming=%v mismatch=%v)", cmd != nil, m.confirming, m.guard.mismatch)
	}
	if !strings.Contains(modalText(m), "no match") {
		t.Fatalf("the modal must say the text does not match:\n%s", modalText(m))
	}
	if got := mutations(dyn); len(got) != 0 {
		t.Fatalf("nothing may be called before the right name is typed, got %v", got)
	}

	// Fix the text: Backspace then the right letter, Enter runs the delete.
	m, _ = pressKey(t, m, tea.KeyBackspace)
	m = typeRunes(t, m, "ck")
	if m.guard.mismatch {
		t.Fatal("typing again must clear the mismatch notice")
	}
	m, cmd = pressKey(t, m, tea.KeyEnter)
	if cmd == nil || m.confirming || m.guard.armed {
		t.Fatal("the right name + Enter must run the mutation and close the modal")
	}
	if msg, ok := cmd().(adminMsg); !ok || msg.err != nil {
		t.Fatalf("delete result: %+v", msg)
	}
	if got := mutations(dyn); len(got) != 1 || got[0] != "delete deployments" {
		t.Fatalf("expected exactly one delete, got %v", got)
	}
}

func TestProtectedTypedConfirmationEscCancels(t *testing.T) {
	m, dyn := guardDeployModel(t, guardProdCtx, protectedCfg())
	m = selectAction(t, m, "delete")
	m = typeRunes(t, m, "back")
	m, cmd := pressKey(t, m, tea.KeyEscape)
	if cmd != nil || m.confirming || m.guard.typing || m.guard.typed != "" || m.guard.armed {
		t.Fatalf("Esc must cancel and forget the typed text (guard=%+v)", m.guard)
	}
	if !strings.Contains(m.statusMsg, "nothing was changed") {
		t.Fatalf("Esc must say nothing was changed, statusMsg=%q", m.statusMsg)
	}
	if got := mutations(dyn); len(got) != 0 {
		t.Fatalf("Esc must not call the cluster, got %v", got)
	}
}

func TestProtectedBulkDeleteRequiresTypingTheCount(t *testing.T) {
	m, dyn := guardPodsModel(t, guardProdCtx, protectedCfg())
	m = selectAction(t, m, "delete-marked")
	if !m.guard.typing || !strings.Contains(modalText(m), "type 2 (number of targets)") {
		t.Fatalf("bulk delete must ask for the number of targets:\n%s", modalText(m))
	}
	m = typeRunes(t, m, "3")
	m, cmd := pressKey(t, m, tea.KeyEnter)
	if cmd != nil || !m.confirming {
		t.Fatal("a wrong count must not run the bulk delete")
	}
	m, _ = pressKey(t, m, tea.KeyBackspace)
	m = typeRunes(t, m, "2")
	_, cmd = pressKey(t, m, tea.KeyEnter)
	if cmd == nil {
		t.Fatal("the right count + Enter must run the bulk delete")
	}
	if msg, ok := cmd().(adminMsg); !ok || msg.err != nil {
		t.Fatalf("bulk delete result: %+v", msg)
	}
	if got := mutations(dyn); len(got) != 2 {
		t.Fatalf("expected two deletes, got %v", got)
	}
}

// stubHelm is a Helm client whose every operation fails after being counted:
// the count proves whether a flow reached Helm at all.
func stubHelm(calls *int) *helm.Client {
	return helm.NewWithProvider(func(string) (*action.Configuration, error) {
		*calls++
		return nil, errors.New("stub helm")
	})
}

func TestProtectedHelmUninstallRequiresTypingTheRelease(t *testing.T) {
	var calls int
	m := helmModel(t)
	cl, _ := guardClient(t, guardProdCtx)
	m.client, m.cfg, m.helm = cl, protectedCfg(), stubHelm(&calls)

	// Rollback is not destructive: Enter is enough, the modal names the context.
	m = selectAction(t, m, "rollback")
	if !m.confirming || m.guard.typing {
		t.Fatalf("rollback must keep the Enter confirmation (typing=%v)", m.guard.typing)
	}
	if !strings.Contains(modalText(m), "⚠ protected context "+guardProdCtx) {
		t.Fatalf("every confirmation modal names the context:\n%s", modalText(m))
	}
	m, _ = pressKey(t, m, tea.KeyEscape)

	m = selectAction(t, m, "uninstall")
	if !m.guard.typing || !strings.Contains(modalText(m), "type back-api (its name)") {
		t.Fatalf("uninstall must ask for the release name:\n%s", modalText(m))
	}
	m = typeRunes(t, m, "back")
	m, cmd := pressKey(t, m, tea.KeyEnter)
	if cmd != nil || calls != 0 {
		t.Fatalf("a partial release name must not reach Helm (calls=%d)", calls)
	}
	m = typeRunes(t, m, "-api")
	_, cmd = pressKey(t, m, tea.KeyEnter)
	if cmd == nil {
		t.Fatal("the release name + Enter must run the uninstall")
	}
	if msg, ok := cmd().(adminMsg); !ok || msg.err == nil || calls != 1 {
		t.Fatalf("the uninstall must reach Helm exactly once (calls=%d msg=%+v)", calls, msg)
	}
}

func TestProtectedScaleToZeroIsDestructive(t *testing.T) {
	clearPrompt := func(m Model) Model {
		for m.promptInput != "" {
			m, _ = pressKey(t, m, tea.KeyBackspace)
		}
		return m
	}

	// A non-zero scale keeps the prompt as its only confirmation.
	m, dyn := guardDeployModel(t, guardProdCtx, protectedCfg())
	m = selectAction(t, m, "scale")
	if !strings.Contains(modalText(m), "⚠ protected context "+guardProdCtx) {
		t.Fatalf("the value prompt must name the protected context:\n%s", modalText(m))
	}
	m = clearPrompt(m)
	m = typeRunes(t, m, "5")
	m, cmd := pressKey(t, m, tea.KeyEnter)
	if cmd == nil || m.confirming || m.guard.armed {
		t.Fatal("scale to 5 must run from the prompt, as before")
	}

	// Scale to 0: typed confirmation before the call.
	m = selectAction(t, m, "scale")
	m = clearPrompt(m)
	m = typeRunes(t, m, "0")
	m, cmd = pressKey(t, m, tea.KeyEnter)
	if cmd != nil || !m.confirming || !m.guard.typing {
		t.Fatalf("scale to 0 on a protected context must ask for the name (cmd=%v confirming=%v typing=%v)", cmd != nil, m.confirming, m.guard.typing)
	}
	if !strings.Contains(m.confirmTitle, "scale Deployment/back to 0") {
		t.Fatalf("the modal must say what is confirmed, got %q", m.confirmTitle)
	}
	if got := mutations(dyn); len(got) != 0 {
		t.Fatalf("nothing may be scaled before the name is typed, got %v", got)
	}
	m = typeRunes(t, m, "back")
	_, cmd = pressKey(t, m, tea.KeyEnter)
	if cmd == nil {
		t.Fatal("the name + Enter must run the scale to 0")
	}
	if msg, ok := cmd().(adminMsg); !ok || msg.err != nil {
		t.Fatalf("scale result: %+v", msg)
	}
	obj, err := dyn.Resource(schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}).
		Namespace("demo").Get(t.Context(), "back", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if r, _, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas"); r != 0 {
		t.Fatalf("replicas=%d, want 0", r)
	}

	// Bulk scale to 0: the count is typed. Bulk scale to 2: Enter.
	m, _ = guardDeployModel(t, guardProdCtx, protectedCfg())
	m = pressRune(t, m, ' ')
	m = selectAction(t, m, "scale-marked")
	m = clearPrompt(m)
	m = typeRunes(t, m, "0")
	m, _ = pressKey(t, m, tea.KeyEnter)
	if !m.guard.typing || !strings.Contains(modalText(m), "type 1 (number of targets)") {
		t.Fatalf("bulk scale to 0 must ask for the count:\n%s", modalText(m))
	}
	m, _ = pressKey(t, m, tea.KeyEscape)
	m = selectAction(t, m, "scale-marked")
	m = clearPrompt(m)
	m = typeRunes(t, m, "2")
	m, _ = pressKey(t, m, tea.KeyEnter)
	if !m.confirming || m.guard.typing {
		t.Fatal("bulk scale to a non-zero value must keep the Enter confirmation")
	}
}

func TestProtectedNonDestructiveKeepsEnter(t *testing.T) {
	m, dyn := guardDeployModel(t, guardProdCtx, protectedCfg())
	m = selectAction(t, m, "restart")
	if !m.confirming || m.guard.typing {
		t.Fatal("a rolling restart is not destructive: Enter confirms")
	}
	if !strings.Contains(modalText(m), "⚠ protected context "+guardProdCtx) {
		t.Fatalf("the modal must name the protected context:\n%s", modalText(m))
	}
	_, cmd := pressKey(t, m, tea.KeyEnter)
	if cmd == nil {
		t.Fatal("Enter must run the restart")
	}
	if msg, ok := cmd().(adminMsg); !ok || msg.err != nil {
		t.Fatalf("restart result: %+v", msg)
	}
	if got := mutations(dyn); len(got) != 1 {
		t.Fatalf("expected one patch, got %v", got)
	}
}

// TestUnprotectedContextKeepsEnter: without a matching glob nothing changes
// but the context line of the modal.
func TestUnprotectedContextKeepsEnter(t *testing.T) {
	m, dyn := guardDeployModel(t, guardDevCtx, protectedCfg())
	m = selectAction(t, m, "delete")
	if !m.confirming || m.guard.typing {
		t.Fatal("delete on an unprotected context must keep the Enter confirmation")
	}
	view := modalText(m)
	if !strings.Contains(view, "context "+guardDevCtx) || strings.Contains(view, "protected") {
		t.Fatalf("the modal must name the context without the protected mark:\n%s", view)
	}
	_, cmd := pressKey(t, m, tea.KeyEnter)
	if cmd == nil {
		t.Fatal("Enter must run the delete")
	}
	if msg, ok := cmd().(adminMsg); !ok || msg.err != nil {
		t.Fatalf("delete result: %+v", msg)
	}
	if got := mutations(dyn); len(got) != 1 {
		t.Fatalf("expected one delete, got %v", got)
	}

	// Scale to 0 runs from the prompt, as before.
	m, _ = guardDeployModel(t, guardDevCtx, protectedCfg())
	m = selectAction(t, m, "scale")
	m, _ = pressKey(t, m, tea.KeyBackspace)
	m = typeRunes(t, m, "0")
	m, cmd = pressKey(t, m, tea.KeyEnter)
	if cmd == nil || m.confirming {
		t.Fatal("scale to 0 on an unprotected context must not add a confirmation")
	}
}

// TestUnarmedMutationFailsClosed: a mutation wired straight to
// requestConfirm, around the palette, has no class. On a protected context
// it is handled as destructive, with the context name as the text to type.
func TestUnarmedMutationFailsClosed(t *testing.T) {
	m, _ := guardDeployModel(t, guardProdCtx, protectedCfg())
	ran := false
	mi, _ := m.requestConfirm("some future verb", func() tea.Msg { ran = true; return nil })
	m = asModel(t, mi)
	if !m.confirming || !m.guard.typing {
		t.Fatal("an unclassified mutation on a protected context must ask for a typed confirmation")
	}
	if !strings.Contains(modalText(m), "type "+guardProdCtx+" (context name)") {
		t.Fatalf("without a known target the context name is typed:\n%s", modalText(m))
	}
	m, cmd := pressKey(t, m, tea.KeyEnter)
	if cmd != nil || ran {
		t.Fatal("Enter alone must not run it")
	}
	m = typeRunes(t, m, guardProdCtx)
	if _, cmd = pressKey(t, m, tea.KeyEnter); cmd == nil {
		t.Fatal("the context name + Enter must run it")
	}

	// In read-only it never opens.
	m, _ = guardDeployModel(t, guardDevCtx, config.Defaults(), WithReadOnly(true))
	mi, cmd = m.requestConfirm("some future verb", func() tea.Msg { ran = true; return nil })
	m = asModel(t, mi)
	if m.confirming || cmd != nil || !strings.Contains(m.statusMsg, "some future verb refused") {
		t.Fatalf("read-only must refuse an unclassified mutation (confirming=%v status=%q)", m.confirming, m.statusMsg)
	}
}

// ---- read-only ----

func TestReadOnlyRefusesBeforeAnyCall(t *testing.T) {
	roGlob := config.Defaults()
	roGlob.ReadOnlyContexts = config.ContextGlobs{"prod-*"}
	cases := []struct {
		name string
		ctx  string
		cfg  config.Config
		opts []Option
		why  string
	}{
		{"flag", guardDevCtx, config.Defaults(), []Option{WithReadOnly(true)}, "--read-only"},
		{"glob", guardProdCtx, roGlob, nil, "readOnlyContexts: prod-*"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, dyn := guardDeployModel(t, c.ctx, c.cfg, c.opts...)
			m = pressRune(t, m, ' ') // mark: the bulk verbs are listed too

			// The palette still lists the verbs, marked unavailable with the reason.
			p := pressRune(t, m, 'a')
			opts := pickerOptions(p)
			for _, id := range []string{"scale-marked", "delete-marked", "scale", "restart", "shell", "edit", "delete"} {
				found := false
				for _, line := range strings.Split(opts, "\n") {
					if strings.HasPrefix(line, id+" ") {
						found = true
						if !strings.Contains(line, "✗ unavailable: read-only ("+c.why+")") {
							t.Errorf("%s must be marked unavailable with the reason, got %q", id, line)
						}
					}
				}
				if !found {
					t.Errorf("read-only must still list %q:\n%s", id, opts)
				}
			}
			for _, line := range strings.Split(opts, "\n") {
				if strings.HasPrefix(line, "port-forward ") && strings.Contains(line, "read-only") {
					t.Errorf("port-forward changes nothing in the cluster and stays available, got %q", line)
				}
			}

			// Selecting any of them is refused with the reason: no modal, no
			// prompt, no command.
			for _, id := range []string{"scale-marked", "restart-marked", "delete-marked", "scale", "restart", "shell", "edit", "delete"} {
				r := selectAction(t, m, id)
				if r.confirming || r.promptKind != promptNone {
					t.Fatalf("%s must not open a modal in read-only", id)
				}
				want := "✗ read-only (" + c.why + "): " + id + " refused — nothing was changed"
				if r.statusMsg != want || r.errMsg != "" {
					t.Fatalf("%s refusal message = %q (err %q), want %q", id, r.statusMsg, r.errMsg, want)
				}
				// The reason outlives the next list refresh.
				if r = asModel(t, first(r.Update(objectsMsg{objects: r.objects}))); r.statusMsg != want {
					t.Fatalf("%s refusal must survive a list refresh, got %q", id, r.statusMsg)
				}
			}

			// 'e' is refused the same way.
			mi, cmd := m.Update(tea.KeyPressMsg{Code: 'e', Text: "e"})
			if cmd == nil {
				t.Fatal("'e' must report the refusal")
			}
			refused, ok := cmd().(guardRefusedMsg)
			if !ok || !strings.Contains(string(refused), "read-only ("+c.why+"): edit refused") {
				t.Fatalf("'e' refusal = %#v", cmd())
			}
			m = asModel(t, mi)
			if shown := asModel(t, first(m.Update(refused))); shown.statusMsg != string(refused) {
				t.Fatalf("the 'e' refusal must reach the status line, got %q", shown.statusMsg)
			}

			// An edit that was open when the context became read-only is not
			// applied, and its temp file does not stay behind.
			tmp := filepath.Join(t.TempDir(), "edit.yaml")
			if err := os.WriteFile(tmp, []byte("spec: {replicas: 9}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, ok := m.applyEdit(editorClosedMsg{path: tmp, original: "spec: {replicas: 3}\n",
				t: deploymentsType, ns: "demo", name: "back", openedAt: time.Now().Add(-time.Minute)})().(guardRefusedMsg); !ok {
				t.Fatal("applying an edit in read-only must be refused")
			}
			if _, err := os.Stat(tmp); !os.IsNotExist(err) {
				t.Fatal("the refused edit must not leave its temp file behind")
			}

			// port-forward still opens its prompt.
			if r := selectAction(t, m, "port-forward"); r.promptKind != promptForward {
				t.Fatal("port-forward must stay available in read-only")
			}

			if got := dyn.Actions(); len(got) != 0 {
				t.Fatalf("read-only must not make a single API call, got %v", got)
			}
		})
	}
}

// TestReadOnlyRefusesEveryPaletteAction sweeps every palette the tool can
// build: under --read-only, no action outside classRead may open a modal or
// return a command.
func TestReadOnlyRefusesEveryPaletteAction(t *testing.T) {
	var helmCalls int
	fixtures := map[string]func() Model{
		"deployment": func() Model { return adminModel(t) },
		"marked deployment": func() Model {
			return pressRune(t, adminModel(t), ' ')
		},
		"node": func() Model {
			m := adminModel(t)
			m.curType = model.ResourceType{Version: "v1", Kind: "Node", Resource: "nodes"}
			m.objects = []model.ResourceObject{{Type: m.curType, Name: "ip-10-0-1-2",
				Raw: map[string]any{"metadata": map[string]any{"name": "ip-10-0-1-2"}}}}
			m.applyRows()
			return pressRune(t, m, ' ')
		},
		"cronjob": func() Model {
			m := adminModel(t)
			m.curType = model.ResourceType{Group: "batch", Version: "v1", Kind: "CronJob", Resource: "cronjobs", Namespaced: true}
			m.objects = []model.ResourceObject{{Type: m.curType, Namespace: "demo", Name: "nightly",
				Raw: map[string]any{"metadata": map[string]any{"name": "nightly", "namespace": "demo"}}}}
			m.applyRows()
			return pressRune(t, m, ' ')
		},
		"jobs drilled from a cronjob": func() Model { return cronDrilledModel(t) },
		"helm": func() Model {
			m := helmModel(t)
			m.helm = stubHelm(&helmCalls)
			return m
		},
		"containers": func() Model {
			m := oomPodModel(t)
			m.containerPod = m.objects[0]
			m.containerRows = kube.PodContainers(m.containerPod.Raw)
			m.applyContainerRows()
			m.screen = screenContainers
			return m
		},
	}
	seen := map[string]bool{}
	for name, build := range fixtures {
		m := build()
		m.guard.readOnly = true
		mi, _ := m.openActions()
		p := asModel(t, mi)
		if len(p.actionList) == 0 {
			t.Fatalf("%s: the fixture offers no action", name)
		}
		for _, e := range p.actionList {
			seen[baseActionID(e.id)] = true
			if classOf(e.id) == classRead {
				continue
			}
			run := p
			run.screen = p.pickerReturn
			ri, cmd := e.run(&run)
			r := asModel(t, ri)
			if cmd != nil || r.confirming || r.promptKind != promptNone {
				t.Errorf("%s: %q went through in read-only (cmd=%v confirming=%v prompt=%v)",
					name, e.id, cmd != nil, r.confirming, r.promptKind)
			}
			if !strings.Contains(r.statusMsg, "read-only (--read-only): "+e.id+" refused") {
				t.Errorf("%s: %q must say why it was refused, got %q", name, e.id, r.statusMsg)
			}
			if !strings.Contains(e.desc, "✗ unavailable: read-only (--read-only)") {
				t.Errorf("%s: %q must be marked unavailable in the palette, got %q", name, e.id, e.desc)
			}
		}
	}
	if helmCalls != 0 {
		t.Fatalf("read-only must not reach Helm, got %d call(s)", helmCalls)
	}
	// The sweep is only worth something if it met the mutating verbs.
	for _, id := range []string{"delete", "scale", "restart", "cordon", "trigger", "suspend", "edit", "shell", "rollback", "uninstall"} {
		if !seen[id] {
			t.Errorf("the fixtures never offered %q: extend them", id)
		}
	}
}

// TestReadOnlyAppliesToAnOpenModal: the lists are reloaded while the app
// runs. A modal or a prompt opened before the context became read-only must
// not run its mutation afterwards.
func TestReadOnlyAppliesToAnOpenModal(t *testing.T) {
	m, dyn := guardDeployModel(t, guardProdCtx, config.Defaults())
	m = selectAction(t, m, "restart")
	m.cfg.ReadOnlyContexts = config.ContextGlobs{"prod-*"}
	m, cmd := pressKey(t, m, tea.KeyEnter)
	if cmd != nil || m.confirming || !strings.Contains(m.statusMsg, "restart refused") {
		t.Fatalf("Enter on a modal opened before read-only must be refused (status=%q)", m.statusMsg)
	}

	m, _ = guardDeployModel(t, guardProdCtx, config.Defaults())
	m = selectAction(t, m, "scale")
	m.cfg.ReadOnlyContexts = config.ContextGlobs{"prod-*"}
	m, cmd = pressKey(t, m, tea.KeyEnter)
	if cmd != nil || m.promptKind != promptNone || !strings.Contains(m.statusMsg, "scale refused") {
		t.Fatalf("committing a prompt opened before read-only must be refused (status=%q)", m.statusMsg)
	}
	if got := dyn.Actions(); len(got) != 0 {
		t.Fatalf("no API call expected, got %v", got)
	}

	// Same for a context that became protected under an open modal.
	m, _ = guardDeployModel(t, guardProdCtx, config.Defaults())
	m = selectAction(t, m, "delete")
	m.cfg.ProtectedContexts = config.ContextGlobs{"prod-*"}
	m, cmd = pressKey(t, m, tea.KeyEnter)
	if cmd != nil || !m.confirming || !m.guard.typing {
		t.Fatal("Enter on a delete modal opened before the context became protected must ask for the name")
	}
}

// TestConfirmationSwallowsTheMouse: a click on the context chip under an open
// confirmation used to open the context picker behind it. The modal names
// the context its command was built for, so nothing may move meanwhile.
func TestConfirmationSwallowsTheMouse(t *testing.T) {
	m, _ := guardPodsModel(t, guardProdCtx, protectedCfg())
	_, zones := m.buildHeaderLine()
	var ctxX int
	for _, z := range zones {
		if z.key == "c" {
			ctxX = z.x0 + 1
		}
	}
	// Precondition: without a modal the same click opens the context picker.
	if open := asModel(t, first(m.Update(click(ctxX, 0)))); open.screen != screenPicker {
		t.Fatalf("precondition: a click on the context chip opens the picker (screen=%v)", open.screen)
	}

	for name, armed := range map[string]Model{
		"confirmation": selectAction(t, m, "delete"),
		"value prompt": selectAction(t, m, "port-forward"),
	} {
		cursor := armed.win.cursor
		got := asModel(t, first(armed.Update(click(ctxX, 0))))
		if got.screen == screenPicker {
			t.Fatalf("%s: a click must not open a picker under the modal", name)
		}
		got = asModel(t, first(got.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})))
		got = asModel(t, first(got.Update(click(5, 5))))
		if got.win.cursor != cursor {
			t.Fatalf("%s: the selection moved under the modal (%d → %d)", name, cursor, got.win.cursor)
		}
		if !got.confirming && got.promptKind == promptNone {
			t.Fatalf("%s: the mouse must not close the modal", name)
		}
	}
}

// ---- header ----

func TestHeaderChipMarksProtectedAndReadOnly(t *testing.T) {
	// Without a matching glob the header is unchanged.
	m, _ := guardDeployModel(t, guardDevCtx, protectedCfg())
	plain := xansi.Strip(m.header())
	if !strings.Contains(plain, "ctx  "+guardDevCtx+" ") || strings.Contains(plain, "⚠") {
		t.Fatalf("an unprotected context keeps its plain chip:\n%s", plain)
	}

	// Protected: the symbol reads with every color stripped (NO_COLOR), and
	// the chip does not render like the regular one.
	m, _ = guardDeployModel(t, guardProdCtx, protectedCfg())
	line, zones := m.buildHeaderLine()
	plain = xansi.Strip(line)
	if !strings.Contains(plain, "ctx  ⚠ "+guardProdCtx+" ") {
		t.Fatalf("a protected context must carry the ⚠ symbol in its chip:\n%s", plain)
	}
	if m.ctxChip(guardProdCtx) == m.theme.CtxVal.Render("⚠ "+guardProdCtx) {
		t.Fatal("the protected chip must not use the regular context style")
	}
	if strings.Contains(line, "\n") || lipgloss.Width(line) > m.width {
		t.Fatalf("the header must stay on one line within the width (%d > %d)", lipgloss.Width(line), m.width)
	}
	// The whole chip, symbol included, still opens the context picker.
	var ctxZone *clickZone
	for i := range zones {
		if zones[i].key == "c" {
			ctxZone = &zones[i]
		}
	}
	if ctxZone == nil {
		t.Fatal("the context chip must stay clickable")
	}
	if got := []rune(plain)[ctxZone.x0:ctxZone.x1]; !strings.Contains(string(got), "⚠ "+guardProdCtx) {
		t.Fatalf("the click zone must cover the chip, got %q", string(got))
	}

	// Read-only: a tag, with or without the protected mark.
	ro := protectedCfg()
	ro.ReadOnlyContexts = config.ContextGlobs{"prod-main-*"}
	m, _ = guardDeployModel(t, guardProdCtx, ro)
	if plain = xansi.Strip(m.header()); !strings.Contains(plain, "⚠ "+guardProdCtx+" [read-only]") {
		t.Fatalf("a protected read-only context must show both marks:\n%s", plain)
	}
	m, _ = guardDeployModel(t, guardDevCtx, config.Defaults(), WithReadOnly(true))
	if plain = xansi.Strip(m.header()); !strings.Contains(plain, guardDevCtx+" [read-only]") {
		t.Fatalf("--read-only must tag the chip on any context:\n%s", plain)
	}

	// A narrow terminal truncates the header, it never wraps it.
	m, _ = guardDeployModel(t, guardProdCtx, ro)
	m.width = 40
	if line = m.header(); strings.Contains(line, "\n") || lipgloss.Width(line) > 40 {
		t.Fatalf("narrow header must be truncated to the width, got width %d", lipgloss.Width(line))
	}
}

// TestGuardModalsFitTheScreen: the typed confirmation is one box with the
// input on the caret row, whatever the length of the name to type.
func TestGuardModalsFitTheScreen(t *testing.T) {
	m, _ := guardDeployModel(t, guardProdCtx, protectedCfg())
	long := strings.Repeat("very-long-name-", 8) + "x"
	base := len(strings.Split(m.View().Content, "\n"))
	m.guard = guardState{armed: true, id: "delete", class: classDestructive, target: long}
	mi, _ := m.requestConfirm("⚠ DELETE Deployment/"+long, nil)
	m = asModel(t, mi)
	box, caretX := m.typedConfirmModal()
	rows := strings.Split(box, "\n")
	for _, r := range rows {
		if w := lipgloss.Width(r); w != m.modalW() {
			t.Fatalf("modal row width %d, want %d: %q", w, m.modalW(), xansi.Strip(r))
		}
	}
	if !strings.HasPrefix(xansi.Strip(rows[inputCaretRow]), "│ ▸ ") {
		t.Fatalf("the input must sit on the caret row, got %q", xansi.Strip(rows[inputCaretRow]))
	}
	if caretX != 4 {
		t.Fatalf("caret column on an empty field = %d, want 4", caretX)
	}
	// The whole name is readable (wrapped, never truncated).
	joined := ""
	for _, r := range rows {
		joined += strings.TrimSpace(strings.Trim(xansi.Strip(r), "│"))
	}
	if !strings.Contains(joined, long) {
		t.Fatalf("the name to type must be shown in full:\n%s", xansi.Strip(box))
	}
	// Typing more than the box is wide keeps the caret inside it.
	m = typeRunes(t, m, long)
	_, caretX = m.typedConfirmModal()
	if caretX >= m.modalW()-1 {
		t.Fatalf("caret column %d leaves the box (width %d)", caretX, m.modalW())
	}
	if got := len(strings.Split(m.View().Content, "\n")); got != base {
		t.Fatalf("the modal must not change the frame height: %d lines, want %d", got, base)
	}
}

// ---- config ----

// TestGuardListsHotReload: the two lists are read from the live config, so
// a hand edit of the file applies at the next tick.
func TestGuardListsHotReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	cfg := config.Defaults()
	if err := config.Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	m, _ := guardDeployModel(t, guardProdCtx, cfg, WithConfigPath(path))
	if g := m.ctxGuard(); g.protected || g.readOnly {
		t.Fatalf("no list, no guard: %+v", g)
	}

	write := func(body string, after time.Duration) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(after)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
		mi, _ := m.Update(tickMsg{})
		m = asModel(t, mi)
	}

	write("schemaVersion: 1\nprotectedContexts: [\"prod-*\"]\n", 2*time.Second)
	if g := m.ctxGuard(); !g.protected || g.readOnly {
		t.Fatalf("protectedContexts edit not picked up: %+v", g)
	}
	if !strings.Contains(xansi.Strip(m.header()), "⚠ "+guardProdCtx) {
		t.Fatal("the header must follow the reloaded list")
	}

	write("schemaVersion: 1\nreadOnlyContexts: [\"*-eks-workloads\"]\n", 4*time.Second)
	if g := m.ctxGuard(); g.protected || !g.readOnly || g.why != "readOnlyContexts: *-eks-workloads" {
		t.Fatalf("readOnlyContexts edit not picked up: %+v", g)
	}

	// A file that does not parse keeps the current lists.
	write("readOnlyContexts: [", 6*time.Second)
	if g := m.ctxGuard(); !g.readOnly {
		t.Fatal("a malformed file must not drop the read-only list")
	}

	write("schemaVersion: 1\n", 8*time.Second)
	if g := m.ctxGuard(); g.protected || g.readOnly {
		t.Fatalf("emptied lists must lift the guard: %+v", g)
	}

	// The lists survive the app's own saves (context/namespace/type persist).
	write("schemaVersion: 1\nprotectedContexts: [\"prod-*\"]\nreadOnlyContexts: [\"audit-*\"]\n", 10*time.Second)
	m.persist()
	saved, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.ProtectedContexts) != 1 || saved.ProtectedContexts[0] != "prod-*" ||
		len(saved.ReadOnlyContexts) != 1 || saved.ReadOnlyContexts[0] != "audit-*" {
		t.Fatalf("the app's own save dropped the lists: %+v / %+v", saved.ProtectedContexts, saved.ReadOnlyContexts)
	}
}

// ---- invariant: every admin action is classified ----

// TestEveryAdminActionIsClassified reads the package's source for every
// actionEntry and checks its id against actionClasses. A verb added without
// a class is handled as destructive at run time; this test makes sure it
// does not ship that way.
func TestEveryAdminActionIsClassified(t *testing.T) {
	ids, problems := scanActionIDs(t)
	for _, p := range problems {
		t.Error(p)
	}
	found := map[string]bool{}
	for _, a := range ids {
		found[baseActionID(a.id)] = true
		if classOf(a.id) == classUnknown {
			t.Errorf("%s: admin action %q is not classified. Add %q to actionClasses in internal/ui/guard.go: "+
				"classRead if it changes nothing in the cluster (it stays available in read-only), "+
				"classMutating if it changes cluster state (refused in read-only), "+
				"classDestructive if it removes something (refused in read-only, typed confirmation on a protected context).",
				a.pos, a.id, baseActionID(a.id))
		}
	}
	// The scanner must see the verbs we know, or it proves nothing.
	for _, id := range []string{"delete", "scale", "cordon", "uncordon", "suspend", "resume", "trigger",
		"edit", "shell", "port-forward", "stop-forward", "rollback", "uninstall", "logs", "datadog"} {
		if !found[id] {
			t.Errorf("the source scan did not find the %q action: the scanner is broken", id)
		}
	}
	var stale []string
	for id := range actionClasses {
		if !found[id] {
			stale = append(stale, id)
		}
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		t.Errorf("actionClasses lists ids no actionEntry uses any more: %v — remove them from internal/ui/guard.go", stale)
	}
}

type scannedAction struct{ id, pos string }

// scanActionIDs returns the id of every actionEntry literal in the package's
// non-test source. An id is a string literal, a local variable assigned
// string literals, or a parameter whose callers pass string literals;
// anything else is reported as a problem.
func scanActionIDs(t *testing.T) (ids []scannedAction, problems []string) {
	t.Helper()
	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, e.Name(), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}

	isEntryType := func(e ast.Expr) bool {
		id, ok := e.(*ast.Ident)
		return ok && id.Name == "actionEntry"
	}
	literal := func(e ast.Expr) (string, bool) {
		lit, ok := e.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(lit.Value)
		return s, err == nil
	}
	// callArgs returns the literals passed at position idx by every caller
	// of the named function; ok is false when a caller passes anything else.
	callArgs := func(fn string, idx int) (vals []string, ok bool) {
		ok = true
		for _, f := range files {
			ast.Inspect(f, func(n ast.Node) bool {
				call, isCall := n.(*ast.CallExpr)
				if !isCall {
					return true
				}
				name := ""
				switch fun := call.Fun.(type) {
				case *ast.Ident:
					name = fun.Name
				case *ast.SelectorExpr:
					name = fun.Sel.Name
				}
				if name != fn || len(call.Args) <= idx {
					return true
				}
				if v, isLit := literal(call.Args[idx]); isLit {
					vals = append(vals, v)
				} else {
					ok = false
				}
				return true
			})
		}
		return vals, ok && len(vals) > 0
	}
	resolve := func(fd *ast.FuncDecl, e ast.Expr) ([]string, bool) {
		if v, ok := literal(e); ok {
			return []string{v}, true
		}
		id, isIdent := e.(*ast.Ident)
		if !isIdent || fd == nil {
			return nil, false
		}
		// A parameter: follow the callers.
		idx := 0
		for _, field := range fd.Type.Params.List {
			for _, name := range field.Names {
				if name.Name == id.Name {
					return callArgs(fd.Name.Name, idx)
				}
				idx++
			}
		}
		// A local variable: every value assigned to it must be a literal.
		var vals []string
		ok := true
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			as, isAssign := n.(*ast.AssignStmt)
			if !isAssign {
				return true
			}
			for i, lhs := range as.Lhs {
				l, isLhsIdent := lhs.(*ast.Ident)
				if !isLhsIdent || l.Name != id.Name {
					continue
				}
				if len(as.Lhs) != len(as.Rhs) {
					ok = false
					continue
				}
				if v, isLit := literal(as.Rhs[i]); isLit {
					vals = append(vals, v)
				} else {
					ok = false
				}
			}
			return true
		})
		return vals, ok && len(vals) > 0
	}
	collect := func(fd *ast.FuncDecl, cl *ast.CompositeLit) {
		pos := fset.Position(cl.Pos()).String()
		var idExpr ast.Expr
		if len(cl.Elts) > 0 {
			idExpr = cl.Elts[0]
			if _, keyed := idExpr.(*ast.KeyValueExpr); keyed {
				idExpr = nil
				for _, el := range cl.Elts {
					kv := el.(*ast.KeyValueExpr)
					if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "id" {
						idExpr = kv.Value
					}
				}
			}
		}
		vals, ok := []string(nil), false
		if idExpr != nil {
			vals, ok = resolve(fd, idExpr)
		}
		if !ok {
			problems = append(problems, pos+": the id of this actionEntry cannot be read from the source. "+
				"Write it as a string literal (or a local variable assigned string literals) so that its class can be checked.")
			return
		}
		for _, v := range vals {
			ids = append(ids, scannedAction{id: v, pos: pos})
		}
	}
	for _, f := range files {
		for _, decl := range f.Decls {
			fd, _ := decl.(*ast.FuncDecl)
			ast.Inspect(decl, func(n ast.Node) bool {
				cl, ok := n.(*ast.CompositeLit)
				if !ok {
					return true
				}
				if isEntryType(cl.Type) {
					collect(fd, cl)
				}
				if arr, isArr := cl.Type.(*ast.ArrayType); isArr && isEntryType(arr.Elt) {
					for _, el := range cl.Elts {
						if inner, isLit := el.(*ast.CompositeLit); isLit && inner.Type == nil {
							collect(fd, inner)
						}
					}
				}
				return true
			})
		}
	}
	return ids, problems
}

// TestActionScannerReportsWhatItCannotRead: the classification test is only
// as good as its scanner, so its failure mode is tested too.
func TestActionScannerReportsWhatItCannotRead(t *testing.T) {
	if classOf("debug") != classUnknown || classOf("debug-parent") != classUnknown {
		t.Fatal("an id missing from actionClasses must be unknown")
	}
	if classOf("delete-marked") != classDestructive || classOf("restart-parent") != classMutating || classOf("datadog-parent") != classRead {
		t.Fatal("the -marked and -parent variants inherit the class of their base id")
	}
	// Unknown is never treated as harmless.
	m, _ := guardDeployModel(t, guardProdCtx, protectedCfg())
	m.guard = guardState{armed: true, id: "debug", class: classOf("debug"), target: "back"}
	if !m.needsTyped() {
		t.Fatal("an unclassified action must be handled as destructive on a protected context")
	}
	m.guard.readOnly = true
	if !m.guardRefuses("debug") {
		t.Fatal("an unclassified action must be refused in read-only")
	}
}
