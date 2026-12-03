package ui

// `kubectl get -o wide` columns for the built-in kinds that used to fall
// back to the generic NAME/STATUS/AGE layout (FR-047). Same rule as the
// kinds in columnsBase: kubectl's columns are the defaults, its longest wide
// ones (CONTAINERS, IMAGES, SELECTOR, binding subjects) and anything kubectl
// does not print are chooser-only (`off`).

import (
	"fmt"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/iadvize/idz-k8s/internal/kube"
	"github.com/iadvize/idz-k8s/internal/model"
)

// wideColumns returns the dedicated columns of the current kind, ok=false
// when it has none (the caller then uses the generic layout).
func (m *Model) wideColumns(ns, name, ready, status, age listColumn) ([]listColumn, bool) {
	kind := m.curType.Kind
	is := func(k string) bool { return strings.EqualFold(kind, k) }
	text := func(title string, fields ...string) listColumn {
		return listColumn{title: title,
			cell: func(_ *Model, o model.ResourceObject) string {
				v, _, _ := unstructured.NestedString(o.Raw, fields...)
				return orDash(v)
			}}
	}
	count := func(title string, fields ...string) listColumn {
		return listColumn{title: title,
			cell: func(_ *Model, o model.ResourceObject) string {
				v, _, _ := unstructured.NestedInt64(o.Raw, fields...)
				return fmt.Sprintf("%d", v)
			}}
	}
	containers := listColumn{title: "CONTAINERS", off: true,
		cell: func(_ *Model, o model.ResourceObject) string { return orDash(templateContainers(o.Raw)) }}
	images := listColumn{title: "IMAGES", off: true,
		cell: func(_ *Model, o model.ResourceObject) string { return orDash(templateImages(o.Raw)) }}
	selector := listColumn{title: "SELECTOR", off: true,
		cell: func(_ *Model, o model.ResourceObject) string { return labelSelectorCell(o.Raw, "spec", "selector") }}

	switch {
	case is("StatefulSet"):
		return []listColumn{ns, name, ready, status, age, containers, images}, true

	case is("DaemonSet"):
		nodeSelector := listColumn{title: "NODE SELECTOR",
			cell: func(_ *Model, o model.ResourceObject) string {
				sel, _, _ := unstructured.NestedStringMap(o.Raw, "spec", "template", "spec", "nodeSelector")
				if len(sel) == 0 {
					return "<none>"
				}
				return joinSelectorMap(sel)
			}}
		return []listColumn{ns, name,
			count("DESIRED", "status", "desiredNumberScheduled"),
			count("CURRENT", "status", "currentNumberScheduled"),
			ready,
			count("UP-TO-DATE", "status", "updatedNumberScheduled"),
			count("AVAILABLE", "status", "numberAvailable"),
			nodeSelector, status, age, containers, images, selector}, true

	case is("ReplicaSet"):
		// Same default as READY's denominator: one replica when unset.
		desired := listColumn{title: "DESIRED",
			cell: func(_ *Model, o model.ResourceObject) string {
				_, d, _ := kube.ReadyCount("ReplicaSet", o.Raw)
				return fmt.Sprintf("%d", d)
			}}
		return []listColumn{ns, name, desired, count("CURRENT", "status", "replicas"), ready,
			status, age, containers, images, selector}, true

	case is("PodDisruptionBudget"):
		budget := func(title, field string) listColumn {
			return listColumn{title: title,
				cell: func(_ *Model, o model.ResourceObject) string {
					// An int or a percentage; kubectl prints N/A when unset.
					v, found, _ := unstructured.NestedFieldNoCopy(o.Raw, "spec", field)
					if !found || v == nil {
						return "N/A"
					}
					return fmt.Sprintf("%v", v)
				}}
		}
		// Zero allowed disruptions blocks a drain: never print it for a
		// budget whose status the controller has not written yet.
		allowed := listColumn{title: "ALLOWED DISRUPTIONS",
			cell: func(_ *Model, o model.ResourceObject) string {
				if v, found, _ := unstructured.NestedInt64(o.Raw, "status", "disruptionsAllowed"); found {
					return fmt.Sprintf("%d", v)
				}
				return "-"
			}}
		healthy := listColumn{title: "HEALTHY", off: true,
			cell: func(_ *Model, o model.ResourceObject) string {
				cur, okC, _ := unstructured.NestedInt64(o.Raw, "status", "currentHealthy")
				want, okW, _ := unstructured.NestedInt64(o.Raw, "status", "desiredHealthy")
				if !okC || !okW {
					return "-"
				}
				return fmt.Sprintf("%d/%d", cur, want)
			}}
		return []listColumn{ns, name, budget("MIN AVAILABLE", "minAvailable"),
			budget("MAX UNAVAILABLE", "maxUnavailable"), allowed, age, healthy}, true

	case is("Namespace"):
		return []listColumn{name, status, age}, true

	case is("ServiceAccount"):
		secrets := listColumn{title: "SECRETS",
			cell: func(_ *Model, o model.ResourceObject) string {
				s, _, _ := unstructured.NestedSlice(o.Raw, "secrets")
				return fmt.Sprintf("%d", len(s))
			}}
		return []listColumn{ns, name, secrets, age}, true

	case is("StorageClass"):
		// kubectl appends " (default)" to the name; the NAME cell stays the
		// bare identity here, so the flag gets its own column.
		def := listColumn{title: "DEFAULT",
			cell: func(_ *Model, o model.ResourceObject) string {
				ann, _, _ := unstructured.NestedStringMap(o.Raw, "metadata", "annotations")
				return yesNo(ann["storageclass.kubernetes.io/is-default-class"] == "true" ||
					ann["storageclass.beta.kubernetes.io/is-default-class"] == "true")
			}}
		expansion := listColumn{title: "ALLOWVOLUMEEXPANSION",
			cell: func(_ *Model, o model.ResourceObject) string {
				v, _, _ := unstructured.NestedBool(o.Raw, "allowVolumeExpansion")
				return yesNo(v)
			}}
		return []listColumn{name, def, text("PROVISIONER", "provisioner"),
			text("RECLAIMPOLICY", "reclaimPolicy"), text("VOLUMEBINDINGMODE", "volumeBindingMode"),
			expansion, age}, true

	case is("NetworkPolicy"):
		podSelector := listColumn{title: "POD-SELECTOR",
			cell: func(_ *Model, o model.ResourceObject) string { return labelSelectorCell(o.Raw, "spec", "podSelector") }}
		types := listColumn{title: "POLICY TYPES", off: true,
			cell: func(_ *Model, o model.ResourceObject) string {
				t, _, _ := unstructured.NestedStringSlice(o.Raw, "spec", "policyTypes")
				return orDash(strings.Join(t, ","))
			}}
		return []listColumn{ns, name, podSelector, age, types}, true

	case is("EndpointSlice"):
		ports := listColumn{title: "PORTS",
			cell: func(_ *Model, o model.ResourceObject) string { return orDash(joinMore(slicePorts(o.Raw), 3)) }}
		endpoints := listColumn{title: "ENDPOINTS",
			cell: func(_ *Model, o model.ResourceObject) string { return orDash(joinMore(sliceAddresses(o.Raw), 3)) }}
		service := listColumn{title: "SERVICE", off: true,
			cell: func(_ *Model, o model.ResourceObject) string {
				return orDash(kube.ObjectLabel(o.Raw, "kubernetes.io/service-name"))
			}}
		return []listColumn{ns, name, text("ADDRESSTYPE", "addressType"), ports, endpoints, age, service}, true

	case is("Event"):
		lastSeen := listColumn{title: "LAST SEEN",
			cell: func(m *Model, o model.ResourceObject) string {
				if t, ok := eventLastSeen(o.Raw); ok {
					return kube.Age(t, m.now())
				}
				return "-"
			},
			less: func(a, b model.ResourceObject) bool {
				ta, oka := eventLastSeen(a.Raw)
				tb, okb := eventLastSeen(b.Raw)
				return ageLess(ta, oka, tb, okb, a.Name, b.Name)
			}}
		object := listColumn{title: "OBJECT",
			cell: func(_ *Model, o model.ResourceObject) string {
				// core/v1 names it involvedObject, events.k8s.io/v1 regarding.
				for _, ref := range []string{"involvedObject", "regarding"} {
					if n, _, _ := unstructured.NestedString(o.Raw, ref, "name"); n != "" {
						k, _, _ := unstructured.NestedString(o.Raw, ref, "kind")
						return strings.ToLower(k) + "/" + n
					}
				}
				return "-"
			}}
		message := listColumn{title: "MESSAGE",
			cell: func(_ *Model, o model.ResourceObject) string {
				msg, _, _ := unstructured.NestedString(o.Raw, "message")
				if msg == "" {
					msg, _, _ = unstructured.NestedString(o.Raw, "note")
				}
				return orDash(cleanCell(msg))
			}}
		occurrences := listColumn{title: "COUNT", off: true,
			cell: func(_ *Model, o model.ResourceObject) string {
				for _, path := range [][]string{{"series", "count"}, {"count"}, {"deprecatedCount"}} {
					if v, found, _ := unstructured.NestedInt64(o.Raw, path...); found {
						return fmt.Sprintf("%d", v)
					}
				}
				return "-"
			}}
		return []listColumn{ns, name, lastSeen, text("TYPE", "type"), text("REASON", "reason"),
			object, message, occurrences}, true

	case is("RoleBinding"), is("ClusterRoleBinding"):
		role := listColumn{title: "ROLE",
			cell: func(_ *Model, o model.ResourceObject) string {
				n, _, _ := unstructured.NestedString(o.Raw, "roleRef", "name")
				if n == "" {
					return "-"
				}
				k, _, _ := unstructured.NestedString(o.Raw, "roleRef", "kind")
				return k + "/" + n
			}}
		subjects := func(title, kind string) listColumn {
			return listColumn{title: title, off: true,
				cell: func(_ *Model, o model.ResourceObject) string {
					return orDash(strings.Join(bindingSubjects(o.Raw, kind), ","))
				}}
		}
		cols := []listColumn{name, role, age, subjects("USERS", "User"),
			subjects("GROUPS", "Group"), subjects("SERVICEACCOUNTS", "ServiceAccount")}
		if m.curType.Namespaced {
			cols = append([]listColumn{ns}, cols...)
		}
		return cols, true

	case is("IngressClass"):
		params := listColumn{title: "PARAMETERS",
			cell: func(_ *Model, o model.ResourceObject) string {
				n, _, _ := unstructured.NestedString(o.Raw, "spec", "parameters", "name")
				if n == "" {
					return "<none>"
				}
				out, _, _ := unstructured.NestedString(o.Raw, "spec", "parameters", "kind")
				if g, _, _ := unstructured.NestedString(o.Raw, "spec", "parameters", "apiGroup"); g != "" {
					out += "." + g
				}
				return out + "/" + n
			}}
		return []listColumn{name, text("CONTROLLER", "spec", "controller"), params, age}, true

	case is("PriorityClass"):
		global := listColumn{title: "GLOBAL-DEFAULT",
			cell: func(_ *Model, o model.ResourceObject) string {
				v, _, _ := unstructured.NestedBool(o.Raw, "globalDefault")
				return yesNo(v)
			}}
		return []listColumn{name, count("VALUE", "value"), global,
			text("PREEMPTIONPOLICY", "preemptionPolicy"), age}, true
	}
	return nil, false
}

// yesNo renders a boolean the way the SUSPEND column does.
func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

// labelSelectorCell prints a metav1.LabelSelector the way kubectl does:
// "app=back,tier in (web,api)", "<none>" for an empty or absent selector.
func labelSelectorCell(raw map[string]interface{}, fields ...string) string {
	sel, found, _ := unstructured.NestedMap(raw, fields...)
	if !found {
		return "<none>"
	}
	var ls metav1.LabelSelector
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(sel, &ls); err != nil {
		return "-"
	}
	return metav1.FormatLabelSelector(&ls)
}

// joinMore joins the first limit items and counts the rest ("a,b,c +2"), the
// compaction the Ingress HOSTS column uses.
func joinMore(items []string, limit int) string {
	if len(items) <= limit {
		return strings.Join(items, ",")
	}
	return fmt.Sprintf("%s +%d", strings.Join(items[:limit], ","), len(items)-limit)
}

// slicePorts lists an EndpointSlice's ports: the number, else the name, else
// "*" (kubectl's fallbacks).
func slicePorts(raw map[string]interface{}) []string {
	ports, _, _ := unstructured.NestedSlice(raw, "ports")
	out := make([]string, 0, len(ports))
	for _, p := range ports {
		pm, ok := p.(map[string]interface{})
		if !ok {
			continue
		}
		if n, found, _ := unstructured.NestedInt64(pm, "port"); found {
			out = append(out, fmt.Sprintf("%d", n))
		} else if n, _ := pm["name"].(string); n != "" {
			out = append(out, n)
		} else {
			out = append(out, "*")
		}
	}
	return out
}

// sliceAddresses flattens the addresses of every endpoint of an EndpointSlice.
func sliceAddresses(raw map[string]interface{}) []string {
	eps, _, _ := unstructured.NestedSlice(raw, "endpoints")
	var out []string
	for _, e := range eps {
		em, ok := e.(map[string]interface{})
		if !ok {
			continue
		}
		addrs, _, _ := unstructured.NestedStringSlice(em, "addresses")
		out = append(out, addrs...)
	}
	return out
}

// eventLastSeen returns when an Event was last observed, across the core/v1
// and events.k8s.io/v1 shapes (series first, like kubectl).
func eventLastSeen(raw map[string]interface{}) (time.Time, bool) {
	for _, path := range [][]string{{"series", "lastObservedTime"}, {"lastTimestamp"}, {"deprecatedLastTimestamp"}, {"eventTime"}} {
		if t := rawTime(raw, path...); !t.IsZero() {
			return t, true
		}
	}
	return time.Time{}, false
}

// bindingSubjects lists the subjects of one kind of a (Cluster)RoleBinding;
// service accounts are qualified by their namespace.
func bindingSubjects(raw map[string]interface{}, kind string) []string {
	subjects, _, _ := unstructured.NestedSlice(raw, "subjects")
	var out []string
	for _, s := range subjects {
		sm, ok := s.(map[string]interface{})
		if !ok {
			continue
		}
		if k, _ := sm["kind"].(string); k != kind {
			continue
		}
		n, _ := sm["name"].(string)
		if sns, _ := sm["namespace"].(string); sns != "" && kind == "ServiceAccount" {
			n = sns + "/" + n
		}
		out = append(out, n)
	}
	return out
}
