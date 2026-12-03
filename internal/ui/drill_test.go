package ui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"

	"github.com/iadvize/idz-k8s/internal/config"
	"github.com/iadvize/idz-k8s/internal/kube"
	"github.com/iadvize/idz-k8s/internal/model"
	"github.com/iadvize/idz-k8s/internal/ui/theme"
)

func deploymentModel(t *testing.T) Model {
	t.Helper()
	dep := model.ResourceType{Group: "apps", Version: "v1", Resource: "deployments", Kind: "Deployment", Namespaced: true}
	m := New(&kube.Client{Namespace: ""}, config.Defaults(), "", WithInitialType(dep))
	m.types = []model.ResourceType{
		dep,
		{Version: "v1", Resource: "pods", Kind: "Pod", Namespaced: true},
	}
	m.objects = []model.ResourceObject{{
		Type: dep, Namespace: "audience-back", Name: "back",
		Status: model.StatusSummary{Level: model.HealthOk},
		Raw: map[string]interface{}{
			"apiVersion": "apps/v1", "kind": "Deployment",
			"metadata": map[string]interface{}{"name": "back", "namespace": "audience-back"},
			"spec": map[string]interface{}{
				"selector": map[string]interface{}{
					"matchLabels": map[string]interface{}{"app": "back"},
				},
			},
		},
	}}
	m.width, m.height = 120, 30
	m.layout()
	m.applyRows()
	return m
}

func TestEnterOnDeploymentDrillsToPods(t *testing.T) {
	m := deploymentModel(t)
	mi, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = asModel(t, mi)
	if m.curType.Resource != "pods" {
		t.Fatalf("Enter on a Deployment should switch to pods, got %q", m.curType.Key())
	}
	if m.drillSelector != "app=back" {
		t.Fatalf("drill selector should be app=back, got %q", m.drillSelector)
	}
	if m.drillFor != "Deployment/back" {
		t.Fatalf("drillFor=%q", m.drillFor)
	}
	if m.client.Namespace != "" {
		t.Fatalf("drill must NOT change the user's namespace filter, got %q", m.client.Namespace)
	}
	if m.drillNamespace != "audience-back" {
		t.Fatalf("drill should scope the query to the workload namespace internally, got %q", m.drillNamespace)
	}
	if cmd == nil {
		t.Fatal("drill should trigger a list reload")
	}
	if !strings.Contains(m.header(), "pods ⊂ Deployment/back") {
		t.Errorf("header should show the drill context, got %q", m.header())
	}
	// Esc restores the deployments list.
	mi, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = asModel(t, mi)
	if m.curType.Resource != "deployments" || m.drillSelector != "" {
		t.Fatalf("Esc should exit the drill, got type=%q selector=%q", m.curType.Key(), m.drillSelector)
	}
}

func TestYamlKeyStillShowsDetail(t *testing.T) {
	m := deploymentModel(t)
	mi, _ := m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	m = asModel(t, mi)
	if m.screen != screenDetail {
		t.Fatalf("'y' should open the YAML detail, screen=%d", m.screen)
	}
	if !strings.Contains(xansi.Strip(m.detail.GetContent()), "kind: Deployment") {
		t.Error("YAML view should render the object")
	}
}

func TestDescribeShowsSummary(t *testing.T) {
	m := deploymentModel(t)
	m.objects[0].CreatedAt = time.Now().Add(-2 * time.Hour)
	m.applyRows()
	mi, cmd := m.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
	m = asModel(t, mi)
	if m.screen != screenDetail {
		t.Fatalf("'d' should open describe, screen=%d", m.screen)
	}
	view := m.detail.View()
	if !strings.Contains(view, "Describe: Deployment/back") {
		t.Errorf("describe header missing: %q", view)
	}
	if cmd == nil {
		t.Fatal("describe should fetch the object's events")
	}
}

func asModel(t *testing.T, mi tea.Model) Model {
	t.Helper()
	switch v := mi.(type) {
	case Model:
		return v
	case *Model:
		return *v
	default:
		t.Fatalf("unexpected model type %T", mi)
		return Model{}
	}
}

func TestEventsFromDrillScopedToItsPods(t *testing.T) {
	m := deploymentModel(t)
	// Drill into Deployment/back.
	mi, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = asModel(t, mi)
	// The drilled list now shows one pod.
	podType := model.ResourceType{Version: "v1", Kind: "Pod", Resource: "pods", Namespaced: true}
	m.objects = []model.ResourceObject{{Type: podType, Namespace: "audience-back", Name: "back-abc12"}}
	m.applyRows()
	// Open the timeline from the drilled view.
	mi, _ = m.openEvents() // '>' palette entry since 2026-07-12
	m = asModel(t, mi)
	if m.eventsScope == nil || !m.eventsScope["audience-back/back-abc12"] {
		t.Fatalf("timeline should be scoped to the drilled pods, got %v", m.eventsScope)
	}
	if m.eventsScopeFor != "Deployment/back" {
		t.Fatalf("scope label=%q", m.eventsScopeFor)
	}
	// Events from other pods are filtered out; own pod stays.
	now := time.Now()
	m.eventRows = []model.Event{
		{Time: now, Type: "Warning", Reason: "BackOff", ObjKind: "Pod", ObjName: "back-abc12", Namespace: "audience-back"},
		{Time: now, Type: "Warning", Reason: "BackOff", ObjKind: "Pod", ObjName: "other-pod", Namespace: "conversations"},
	}
	m.renderEvents()
	view := m.events.View()
	if !strings.Contains(view, "back-abc12") {
		t.Error("own pod's events must be shown")
	}
	if strings.Contains(view, "other-pod") {
		t.Error("other pods' events must be hidden when scoped")
	}
	if !strings.Contains(view, "scope:[Deployment/back]") {
		t.Error("header should show the scope")
	}
}

func TestOwnerKeyWalksUpTheChain(t *testing.T) {
	podType := model.ResourceType{Version: "v1", Kind: "Pod", Resource: "pods", Namespaced: true}
	rsType := model.ResourceType{Group: "apps", Version: "v1", Kind: "ReplicaSet", Resource: "replicasets", Namespaced: true}
	m := New(&kube.Client{Namespace: ""}, config.Defaults(), "", WithInitialType(podType))
	m.types = []model.ResourceType{podType, rsType}
	m.objects = []model.ResourceObject{{
		Type: podType, Namespace: "demo", Name: "back-abc12",
		Raw: map[string]interface{}{
			"metadata": map[string]interface{}{
				"name": "back-abc12",
				"ownerReferences": []interface{}{
					map[string]interface{}{"apiVersion": "apps/v1", "kind": "ReplicaSet", "name": "back-7f9c4"},
				},
			},
		},
	}}
	m.width, m.height = 120, 30
	m.layout()
	m.applyRows()

	mi, cmd := m.Update(tea.KeyPressMsg{Code: 'o', Text: "o"})
	m = asModel(t, mi)
	if m.curType.Kind != "ReplicaSet" {
		t.Fatalf("'o' should switch to the owner type, got %q", m.curType.Key())
	}
	if m.filter.Value() != "back-7f9c4" {
		t.Fatalf("filter should target the owner name, got %q", m.filter.Value())
	}
	if cmd == nil {
		t.Fatal("owner navigation should reload the list")
	}
}

func TestOwnerKeyNoOwner(t *testing.T) {
	m := deploymentModel(t) // deployment fixture has no ownerReferences
	mi, cmd := m.Update(tea.KeyPressMsg{Code: 'o', Text: "o"})
	m = asModel(t, mi)
	if cmd != nil || m.curType.Kind != "Deployment" {
		t.Fatalf("no owner: should stay put, type=%q", m.curType.Key())
	}
	if !strings.Contains(m.statusMsg, "no owner") {
		t.Errorf("statusMsg should explain, got %q", m.statusMsg)
	}
}

// TestTypeSwitchClearsDrill: the drill scope is left on a ':' type switch;
// the ACTIVE text filter now follows (owner decision 2026-07-30 — see
// TestActiveFilterFollowsTypeSwitch, which replaced the old cleared-filter
// rule of this test).
func TestTypeSwitchClearsDrill(t *testing.T) {
	m := deploymentModel(t)
	// Drill into the deployment, then set a text filter too.
	mi, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = asModel(t, mi)
	m.filter.SetValue("leftover")
	// Jump to another type via the ':' picker.
	svc := model.ResourceType{Version: "v1", Kind: "Service", Resource: "services", Namespaced: true}
	m.types = append(m.types, svc)
	mi, _ = m.openPicker(pickType)
	m = asModel(t, mi)
	for _, r := range "services" {
		mi, _ = m.handlePickerKey(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = asModel(t, mi)
	}
	mi, _ = m.handlePickerKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = asModel(t, mi)

	if m.curType.Resource != "services" {
		t.Fatalf("type should switch to services, got %q", m.curType.Key())
	}
	if m.drillSelector != "" || m.drillNamespace != "" {
		t.Fatalf("drill must be cleared on type switch, got selector=%q ns=%q", m.drillSelector, m.drillNamespace)
	}
	if m.filter.Value() != "leftover" {
		t.Fatalf("the active filter must follow the type switch, got %q", m.filter.Value())
	}
}

func TestMouseToggle(t *testing.T) {
	m := deploymentModel(t)
	m.mouseOn = true
	mi, _ := m.Update(tea.KeyPressMsg{Code: 'm', Text: "m"})
	m = asModel(t, mi)
	if m.mouseOn {
		t.Fatal("'m' should disable mouse capture")
	}
	if m.View().MouseMode != tea.MouseModeNone {
		t.Fatal("the view must release the mouse when capture is off")
	}
	if !strings.Contains(m.statusMsg, "copy") {
		t.Errorf("status should explain copy mode, got %q", m.statusMsg)
	}
	mi, _ = m.Update(tea.KeyPressMsg{Code: 'm', Text: "m"})
	m = asModel(t, mi)
	if !m.mouseOn || m.View().MouseMode != tea.MouseModeCellMotion {
		t.Fatal("'m' again should re-enable mouse capture")
	}
}

func TestPickerTypingSwallowsGlobalKeys(t *testing.T) {
	m := deploymentModel(t)
	mi, _ := m.openPicker(pickType)
	m = asModel(t, mi)
	m.mouseOn = true
	// Type "qm" — must go into the picker filter, not quit / toggle mouse.
	m = send2(t, m, tea.KeyPressMsg{Code: 'q', Text: "q"})
	m = send2(t, m, tea.KeyPressMsg{Code: 'm', Text: "m"})
	if m.screen != screenPicker {
		t.Fatalf("typing must stay in the picker, screen=%d", m.screen)
	}
	if m.pickerQuery != "qm" {
		t.Fatalf("picker query=%q want qm", m.pickerQuery)
	}
	if !m.mouseOn {
		t.Fatal("typing 'm' in a picker must not toggle the mouse")
	}
}

func send2(t *testing.T, m Model, msg tea.KeyPressMsg) Model {
	t.Helper()
	mi, _ := m.Update(msg)
	return asModel(t, mi)
}

func TestLogBufferAccumulates(t *testing.T) {
	m := deploymentModel(t)
	m.screen = screenLogs
	mi, _ := m.Update(logLineMsg{Text: "line one"})
	m = asModel(t, mi)
	mi, _ = m.Update(logLineMsg{Text: "line two"})
	m = asModel(t, mi)
	view := m.logsView.View()
	if !strings.Contains(view, "line one") || !strings.Contains(view, "line two") {
		t.Fatalf("both log lines must be visible, got %q", view)
	}
	if len(m.logBuf) != 2 {
		t.Fatalf("buffer should hold 2 lines, got %d", len(m.logBuf))
	}
}

func TestDeploymentListShowsReadyColumn(t *testing.T) {
	m := deploymentModel(t)
	m.objects[0].Raw["spec"].(map[string]interface{})["replicas"] = int64(3)
	m.objects[0].Raw["status"] = map[string]interface{}{"readyReplicas": int64(1)}
	m.applyRows()
	row, _ := m.win.Selected()
	if len(row) < 5 {
		t.Fatalf("row too short: %v", row)
	}
	if row[3] != "1/3" {
		t.Fatalf("READY column = %q, want 1/3", row[3])
	}
	// -o wide order: READY, UP-TO-DATE, AVAILABLE, then STATUS.
	if !strings.Contains(row[6], "1/3 ready") {
		t.Fatalf("status should flag partial readiness, got %q", row[6])
	}
}

func TestMergedLogPrefixColoredAndStable(t *testing.T) {
	m := deploymentModel(t)
	m.screen = screenLogs
	mi, _ := m.Update(logLineMsg{Pod: "web-1", Text: "hello"})
	m = asModel(t, mi)
	if len(m.logBuf) != 1 || !strings.Contains(m.logBuf[0], "[web-1]") || !strings.Contains(m.logBuf[0], "hello") {
		t.Fatalf("merged line must carry the pod prefix, got %q", m.logBuf)
	}
	// Stable color: same pod always maps to the same style.
	first := theme.PodPrefix("web-1")
	second := theme.PodPrefix("web-1")
	if first.Render("x") != second.Render("x") {
		t.Fatal("pod prefix color must be deterministic")
	}
	// Single-pod stream (Pod == "") keeps raw lines.
	mi, _ = m.Update(logLineMsg{Text: "raw"})
	m = asModel(t, mi)
	if m.logBuf[1] != "raw" {
		t.Fatalf("single-pod lines must stay raw, got %q", m.logBuf[1])
	}
}

func TestTypePickerOpensHelmViaColon(t *testing.T) {
	m := deploymentModel(t)
	m.helm = nil // openHelm guards on nil with a message; give it a client-less path
	mi, _ := m.openPicker(pickType)
	m = asModel(t, mi)
	if len(m.pickerOpts) == 0 || m.pickerOpts[0] != "◆ helm releases" {
		t.Fatalf("helm entry should be pinned first, got %v", m.pickerOpts[:min(2, len(m.pickerOpts))])
	}
	for _, r := range "helm" {
		mi, _ = m.handlePickerKey(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = asModel(t, mi)
	}
	row, _ := m.pickerWin.Selected()
	if len(row) == 0 || row[0] != "◆ helm releases" {
		t.Fatalf("typing 'helm' should narrow to the helm entry, got %v", row)
	}
	mi, _ = m.handlePickerKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = asModel(t, mi)
	// helm==nil → stays put with a message; with a client it opens screenHelm.
	if m.screen == screenPicker {
		t.Fatal("Enter on the helm entry should leave the picker")
	}
}

func TestTypePickerShortNames(t *testing.T) {
	m := deploymentModel(t)
	m.types = []model.ResourceType{
		{Version: "v1", Kind: "Pod", Resource: "pods", Namespaced: true, ShortNames: []string{"po"}},
		{Version: "v1", Kind: "Service", Resource: "services", Namespaced: true, ShortNames: []string{"svc"}},
		{Group: "apps", Version: "v1", Kind: "Deployment", Resource: "deployments", Namespaced: true, ShortNames: []string{"deploy"}},
	}
	mi, _ := m.openPicker(pickType)
	m = asModel(t, mi)
	// Typing the kubectl alias narrows to the aliased type.
	for _, r := range "svc" {
		mi, _ = m.handlePickerKey(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = asModel(t, mi)
	}
	row, ok := m.pickerWin.Selected()
	if !ok || !strings.Contains(row[0], "v1/services") {
		t.Fatalf("':svc' should narrow to services, got %v", row)
	}
	if !strings.Contains(row[0], "(svc)") {
		t.Fatalf("option label should advertise the alias, got %q", row[0])
	}
	// Enter resolves the label back to the real type.
	mi, _ = m.handlePickerKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = asModel(t, mi)
	if m.curType.Resource != "services" {
		t.Fatalf("selection should switch to services, got %q", m.curType.Key())
	}
}

func TestRowHealthThresholds(t *testing.T) {
	m := deploymentModel(t)
	mk := func(ready, desired int64) model.ResourceObject {
		return model.ResourceObject{
			Type: m.curType, Namespace: "demo", Name: "d",
			Status: model.StatusSummary{Level: model.HealthOk},
			Raw: map[string]interface{}{
				"spec":   map[string]interface{}{"replicas": desired},
				"status": map[string]interface{}{"readyReplicas": ready},
			},
		}
	}
	if lvl := m.rowHealth(mk(3, 3)); lvl != model.HealthOk {
		t.Errorf("3/3 should stay Ok, got %v", lvl)
	}
	if lvl := m.rowHealth(mk(2, 3)); lvl != model.HealthWarning {
		t.Errorf("2/3 (67%%) should be Warning (yellow), got %v", lvl)
	}
	if lvl := m.rowHealth(mk(1, 3)); lvl != model.HealthError {
		t.Errorf("1/3 (33%% ≤60%%) should be Error (red), got %v", lvl)
	}
	if lvl := m.rowHealth(mk(3, 5)); lvl != model.HealthError {
		t.Errorf("3/5 (60%% ≤60%%) should be Error, got %v", lvl)
	}
}

func TestNodeAndHPAColumns(t *testing.T) {
	m := deploymentModel(t)
	// Nodes: no NAMESPACE column; -o wide defaults visible, karpenter
	// columns available in the chooser (off by default, 2026-07-12).
	m.curType = model.ResourceType{Version: "v1", Kind: "Node", Resource: "nodes", Namespaced: false}
	titles := []string{}
	for _, c := range m.columnsForType() {
		titles = append(titles, c.title)
	}
	joined := strings.Join(titles, ",")
	for _, want := range []string{"PODS READY", "ROLES", "VERSION", "INTERNAL-IP"} {
		if !strings.Contains(joined, want) {
			t.Errorf("node columns missing %s: %s", want, joined)
		}
	}
	for _, banned := range []string{"NAMESPACE", "INSTANCE", "NODEPOOL"} {
		if strings.Contains(joined, banned) {
			t.Errorf("%s must not be a default node column: %s", banned, joined)
		}
	}
	// Node cells resolve karpenter/instance labels (via the base set) + pod
	// readiness + the -o wide fields.
	m.nodePods = map[string][2]int{"n1": {12, 14}}
	node := model.ResourceObject{Name: "n1", Raw: map[string]interface{}{
		"metadata": map[string]interface{}{"labels": map[string]interface{}{
			"node.kubernetes.io/instance-type": "m6i.2xlarge",
			"karpenter.sh/nodepool":            "general-arm",
			"node-role.kubernetes.io/worker":   "",
		}},
		"status": map[string]interface{}{
			"nodeInfo": map[string]interface{}{"kubeletVersion": "v1.33.1"},
			"addresses": []interface{}{
				map[string]interface{}{"type": "InternalIP", "address": "10.0.1.2"},
			},
		},
	}}
	got := map[string]string{}
	for _, c := range m.columnsBase() {
		got[c.title] = c.cell(&m, node)
	}
	if got["PODS READY"] != "12/14" || got["INSTANCE"] != "m6i.2xlarge" || got["NODEPOOL"] != "general-arm" {
		t.Errorf("node cells wrong: %v", got)
	}
	if got["ROLES"] != "worker" || got["VERSION"] != "v1.33.1" || got["INTERNAL-IP"] != "10.0.1.2" {
		t.Errorf("wide node cells wrong: %v", got)
	}

	// HPA: targets/min/max/replicas.
	m.curType = model.ResourceType{Group: "autoscaling", Version: "v2", Kind: "HorizontalPodAutoscaler", Resource: "horizontalpodautoscalers", Namespaced: true}
	hpa := model.ResourceObject{Namespace: "demo", Name: "web", Raw: map[string]interface{}{
		"spec": map[string]interface{}{
			"minReplicas": int64(2), "maxReplicas": int64(10),
			"metrics": []interface{}{map[string]interface{}{
				"resource": map[string]interface{}{
					"name":   "cpu",
					"target": map[string]interface{}{"averageUtilization": int64(80)},
				},
			}},
		},
		"status": map[string]interface{}{
			"currentReplicas": int64(4), "desiredReplicas": int64(6),
			"currentMetrics": []interface{}{map[string]interface{}{
				"resource": map[string]interface{}{
					"name":    "cpu",
					"current": map[string]interface{}{"averageUtilization": int64(43)},
				},
			}},
		},
	}}
	got = map[string]string{}
	for _, c := range m.columnsForType() {
		got[c.title] = c.cell(&m, hpa)
	}
	if got["TARGETS"] != "cpu 43%/80%" || got["MIN"] != "2" || got["MAX"] != "10" || got["REPLICAS"] != "4→6" {
		t.Errorf("hpa cells wrong: %v", got)
	}
}

func TestDedicatedColumnsPerType(t *testing.T) {
	m := deploymentModel(t)
	cellsFor := func(kind, resource string, namespaced bool, raw map[string]interface{}) map[string]string {
		m.curType = model.ResourceType{Version: "v1", Kind: kind, Resource: resource, Namespaced: namespaced}
		o := model.ResourceObject{Namespace: "demo", Name: "x", Raw: raw}
		out := map[string]string{}
		for _, c := range m.columnsForType() {
			out[c.title] = c.cell(&m, o)
		}
		return out
	}

	got := cellsFor("Ingress", "ingresses", true, map[string]interface{}{
		"spec": map[string]interface{}{
			"ingressClassName": "nginx",
			"rules": []interface{}{
				map[string]interface{}{"host": "a.iadvize.com"},
				map[string]interface{}{"host": "b.iadvize.com"},
				map[string]interface{}{"host": "c.iadvize.com"},
			},
		},
	})
	if got["CLASS"] != "nginx" || got["HOSTS"] != "a.iadvize.com,b.iadvize.com +1" {
		t.Errorf("ingress cells: %v", got)
	}

	got = cellsFor("PersistentVolumeClaim", "persistentvolumeclaims", true, map[string]interface{}{
		"spec":   map[string]interface{}{"storageClassName": "gp3"},
		"status": map[string]interface{}{"capacity": map[string]interface{}{"storage": "20Gi"}},
	})
	if got["CAPACITY"] != "20Gi" || got["STORAGECLASS"] != "gp3" {
		t.Errorf("pvc cells: %v", got)
	}

	got = cellsFor("Job", "jobs", true, map[string]interface{}{
		"spec": map[string]interface{}{"completions": int64(3)},
		"status": map[string]interface{}{
			"succeeded":      int64(2),
			"startTime":      "2026-07-05T10:00:00Z",
			"completionTime": "2026-07-05T10:03:30Z",
		},
	})
	if got["COMPLETIONS"] != "2/3" || got["DURATION"] != "3m" {
		t.Errorf("job cells: %v", got)
	}

	got = cellsFor("CronJob", "cronjobs", true, map[string]interface{}{
		"spec":   map[string]interface{}{"schedule": "*/10 * * * *", "suspend": true},
		"status": map[string]interface{}{},
	})
	if got["SCHEDULE"] != "*/10 * * * *" || got["SUSPEND"] != "yes" || got["LAST RUN"] != "-" {
		t.Errorf("cronjob cells: %v", got)
	}

	got = cellsFor("Secret", "secrets", true, map[string]interface{}{
		"type": "kubernetes.io/tls",
		"data": map[string]interface{}{"tls.crt": "x", "tls.key": "y"},
	})
	if got["TYPE"] != "kubernetes.io/tls" || got["DATA"] != "2" {
		t.Errorf("secret cells: %v", got)
	}

	// Shapes observed on Karpenter 1.14 (dev, 2026-11-04): a drifted claim
	// carries Drifted=True with the reason, any other claim no Drifted
	// condition at all, which must render "-" and not a guessed "False".
	got = cellsFor("NodeClaim", "nodeclaims", false, map[string]interface{}{
		"status": map[string]interface{}{"conditions": []interface{}{
			map[string]interface{}{"type": "Drifted", "status": "True", "reason": "RequirementsDrifted"},
			map[string]interface{}{"type": "Ready", "status": "True", "reason": "Ready"},
		}},
	})
	if got["DRIFTED"] != "True (RequirementsDrifted)" {
		t.Errorf("drifted nodeclaim cells: %v", got)
	}
	got = cellsFor("NodeClaim", "nodeclaims", false, map[string]interface{}{
		"status": map[string]interface{}{"conditions": []interface{}{
			map[string]interface{}{"type": "Ready", "status": "True", "reason": "Ready"},
		}},
	})
	if got["DRIFTED"] != "-" {
		t.Errorf("nodeclaim without drift cells: %v", got)
	}

	// `kubectl get -o wide` columns of the kinds that used to get the
	// generic NAME/STATUS/AGE layout (FR-047). titlesFor returns the
	// default-visible titles and the chooser-only ones.
	titlesFor := func(kind, resource string, namespaced bool) (on, off []string) {
		m.curType = model.ResourceType{Version: "v1", Kind: kind, Resource: resource, Namespaced: namespaced}
		for _, c := range m.columnsBase() {
			if c.off {
				off = append(off, c.title)
			} else {
				on = append(on, c.title)
			}
		}
		return on, off
	}
	expectTitles := func(kind, resource string, namespaced bool, wantOn, wantOff string) {
		t.Helper()
		on, off := titlesFor(kind, resource, namespaced)
		if strings.Join(on, "|") != wantOn || strings.Join(off, "|") != wantOff {
			t.Errorf("%s columns: on=%s off=%s\nwant on=%s off=%s", kind,
				strings.Join(on, "|"), strings.Join(off, "|"), wantOn, wantOff)
		}
	}
	podTemplate := map[string]interface{}{"spec": map[string]interface{}{
		"nodeSelector": map[string]interface{}{"kubernetes.io/os": "linux"},
		"containers": []interface{}{
			map[string]interface{}{"name": "app", "image": "registry/app:1.2"},
			map[string]interface{}{"name": "proxy", "image": "registry/proxy:3"},
		},
	}}
	selector := map[string]interface{}{
		"matchLabels": map[string]interface{}{"app": "back"},
		"matchExpressions": []interface{}{
			map[string]interface{}{"key": "tier", "operator": "In", "values": []interface{}{"api", "web"}},
		},
	}

	expectTitles("StatefulSet", "statefulsets", true, "NAMESPACE|NAME|READY|STATUS|AGE", "CONTAINERS|IMAGES")
	got = cellsForAll(&m, "StatefulSet", map[string]interface{}{
		"spec":   map[string]interface{}{"replicas": int64(3), "template": podTemplate},
		"status": map[string]interface{}{"readyReplicas": int64(2)},
	})
	if got["READY"] != "2/3" || got["CONTAINERS"] != "app,proxy" || got["IMAGES"] != "registry/app:1.2,registry/proxy:3" {
		t.Errorf("statefulset cells: %v", got)
	}

	expectTitles("DaemonSet", "daemonsets", true,
		"NAMESPACE|NAME|DESIRED|CURRENT|READY|UP-TO-DATE|AVAILABLE|NODE SELECTOR|STATUS|AGE", "CONTAINERS|IMAGES|SELECTOR")
	got = cellsForAll(&m, "DaemonSet", map[string]interface{}{
		"spec": map[string]interface{}{"selector": selector, "template": podTemplate},
		"status": map[string]interface{}{
			"desiredNumberScheduled": int64(5), "currentNumberScheduled": int64(5), "numberReady": int64(4),
			"updatedNumberScheduled": int64(3), "numberAvailable": int64(4),
		},
	})
	if got["DESIRED"] != "5" || got["CURRENT"] != "5" || got["READY"] != "4/5" || got["UP-TO-DATE"] != "3" ||
		got["AVAILABLE"] != "4" || got["NODE SELECTOR"] != "kubernetes.io/os=linux" ||
		got["SELECTOR"] != "app=back,tier in (api,web)" {
		t.Errorf("daemonset cells: %v", got)
	}
	if got = cellsForAll(&m, "DaemonSet", map[string]interface{}{}); got["NODE SELECTOR"] != "<none>" {
		t.Errorf("daemonset without node selector: %v", got)
	}

	expectTitles("ReplicaSet", "replicasets", true,
		"NAMESPACE|NAME|DESIRED|CURRENT|READY|STATUS|AGE", "CONTAINERS|IMAGES|SELECTOR")
	got = cellsForAll(&m, "ReplicaSet", map[string]interface{}{
		"spec":   map[string]interface{}{"replicas": int64(4), "selector": selector, "template": podTemplate},
		"status": map[string]interface{}{"replicas": int64(4), "readyReplicas": int64(1)},
	})
	if got["DESIRED"] != "4" || got["CURRENT"] != "4" || got["READY"] != "1/4" || got["IMAGES"] == "-" {
		t.Errorf("replicaset cells: %v", got)
	}

	expectTitles("PodDisruptionBudget", "poddisruptionbudgets", true,
		"NAMESPACE|NAME|MIN AVAILABLE|MAX UNAVAILABLE|ALLOWED DISRUPTIONS|AGE", "HEALTHY")
	got = cellsForAll(&m, "PodDisruptionBudget", map[string]interface{}{
		"spec":   map[string]interface{}{"minAvailable": "50%"},
		"status": map[string]interface{}{"disruptionsAllowed": int64(0), "currentHealthy": int64(2), "desiredHealthy": int64(2)},
	})
	if got["MIN AVAILABLE"] != "50%" || got["MAX UNAVAILABLE"] != "N/A" || got["ALLOWED DISRUPTIONS"] != "0" || got["HEALTHY"] != "2/2" {
		t.Errorf("pdb cells: %v", got)
	}
	// No status yet: "0 allowed" would claim a blocked drain nobody observed.
	got = cellsForAll(&m, "PodDisruptionBudget", map[string]interface{}{"spec": map[string]interface{}{"maxUnavailable": int64(1)}})
	if got["MAX UNAVAILABLE"] != "1" || got["ALLOWED DISRUPTIONS"] != "-" || got["HEALTHY"] != "-" {
		t.Errorf("pdb without status cells: %v", got)
	}

	expectTitles("Namespace", "namespaces", false, "NAME|STATUS|AGE", "")

	expectTitles("ServiceAccount", "serviceaccounts", true, "NAMESPACE|NAME|SECRETS|AGE", "")
	got = cellsForAll(&m, "ServiceAccount", map[string]interface{}{
		"secrets": []interface{}{map[string]interface{}{"name": "token-a"}},
	})
	if got["SECRETS"] != "1" {
		t.Errorf("serviceaccount cells: %v", got)
	}

	expectTitles("StorageClass", "storageclasses", false,
		"NAME|DEFAULT|PROVISIONER|RECLAIMPOLICY|VOLUMEBINDINGMODE|ALLOWVOLUMEEXPANSION|AGE", "")
	got = cellsForAll(&m, "StorageClass", map[string]interface{}{
		"metadata": map[string]interface{}{"annotations": map[string]interface{}{
			"storageclass.kubernetes.io/is-default-class": "true"}},
		"provisioner": "ebs.csi.aws.com", "reclaimPolicy": "Delete",
		"volumeBindingMode": "WaitForFirstConsumer", "allowVolumeExpansion": true,
	})
	if got["DEFAULT"] != "yes" || got["PROVISIONER"] != "ebs.csi.aws.com" || got["RECLAIMPOLICY"] != "Delete" ||
		got["VOLUMEBINDINGMODE"] != "WaitForFirstConsumer" || got["ALLOWVOLUMEEXPANSION"] != "yes" {
		t.Errorf("storageclass cells: %v", got)
	}

	expectTitles("NetworkPolicy", "networkpolicies", true, "NAMESPACE|NAME|POD-SELECTOR|AGE", "POLICY TYPES")
	got = cellsForAll(&m, "NetworkPolicy", map[string]interface{}{
		"spec": map[string]interface{}{"podSelector": selector, "policyTypes": []interface{}{"Ingress", "Egress"}},
	})
	if got["POD-SELECTOR"] != "app=back,tier in (api,web)" || got["POLICY TYPES"] != "Ingress,Egress" {
		t.Errorf("networkpolicy cells: %v", got)
	}
	got = cellsForAll(&m, "NetworkPolicy", map[string]interface{}{"spec": map[string]interface{}{"podSelector": map[string]interface{}{}}})
	if got["POD-SELECTOR"] != "<none>" {
		t.Errorf("networkpolicy selecting every pod: %v", got)
	}

	expectTitles("EndpointSlice", "endpointslices", true, "NAMESPACE|NAME|ADDRESSTYPE|PORTS|ENDPOINTS|AGE", "SERVICE")
	got = cellsForAll(&m, "EndpointSlice", map[string]interface{}{
		"metadata":    map[string]interface{}{"labels": map[string]interface{}{"kubernetes.io/service-name": "back"}},
		"addressType": "IPv4",
		"ports": []interface{}{
			map[string]interface{}{"name": "http", "port": int64(8080)},
			map[string]interface{}{"name": "metrics"},
		},
		"endpoints": []interface{}{
			map[string]interface{}{"addresses": []interface{}{"10.0.0.1"}},
			map[string]interface{}{"addresses": []interface{}{"10.0.0.2", "10.0.0.3"}},
			map[string]interface{}{"addresses": []interface{}{"10.0.0.4"}},
			map[string]interface{}{"addresses": []interface{}{"10.0.0.5"}},
		},
	})
	if got["ADDRESSTYPE"] != "IPv4" || got["PORTS"] != "8080,metrics" ||
		got["ENDPOINTS"] != "10.0.0.1,10.0.0.2,10.0.0.3 +2" || got["SERVICE"] != "back" {
		t.Errorf("endpointslice cells: %v", got)
	}

	expectTitles("Event", "events", true, "NAMESPACE|NAME|LAST SEEN|TYPE|REASON|OBJECT|MESSAGE", "COUNT")
	seen := time.Now().Add(-90 * time.Minute).UTC().Format(time.RFC3339)
	got = cellsForAll(&m, "Event", map[string]interface{}{
		"lastTimestamp": seen, "type": "Warning", "reason": "BackOff", "count": int64(12),
		"involvedObject": map[string]interface{}{"kind": "Pod", "name": "back-abc"},
		"message":        "Back-off restarting\nfailed container",
	})
	if got["LAST SEEN"] != "1h" || got["TYPE"] != "Warning" || got["REASON"] != "BackOff" ||
		got["OBJECT"] != "pod/back-abc" || got["MESSAGE"] != "Back-off restarting failed container" || got["COUNT"] != "12" {
		t.Errorf("core event cells: %v", got)
	}
	// events.k8s.io/v1 shape: regarding/note/eventTime, no count.
	got = cellsForAll(&m, "Event", map[string]interface{}{
		"eventTime": time.Now().Add(-20 * time.Minute).UTC().Format("2006-01-02T15:04:05.000000Z"),
		"regarding": map[string]interface{}{"kind": "Node", "name": "ip-10-0-0-1"}, "note": "Node is ready",
	})
	if got["LAST SEEN"] != "20m" || got["OBJECT"] != "node/ip-10-0-0-1" ||
		got["MESSAGE"] != "Node is ready" || got["COUNT"] != "-" {
		t.Errorf("events.k8s.io event cells: %v", got)
	}

	expectTitles("RoleBinding", "rolebindings", true, "NAMESPACE|NAME|ROLE|AGE", "USERS|GROUPS|SERVICEACCOUNTS")
	expectTitles("ClusterRoleBinding", "clusterrolebindings", false, "NAME|ROLE|AGE", "USERS|GROUPS|SERVICEACCOUNTS")
	got = cellsForAll(&m, "ClusterRoleBinding", map[string]interface{}{
		"roleRef": map[string]interface{}{"kind": "ClusterRole", "name": "view"},
		"subjects": []interface{}{
			map[string]interface{}{"kind": "User", "name": "alice"},
			map[string]interface{}{"kind": "Group", "name": "sre"},
			map[string]interface{}{"kind": "ServiceAccount", "name": "ci", "namespace": "tools"},
		},
	})
	if got["ROLE"] != "ClusterRole/view" || got["USERS"] != "alice" || got["GROUPS"] != "sre" || got["SERVICEACCOUNTS"] != "tools/ci" {
		t.Errorf("clusterrolebinding cells: %v", got)
	}

	expectTitles("IngressClass", "ingressclasses", false, "NAME|CONTROLLER|PARAMETERS|AGE", "")
	got = cellsForAll(&m, "IngressClass", map[string]interface{}{"spec": map[string]interface{}{
		"controller": "ingress.k8s.aws/alb",
		"parameters": map[string]interface{}{"apiGroup": "elbv2.k8s.aws", "kind": "IngressClassParams", "name": "alb"},
	}})
	if got["CONTROLLER"] != "ingress.k8s.aws/alb" || got["PARAMETERS"] != "IngressClassParams.elbv2.k8s.aws/alb" {
		t.Errorf("ingressclass cells: %v", got)
	}
	if got = cellsForAll(&m, "IngressClass", map[string]interface{}{}); got["PARAMETERS"] != "<none>" {
		t.Errorf("ingressclass without parameters: %v", got)
	}

	expectTitles("PriorityClass", "priorityclasses", false, "NAME|VALUE|GLOBAL-DEFAULT|PREEMPTIONPOLICY|AGE", "")
	got = cellsForAll(&m, "PriorityClass", map[string]interface{}{
		"value": int64(1000000), "globalDefault": false, "preemptionPolicy": "PreemptLowerPriority",
	})
	if got["VALUE"] != "1000000" || got["GLOBAL-DEFAULT"] != "no" || got["PREEMPTIONPOLICY"] != "PreemptLowerPriority" {
		t.Errorf("priorityclass cells: %v", got)
	}

	// Any other kind keeps the generic layout.
	expectTitles("Lease", "leases", true, "NAMESPACE|NAME|STATUS|AGE", "")
}

// cellsForAll renders every column the current kind offers (chooser-only
// ones included) for one object. The kind must have been selected first.
func cellsForAll(m *Model, kind string, raw map[string]interface{}) map[string]string {
	m.curType.Kind = kind
	o := model.ResourceObject{Namespace: "demo", Name: "x", Raw: raw}
	out := map[string]string{}
	for _, c := range m.columnsBase() {
		out[c.title] = c.cell(m, o)
	}
	return out
}

func TestPadToRuneSafe(t *testing.T) {
	// Multi-byte glyphs must not trigger a spurious "…" (bytes > cells).
	s := padTo("✓ OK — fine", 20)
	if strings.Contains(s, "…") {
		t.Fatalf("no truncation expected, got %q", s)
	}
	if got := len([]rune(s)); got != 20 {
		t.Fatalf("padded width = %d runes, want 20", got)
	}
	// Real truncation still works, rune-safe.
	if got := padTo("éééééééééé", 5); !strings.Contains(got, "…") || len([]rune(got)) != 5 {
		t.Fatalf("rune-safe truncate broken: %q", got)
	}
}

// TestEnterOnNodeDrillsToItsPods: Enter on the nodes list opens the pods
// scheduled on that node (list twin of the topology view).
func TestEnterOnNodeDrillsToItsPods(t *testing.T) {
	nodeType := model.ResourceType{Version: "v1", Resource: "nodes", Kind: "Node", Namespaced: false}
	m := New(&kube.Client{Namespace: ""}, config.Defaults(), "", WithInitialType(nodeType))
	m.types = []model.ResourceType{
		nodeType,
		{Version: "v1", Resource: "pods", Kind: "Pod", Namespaced: true},
	}
	m.objects = []model.ResourceObject{{
		Type: nodeType, Name: "ip-10-0-1-2",
		Status: model.StatusSummary{Level: model.HealthOk},
		Raw: map[string]interface{}{
			"apiVersion": "v1", "kind": "Node",
			"metadata": map[string]interface{}{"name": "ip-10-0-1-2"},
		},
	}}
	m.width, m.height = 120, 30
	m.layout()
	m.applyRows()

	mi, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = asModel(t, mi)
	if cmd == nil {
		t.Fatal("node drill should issue a list command")
	}
	if m.curType.Resource != "pods" {
		t.Fatalf("Enter on a Node should switch to pods, got %q", m.curType.Key())
	}
	if m.drillNode != "ip-10-0-1-2" || m.drillFor != "Node/ip-10-0-1-2" {
		t.Fatalf("drillNode=%q drillFor=%q", m.drillNode, m.drillFor)
	}
	if m.drillSelector != "" {
		t.Fatalf("node drill must not set a label selector, got %q", m.drillSelector)
	}

	// Esc restores the nodes list.
	mi, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = asModel(t, mi)
	if m.curType.Resource != "nodes" || m.drillNode != "" {
		t.Fatalf("Esc should restore nodes, got type=%q drillNode=%q", m.curType.Key(), m.drillNode)
	}
}

// drillChainModel builds a CronJob list backed by a fake dynamic client
// holding the CronJob, the Job it owns (plus a foreign Job) and the Job's pod.
func drillChainModel(t *testing.T) Model {
	t.Helper()
	cronType := model.ResourceType{Group: "batch", Version: "v1", Kind: "CronJob", Resource: "cronjobs", Namespaced: true}
	jobType := model.ResourceType{Group: "batch", Version: "v1", Kind: "Job", Resource: "jobs", Namespaced: true}
	podType := model.ResourceType{Version: "v1", Kind: "Pod", Resource: "pods", Namespaced: true}

	cronRaw := map[string]any{
		"apiVersion": "batch/v1", "kind": "CronJob",
		"metadata": map[string]any{"name": "nightly", "namespace": "demo", "uid": "cron-uid-1"},
		"spec":     map[string]any{"schedule": "0 * * * *"},
	}
	ownedJob := map[string]any{
		"apiVersion": "batch/v1", "kind": "Job",
		"metadata": map[string]any{"name": "nightly-123", "namespace": "demo",
			"ownerReferences": []any{map[string]any{"kind": "CronJob", "name": "nightly", "uid": "cron-uid-1"}}},
		"spec": map[string]any{"selector": map[string]any{
			"matchLabels": map[string]any{"job-name": "nightly-123"}}},
	}
	foreignJob := map[string]any{
		"apiVersion": "batch/v1", "kind": "Job",
		"metadata": map[string]any{"name": "other-job", "namespace": "demo", "uid": "job-uid-9"},
		"spec":     map[string]any{"selector": map[string]any{"matchLabels": map[string]any{"job-name": "other-job"}}},
	}
	jobPod := map[string]any{
		"apiVersion": "v1", "kind": "Pod",
		"metadata": map[string]any{"name": "nightly-123-abc", "namespace": "demo",
			"labels": map[string]any{"job-name": "nightly-123"}},
		"spec": map[string]any{"containers": []any{map[string]any{"name": "worker", "image": "batch:1"}}},
		"status": map[string]any{"phase": "Running", "containerStatuses": []any{
			map[string]any{"name": "worker", "ready": true, "state": map[string]any{"running": map[string]any{}}}}},
	}
	scheme := runtime.NewScheme()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(scheme,
		map[schema.GroupVersionResource]string{
			{Group: "batch", Version: "v1", Resource: "cronjobs"}: "CronJobList",
			{Group: "batch", Version: "v1", Resource: "jobs"}:     "JobList",
			{Version: "v1", Resource: "pods"}:                     "PodList",
		},
		&unstructured.Unstructured{Object: cronRaw},
		&unstructured.Unstructured{Object: ownedJob},
		&unstructured.Unstructured{Object: foreignJob},
		&unstructured.Unstructured{Object: jobPod})

	m := New(&kube.Client{Namespace: "demo", Dynamic: dyn}, config.Defaults(), "", WithInitialType(cronType))
	m.types = []model.ResourceType{cronType, jobType, podType}
	m.width, m.height = 140, 30
	m.layout()
	m.objects = []model.ResourceObject{{Type: cronType, Namespace: "demo", Name: "nightly", Raw: cronRaw}}
	m.applyRows()
	return m
}

// TestDrillChainCronJobToContainers (owner request 2026-07-31): Enter walks
// CronJob → Jobs (owned only) → Pods (by selector) → Containers, and each Esc
// pops exactly one level.
func TestDrillChainCronJobToContainers(t *testing.T) {
	m := drillChainModel(t)

	// CronJob → its Jobs (the foreign job must not show).
	mi, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = asModel(t, mi)
	if m.curType.Kind != "Job" || m.drillOwnerUID != "cron-uid-1" {
		t.Fatalf("level 1: type=%q ownerUID=%q", m.curType.Key(), m.drillOwnerUID)
	}
	if cmd == nil {
		t.Fatal("drill must reload the list")
	}
	m = asModel(t, applyMsg(t, m, cmd))
	if len(m.rowObjs) != 1 || m.rowObjs[0].Name != "nightly-123" {
		t.Fatalf("only the owned job must show, got %+v", m.rowObjs)
	}
	if !strings.Contains(m.header(), "jobs ⊂ CronJob/nightly") {
		t.Fatalf("header should show the level, got %q", m.header())
	}

	// Job → its Pods (label selector).
	mi, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = asModel(t, mi)
	if m.curType.Kind != "Pod" || m.drillSelector != "job-name=nightly-123" {
		t.Fatalf("level 2: type=%q selector=%q", m.curType.Key(), m.drillSelector)
	}
	m = asModel(t, applyMsg(t, m, cmd))
	if len(m.rowObjs) != 1 || m.rowObjs[0].Name != "nightly-123-abc" {
		t.Fatalf("job pods: %+v", m.rowObjs)
	}

	// Pod → its containers.
	mi, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = asModel(t, mi)
	if m.screen != screenContainers || len(m.containerRows) != 1 || m.containerRows[0].Name != "worker" {
		t.Fatalf("level 3: screen=%d rows=%+v", m.screen, m.containerRows)
	}

	// Esc pops one level at a time: containers → pods → jobs → cronjobs.
	mi, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = asModel(t, mi)
	if m.screen != screenList || m.curType.Kind != "Pod" {
		t.Fatalf("Esc from containers: screen=%d type=%q", m.screen, m.curType.Key())
	}
	mi, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = asModel(t, mi)
	if m.curType.Kind != "Job" || m.drillOwnerUID != "cron-uid-1" {
		t.Fatalf("Esc to jobs: type=%q ownerUID=%q", m.curType.Key(), m.drillOwnerUID)
	}
	mi, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = asModel(t, mi)
	if m.curType.Kind != "CronJob" || m.drilling() {
		t.Fatalf("Esc to cronjobs: type=%q drilling=%v", m.curType.Key(), m.drilling())
	}
}

// applyMsg runs a command and feeds its message back into the model.
func applyMsg(t *testing.T, m Model, cmd tea.Cmd) tea.Model {
	t.Helper()
	if cmd == nil {
		return m
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out tea.Model = m
		for _, c := range batch {
			out = applyMsg(t, asModel(t, out), c)
		}
		return out
	}
	mi, _ := m.Update(msg)
	return mi
}

// TestDrillIngressToServices: Enter on an Ingress lists exactly its backend
// services; a kind with no child keeps opening the YAML detail.
func TestDrillIngressToServices(t *testing.T) {
	ingType := model.ResourceType{Group: "networking.k8s.io", Version: "v1", Kind: "Ingress", Resource: "ingresses", Namespaced: true}
	svcType := model.ResourceType{Version: "v1", Kind: "Service", Resource: "services", Namespaced: true}
	cmType := model.ResourceType{Version: "v1", Kind: "ConfigMap", Resource: "configmaps", Namespaced: true}
	ingRaw := map[string]any{
		"apiVersion": "networking.k8s.io/v1", "kind": "Ingress",
		"metadata": map[string]any{"name": "web", "namespace": "demo"},
		"spec": map[string]any{"rules": []any{map[string]any{"http": map[string]any{"paths": []any{
			map[string]any{"backend": map[string]any{"service": map[string]any{"name": "front"}}},
		}}}}},
	}
	svcFront := map[string]any{"apiVersion": "v1", "kind": "Service",
		"metadata": map[string]any{"name": "front", "namespace": "demo"}}
	svcOther := map[string]any{"apiVersion": "v1", "kind": "Service",
		"metadata": map[string]any{"name": "unrelated", "namespace": "demo"}}
	scheme := runtime.NewScheme()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(scheme,
		map[schema.GroupVersionResource]string{
			{Group: "networking.k8s.io", Version: "v1", Resource: "ingresses"}: "IngressList",
			{Version: "v1", Resource: "services"}:                              "ServiceList",
			// Listing services derives their status from their backends —
			// the fake refuses to LIST a kind it does not know.
			{Group: "discovery.k8s.io", Version: "v1", Resource: "endpointslices"}: "EndpointSliceList",
			{Version: "v1", Resource: "endpoints"}:                                 "EndpointsList",
		},
		&unstructured.Unstructured{Object: ingRaw},
		&unstructured.Unstructured{Object: svcFront},
		&unstructured.Unstructured{Object: svcOther})

	m := New(&kube.Client{Namespace: "demo", Dynamic: dyn}, config.Defaults(), "", WithInitialType(ingType))
	m.types = []model.ResourceType{ingType, svcType, cmType}
	m.width, m.height = 140, 30
	m.layout()
	m.objects = []model.ResourceObject{{Type: ingType, Namespace: "demo", Name: "web", Raw: ingRaw}}
	m.applyRows()

	mi, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = asModel(t, mi)
	if m.curType.Kind != "Service" {
		t.Fatalf("Ingress must drill to services, got %q", m.curType.Key())
	}
	m = asModel(t, applyMsg(t, m, cmd))
	if len(m.rowObjs) != 1 || m.rowObjs[0].Name != "front" {
		t.Fatalf("only the backend service must show, got %+v", m.rowObjs)
	}

	// A ConfigMap has no child: Enter opens the YAML detail as before.
	m2 := New(&kube.Client{Namespace: "demo"}, config.Defaults(), "", WithInitialType(cmType))
	m2.width, m2.height = 140, 30
	m2.layout()
	m2.objects = []model.ResourceObject{{Type: cmType, Namespace: "demo", Name: "cfg",
		Raw: map[string]any{"apiVersion": "v1", "kind": "ConfigMap",
			"metadata": map[string]any{"name": "cfg", "namespace": "demo"}}}}
	m2.applyRows()
	mi, _ = m2.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m2 = asModel(t, mi)
	if m2.screen != screenDetail {
		t.Fatalf("a childless kind must open the YAML detail, screen=%d", m2.screen)
	}
}
