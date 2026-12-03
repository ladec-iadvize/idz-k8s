# Feature Specification: Kubernetes TUI Overview & Admin Client

**Feature Branch**: `001-k8s-tui-client`

**Created**: 2026-07-02

**Status**: Living spec — realigned 2026-09-04 with everything shipped through v3.11.0; vNext batch specified 2026-09-04 (vim mode, topology rework, Datadog deep-link — FR-038/FR-039, US17)

**Input**: User description: "L'objectif du projet est d'avoir une TUI en tant que client Kubernetes. Il va servir à administrer le cluster Kubernetes au quotidien. Il faut que la TUI puisse être cliquable. Il faut aussi des raccourcis maniables non exotiques" (amended: visual elements / charts; amended: customizable views; **amended (pivot): the tool is READ-ONLY — an overview & debugging tool, no mutating administrative actions. Actions are performed elsewhere (e.g. k9s). New overview capabilities: a topology view (which pods run on which nodes), app sizing recommendations, and an events timeline.**)

## Clarifications

### Session 2026-09-04 (vNext batch: vim, topology rework, Datadog link, cleanup)

- Q: Scope of vim support? → A: Owner decision — a FULL vim keymap (hjkl including l=open/right and h=back, gg/G, half/full-page motions), available ONLY when the tool is launched with a dedicated option (launch flag; default bindings are untouched without it). Conflicting defaults (e.g. 'l' = logs) get explicit vim-mode alternatives; the help overlay always shows the ACTIVE keymap. `EDITOR=vim` in the edit flow must also be verified. (New FR-038.)
- Q: Direction for the topology rework? → A: Owner picked ALL THREE proposed directions combined: (a) nodes collapsed by default — header + capacity gauges only, the selected/expanded node shows its pods; (b) real observed usage from Prometheus displayed next to reserved requests (never estimated — FR-021 applies); (c) a heatmap/grid overview of all nodes colored by pressure, with the selected node's detail. Must stay readable and interactive at 100+ nodes. (Extends FR-013/US4.)
- Q: Datadog logs deep-link? → A: Owner request — a shortcut + actions-palette entry that opens the operator's browser on Datadog Logs scoped to the current selection (namespace/pod or workload). Site and query template are configurable (default site: datadoghq.eu); this is purely a URL handed to the OS browser — the tool never sends any data to Datadog. Unconfigured/unresolvable → explicit message, never a guessed link. (New FR-039.)
- Q: "Clean pass" on code and features? → A: Recorded as TASKS, not requirements: a code-cleanup audit (dead code, duplication, oversized files, guard-test gaps — like the 2026-07-12 audit) and a feature-consistency audit against the consistency invariant plus a groomed proposal for the next feature batch, reported to the owner.

### Session 2026-09-04 (realignment through v3.11)

- Q: Should admin actions apply to several objects at once? → A: Yes — Space marks rows, and marked workloads get bulk actions in the actions palette: bulk delete, bulk rolling restart, and bulk scale (owner request 2026-08-27). One value prompt (pre-filled only when every target already agrees on the value — never a misleading default), then ONE confirmation naming every target, then one API call per object with partial failures reported individually. Success consumes the marks. Marks also scope the analysis views. (New FR-037.)
- Q: Is exec-into-pod still out of scope? → A: No — shell-into-pod shipped in v3.4 (owner request 2026-07-31) and is listed in FR-012. Node drain is the only admin action still out of scope (a future spec change, not a patch).
- Q: How does relationship navigation work in practice? → A: Enter walks DOWN exactly one level along the resource chain (workload/Service → Pods, CronJob → Jobs, Node → Pods, Namespace → its resources, Ingress → its backend Services); Esc pops exactly one level. Inside a drilled list the actions palette offers the selection's actions AND the parent's — including on an empty child level, where it matters most — and an empty child level explains WHY it is empty instead of showing a bare table. (Extends FR-026; owner requests 2026-07-31 and 2026-08-03.)
- Q: What does '/' filtering match? → A: The row's identity plus EVERY visible column's rendered cell; a space in the query means AND. Deliberate exception: the events timeline matches object identity only, so typing "back" finds pods named *back* rather than every BackOff event. (Extends FR-007; owner request 2026-08-03.)
- Q: How is an edit applied ('e')? → A: As a merge of original→edited — only the operator's changes are sent, never a whole-object replacement, so concurrent changes to other fields survive and a stale snapshot does not make the save fail spuriously. (Extends FR-012; owner report 2026-08-04.)

### Session 2026-08-21

- Q: Should view customizations (custom columns included) be editable outside the TUI? → A: Yes — the config file is a supported editing surface, cohabiting with the in-app 'C' chooser: same file, either surface. External edits to the file are picked up at refresh-tick cadence without a restart; a file that does not parse keeps the current settings (FR-025 tolerance) and is reported. (Extends FR-025; see contracts/config-schema.md → Live reload.)

### Session 2026-07-02

- Q: Data freshness / update mechanism for "near real time" (FR-006)? → A: Periodic refresh, configurable by the operator, default ~5 s.
- Q: Should the client support Custom Resources (CRDs), not just built-in types (FR-002)? → A: Yes — dynamic discovery of all API resource types, including CRDs.
- Q: Policy for revealing secret values in plaintext (FR-015)? → A: Masked by default; revealed freely on explicit request, with no gating or audit beyond the operator's existing cluster access.
- Q: Should the client keep a local audit/history of mutating actions? → A: No — and superseded by the read-only pivot below: the tool performs no mutating actions at all.
- Q: Multi-cluster — simultaneous view or single active context (FR-003)? → A: Single active context at a time, with fast switching between contexts.

### Session 2026-07-02 (read-only pivot)

- Q: Should the tool perform administrative/mutating actions? → A: No. The tool is strictly read-only — an overview and debugging client. Mutating administration is out of scope and is done in a separate tool (e.g. k9s).

### Session 2026-07-24 (v3 pivot: administration)

- Q: Should the read-only posture be kept? → A: No — owner decision 2026-07-24: the read-only pivot is REVERSED. The tool administers the cluster directly (edit YAML, scale, rolling restart, delete, cordon/uncordon, suspend/resume, port-forward, Helm rollback/uninstall), with no separate opt-in flag. The safety contract replacing "read-only" is: EVERY mutating action requires an explicit confirmation step (confirmation modal or value prompt) before any API call, runs under the operator's own RBAC, and reports its outcome explicitly. This supersedes the 2026-07-05 "opt-in --admin flag" intent and the 2026-07-02 read-only pivot (kept below as history).

### Session 2026-07-06 (v2 kickoff)

- Q: v2 scope? → A: All six deferred P3 stories — US8 customizable views (first), US6 sizing recommendations, US13 posture, US14 connectivity, US15 access view, US16 read-only diff — plus the shared-informers optimization (ex-T010). Read-only invariant unchanged.

### Session 2026-07-03

- Q: v1 scope across the 16 user stories? → A: v1 = P1 + P2 (US1–US5, US7, US9–US12); P3 stories (US6 sizing, US8 customizable views, US13 posture, US14 connectivity, US15 access, US16 diff) are deferred to backlog.
- Q: Metrics source for usage gauges and time-series trend charts? → A: Requires Prometheus (or equivalent) for history; trend window is the last 1 hour. Without such a source, trend charts show "unavailable".
- Q: One metrics backend or two (instantaneous vs history)? → A: Prometheus is the single metrics source for both instantaneous usage and history; metrics-server is not required.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Cluster overview & inspection (Priority: P1)

An operator opens the client to understand the current state of the cluster.
They browse resource types (pods, deployments, services, nodes, and any CRD),
drill into a resource to read its details and events, follow a pod's logs, and
switch the active namespace or cluster context. *(v3)* Administration happens in
the same tool, always behind an explicit confirmation (FR-012).

**Why this priority**: Inspection is the foundation of the overview
tool and the minimum viable product on its own.

**Independent Test**: Point the client at a cluster with existing workloads,
browse a namespace, open a pod, read its details and logs — and confirm that no
mutating action anywhere in the interface reaches the cluster without its
confirmation step (v3, FR-012).

**Acceptance Scenarios**:

1. **Given** a reachable cluster, **When** the operator launches the client, **Then** the current context, active namespace, and a resource list are displayed.
2. **Given** a resource list, **When** the operator selects a resource, **Then** its details (status, metadata, events) are shown.
3. **Given** a running pod, **When** the operator opens its logs, **Then** logs stream live and can be paused, scrolled, and filtered.
4. **Given** any view, **When** the operator triggers an admin action (v3), **Then** it is reachable through the actions palette or its dedicated key and ALWAYS asks for confirmation before touching the cluster.
5. **Given** several namespaces or contexts, **When** the operator switches them, **Then** the views update to the selected scope.
6. **Given** a custom resource whose CRD declares printer columns, **When** the operator opens its list, **Then** the list shows the columns `kubectl get` shows for it (sync and health status of an Argo CD Application, readiness of a Certificate…), the `-o wide` ones are one toggle away in the column chooser, and every cell sorts and filters like a built-in column (FR-047).
7. **Given** a custom resource whose CRD the operator cannot read, **When** they open its list, **Then** the objects are listed with the generic columns and nothing is guessed (FR-047).

---

### User Story 2 - Graphical resource views for debugging (Priority: P1)

An operator diagnoses problems visually rather than by reading raw numbers:
color-coded health, usage gauges (CPU/memory vs requests/limits), and time-series
charts of how a workload's or node's resource usage evolves. These visuals are
the core value of the tool for spotting saturation, throttling, or imbalance.

**Why this priority**: The explicit purpose of the pivot is a graphical overview
to debug and understand the cluster; the visuals are central, not decorative.

**Independent Test**: Open a node or workload and confirm CPU/memory usage is
shown as a gauge plus a trend chart, with health conveyed by color, matching the
underlying numeric values.

**Acceptance Scenarios**:

1. **Given** a selected node or workload, **When** the operator views its usage, **Then** usage is shown graphically (gauge/bar) relative to request/limit, alongside the numeric value.
2. **Given** a resource with a health/status, **When** it is listed or opened, **Then** status is color-coded with a non-color fallback (symbol/label).
3. **Given** a metric that changes over time, **When** the operator opens its trend view, **Then** a time-series chart of recent values is displayed.
4. **Given** a terminal without color/rich rendering, **When** the operator uses the client, **Then** the same information is available in readable text.
5. **Given** any visual, **When** it renders, **Then** it accurately reflects the data and shows an explicit "unavailable/stale" state rather than a misleading one.

---

### User Story 3 - Ergonomic keyboard-driven control (Priority: P1)

An operator drives the entire interface from the keyboard using familiar,
predictable shortcuts (navigation, search/filter, back, quit, help), with a
discoverable help overlay listing every active shortcut for the current view.

**Why this priority**: A terminal overview tool is only usable at daily-driver
speed if navigation is fast and shortcuts match what operators already expect.

**Independent Test**: Using only the keyboard, navigate list → detail → back,
filter a list, open help, and quit — confirming every shortcut is discoverable
and conventional.

**Acceptance Scenarios**:

1. **Given** any view, **When** the operator requests help, **Then** an overlay lists all shortcuts active in that view.
2. **Given** a resource list, **When** the operator uses navigation keys, **Then** the selection moves and the list scrolls to keep it visible.
3. **Given** a resource list, **When** the operator filters and types, **Then** the list narrows in real time.
4. **Given** a nested view, **When** the operator presses "back", **Then** the previous view is restored.
5. **Given** the shortcut set, **When** reviewed, **Then** it uses common conventions, not exotic combinations.
6. *(FR-038)* **Given** the tool launched with the vim option (`--vim`, or `vim: true` in the config file), **When** the operator uses vim motions (hjkl, gg/G, half/full-page), **Then** they navigate as in vim, every capability of the default keymap stays reachable, and the help overlay lists the vim bindings.
7. *(FR-038)* **Given** the tool launched WITHOUT the vim option, **When** the operator uses the keyboard, **Then** the default bindings are exactly unchanged.
8. *(FR-038)* **Given** vim mode and an open filter, prompt or type-to-filter picker, **When** the operator types `hjkl` or `gg`, **Then** the letters are text and nothing navigates.

---

### User Story 4 - Topology view (pods ↔ nodes) (Priority: P2)

An operator opens a topology view to see how workloads are placed across the
cluster: which pods run on which nodes, how pods distribute across nodes, and
where a node is hot or unbalanced. Selecting a node shows its pods; selecting a
pod highlights its node. *(vNext rework, owner decision 2026-09-04 — all three
directions combined)*: the view opens on a heatmap/grid of all nodes colored by
pressure; nodes are collapsed by default (header + capacity gauges), and the
selected node expands to its pods; observed usage (from the metrics source) is
shown next to reserved requests — "unavailable", never estimated, without it.
The whole view stays readable and interactive at 100+ nodes.

**Why this priority**: Placement is a frequent debugging question ("why is this
node saturated / where does this pod run"). It is a headline overview capability
but builds on the inspect foundation.

**Independent Test**: Open the topology view on a multi-node cluster and confirm
each node lists the pods scheduled on it, and that selecting a pod reveals its
host node.

**Acceptance Scenarios**:

1. **Given** a multi-node cluster, **When** the operator opens the topology view, **Then** nodes are shown with the pods scheduled on each.
2. **Given** the topology view, **When** the operator selects a node, **Then** its pods (and its usage) are shown.
3. **Given** the topology view, **When** the operator selects a pod, **Then** its host node is highlighted and its details are reachable.
4. **Given** a node under resource pressure, **When** shown in topology, **Then** its state is visually distinguishable (color/indicator).
5. *(vNext)* **Given** a cluster of 100+ nodes, **When** the operator opens the topology view, **Then** a grid shows one cell per node, shaded and colored by pressure, above a list where every node is one collapsed row with its reserved and used gauges: the whole overview on one screen, no pod listed yet.
6. *(vNext)* **Given** the topology view, **When** the operator selects a node (arrows, or a click on its cell or row), **Then** that node alone expands to its capacity lines and its pod table, and `Enter` opens its pods.
7. *(vNext)* **Given** no reachable metrics source, **When** the topology is shown, **Then** every used value reads "unavailable" with the reason, and the pressure is derived from reserved requests and node conditions only, never from a guess.
8. *(vNext)* **Given** the topology view, **When** the operator searches a pod name, **Then** the nodes that run a match are marked in the grid and the matching pods are listed under their node without expanding the others.
9. *(vNext)* **Given** a terminal without color, **When** the topology is shown, **Then** the pressure of each node still reads from its glyph.
5. **Given** a large cluster, **When** the topology view opens, **Then** it stays readable and navigable (grouping/scrolling), not an unreadable wall.
6. *(vNext)* **Given** the topology view opens, **Then** all nodes appear as a pressure-colored overview with collapsed entries (header + gauges), not one giant pod wall.
7. *(vNext)* **Given** a selected node, **When** expanded, **Then** its pods are listed with reserved AND observed usage side by side; without a metrics source, observed shows "unavailable" — never an estimate.
8. *(vNext)* **Given** 100+ nodes, **When** navigating the topology, **Then** selection, expand/collapse, and drill stay responsive with no perceptible freeze.

---

### User Story 5 - Events timeline (Priority: P2)

An operator reviews cluster events on a timeline to debug what happened and
when: recent events ordered in time, filterable by namespace/resource/severity,
and correlatable with a selected resource.

**Why this priority**: Events are the primary breadcrumb trail for debugging;
a time-ordered, filterable view speeds root-cause analysis.

**Independent Test**: Trigger some cluster activity, open the events timeline,
and confirm events appear in time order and can be filtered to a single resource.

**Acceptance Scenarios**:

1. **Given** recent cluster activity, **When** the operator opens the events timeline, **Then** events are shown ordered by time (most recent discoverable).
2. **Given** the timeline, **When** the operator filters by namespace/resource/severity, **Then** only matching events remain.
3. **Given** a selected resource, **When** the operator views its events, **Then** the timeline is scoped to that resource.
4. **Given** warning/error events, **When** displayed, **Then** they are visually distinguishable from normal ones.
5. **Given** the known retention limit of cluster events, **When** older events have expired, **Then** the timeline indicates the visible window rather than implying completeness.
6. **Given** the timeline, **When** the operator cycles the time scale (5m/15m/1h/6h/24h/all), **Then** events are filtered AND the axis rescales, with visible per-window counts proving the scale changed.
7. **Given** a pod that was OOM-killed, **When** its events appear on the timeline, **Then** the last-termination reason is annotated on the row and detailed under the selected event — never inferred beyond what the API reports.

---

### User Story 6 - App sizing recommendations (Priority: P3)

An operator sees advisory right-sizing recommendations for workloads based on
observed usage versus configured requests/limits: flags for over-provisioned
(usage far below requests) and under-provisioned / at-risk (usage near or above
limits, throttling). Recommendations are advisory only and always show the
observed data they are based on.

**Why this priority**: High-value for cost and reliability, but depends on
metrics and observation history, so it comes after the core overview.

**Independent Test**: On a workload with a metrics history, confirm a
recommendation appears (e.g. "requests appear oversized") together with the
observed usage vs request/limit it is based on; on a workload without enough
data, confirm no recommendation is fabricated.

**Acceptance Scenarios**:

1. **Given** a workload with sufficient observed usage history, **When** the operator opens sizing, **Then** an advisory recommendation is shown with the observed usage vs requests/limits behind it.
2. **Given** usage consistently far below requests, **When** evaluated, **Then** it is flagged as over-provisioned.
3. **Given** usage near/above limits or evidence of throttling, **When** evaluated, **Then** it is flagged as under-provisioned / at-risk.
4. **Given** insufficient data or no metrics source, **When** the operator opens sizing, **Then** the tool states that no recommendation can be made — it never invents figures.
5. **Given** any recommendation, **When** shown, **Then** it is clearly labeled advisory and never applied automatically by the tool.

---

### User Story 7 - Clickable, mouse-driven navigation (Priority: P2)

An operator uses the mouse: clicking a resource selects it, clicking a
tab/breadcrumb switches views, clicking an on-screen element activates it, and
the wheel scrolls long lists, logs, and the timeline.

**Why this priority**: Explicit requirement; lowers the barrier for operators who
have not memorized every shortcut. Builds on the navigable interface.

**Independent Test**: With the mouse only, click into a namespace, open a pod,
open the topology and timeline, and scroll — confirming the same destinations
reachable by keyboard are reachable by clicking.

**Acceptance Scenarios**:

1. **Given** a resource list, **When** the operator clicks a row, **Then** it becomes the selection.
2. **Given** a list, **When** the operator double-clicks a row (or clicks an "open" affordance), **Then** the detail view opens.
3. **Given** on-screen tabs/menus/labels, **When** clicked, **Then** the corresponding view is activated.
4. **Given** a long list/log/timeline, **When** the operator wheel-scrolls, **Then** the content scrolls.
5. **Given** a terminal not forwarding mouse events, **When** the operator uses the client, **Then** all functionality remains reachable by keyboard.

---

### User Story 8 - Customizable views (Priority: P3)

An operator tailors resource lists to how they work: choosing which columns
appear and in what order, the default sort and filters, saving named views for
recurring lookups, and resetting to defaults. Customizations persist across
sessions.

**Why this priority**: Removes daily friction, but not required for a first
usable overview.

**Independent Test**: Hide/add/reorder columns, change sort, save, relaunch and
confirm restore; then reset and confirm defaults return.

**Acceptance Scenarios**:

1. **Given** a resource list, **When** the operator chooses/hides/reorders columns, **Then** the list reflects the choice immediately.
2. **Given** a customized view, **When** saved and relaunched, **Then** the customization is restored.
3. **Given** an arrangement, **When** saved as a named view, **Then** the operator can switch to it later.
4. **Given** a customized view, **When** reset, **Then** defaults return.
5. **Given** stored customizations, **When** they reference something no longer available, **Then** the client falls back to defaults without failing to start.

---

### User Story 9 - Ownership & dependency graph (Priority: P2)

An operator navigates the relationships between objects to debug routing and
ownership: `Deployment → ReplicaSet → Pods`, `Service → Endpoints → Pods`,
`Ingress → Service`, and up/down an object's owner chain. *(v3.5+)* The primary
gesture is the drill chain: Enter walks down one level (workload/Service → Pods,
CronJob → Jobs, Node → Pods, Namespace → its resources, Ingress → backend
Services), Esc pops exactly one level back. A drilled list also exposes the
PARENT's actions (e.g. trigger the CronJob whose Jobs are on screen), even when
the child level is empty; an empty child level states why it is empty.

**Why this priority**: Relationship navigation resolves frequent "why is my
service not routing / what owns this pod" questions; high value.

**Independent Test**: Open a Service with no ready backends and confirm the graph
shows it has zero endpoints and no backing pods.

**Acceptance Scenarios**:

1. **Given** a Deployment, **When** the operator opens its dependency graph, **Then** its ReplicaSets and Pods are shown linked.
2. **Given** a Service, **When** viewing its graph, **Then** its Endpoints and backing pods are shown, including when there are zero endpoints.
3. **Given** a Pod, **When** navigating up, **Then** its owning controller chain is shown.
4. **Given** a workload in a list, **When** the operator presses Enter, **Then** its children open (one level); Esc restores exactly the previous level.
5. **Given** a drilled list — even an empty one — **When** the operator opens the actions palette, **Then** the parent's actions are offered alongside the selection's.
6. **Given** a legitimately empty child level (e.g. a CronJob between two runs), **When** displayed, **Then** the empty state explains why instead of implying a broken link.

---

### User Story 10 - Workload failure diagnostics (Priority: P2)

An operator quickly sees why workloads are failing: restart counts, last
container termination reason (e.g. **OOMKilled**, non-zero exit code), and
evicted pods with their reason.

**Why this priority**: Crash/OOM/eviction triage is the most common daily
debugging task; surfacing termination reasons saves digging through describe.

**Independent Test**: On a crashlooping pod, confirm its restart count and last
termination reason (e.g. OOMKilled) are shown without leaving the view.

**Acceptance Scenarios**:

1. **Given** pods restarting, **When** opening diagnostics, **Then** per-container restart counts and last termination reason (e.g. OOMKilled, exit code) are shown.
2. **Given** an OOMKilled container, **When** displayed, **Then** it is flagged distinctly.
3. **Given** evicted pods, **When** listed, **Then** each shows its eviction reason.

---

### User Story 11 - Scheduling & capacity (Priority: P2)

An operator understands scheduling pressure: why pods are Pending/unschedulable,
and per-node bin-packing (allocatable vs requested vs used) with remaining
headroom.

**Why this priority**: Complements topology; explains node saturation and why
new pods will not schedule.

**Independent Test**: With a Pending pod present, confirm the scheduling view
shows its unschedulable reason, and a node's allocatable vs requested capacity.

**Acceptance Scenarios**:

1. **Given** pending pods, **When** opening the scheduling view, **Then** each shows its scheduling reason (e.g. insufficient cpu/memory).
2. **Given** a node, **When** viewing capacity, **Then** allocatable vs requested (and used, when metrics available) are shown with headroom.
3. **Given** no metrics source, **When** "used" is unavailable, **Then** allocatable/requested still show and used shows "unavailable".

---

### User Story 12 - Helm release overview (Priority: P2)

Workloads are deployed via Helm charts. An operator reviews Helm releases: name,
namespace, chart and version, current revision, status (deployed / failed /
pending / superseded), and revision history — to debug bad or stuck deploys. The
tool can also roll back or uninstall a release behind an explicit confirmation (v3); install/upgrade stay out of scope. *(v3.6)* The release detail exposes what
Helm actually stores per revision: each resource's own rendered manifest, the
per-revision chart/app versions (so the history answers "what shipped at
revision N"), the release NOTES, and the hooks with their last run — plus the
LIVE state of each rendered resource on demand, with fetch errors shown, never
faked.

**Why this priority**: Since deployment is Helm-based, release state is the
natural unit for debugging "what changed / why did this deploy fail".

**Independent Test**: On a Helm-managed workload, confirm its release, current
revision, and history are shown, and that rollback/uninstall exist only behind
the FR-012 confirmation (no install/upgrade affordance anywhere).

**Acceptance Scenarios**:

1. **Given** Helm-managed workloads, **When** opening releases, **Then** installed releases are listed with name, namespace, chart, version, revision, and status.
2. **Given** a release, **When** viewing its history, **Then** its revisions and per-revision status are shown.
3. **Given** a failed or pending release, **When** displayed, **Then** it is flagged; rollback/uninstall (v3) go through the actions palette and its confirmation step.
4. **Given** a release revision, **When** the operator opens a resource it shipped, **Then** that resource's own rendered manifest is shown, and its live cluster state is one interaction away (errors reported, never faked).

---

### User Story 13 - Compliance & posture overview (Priority: P3)

An operator sees an advisory posture report across workloads, flagging config
that violates common security/reliability best practices: missing
requests/limits, privileged containers, running as root, missing liveness/
readiness probes, images pinned to `latest`, namespaces without a NetworkPolicy,
and TLS secrets near or past expiry. Findings are advisory.

**Why this priority**: Turns the overview into a posture lens aligned
with the project constitution (performance, security). Valuable but not core to
day-one debugging.

**Independent Test**: On a workload with no resource limits and a `latest` image,
confirm both are reported as posture findings referencing the concrete object.

**Acceptance Scenarios**:

1. **Given** workloads, **When** opening posture, **Then** findings are listed by rule (no requests/limits, privileged, runs as root, no probes, `latest` image, no NetworkPolicy).
2. **Given** TLS secrets, **When** checked, **Then** those near or past expiry are flagged with their expiry date.
3. **Given** any finding, **When** shown, **Then** it references the concrete object/field, is clearly advisory, and no figure is fabricated.

---

### User Story 14 - Connectivity / NetworkPolicy view (Priority: P3)

An operator debugs connectivity for a pod: which NetworkPolicies select it and
what ingress/egress they allow, or whether it is unrestricted.

**Why this priority**: NetworkPolicy effects are hard to reason about; a per-pod
summary speeds connectivity debugging.

**Independent Test**: On a pod selected by a policy, confirm the policy and its
allowed peers are listed; on a pod with no policy, confirm it is shown as
unrestricted.

**Acceptance Scenarios**:

1. **Given** a pod, **When** opening its connectivity view, **Then** the NetworkPolicies selecting it are listed.
2. **Given** those policies, **When** displayed, **Then** allowed ingress/egress peers are summarized.
3. **Given** a pod matched by no policy, **When** displayed, **Then** it is shown as unrestricted.

---

### User Story 15 - Access (RBAC) view (Priority: P3)

An operator sees what their credentials can read and why some resource types are
inaccessible, so the overview's blind spots are explicit.

**Why this priority**: Explains "why don't I see X" and sets expectations;
low effort, complements least-privilege operation.

**Independent Test**: With a restricted kubeconfig, confirm the access view
summarizes allowed reads and marks a forbidden type as inaccessible with a reason.

**Acceptance Scenarios**:

1. **Given** the operator's credentials, **When** opening the access view, **Then** their read permissions are summarized.
2. **Given** an inaccessible resource type, **When** browsing, **Then** it is marked inaccessible with the reason, without erroring the app.

---

### User Story 16 - Manifest drift diff (Priority: P3)

An operator compares an object's live state against its last-applied
configuration to see drift, without any ability to apply changes.

**Why this priority**: Drift is a common debugging clue; the diff exposes
it safely. Niche, hence P3.

**Independent Test**: On an object with a last-applied annotation, confirm the
diff between live and last-applied is shown and no apply/edit affordance exists.

**Acceptance Scenarios**:

1. **Given** an object with a last-applied annotation, **When** opening diff, **Then** the differences between live and last-applied are shown.
2. **Given** no such annotation, **When** opening diff, **Then** the tool states no baseline is available.
3. **Given** the diff, **When** shown, **Then** the diff itself offers no apply affordance; fixing drift goes through the edit action and its confirmation (FR-012 v3).

---

### User Story 17 - Datadog logs deep-link (Priority: P2) *(vNext, owner request 2026-09-04)*

Application logs are centralized in Datadog. From the resource under
inspection, an operator jumps straight to the matching Datadog Logs view in
their browser — scoped to the selected pod (or workload/namespace) — instead of
rebuilding the query by hand. The tool only OPENS a link: it never sends
anything to Datadog and never proxies its data.

**Why this priority**: The in-TUI logs cover live tailing; historical/indexed
log analysis lives in Datadog, and hand-building the scope query is the daily
friction this removes.

**Independent Test**: With a configured Datadog site, select a pod, trigger the
deep-link, and confirm the browser opens Datadog Logs filtered to exactly that
pod; with no configuration, confirm an explicit message and no browser launch
with a guessed URL.

**Acceptance Scenarios**:

1. **Given** a selected pod and a configured Datadog link, **When** the operator triggers the deep-link (shortcut or actions palette), **Then** the OS browser opens Datadog Logs scoped to that pod (its namespace/identity in the query).
2. **Given** a selected workload or namespace, **When** triggering the deep-link, **Then** the query is scoped to that level (all its pods).
3. **Given** the query template or site is customized in the config file, **When** the link opens, **Then** it honors the customization.
4. **Given** no Datadog configuration can produce a link for the selection, **When** triggered, **Then** the tool says so explicitly — it never opens a guessed or partial URL.
5. **Given** any use of the feature, **Then** no request is ever made by the tool to Datadog — the URL is handed to the operator's browser and nothing else leaves the tool.

---

### User Story 23 - Protected and read-only contexts (Priority: P1)

The same keystrokes delete a pod on a development cluster and on production,
and the confirmation looks the same on both. An operator who switches between
the two many times a day marks the production contexts as protected: the
interface shows it at all times, every confirmation names the context, and a
destructive action there costs one more deliberate gesture — typing the name
of what is about to go. For audits and incident reviews, a context (or a
whole session) can be strictly read-only.

**Why this priority**: A destructive action on the wrong cluster is the most
expensive mistake the tool makes possible, and a confirmation the hand
answers by reflex does not prevent it.

**Independent Test**: With a context matching `protectedContexts`, delete an
object: Enter alone does nothing until the object's name is typed. With a
context matching `readOnlyContexts`, or under `--read-only`, try every admin
action: each is refused with the reason and the cluster receives no call.
With neither list set, every flow behaves as before.

**Acceptance Scenarios**:

1. **Given** a context matching a `protectedContexts` glob, **When** it is active, **Then** the header's context chip carries a warning treatment that still reads without color, on the same header line.
2. **Given** a protected context, **When** the operator confirms a delete, a Helm uninstall or a scale to 0, **Then** Enter is only accepted once the target's name has been typed; a wrong text keeps the modal open and says so; Esc cancels and changes nothing.
3. **Given** a protected context and a bulk action over N marked rows, **When** the action is destructive, **Then** the operator types N.
4. **Given** a protected context, **When** the operator confirms a mutation that is not destructive (rolling restart, cordon, suspend, a non-zero scale…), **Then** Enter confirms as before and the modal names the context.
5. **Given** a context matching a `readOnlyContexts` glob or a session started with `--read-only`, **When** the operator opens the actions palette, **Then** the mutating actions are still listed, marked unavailable with the reason, and selecting one — or pressing the edit key — is refused with that reason before any call to the cluster.
6. **Given** read-only, **When** the operator asks for a port-forward, **Then** it opens (nothing changes in the cluster); **When** the operator asks for a shell, **Then** it is refused (anything can be changed from inside).
7. **Given** the two lists are edited in the config file while the client runs, **Then** the change applies at the next reload, including to a confirmation that was already open.

---

### User Story - Read what a crashed instance printed (Priority: P2) *(FR-042, owner batch 2026-12-03)*

A container restarted. The first question is what the instance that died
printed, and when. From the logs view the operator switches to the previous
terminated instance, shows the timestamps, narrows the stream to the last few
minutes, spots the warning and error lines by their color, and saves what is
on screen to a file to attach to a ticket — without leaving the tool for
`kubectl logs --previous`.

**Why this priority**: The live tail answers "what is it doing now". After a
crash the answer is in the instance that no longer runs, and reading it is the
daily reason to leave the tool.

**Independent Test**: Open the logs of a pod whose container restarted, press
`p` and confirm the header names the previous instance and why it ended; on a
pod that never restarted, confirm an explicit "no previous instance" and no
line from the running instance. Toggle the timestamps and confirm the stream
is not reloaded. Save the buffer and confirm the file holds what is displayed,
without color codes.

**Acceptance Scenarios**:

1. **Given** the logs of a container that already terminated once, **When** the operator asks for the previous instance, **Then** that instance's logs replace the live ones and the header says which instance is shown and why and when it ended, as the API reports it.
2. **Given** a container that never terminated, **When** the operator asks for the previous instance, **Then** the view states that there is none — it never stays blank and never shows the running instance's lines in its place.
3. **Given** a workload's merged logs, **When** the operator asks for the previous instance, **Then** each pod answers for itself: pods with a terminated instance give its logs, every other pod is named as having no previous instance, and the header counts both.
4. **Given** any log stream, **When** the operator shows or hides the timestamps, **Then** the display changes at once and the stream is not reloaded.
5. **Given** any log stream, **When** the operator cycles the time window (5m / 15m / 1h / all), **Then** the stream reloads from that point and the header shows the active window, the number of lines loaded and the time of the oldest one.
6. **Given** lines that declare a warning or error level (a level token before the message, or a JSON/logfmt level field), **Then** they take the warning/error color; a line that only mentions such a word in its message is left as it is, and the text of a line is never altered.
7. **Given** a non-empty log buffer, **When** the operator saves it, **Then** a file named after the namespace, the object and the time is created in the current directory, holding the lines as displayed without color codes, and the status line shows its path; a write failure is reported as such and an existing file is never overwritten.

---

### User Story 20 - Copy palette (Priority: P2) *(owner request 2026-12-03)*

An operator pastes what the tool shows into tickets, chat and terminals all
day: a pod name, an object's YAML, the kubectl command that reproduces the
view, a table of rows, a stretch of logs. One palette (`Y`) puts any of them
on the system clipboard — exactly as displayed, over the terminal itself, so
it also works through SSH.

**Why this priority**: The only way out of the interface was to turn the mouse
off and select by hand, which cuts columns and drags borders along. Getting
data out is a daily gesture, not a corner case.

**Independent Test**: On a filtered, sorted list with two marked rows, open the
copy palette and copy the table as Markdown: the clipboard holds exactly those
two rows with the visible columns in their order. On a Secret, copy its YAML:
the clipboard holds the masked value.

**Acceptance Scenarios**:

1. **Given** a list (drilled or not) with a selected row, **When** the operator opens the copy palette, **Then** it offers the selection's name, its `namespace/name`, its YAML and the equivalent `kubectl` command, with context and namespace spelled out.
2. **Given** any table (main list, usage, sizing, containers, Helm releases, events), **When** the operator copies it as Markdown, CSV or TSV, **Then** the clipboard holds the visible columns in their order with the current filter and sort applied, without styling — and only the marked rows when some are marked.
3. **Given** a content view (YAML, describe, logs, diff, Helm values, analysis views), **When** the operator copies its content, **Then** the clipboard holds the whole content, not only the lines on screen; for logs it is the buffer, and the matching `kubectl logs` command is offered.
4. **Given** a Secret, **When** anything is copied from a screen where its values are masked, **Then** the clipboard holds the masked values; the values leave only after an explicit reveal on that screen.
5. **Given** a payload larger than the configured clipboard limit, **When** the operator copies it, **Then** nothing is sent and the tool says how large it is and what the limit is — it never sends a truncated copy.
6. **Given** a successful copy, **Then** the status line says what was copied and how much, and no confirmation was asked (copying changes nothing in the cluster).

---

### Edge Cases

- What happens when the cluster is unreachable or the connection drops mid-session? Clear connection status; recover/reconnect without crashing.
- How does the client handle a namespace or cluster with thousands of resources? Lists and topology stay responsive (virtualized/grouped), never freezing.
- What happens when the operator's credentials expire during a session? Surface an auth error; allow re-auth or context switch without losing the session.
- How does the client behave in a terminal without mouse events or a small window? Keyboard access stays complete; layout degrades gracefully.
- How do visuals behave without color/rich rendering, or when a metrics source is unavailable? Fall back to readable text; show an explicit "unavailable" state, never an empty/misleading chart.
- What happens when saved customizations are missing/corrupted/outdated? Start on defaults; never fail to launch.
- How is completeness of the events timeline handled given cluster event retention? Indicate the visible window; do not imply events beyond retention.
- What if the operator lacks read permission on a resource type? Show it as inaccessible with a clear message, without erroring the whole app.
- What happens when a bulk action succeeds on some marked targets and fails on others? Each failure is reported per target; the operator is never shown a blanket success.
- What happens when marked workloads disagree on the value a bulk prompt would pre-fill (e.g. replicas)? The prompt starts empty rather than suggesting a misleading value.
- What happens when the OS cannot open a browser (headless/SSH session)? The Datadog URL is shown so the operator can copy it; the failure is explicit.
- What happens in vim mode to the keys vim motions displace (e.g. 'l' = logs)? Each displaced action keeps an explicit, help-listed alternative — no capability is lost in either keymap. Logs move to `L`, the events kind picker to `K`.
- What happens to a lone `g` in vim mode? It waits one second for the second `g`. Any other key cancels it and does its own job; a `g` typed in a field is text and never counts as half a chord.
- What do `h` and `l` do where there is a left and a right (logs, column chooser)? They scroll or reorder there, and `Esc`/`Enter` remain the way back and the way in.
- What does `l` do on a confirmation modal in vim mode? Nothing: only `Enter` confirms a mutation.
- What happens on the topology heatmap when a node's pressure cannot be computed (no metrics)? The node is shown with its requests-based state and an explicit "usage unavailable" — never an estimated color.
- What happens when the previous instance is asked for and the pod's status cannot tell whether one exists (no container named on a multi-container pod, pod read denied)? The log request is made anyway and the API's own answer — logs or error — is shown; the tool claims nothing about the instance.
- What happens when a time window or a previous instance holds more lines than the buffer? Only the most recent lines are loaded, and the header gives the time of the oldest one, so the operator sees how far back the view really goes; when live lines later push older ones out of the buffer, the header says that the oldest were dropped. The window is never presented as complete when it is not.
- What happens when a log line was already colored by the application? It is displayed as it came; the tool adds no color of its own on top.
- What happens when the terminal ignores clipboard sequences, or caps them below the tool's limit? The tool cannot know (the terminal does not answer); the documentation says which terminal setting allows it, and the limit is configurable. A payload over the limit is refused whole, never truncated.
- What happens when marked rows are hidden by the current filter? A table export follows what is visible: with no marked row on screen, the visible rows are exported.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: The client MUST connect to a Kubernetes cluster using the operator's existing standard credentials/configuration, and MUST NOT require a separate credential store.
- **FR-002**: The client MUST dynamically discover all resource types exposed by the cluster's API — including Custom Resources (CRDs), not only built-in types — and MUST allow the operator to switch between any discovered type.
- **FR-003**: The client MUST allow the operator to change the active namespace and the active cluster context from within the interface. Exactly one cluster context is active at a time, with fast switching; it does not display multiple clusters simultaneously.
- **FR-004**: The client MUST display the detailed state of a selected resource, including status, metadata, and related events.
- **FR-005**: The client MUST stream a pod/container's logs live, with the ability to pause, scroll, and filter. Long lines can be wrapped or scrolled sideways; the operator can insert a visible separator into the stream (to mark "before/after my action") and clear the visible buffer without stopping the stream.
- **FR-006**: The client MUST refresh displayed data on a periodic interval without a manual full refresh; the interval MUST be configurable and default to approximately 5 seconds.
- **FR-007**: Users MUST be able to filter/search within any resource list and the events timeline by typing. The query matches the row's identity plus every VISIBLE column's displayed value; a space between terms means AND. Deliberate exception: the events timeline matches object identity only, so a name query is not drowned by event reasons (e.g. "back" ≠ every BackOff).
- **FR-008**: The client MUST be fully operable using only the keyboard, with no function reachable exclusively by mouse.
- **FR-009**: Keyboard shortcuts MUST follow common, widely recognized conventions and avoid exotic or hard-to-reach combinations.
- **FR-010**: The client MUST provide a discoverable, context-aware help overlay listing all shortcuts active in the current view.
- **FR-011**: The client MUST support mouse interaction: clicking to select, clicking to activate on-screen controls/navigation, and wheel scrolling.
- **FR-012** *(v3, 2026-07-24 — supersedes the read-only rule)*: The client provides administration actions (edit YAML, scale, rolling restart, delete, cordon/uncordon, suspend/resume/trigger CronJobs, port-forward, shell-into-pod, Helm rollback/uninstall). EVERY mutating action MUST be preceded by an explicit confirmation step — a confirmation modal or a value prompt — and MUST never run from a single keypress. Mutations run strictly under the operator's own RBAC and their outcome (success or error) MUST be reported explicitly. The edit action applies only the operator's changes (a merge of original→edited), never a whole-object replacement — concurrent changes to other fields survive, and churn during the editing session does not spuriously fail the save. Bulk variants of admin actions over marked rows follow FR-037.
- **FR-013**: The client MUST provide a topology view showing which pods are scheduled on which nodes, allowing selection from node→pods and pod→node, and visually distinguishing nodes under resource pressure. *(vNext rework, 2026-09-04)*: the view MUST open on a pressure-colored overview (heatmap/grid) of all nodes with each node collapsed to its header + capacity gauges; the selected node expands to its pods; observed usage from the metrics source is displayed next to reserved requests and degrades to an explicit "unavailable" (FR-021) — and the view MUST stay readable and interactive at 100+ nodes (SC-005).
- **FR-014**: The client MUST provide an events timeline: cluster events ordered in time, filterable by namespace/resource/severity, scopable to a selected resource, with warning/error events visually distinguished, and it MUST indicate the visible window rather than implying completeness beyond event retention. The operator can cycle the visible time window (5m/15m/1h/6h/24h/all, default all); changing it filters the events AND rescales the axis, with per-window counts visible so the change is provable on a busy cluster. Pods that were OOM-killed carry their last-termination reason on the timeline, taken verbatim from the API.
- **FR-015**: The client MUST mask sensitive values (e.g. secret contents) by default and reveal them only on explicit operator request; revealing requires no authorization beyond the operator's existing cluster access, and the client MUST NOT gate or audit the reveal action.
- **FR-016**: The client MUST show the current connection status and handle unreachable clusters, dropped connections, and expired credentials without crashing.
- **FR-017**: The client MUST remain responsive when browsing namespaces, resource types, topology, or timelines containing large numbers of items.
- **FR-018**: The client MUST operate strictly within the permissions granted to the operator's credentials and MUST NOT attempt to elevate privileges. RBAC denials on admin actions are surfaced explicitly (the access view shows the granted verbs).
- **FR-019**: The client MUST present visual representations of quantitative cluster data, including resource-usage gauges/bars (CPU/memory vs requests/limits) and time-series trend charts for workloads and nodes, to support debugging. Trend charts source their history from Prometheus (or an equivalent metrics backend) and display a rolling **last-1-hour** window; when no such source is available, trend charts show an explicit "unavailable" state (per FR-021).
- **FR-020**: The client MUST convey resource health/status with color coding AND a non-color fallback (symbol or label).
- **FR-021**: Visual elements MUST accurately reflect underlying data and MUST clearly indicate when the data source is unavailable or stale, rather than rendering an empty or misleading visual.
- **FR-022**: When the terminal lacks color or rich-rendering capability, the client MUST degrade gracefully and keep the same information available in readable text.
- **FR-023**: The client MUST provide advisory app sizing recommendations derived from observed usage versus configured requests/limits (flagging over-provisioned and under-provisioned / at-risk workloads). Recommendations MUST be based only on real observed data, MUST display the data behind them, MUST NOT be shown when data is insufficient (no fabricated figures), and are advisory only (never applied automatically).
- **FR-024**: Users MUST be able to customize resource views (which columns/fields are shown, their order, default sort and filter). Sorting on a health-style column (e.g. READY) breaks ties by size, so among equally-healthy rows the biggest workloads surface first.
- **FR-025**: The client MUST persist view customizations across sessions and restore them on the next launch, MUST allow saving/switching named views and resetting to defaults, and MUST tolerate missing/invalid/outdated customizations by falling back to defaults without failing to start. The configuration file MUST be hand-editable: external changes are applied while the client runs (refresh-tick cadence, no restart), and a file that does not parse keeps the current in-memory settings rather than resetting anything (clarification 2026-08-21).
- **FR-026**: The client MUST let the operator navigate object relationships (ownership and routing) — e.g. Deployment→ReplicaSet→Pods, Service→Endpoints→Pods, Ingress→Service — up and down the graph, and MUST make a broken link (e.g. a Service with zero endpoints) visible. Drill semantics: one gesture walks DOWN exactly one level of the chain (workload/Service → Pods, CronJob → Jobs, Node → Pods, Namespace → its resources, Ingress → backend Services) and "back" pops exactly one level. A drilled level MUST offer the parent's admin actions alongside the selection's — including when the child level is empty — and an empty child level MUST explain why it is empty (unmatched filter, legitimately-empty relationship such as a CronJob between runs, or a possibly broken link) rather than showing a bare table.
- **FR-027**: The client MUST surface workload failure diagnostics: per-container restart counts, last termination reason (including OOMKilled and exit codes), and evicted pods with their eviction reason, with failure states visually distinguished.
- **FR-028**: The client MUST provide a scheduling & capacity view showing the reason each Pending/unschedulable pod cannot be scheduled, and per-node bin-packing (allocatable vs requested vs used, with remaining headroom); "used" is sourced from Prometheus and degrades to "unavailable" when Prometheus is not reachable.
- **FR-029**: The client MUST provide a Helm release overview: installed releases (name, namespace, chart, version, current revision, status) and per-release revision history, flagging failed/pending/stuck releases. *(v3)* Rollback and uninstall are available under the FR-012 confirmation contract; install and upgrade remain out of scope. *(v3.6)* The release detail MUST expose what Helm stores per revision: each resource's own rendered manifest, per-revision chart/app versions, the release NOTES, and the hooks with their last run; each rendered resource's LIVE cluster state is reachable on demand, with fetch errors shown explicitly, never faked.
- **FR-030**: The client MUST provide an advisory compliance/posture overview flagging common issues (missing requests/limits, privileged containers, running as root, missing liveness/readiness probes, images pinned to `latest`, namespaces without a NetworkPolicy, TLS secrets near/after expiry). Findings MUST be derived only from observed configuration, MUST reference the concrete object/field, MUST NOT fabricate data, and are advisory only (never enforced automatically).
- **FR-031**: The client MUST provide a per-pod connectivity view listing the NetworkPolicies that select it and the ingress/egress they allow, and MUST indicate when a pod is unrestricted by any policy.
- **FR-032**: The client MUST provide an access (RBAC) view summarizing what the operator's credentials can do (read AND write verbs, read verbs listed first), and MUST mark inaccessible resource types with the reason rather than erroring the application.
- **FR-033**: The client MUST provide a diff between an object's live state and its last-applied configuration (when available), stating when no baseline exists. The diff view itself offers no apply affordance; changes go through the edit action (FR-012 v3).
- **FR-034**: The client MUST be able to tail logs merged across all pods of a selected workload in chronological order (in addition to single-pod logs per FR-005).
- **FR-035**: The client MUST provide a "top consumers" view (top pods/nodes by CPU/memory), sourced from Prometheus; when Prometheus is not reachable, it shows an explicit "unavailable" state.
- **FR-036**: The interface MUST be approachable by a general technical audience, not only Kubernetes experts: prefer graphical representations (charts, gauges, timelines, color) over raw text wherever they aid comprehension, keep every capability discoverable from the interface itself (visible menus/selectors, contextual shortcut help), and avoid jargon-only output. Prior kubectl/k9s experience MUST NOT be required to perform the core overview tasks.
- **FR-037** *(v3.11, owner request 2026-08-27)*: The operator MUST be able to mark several rows and act on them at once. Marks scope the analysis views, and marked workloads get bulk admin actions (delete, rolling restart, scale) in the actions palette under the FR-012 contract: at most one value prompt for the whole batch — pre-filled only when every target already agrees on the value, otherwise empty — then ONE confirmation step naming every target, then one API call per object. Partial failures MUST be reported per target (never a blanket success), and a fully successful bulk action consumes the marks.
- **FR-038** *(owner request 2026-09-04; `--vim` flag, `vim: true` in the config file)*: The client MUST offer a full vim keymap — hjkl navigation (including l = open/right and h = back), gg/G top/bottom, half- and full-page motions — active ONLY when the tool is launched with a dedicated option; without it, the default bindings are exactly unchanged. Every action displaced by a vim motion keeps an explicit alternative in vim mode (no capability lost in either keymap), the help overlay always reflects the ACTIVE keymap (FR-010), and every binding in both keymaps carries help text. Using vim as the external editor for the edit flow MUST work (suspend/resume of the interface). The motions MUST apply to every navigable surface (lists, tables, content views, logs, and a picker's list where they do not break typing); in every typing mode the vim letters MUST remain text, and no vim key may confirm a mutation (FR-012).
- **FR-039** *(vNext, owner request 2026-09-04)*: The client MUST provide a deep-link to the operator's external log platform (Datadog): a shortcut and an actions-palette entry that open the OS browser on the platform's log view scoped to the current selection (pod, or workload/namespace level). The destination site and the query template MUST be configurable in the config file (sensible defaults provided). The tool only hands a URL to the browser — it MUST NOT send any data to the platform or proxy its content. When no valid link can be built (unset config, unresolvable selection), the client states it explicitly and never opens a guessed URL.
- **FR-041** *(owner request 2026-12-03)*: The client MUST offer a copy palette (one key, `Y`, from every view; same modal as the views and actions palettes) that puts on the system clipboard, through the terminal's own clipboard channel so that it works over SSH: (a) for a selected row, its name, its `namespace/name`, its YAML and the equivalent `kubectl` command with context and namespace always explicit; (b) the table on screen — main list and the usage, sizing, containers, Helm-release and event tables — as Markdown, CSV or TSV, with the visible columns in their order, the current filter and sort applied, only the marked rows when marks are on screen, and no styling; (c) for a content view, its full content rather than the visible window — for logs the buffer, plus the matching `kubectl logs` command. What is copied is what is displayed: Secret values leave masked unless revealed on that screen (FR-015). A payload over the clipboard size limit (configurable) is refused with its size and never truncated. Copying is not a mutation and asks no confirmation; the status line confirms what was copied and how much.
- **FR-042** *(owner batch 2026-12-03, extends FR-005 and FR-034)*: From the logs view the operator MUST be able to (a) read the logs of the PREVIOUS terminated instance of the container, with an explicit state when there is none and a header that says which instance is shown; in a merged workload view each pod answers for itself and the pods without a previous instance are named; (b) show or hide the API's timestamp of each line without reloading the stream; (c) restrict the stream to a time window (5m / 15m / 1h / all), which reloads it from that point, the header showing the active window and how far back the loaded lines go; (d) see the lines that DECLARE a warning or error level in the corresponding color — detection reads only a level token ahead of the message or a JSON/logfmt level field, never the message itself, never alters the text, and leaves lines readable without color; (e) save the buffer as displayed, without color codes, to a file named after the namespace, the object and the time in the current directory, with the path shown and any write failure reported explicitly. Wrap, sideways scroll, separators, clear, pause and search keep working on all of it.
- **FR-047** *(owner batch 2026-12-03)*: The list of a custom resource MUST show the printer columns its CustomResourceDefinition declares for the served version, as `kubectl get` does: priority 0 columns by default, priority > 0 columns (kubectl's `-o wide`) available in the column chooser. `date` columns render as an age and sort by the real instant, `integer` and `number` columns sort by value, every cell is filterable like any visible cell, and a value absent from an object renders as an explicit "-" (FR-021). The definition is read once per type and per cluster connection, never per row or per frame. When it cannot be read (forbidden, aggregated API without a CRD) or declares no column, the list keeps the generic columns. Built-in kinds that only had the generic columns (StatefulSet, DaemonSet, ReplicaSet, PodDisruptionBudget, ServiceAccount, StorageClass, NetworkPolicy, EndpointSlice, Event, RoleBinding and ClusterRoleBinding, IngressClass, PriorityClass) get the columns of `kubectl get -o wide`; whatever kubectl does not print by default stays off until chosen. Saved view prefs keep their semantics (FR-025): columns new to a type appear next to a saved arrangement, and custom label and field columns keep working beside them.

- **FR-048**: The operator MUST be able to declare, by glob on the kube context name, which contexts are **protected** and which are **read-only**, and to start a whole session read-only with a launch flag. Both lists are optional; without them nothing changes. (a) A protected context MUST be distinguishable at all times in the header by a treatment that does not rely on color, without adding a header line. Every confirmation modal and value prompt names the context. Destructive actions — delete, bulk delete, Helm uninstall, scale to 0 — MUST require typing the target's name, or the number of targets for a bulk action, before the confirmation is accepted; other mutations keep the FR-012 confirmation. (b) In read-only, every mutating action MUST be refused before any call to the cluster, with a message naming the reason (the flag or the matching glob); the actions palette keeps listing them, marked unavailable. Port-forward stays available (the cluster is not modified); shell is refused (it can modify anything from inside). (c) Every admin action MUST be classified as read, mutating or destructive; an unclassified action is handled as destructive and refused in read-only, and the classification is test-enforced so a new action cannot ship without one. A malformed glob matches every context: a typo fails towards more protection.

### Key Entities *(include if feature involves data)*

- **Cluster Context**: A named connection to a cluster (cluster + identity). One is active at a time; the operator can switch.
- **Namespace**: A logical partition scoping most resources; the operator selects an active one.
- **Resource**: Any Kubernetes object the operator inspects (built-in or CRD), with type, name, status, metadata, and events.
- **Node**: A cluster machine hosting pods; carries usage/pressure state and a set of scheduled pods (topology).
- **Event**: A time-stamped cluster event with type/severity, involved object, reason, and message (timeline).
- **Metric Series**: Time-ordered observed usage (CPU/memory) for a workload or node, used for charts and sizing.
- **Sizing Recommendation**: An advisory assessment (over/under-provisioned/ok) for a workload, derived from Metric Series vs requests/limits, with the supporting data and a confidence/insufficient-data state.
- **Shortcut**: A keyboard binding scoped to a view, listed in the help overlay.
- **Saved View**: A named, persisted list arrangement (columns/order/sort/filter) the operator can restore, switch to, or reset.
- **Helm Release**: A deployed Helm release with name, namespace, chart, chart/app version, current revision, status (deployed/failed/pending/superseded), and a revision history.
- **Dependency Edge**: A relationship between two objects — owns (owner→owned), routes-to (Service→Endpoints/Pods, Ingress→Service), or selects (policy→pod) — used to build the ownership/connectivity graphs.
- **Posture Finding**: An advisory assessment against a best-practice rule, with rule id, severity, a reference to the concrete object/field, and an advisory message. Never fabricated; never enforced automatically.
- **Scheduling Reason**: For a Pending/unschedulable pod, the reason it cannot be scheduled (e.g. insufficient cpu/memory), surfaced in the scheduling & capacity view.
- **Mark**: A transient per-row selection the operator toggles; the set of marked objects scopes analysis views and is the target of bulk admin actions (FR-037). Marks are consumed by a fully successful bulk action.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: An operator can locate a specific pod in a known namespace and open its details in under 15 seconds from launch.
- **SC-002**: An operator can view a pod's live logs within 3 interactions of the main view.
- **SC-003**: Every destination reachable by keyboard is also reachable by mouse and vice versa (100% parity).
- **SC-004**: A new operator familiar with terminal tools can perform the core overview tasks (browse, inspect, view usage) relying only on in-app help — 90% task completion on first attempt in usability testing.
- **SC-005**: Resource lists and the topology view remain interactive (no perceptible freeze) with at least 5,000 pods across at least 100 nodes.
- **SC-006** *(v3)*: The client performs zero UNCONFIRMED mutating API operations: every mutation is preceded by an explicit confirmation or value prompt — verifiable by test harness (a mutation without its confirmation step is a defect).
- **SC-007**: The client recovers from a dropped cluster connection and resumes without a restart in at least 95% of transient-disconnection cases.
- **SC-008**: Sensitive values are masked by default in 100% of views that display them.
- **SC-009**: An operator can identify an over-utilized or unhealthy workload/node from its visual indicators without reading raw numbers — ≥90% correct identification in usability testing.
- **SC-010**: Every visual element has a readable textual equivalent, so 100% of visually conveyed information remains accessible in a no-color / no-rich-rendering terminal.
- **SC-011**: An operator can determine which node hosts a given pod (and the pods on a given node) via the topology view in under 10 seconds.
- **SC-012**: The events timeline presents events in correct time order and can be scoped to a single resource in ≤ 2 interactions.
- **SC-013**: Sizing recommendations are shown only when backed by observed data; in 100% of insufficient-data cases the tool states no recommendation rather than showing a figure.
- **SC-014**: An operator can customize a resource list and have it restored after relaunch in 100% of cases, and reset it to defaults in a single action; a corrupted customization never prevents startup.
- **SC-015**: From a Service with no ready backends, an operator can identify the missing endpoints/pods via the dependency graph in under 20 seconds.
- **SC-016**: For a crashlooping pod, the last container termination reason (e.g. OOMKilled) is visible within 2 interactions of selecting it.
- **SC-017**: For a Helm-managed workload, its release status and current revision are discoverable in ≤ 2 interactions, and Helm rollback/uninstall always go through the FR-012 confirmation step (install/upgrade are not offered).
- **SC-018**: 100% of posture findings reference a concrete object/field; none are fabricated, and none are shown when the underlying configuration cannot be observed.
- **SC-019**: For a Pending pod, its scheduling reason is visible in the scheduling view within 2 interactions.
- **SC-020** *(v3.11)*: A bulk action over N marked workloads asks for exactly ONE confirmation naming all N targets, issues no unconfirmed call, and in 100% of partial-failure cases reports each failed target individually.
- **SC-021** *(v3.5)*: From any workload list, the operator reaches the workload's pods in one interaction and returns to the exact previous level in one interaction.
- **SC-022** *(FR-038)*: With the vim option, 100% of the capabilities reachable in the default keymap remain reachable, and every binding of the active keymap appears in the help overlay; without the option, the default keymap is byte-for-byte unchanged (regression-tested).
- **SC-023** *(vNext)*: On a 100+ node cluster, the topology overview fits the screen without scrolling through pod walls, and the operator reaches any node's pod detail in ≤ 2 interactions with no perceptible freeze (SC-005 scale).
- **SC-024** *(vNext)*: From a selected pod, the operator reaches the correctly-scoped external log view in 1 interaction; in 100% of unconfigured/unresolvable cases the tool states why instead of opening a wrong URL; the tool itself performs zero network calls to the log platform.
- **SC-030**: From any view the operator puts the selection's name, YAML, kubectl command or the table on screen on the clipboard through one palette, without leaving the view; a table export matches the visible rows and columns exactly (filter, sort, marks); in 100% of cases a masked Secret value is absent from the clipboard payload; a payload over the limit sends nothing rather than a truncated copy.
- **SC-031** *(owner batch 2026-12-03)*: From the logs of a restarted container, the operator reads what the previous instance printed in 1 interaction; in 100% of cases where no previous instance exists the view says so and shows no line of the running instance; toggling timestamps never reloads the stream; 0 lines are colored for a level word that appears only inside their message; a saved file contains 0 terminal color codes and never replaces an existing file.
- **SC-036**: For a custom resource whose CRD declares printer columns, 100% of its priority 0 columns are visible in the list with no configuration, for exactly one CRD read per type and per cluster connection; in 100% of the cases where the CRD cannot be read, the objects are still listed with the generic columns; a list of 5,000 custom objects still sorts and filters with no perceptible delay (SC-005 scale).

- **SC-038**: On a protected context, 100% of destructive actions require the typed name (or count) before any call; in read-only, 100% of mutating actions are refused with zero calls to the cluster and a stated reason; an admin action without a class fails the test suite. With neither list set and no flag, every confirmation flow is unchanged.

## Assumptions

- The audience is broader than SRE/platform experts: the tool targets a general technical audience (developers, support, anyone operating around the cluster). The interface therefore prioritizes **graphical, self-explanatory presentation** — visual cues, charts, discoverable menus and contextual help — over terse expert-only output; knowing kubectl/k9s must not be a prerequisite.
- The client reuses the operator's existing Kubernetes credentials and configuration and inherits the operator's permissions — it never elevates privileges (consistent with the constitution's least-privilege principle).
- *(v3, updated 2026-09-04)* The tool administers the cluster directly; shell-into-pod shipped in v3.4, so node drain is the single remaining out-of-scope action (still done via kubectl when needed — a future spec change, not a patch).
- Multi-context support relies on contexts already present in the operator's configuration; the client does not create or manage credentials.
- The primary environment is a standard terminal emulator supporting mouse reporting; graceful degradation is expected where it does not.
- Localization is out of scope for the first version; the interface default language is English.
- The interface must render rich visual elements (charts, gauges, topology, color) in a terminal; this constrains the choice of the underlying interface toolkit (deferred to planning) which MUST support these visuals while preserving full keyboard operability and graceful degradation.
- **Prometheus (or an equivalent) is the single metrics source** for all usage data — instantaneous gauges, per-node "used", top consumers, and the rolling **last-1-hour** trend charts (and later, sizing recommendations). metrics-server is not required. The events timeline depends on cluster event retention. When Prometheus is unreachable or event retention is limited, the tool shows an explicit "unavailable" / limited-window state rather than blocking or fabricating data.
- View customizations are per-operator, stored locally with the operator's other client settings; team-wide shared views are out of scope for the first version.
- No client-side audit trail is kept; mutations are attributable server-side via the API audit log and the "idz-k8s" field manager.
- Workloads are deployed via Helm charts; the tool reads Helm release state (releases, revisions, history, status) and *(v3)* can roll back or uninstall a release behind an explicit confirmation. Install/upgrade stay in the deployment pipeline.
- Ownership, routing, and connectivity graphs are derived from live API objects; relations that depend on annotations (e.g. the diff's last-applied configuration) are shown as unavailable when the annotation is absent.
- Posture rules cover a common baseline (requests/limits, privileged, run-as-root, probes, `latest` image, NetworkPolicy presence, TLS expiry); the specific rule set can grow later and is intentionally advisory, not enforced.
- *(vNext)* The external log platform is Datadog on the EU site (`datadoghq.eu`) by default; the deep-link is a plain URL opened by the OS browser — the operator's existing Datadog session handles authentication, and the tool holds no Datadog credentials. The code-cleanup and feature-consistency audits requested on 2026-09-04 are engineering tasks (see tasks.md), not product requirements.
- **v1 scope**: the first version delivers the P1 and P2 user stories (US1 inspection, US2 graphical debug views, US3 keyboard, US4 topology, US5 events timeline, US7 mouse, US9 dependency graph, US10 failure diagnostics, US11 scheduling & capacity, US12 Helm overview). The P3 stories — US6 sizing recommendations, US8 customizable views, US13 posture, US14 connectivity/NetworkPolicy, US15 access/RBAC view, US16 drift diff — are deferred to a later version (backlog), along with their FRs (FR-023, FR-024/FR-025, FR-030, FR-031, FR-032, FR-033) and success criteria (SC-013, SC-014, SC-018).
- **v3 (owner decision, 2026-07-24)**: the administration mode is IN — not as an opt-in flag but as the product itself (see the 2026-07-24 clarification). Every mutating action carries a mandatory confirmation step and is bounded by the operator's RBAC; exec-into-pod shipped in v3.4 and only node drain remains deferred. The former enforcement tests (zero-mutating-verb sweep, Helm mutating-action grep) are replaced by admin-operation tests plus the UI confirmation-gate tests.
