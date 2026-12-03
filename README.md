# idz-k8s — Kubernetes overview & admin TUI

`idz-k8s` is a terminal UI to **observe, debug and administer** a Kubernetes
cluster. It offers a graphical, discoverable overview — usage gauges and trend
charts, a pods↔nodes topology with bin-packing, an events timeline, workload
failure diagnostics, dependency navigation, a Helm release inspector — plus
the day-to-day admin actions (`a` on any selection): edit YAML in `$EDITOR`,
scale, rolling restart, delete, cordon/uncordon, suspend/resume CronJobs,
port-forward, Helm rollback/uninstall. **Every mutating action asks for an
explicit confirmation before touching the cluster** and runs under your own
RBAC — nothing ever mutates from a single keypress.

It targets a general technical audience: everything is discoverable from the
interface itself (visible menus, contextual shortcut help, clickable
controls) — prior kubectl/k9s experience is not required.

## Install

### Homebrew (recommended)

```bash
brew tap ladec-iadvize/idz-k8s https://github.com/ladec-iadvize/idz-k8s
brew trust ladec-iadvize/idz-k8s   # recent Homebrew requires trusting third-party taps
brew install idz-k8s
```

Update to the latest release:

```bash
brew update && brew upgrade idz-k8s
```

### Prebuilt binaries

Prebuilt binaries for Linux/macOS (amd64/arm64) are attached to every
[release](https://github.com/ladec-iadvize/idz-k8s/releases) — download,
untar, run. Or build from source:

### Expired AWS SSO credentials

If the cluster rejects your credentials at startup (typically the day's AWS
SSO session has expired), idz-k8s runs the right login command **for you** —
derived from the kubeconfig's exec plugin and your AWS config (e.g.
`aws sso login --sso-session iAdvizeSSO`) — waits for the browser flow, then
starts normally. No more empty screens.

- override the command: `--login-cmd '…'` or `loginCommand:` in the config file
- disable entirely: `--no-login`
- a network failure (VPN down) never triggers a login — only credential
  errors do

## Build & run

Requires Go 1.26+ and a kubeconfig with read access.

```bash
go build -o idz-k8s ./cmd/idz-k8s
./idz-k8s                      # current kubeconfig context, all namespaces
./idz-k8s -n team-a            # start on one namespace
./idz-k8s --context prod-eks   # start on a specific context
```

Flags: `--kubeconfig`, `--context`, `-n/--namespace`, `--config`,
`--prometheus-url`, `--refresh` (seconds), `--theme` (auto/dark/light —
`auto` follows the terminal background; also persistable as `theme:` in the
config file), `--vim` (vim keymap, see [Interaction](#interaction); also
`vim: true` in the config file), `--no-mouse`, `--no-color`, `--read-only`
(refuse every mutating action for the session — see [Protected and read-only contexts](#protected-and-read-only-contexts)),
`--version`, and `--kikoo` (you will know it when you see it 💚).

## Views

| Key | View |
|-----|------|
| (list) | Browse any resource type — built-ins and CRDs — with READY/STATUS/AGE; default columns mirror **`kubectl get -o wide`** per type (pods add IP/NODE, deployments UP-TO-DATE/AVAILABLE, services CLUSTER-IP/PORT(S), nodes ROLES/VERSION/INTERNAL-IP, daemonsets DESIRED/CURRENT/NODE SELECTOR, PDBs ALLOWED DISRUPTIONS, storage classes PROVISIONER, Karpenter nodeclaims DRIFTED with its reason…). **Custom resources list with the printer columns of their CRD**, like `kubectl get`: SYNC STATUS and HEALTH STATUS for Argo CD Applications, READY for cert-manager Certificates, NODECLASS/NODES for Karpenter NodePools; a CRD that cannot be read (RBAC) keeps NAME/STATUS/AGE. Extra columns — live pod usage (CPU/MEM + `%R` of request), karpenter INSTANCE/NODEPOOL, IMAGES, SELECTOR… — are one `Space` away in the `C` chooser |
| `Enter` | Drill down: a workload/Service opens **its pods**, a node opens **the pods it hosts**; a pod opens its YAML |
| `y` / `d` | YAML view / describe (conditions + the object's events, messages in full; Services show their backends). Secret values are **masked**; `x` on a Secret's detail reveals/hides them |
| `l` | Live logs — on a workload: **merged logs of all its pods**, color-coded per pod; in the containers view: that container's logs |
| in logs: `w` / `←` `→` / `ctrl+l` / `M` | `w` folds long lines onto the next line (wrap); `←`/`→` shift the view sideways 20 columns at a time when wrapping is off; **`ctrl+l` clears what is buffered** (the stream keeps running); **`M` inserts a timestamped separator** — mark the stream, trigger something, read only what came after. `Space` pauses the follow, `End` resumes at the tail |
| in logs: `p` / `t` / `T` / `ctrl+s` | **`p` shows the previous instance** of the container — what it printed before it died (`kubectl logs --previous`), with why and when it ended; a pod that never restarted says "no previous instance", and on a workload each pod answers for itself. **`t` cycles a time window** (5m / 15m / 1h / all) and reloads the stream from there. **`T` shows the timestamps** (the API's, in local time) without reloading anything. **`ctrl+s` saves the buffer** as displayed, without colors, to `<namespace>_<object>_<time>.log` in the current directory. Lines that declare a warning or error level are colored. The line above the logs shows the instance, the window, the timestamps (three clickable chips), how many lines are loaded and since when |
| `D` | **Open the selection's logs in Datadog** (browser): a pod → that pod; a Deployment/StatefulSet/DaemonSet/Job/CronJob → all its pods; a namespace → the whole namespace. Also in the `a` palette (`datadog`, and `datadog-parent` inside a drilled list). idz-k8s only builds the URL — it never calls Datadog; your browser session does the login. No browser (SSH)? The URL is shown to copy |
| `Y` | **Copy palette**: puts on the clipboard what the screen shows — the selection's name, `namespace/name`, YAML and the equivalent `kubectl` command (context and namespace spelled out); the table as **Markdown, CSV or TSV** (visible columns, current filter and sort, only the marked rows when some are marked); on a content view (YAML, describe, logs, diff, Helm values, analysis views) the **whole content**, not just the window — for logs, the buffer and the matching `kubectl logs`. Works over SSH (OSC 52). Secret values are copied masked unless revealed with `x` on that screen. The status line says what was copied and how much; a copy too large for the terminal is refused, never truncated |
| `a` | **Actions palette** (admin): the actions the selection supports — scale, rolling restart, port-forward, **shell into the pod** (bash, sh fallback), cordon/uncordon, suspend/resume, **trigger a CronJob now**, edit, delete; Helm releases get rollback/uninstall. Mark several rows with `Space` and the palette adds **bulk actions** on the whole marked set — scale to one replica count, rolling restart, cordon/uncordon, suspend/resume, delete. Every mutation asks for confirmation (`Enter` confirm · `Esc` cancel) and the modal names the context. On a **protected context** the destructive ones ask you to type the target's name; on a **read-only** one the mutating actions stay listed, marked unavailable with the reason |
| `e` | Edit the selection's YAML in `$KUBE_EDITOR`/`$EDITOR`. **Save, then close the file/tab** — the edit is applied when the editor releases it, as a patch of what you changed (concurrent changes to other fields survive). GUI editors get `--wait` added automatically; an unchanged file sends nothing |
| `> topology` | Topology: a **heat grid of every node** (one cell per node, shaded and colored by pressure: `░` `▒` `▓` `█`, `!` for a node condition, `✗` for NotReady) above the node list. Each node is one row with its **reserved and observed** CPU/RAM gauges; the selected node expands to its capacity (free room included) and its pods, biggest first, with request and observed usage per pod. `↑`/`↓` or a click on a cell select a node, `Enter` opens its pods, `s`/`S` or a click on a column title sort (hottest first by default), `w` keeps the nodes under pressure, `/` finds a node or the node that runs a pod. Usage comes from Prometheus and reads "unavailable" without it; the heat then counts reserved requests only. A node whose pods are not all sampled shows its usage as a lower bound (`≥`) |
| `> events` | Events **timeline**: a time axis per object, warnings highlighted (`w` = warnings only, `k` = kind filter, **`t` = time scale**: 5m/15m/1h/6h/24h/all — zoom in to separate a burst, out to see the whole retention); the header shows the **event and object counts** for the current scale; lanes take at most a third of the height so the detail list stays usable; **an OOMKilled pod is flagged on its event row** and the selected event names why that pod last stopped; the selected event's message shows in full below the list, `Enter` opens the referenced object |
| `> failures` | Failure diagnostics **grouped by failure type** (CrashLoopBackOff, OOMKilled, evictions, restarts, unschedulable — with the scheduler's reason), error groups first; `↑`/`↓` select, `Enter` opens the pod, `w` errors only |
| `> usage` | Usage (from the pods or deployments list): **CPU and memory side by side** — values, gauges relative to the top consumer; per-deployment rows aggregate their pods; sortable/filterable like every table |
| `> connectivity` | Connectivity: which NetworkPolicies select a pod (or a workload's template) and the allowed ingress/egress peers/ports — explicit **unrestricted** and **default-deny** states |
| `> access` | Access (RBAC): the API server's own answer on what your credentials can do (read and write verbs), plus the discovered types you cannot list; a 403 on a list names the type instead of faking a disconnection |
| `> posture` | Posture (advisory): best-practice findings by rule — missing requests/limits, privileged/root containers, missing probes, `latest` images, namespaces without NetworkPolicy, TLS certificates near/past expiry; `Enter` opens the referenced object, `w` errors only |
| `> sizing` | Sizing (advisory): a recap **table of every listed workload** — usage-vs-request gauges and ✓/!/✗ verdicts for CPU & memory, worst first; `Enter` opens the detailed panel (avg/peak gauges vs request/limit). Never applied, never estimated |
| `> helm releases` | Helm releases: sortable/filterable list; `Enter` opens the release — **history with the chart/app version of each revision**, the deployed resources with their **live state**, the chart metadata (description, subcharts, deprecation), its **hooks with their last run**, **NOTES.txt** and the user values. In the release detail: `↑`/`↓` select a resource, `Enter` shows **its chart-rendered definition**, `y` its **live object**, `v` toggles values-only |
| RESTARTS column | Says **why** it restarted when the cluster knows (`4 (OOMKilled (exit 137))`) — an OOM kill is otherwise invisible on a pod that is running again. The containers view (Enter on a pod) has a full **LAST TERMINATION** column, and the pods list offers one in the `C` chooser |
| `Enter` | **Drill DOWN one level** (k9s-like): Deployment/StatefulSet/DaemonSet/ReplicaSet/Job/Service → their Pods → **Containers**, CronJob → its Jobs → Pods, Ingress → its backend Services, Node → the pods it hosts, Namespace → its pods. `Esc` pops exactly one level. On a kind with no child, `Enter` opens the YAML detail |
| `o` | Jump UP the owner chain (pod → ReplicaSet → Deployment) |
| `> diff` | Diff: live object vs its `last-applied` configuration — drifted fields with both values; explicit no-baseline / no-drift states |

All analysis views live behind the **`>` views palette** — one key, a
type-to-filter list (like the `:` resource picker), no per-view shortcut to
memorize. Navigation keys (`:` type, `n` namespace, `c` context, `/`) work
identically **from every view**.

## Interaction

- **Keyboard**: arrows/PgUp/PgDn, `/` filter (centered input, live — matches
  **every visible column**: name, namespace, status, version, image, node, IP…;
  a space means AND, e.g. `1.30 ready`), `:` resource
  type (kubectl short names work: `:svc`, `:deploy`, `:helm`…; native types listed first, CRDs below), `n` namespace (a glob like `staging-*` scopes
  every view to all matching namespaces), `c` context, `?` contextual help, `q` quit. `s`/`S` sort
  columns, `Space` marks resources (then `f`/`v`/`z` scope to the selection),
  `w` warnings-only in the timeline, `Space` pauses log follow.
- **Vim keys** (`--vim`, or `vim: true` in the config file): `j`/`k` move,
  `l` opens and `h` goes back, `gg`/`G` jump to the top and bottom,
  `ctrl+d`/`ctrl+u` move half a page, `ctrl+f`/`ctrl+b` a full page — on
  lists, tables, content views and logs. The two keys they take move to their
  capital: logs are on `L`, the events kind picker on `K`. Arrows, `Enter`,
  `Esc`, `PgUp`/`PgDn`, `Home`/`End` keep working, and `?` always lists the
  keys of the keymap in use. Where `h`/`l` have a left and a right to go to
  (logs, column chooser) they scroll or reorder, and `Esc` is the way back.
  Letters typed in a filter, a prompt or a type-to-filter picker are text;
  the `ctrl` motions still move a picker's list. Without the option the
  default keys are unchanged.
- **Customizable views**: `C` opens the column chooser (Space shows/hides,
  `←`/`→` reorders — per resource type), including **custom fields**: a label
  key (`app`, `team`) or any object field by dot path (`.status.podIP`,
  `.spec.nodeName`) — rendered like built-in columns (`POD IP`), removable
  with `⌫` in the chooser. Sort and committed filters are
  remembered per type across launches, `V` saves the whole arrangement (type,
  namespace, columns, sort, filter) as a **named view** and reopens it later,
  `R` resets the current type to its defaults.
- **Mouse**: click to select, double-click to open, wheel to scroll, click
  column headers to sort, click header chips (ctx/ns/type) and footer shortcut
  labels to trigger them. `m` toggles mouse capture to select text by hand;
  `Y` copies names, YAML, commands and whole tables without selecting anything.
- Pickers and filters open as **centered modals** over the current view.
  **`/` works everywhere, the same way**: it filters row views (lists, Helm
  releases, events, sizing table) and searches content views vim-style
  (describe/YAML, logs, failures, topology, posture, connectivity, access,
  diff, Helm detail & values) — matches highlighted, `n`/`N` to navigate,
  `Esc` clears first, then goes back.
- **Live updates**: the list follows the cluster in real time (watch-driven,
  throttled to ~4 fps) — a rolling update is visible as it happens, no manual
  refresh; the periodic tick remains only as a safety net.

## Cookbook

Concrete, keystroke-by-keystroke recipes for the common moves.

**Add a column (pod IP on the pods list)**
1. `:po` `Enter` to open the pods list, then `C` (column chooser)
2. `End` to reach `◆ add custom field…`, `Enter`
3. Type `.status.podIP` — a leading dot means an object field; a plain word
   (`app`, `team`) means a label key — then `Enter`
4. `Enter` again to apply: a `POD IP` column appears, and it is remembered
   for pods across restarts

**See a custom resource the way kubectl prints it**
1. `:applications` `Enter` (or any CRD, by name or short name): the list opens
   with the columns `kubectl get` prints for it — nothing to configure
2. `C`: the columns kubectl keeps for `-o wide` are listed unchecked, with the
   tool's own STATUS and AGE; `Space` on one, `Enter` to apply
3. `s` or a click on a header sorts: dates by age, numbers by value; `/degraded`
   keeps the rows where any column says so

**Remove a column (or fix a typo)**
`C`, move onto the entry — custom ones read like `POD IP  (field:.status.podIP)` —
and press `⌫`: the custom field is deleted (`Enter` applies). Built-in columns
can only be hidden with `Space` (NAME always stays); `R` resets the whole type
to its defaults.

**Reorder / hide columns**
`C`, `←`/`→` moves the highlighted column, `Space` shows/hides it, `Enter`
applies.

**Save a named view (a "crashwatch")**
1. On pods: `/` then `api` `Enter` (filter), `s` until RESTARTS, `S` (descending)
2. `V` → `◆ save current view as…` → type `crashwatch` `Enter`
3. Later, from anywhere: `V` → `crashwatch` restores type, namespace, columns,
   sort and filter. Saving under the same name updates it.

**Scope to a namespace family**
`n`, type `staging-*`, select `◆ pattern: staging-*` — every view (lists,
events, failures, topology, posture) follows the pattern.

**Watch a rolling update live**
`:deploy`, `Enter` on the deployment: its pods appear, terminate and turn
ready in real time (watch-driven, ~4 fps). `Esc` returns to the deployments.

**Browse with vim keys**
Start with `idz-k8s --vim` (or put `vim: true` in the config file).
`:deploy` `Enter`, then `j`/`k` to a deployment, `l` to its pods, `l` to a
pod's containers, `l` to the logs. There `k` or `ctrl+u` scroll back (and
pause the follow), `gg` goes to the first line, `G` back to the tail, `h`/`l`
scroll long lines sideways. `Esc` leaves the logs, then `h` `h` walks back up
to the deployments. `L` opens the logs straight from a list.

**Find the hot node, or the node that runs a pod**
`>` then `topology`: the grid shows every node at once, hottest first. Click
a cell (or move with `↑`/`↓`) to expand that node; `w` hides the calm ones.
To locate a pod, `/` then part of its name: the nodes that run a match are
marked in the grid and the matching pods show under their node (`n`/`N`
walk them, a click selects the node). Space-marked nodes, pods or workloads
on the list narrow the topology to them.

**Find text anywhere**
`/` behaves the same everywhere: on row views it filters (the committed query
stays visible as a header chip); on content views (describe/YAML, logs, Helm
values…) it highlights every match — `n`/`N` navigate, the first `Esc` clears,
the second leaves the view.

**Make production harder to break**
1. Add `protectedContexts: ["prod-*"]` to the config file (it is picked up
   while idz-k8s runs).
2. Switch to a matching context with `c`: its header chip turns into a
   warning block starting with `⚠`.
3. `a` → `delete` on a deployment named `back`: the modal names the context
   and waits for you to type `back` before `Enter` does anything. A bulk
   delete over 3 marked rows waits for `3`. `Esc` cancels.
4. A rolling restart, a cordon or a scale to 5 still confirm with `Enter`;
   a scale to 0 asks for the name.

**Look without touching**
`idz-k8s --read-only` for one session, or `readOnlyContexts: ["prod-*"]` to
make it permanent for those contexts. The header chip is tagged
`[read-only]`; `a` still lists every verb, the mutating ones marked
`✗ unavailable: read-only (…)`. Selecting one, or pressing `e`, prints the
reason on the status line and sends nothing to the cluster.

**Read what a crashed pod printed**
1. `:po`, find the pod whose RESTARTS cell names a reason, `l` (or `Enter` then
   `l` on the container that restarted)
2. `p`: the logs of the instance that died replace the live ones — the line
   above them says `instance:[previous ▾]` and why and when it ended
3. `T` to see when each line was printed; `t` to keep only the last 5m, 15m
   or 1h; `/` to search
4. `ctrl+s` writes what you see to a `.log` file in the directory idz-k8s was
   started from (the status line shows the path); `p` returns to the live logs

On a Deployment, `l` then `p` reads the previous instance of every pod that
has one and names the pods that have none.

**Reveal a Secret**
`:secret`, then `Enter` (or `y`) to open its YAML: values are masked; `x`
toggles the reveal. Nothing is ever written to disk or logs.

**Paste a table into a ticket**
Filter and sort the list until it shows what you want (`/`, `s`), optionally
mark the rows that matter with `Space`, then `Y` → `markdown` (`csv` and `tsv`
for a spreadsheet). The status line confirms: `✓ copied 42 rows as Markdown`.
The usage, sizing, containers, Helm and events tables export the same way.

**Hand someone the command behind what you see**
`Y` → `kubectl` on a row copies
`kubectl --context <ctx> -n <ns> get <resource> <name> -o yaml`; in the logs
view it copies the `kubectl logs` command reading the same stream, previous
instance (`p`), time window (`t`) and timestamps (`T`) included.

**Copy logs or a whole YAML**
In the logs view, `Y` → `content` copies the buffer (up to 5,000 lines, plain
text, pod prefixes kept) — press `ctrl+l` first if you only want what happens
next. On a YAML or describe view, `content` is the whole document and
`visible` the lines on screen. If the status line answers `not copied: … over
the … OSC 52 limit`, nothing was sent: in logs, `tail` copies the most recent
lines that fit; elsewhere narrow the content, or see `clipboardMaxBytes` below.

**Check if an app is right-sized**
`:deploy` then `z`: one row per workload, worst first, with usage-vs-request
gauges. `Enter` on a row opens the detailed panel (average and peak bars
against request/limit).

## Advisory criteria (sizing)

Verdicts are derived only from observed data over the last hour, in this
order — thresholds live in `internal/model/sizing.go`:

1. no observed data → **no recommendation** (never estimated)
2. no request configured → hint to set one near the observed peak
3. peak ≥ 90% of the limit → **under-provisioned / at risk** (OOM, throttling)
4. average ≥ request → **under-provisioned**
5. peak < 50% of the request → **over-provisioned**
6. otherwise → **sized correctly**

## Metrics (Prometheus)

Prometheus is the single metrics source (gauges, 1-hour trend charts, top
consumers). The in-cluster Prometheus is **auto-discovered per context** and
reached through the Kubernetes API server proxy — no port-forward needed.
Override with `--prometheus-url`. Without a reachable Prometheus, usage visuals
show an explicit “unavailable” state; everything else keeps working. The
topology's "used" figures are the sum of the observed usage of the pods shown
on each node (the same pods its reserved requests count), read with two
queries whatever the cluster size.

## Configuration

`~/.config/idz-k8s/config.yaml` (never contains credentials):

```yaml
schemaVersion: 1
refreshIntervalSeconds: 5
prometheusURL: ""          # optional override
theme: auto
vim: false                 # true = vim keymap, same as --vim
lastContext: dev-main      # restored on startup
lastNamespace: ""          # "" = all namespaces (the default scope)
lastType: apps/v1/deployments
protectedContexts: ["prod-*"]   # typed confirmation for destructive actions
readOnlyContexts: []            # every mutating action refused
viewPrefs:                 # per-type customization ('C', 's', '/')
  v1/pods:
    columns: [NAME, RESTARTS, NODE, STATUS, AGE]
    sortCol: RESTARTS
    sortAsc: false
savedViews:                # named views ('V')
  - name: crashwatch
    type: v1/pods
    namespace: ""
    sortCol: RESTARTS
    filter: api
```

### Copy palette (`Y`)

The copy goes through the terminal (OSC 52), so the terminal decides: it must
allow applications to write the clipboard (iTerm2: *Settings → General →
Selection → Applications in terminal may access clipboard*; tmux:
`set -s set-clipboard on`). A terminal that ignores the sequence sends nothing
back, so idz-k8s cannot detect it — if a paste comes out empty, check that
setting first.

Terminals also cap how much they accept. idz-k8s refuses anything over
74,994 bytes (a 100,000-byte escape sequence) rather than send a copy the
terminal might cut. When yours takes more, raise the limit:

```yaml
clipboardMaxBytes: 1048576   # bytes of text per copy; unset = 74994
```

### Datadog logs link (`D`)

Works out of the box on the iAdvize log pipeline (Datadog EU, logs shipped by
Alloy with `@namespace`, `@cluster_name`, `@pod_owner` and `@container_name` =
pod name). To point it elsewhere, add a `datadog:` block — every field is
optional:

```yaml
datadog:
  site: datadoghq.eu       # us5.datadoghq.com, datadoghq.com… — "off" disables the link
  window: 1h               # how far back the link looks (live): 30m, 6h, 2d…
  podQuery: "@namespace:{namespace} @container_name:{pod}"
  workloadQuery: "@cluster_name:{context} @namespace:{namespace} @pod_owner:{owner}"
  namespaceQuery: "@cluster_name:{context} @namespace:{namespace}"
```

Placeholders: `{namespace}`, `{pod}`, `{name}`, `{kind}` (lowercase kind),
`{context}` (the kube context — named like the Datadog cluster here) and
`{owner}` (the pods' owner: `ReplicaSet/<deployment>-*` minus same-prefix
sibling deployments, `Job/<cronjob>-*`, `StatefulSet/<name>`…). A template
that cannot be filled for the selection gives an explicit message, never a
half-built link. The link searches every index: `@cluster_name` already
separates dev from prod, and some prod logs (Kubernetes events, a few batch
services) live outside `main`.

Invalid or stale entries (an unknown column, a type absent from the cluster)
are ignored gracefully — they never break startup.

### Protected and read-only contexts

Two optional lists of globs on the kube context name (`*`, `?`, `[…]`, the
same language as the namespace scope; `*` also matches the `/` of an EKS ARN
context name). Without them nothing changes.

```yaml
protectedContexts: ["prod-*"]
readOnlyContexts: ["audit-*"]
```

| | Protected | Read-only |
|---|---|---|
| Header chip | warning block, `⚠ <context>` | `<context> [read-only]` |
| Delete, bulk delete, Helm uninstall, scale to 0 | type the target's name (the number of targets for a bulk action), then `Enter` | refused |
| Other mutations: edit, scale, rolling restart, cordon/uncordon, suspend/resume, trigger, Helm rollback | as usual | refused |
| Shell | as usual | refused: anything can be changed from inside |
| Port-forward, logs, Datadog link | as usual | as usual: nothing changes in the cluster |

`--read-only` makes the whole session read-only, whatever the context. A
refusal always says why — the flag, or the glob that matched — and happens
before any call to the cluster. A context can be in both lists; read-only
wins.

A malformed glob (`[prod`) matches every context: a typo fails towards more
protection, and the message names the faulty glob. The lists follow the file
like every other setting, so an edit applies at the next refresh tick, even
to a confirmation that is already open.

### Editing the file by hand (columns included)

The file is a first-class editing surface, not just a store: edit it in your
editor — even while idz-k8s is running — and the change is picked up at the
next refresh tick (a status message confirms the reload). The in-app 'C'
chooser keeps working against the same file; whichever surface wrote last
wins. A half-saved or malformed file never resets anything: idz-k8s keeps the
current settings and tells you the file does not parse.

`viewPrefs.<type>.columns` accepts, in display order:

- a built-in column title (`NAME`, `STATUS`, `NODE`, … — as shown in 'C'); for a
  custom resource, the titles are the upper-cased names of its CRD's printer
  columns (`SYNC STATUS`, `HEALTH STATUS`),
- `label:<key>` — the value of that label (`label:team`,
  `label:app.kubernetes.io/version`),
- `field:.<dot.path>` — any object field (`field:.spec.nodeName`,
  `field:.status.podIP`).

```yaml
viewPrefs:
  apps/v1/deployments:
    columns: [NAMESPACE, NAME, READY, "label:team", "field:.spec.strategy.type", AGE]
    hidden: [UP-TO-DATE]   # base columns explicitly turned off
```

Base columns in neither `columns` nor `hidden` are ones added by a newer
version: they show up by default so an update never ships invisible features.

## Guarantees

- **No mutation without confirmation** — every admin action goes through a
  confirmation modal or a value prompt (tested), is attributed to the
  `idz-k8s` field manager, and runs under your own RBAC.
- **Protected and read-only contexts hold for every action** — each admin
  action has a class (read, mutating, destructive) and a test fails when one
  is added without it; an unclassified action is handled as destructive.
- Secrets are **masked by default** (explicit reveal only); nothing sensitive
  is ever persisted or logged.
- The copy palette (`Y`) hands your terminal what the screen shows, nothing
  more: masked Secret values stay masked, and a copy over the size limit is
  refused whole instead of truncated.
- The Datadog link is a URL handed to your browser — idz-k8s makes no call to
  Datadog and holds no Datadog key.
- Graceful degradation: no color (`NO_COLOR`), no mouse, unreachable
  Prometheus, lost cluster connection (auto-retry with status).
- Responsive at ≥5,000 pods / 100 nodes (windowed rendering; validated in tests).

## Development

```bash
go build ./... && go vet ./... && go test ./...
```

- `internal/kube` — client-go layer (discovery incl. CRDs, lists, logs,
  topology, diagnostics, endpoints, admin operations, port-forward)
- `internal/metrics` — Prometheus (instant + range queries, autodiscovery proxy)
- `internal/helm` — Helm release storage reader + rollback/uninstall actions
- `internal/datadog` — Datadog Logs deep-link URL builder (pure, no network)
- `internal/ui` — Bubble Tea interface (views, theme, keymap, mouse)
- `specs/001-k8s-tui-client/` — the full spec-kit lifecycle: spec, plan,
  research, contracts, quickstart, tasks

### Contributing and releases

Open a pull request against `main` and give it a conventional title
(`feat(list): …`, `fix(ui): …`): it becomes the commit subject on merge.
Once CI is green on `main`, the merge releases itself — a `feat` bumps the
minor version, a `fix` or `perf` the patch, anything else releases nothing.
The Homebrew formula follows, so `brew upgrade idz-k8s` picks the change up
a few minutes after the merge.

The manual validation scenarios live in
[`specs/001-k8s-tui-client/quickstart.md`](specs/001-k8s-tui-client/quickstart.md).
