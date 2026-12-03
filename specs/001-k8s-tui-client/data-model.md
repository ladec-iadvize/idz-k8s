# Data Model: Kubernetes TUI Overview & Admin Client

**Feature**: 001-k8s-tui-client | **Date**: 2026-07-03 (v1 snapshot; v3 additions noted 2026-09-04)

Covers the in-memory domain the UI consumes (projections of API,
Prometheus, and Helm data) and the small local preferences file. Concrete Go
types live in `internal/model` and `internal/config`. This is the v1 (P1+P2)
model; P3 entities (Saved View, Posture Finding, Sizing Recommendation) shipped
in v2, and v3 added admin-era entities (see "v3 additions" below).

---

## In-memory domain (projections — the UI never mutates them)

### ResourceType
Discovered API resource type the operator can browse.

| Field | Type | Notes |
|-------|------|-------|
| group / version / kind | string | GVK |
| resource | string | plural wire name |
| namespaced | bool | scope |
| verbs | []string | advertised verbs (read subset used) |
| isCRD | bool | discovered as a Custom Resource |
| defaultColumns | []ColumnDef | from server `additionalPrinterColumns` when available, else sensible defaults |

**Source**: discovery client (FR-002). **Uniqueness**: (group, version, resource).

### ResourceObject
A single instance of a ResourceType.

| Field | Type | Notes |
|-------|------|-------|
| type | ResourceType (ref) | its kind |
| namespace / name / uid | string | identity |
| resourceVersion | string | change detection |
| status | StatusSummary | derived health |
| raw | Unstructured | full object for detail |
| createdAt | timestamp | age |

**Lifecycle**: created → updated → deleted, reflected via informer cache (the cache only observes; mutations go through the confirmed admin operations).

### StatusSummary
Display health for color coding (FR-020).

| Field | Type | Notes |
|-------|------|-------|
| level | enum {Ok, Warning, Error, Unknown} | color |
| label / symbol | string | non-color fallback |
| reason | string | optional |

### Node
A cluster machine (topology + capacity).

| Field | Type | Notes |
|-------|------|-------|
| name | string | |
| allocatable | {cpu, memory} | schedulable capacity |
| requested | {cpu, memory} | summed pod requests |
| used | {cpu, memory} \| unavailable | from Prometheus (FR-028); unavailable if Prometheus down |
| pods | []ref(ResourceObject) | scheduled pods (topology) |
| pressure | enum {Ok, Warning, Error, Unknown} | visual state |

### ContainerDiagnostic (failure diagnostics, FR-027)

| Field | Type | Notes |
|-------|------|-------|
| pod / container | ref / string | subject |
| restartCount | int | |
| lastTerminationReason | string | e.g. OOMKilled, Error |
| lastExitCode | int | |
| evicted | bool | + evictionReason for evicted pods |

### DependencyEdge (FR-026)

| Field | Type | Notes |
|-------|------|-------|
| from / to | ref(ResourceObject) | endpoints |
| relation | enum {owns, routes-to} | owns (ownerRef), routes-to (Svc→Endpoints→Pods, Ingress→Svc) |

A Service with zero routes-to edges to ready pods is a visible "broken link".

### SchedulingReason (FR-028)

| Field | Type | Notes |
|-------|------|-------|
| pod | ref | pending/unschedulable pod |
| reason | string | e.g. insufficient cpu/memory |

### Event (timeline, FR-014)

| Field | Type | Notes |
|-------|------|-------|
| time | timestamp | ordering key |
| type | enum {Normal, Warning} | severity (Warning/Error distinguished) |
| involvedObject | ref | scoping |
| reason / message | string | |

Bounded by cluster event retention; the timeline shows its visible window.

### MetricSeries / MetricSample (FR-019)

| Field | Type | Notes |
|-------|------|-------|
| subject | ref (workload/node) | |
| kind | enum {CPU, Memory} | |
| current | quantity \| unavailable | instant value (Prometheus) |
| request / limit | quantity | from the object spec |
| series | []{ts, value} | rolling last-1-hour (Prometheus query_range) |
| available | bool | false ⇒ "unavailable" state (FR-021) |

**Source**: Prometheus only (single source). No metrics-server.

### HelmRelease (FR-029)

| Field | Type | Notes |
|-------|------|-------|
| name / namespace | string | |
| chart / chartVersion / appVersion | string | |
| revision | int | current |
| status | enum {deployed, failed, pending, superseded, ...} | flagged when failed/pending |
| history | []{revision, status, updated} | revision history |

**Source**: Helm v3 storage (read); v3 rollback/uninstall via the action package, behind confirmation.

### ColumnDef
Column definition for a resource list.

| Field | Type | Notes |
|-------|------|-------|
| id / header | string | |
| jsonPath | string | field into the object |
| width | int/auto | |
| sortable | bool | |

*(User-customized/saved column sets are P3 — not in v1; v1 uses server/default columns.)*

### PrinterColumn
One `additionalPrinterColumns` entry of a CRD version (FR-047), read from the
CustomResourceDefinition and evaluated client-side against the listed objects.

| Field | Type | Notes |
|-------|------|-------|
| name | string | header, shown upper-cased |
| type | enum {string, integer, number, boolean, date} | `date` renders as an age; `integer`/`number`/`date` sort by value |
| jsonPath | string | evaluated with client-go's JSONPath; no match → "-" |
| priority | int | 0 = default column, > 0 = column chooser only (kubectl's `-o wide`) |

### Shortcut
A keyboard binding scoped to a view, listed in the help overlay.

---

## Persisted preferences (`~/.config/idz-k8s/config.yaml`)

Small and secret-free (Principle IV). Customizable/saved views are P3 → absent in v1.

### AppConfig

| Field | Type | Default | Notes |
|-------|------|---------|-------|
| schemaVersion | int | 1 | forward-compatible migration |
| refreshIntervalSeconds | int | 5 | configurable cadence (FR-006); invalid → 5 |
| prometheusURL | string | (unset) | single metrics source endpoint (D5) |
| theme | string | "auto" | color / auto-degrade |
| lastContext | string | (unset) | remembered active context |

**Fallback rule (FR-026 tolerance analogue)**: a malformed/unreadable config loads
as empty defaults and the client still starts; an unset `prometheusURL` simply
yields "metrics unavailable" states, never a crash.

---

## Relationships

- `ResourceType 1—* ResourceObject`.
- `Node 1—* ResourceObject` (pods scheduled on it) — topology.
- `ResourceObject 1—* ContainerDiagnostic`, `1—* Event`, `1—* MetricSample`.
- `DependencyEdge` connects two `ResourceObject`s (owns / routes-to).
- `HelmRelease *—* ResourceObject` (a release manages workloads) via labels/annotations.
- `AppConfig` is a single local document.

## v3 additions (2026-09-04 realignment)

- **Mark**: transient per-row selection (Space); the marked set scopes analysis views and is the target of bulk admin actions (FR-037); consumed by a fully successful bulk action. Lives in UI state, never persisted.
- **Drill frame**: one entry of the drill stack (parent object + its type + the child-selection mode: bySelector/byOwner/byNode/byNamespace/byNames); Esc pops exactly one (FR-026 v3.5). Carries the parent for `parentActions()`.
- **HelmReleaseDetail / HelmResource**: per-revision payload — each resource's own rendered manifest, chart/app versions, NOTES, hooks with last run (FR-029 v3.6).
- **LastTermination**: why a container last stopped (reason + exit code from `status.lastState.terminated`), surfaced in RESTARTS cells, the containers view, and the events timeline (FR-027/FR-014) — never inferred.

## Validation rules (from requirements)

- v3: mutating verbs are issued only by the admin operations, each behind an explicit UI confirmation (FR-012 v3, SC-006 v3).
- Refresh interval ≥ 1 s (else default) — FR-006.
- Secret/sensitive fields masked by default in every view — FR-015.
- Metrics values shown only when Prometheus provides them; otherwise "unavailable", never estimated — FR-021 + constitution data-integrity.
- Config load never blocks startup on bad data.
- Every visual value has a textual equivalent field — SC-010.
