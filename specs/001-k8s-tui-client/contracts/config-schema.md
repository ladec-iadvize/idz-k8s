# Contract: Configuration File Schema

**Location**: `$XDG_CONFIG_HOME/idz-k8s/config.yaml` (default `~/.config/idz-k8s/config.yaml`), overridable with `--config`.

**Guarantee**: NEVER contains credentials or secret values (Principle IV). Holds
only preferences. The file is a supported editing surface: hand edits are
picked up while the client runs (see Load/save contract).

## Schema

```yaml
schemaVersion: 1                 # int, required
refreshIntervalSeconds: 5        # int >= 1; invalid → 5 (FR-006)
prometheusURL: http://prometheus.monitoring:9090   # single metrics source (D5); unset → metrics "unavailable"
theme: auto                      # "auto" | "dark" | "light" | "none"
vim: false                       # true = vim keymap (FR-038), read at startup; omitted when false
lastContext: prod-eu             # string, optional convenience
lastNamespace: ""                # "" = all namespaces
lastType: apps/v1/deployments    # resource type key restored at startup
loginCommand: ""                 # command run when credentials are rejected (never a credential)
protectedContexts: ["prod-*"]    # globs on the kube context name (FR-048); destructive actions ask for a typed confirmation
readOnlyContexts: []             # globs on the kube context name (FR-048); every mutating action is refused
clipboardMaxBytes: 74994         # int; largest text one copy sends over OSC 52 (FR-041); unset/0 → 74994
viewPrefs:                       # per-type view customization (US8, FR-024/FR-025)
  <type key>:                    # e.g. v1/pods, apps/v1/deployments
    columns: [NAME, "label:team", "field:.spec.nodeName"]  # display order; built-in titles, label:<key>, field:.<path>
                                 # custom resources: a title is the upper-cased name of a CRD printer column (SYNC STATUS)
    hidden: [UP-TO-DATE]         # base columns explicitly turned off
    sortCol: READY               # column title; "" = none
    sortAsc: true
    filter: api
datadog:                         # logs deep-link (FR-039); every field optional, unset = built-in default
  site: datadoghq.eu             # Datadog site; "off" disables the link
  window: 1h                     # live time span of the link (Go duration or Nd)
  podQuery: "@namespace:{namespace} @container_name:{pod}"
  workloadQuery: "@cluster_name:{context} @namespace:{namespace} @pod_owner:{owner}"
  namespaceQuery: "@cluster_name:{context} @namespace:{namespace}"
savedViews:                      # named arrangements (US8)
  - name: crashwatch
    type: v1/pods
    namespace: ""
    columns: []                  # same semantics as viewPrefs
    hidden: []
    sortCol: RESTARTS
    sortAsc: false
    filter: api
```

## Field rules

| Field | Constraint | On violation |
|-------|-----------|--------------|
| `schemaVersion` | integer ≥ 1 | unknown/absent → best-effort load |
| `refreshIntervalSeconds` | integer ≥ 1 | missing/invalid → 5 |
| `prometheusURL` | valid URL | absent/invalid → all usage/trend visuals show "unavailable" (never a crash) |
| `theme` | one of enum | unknown → `auto` |
| `lastContext` | string | unresolved at runtime → fall back to kubeconfig current-context |
| `protectedContexts`, `readOnlyContexts` | list of globs on the context name: `*`, `?`, `[…]`, anchored, case-sensitive; `*` also crosses `/` (EKS ARN context names). A single scalar is read as a one-item list; blank items are dropped | absent/empty → no context is protected or read-only. A malformed glob matches EVERY context (a typo fails towards more protection) and the refusal message names it. Anything but a list or a scalar → the file does not parse (see Load/save) |
| `vim` | bool | not a bool → the file does not parse → defaults (vim off). Read at startup only; `--vim`/`--vim=false` wins for the run |
| `clipboardMaxBytes` | integer > 0, bytes of text | absent/≤ 0 → 74994 (a 100,000-byte OSC 52 sequence). A copy over the limit is refused with its size, never truncated |
| `datadog.site` | Datadog site host (`datadoghq.eu`, `us5.datadoghq.com`…) or `off` | not a site → explicit message on use, no link |
| `datadog.window` | Go duration or `Nd`, > 0 | invalid → explicit message on use, no link; unset → 1h |
| `datadog.*Query` | template; placeholders `{namespace}` `{pod}` `{name}` `{kind}` `{context}` `{owner}` | unknown/empty placeholder → explicit message on use, no link. Defaults stay in code (not written to the file) |

## Load/save contract

- **Load** at startup; a malformed/unreadable file loads as empty defaults and the
  client still starts (a warning goes to the log, not a blocking error).
- **Save** on preference change; writes are atomic (write-temp-then-rename).
- **Live reload** (owner request 2026-08-21): the file's mtime is checked at
  refresh-tick cadence; an external change is reloaded and applied without a
  restart (a status message confirms it). A file that does not parse keeps the
  CURRENT in-memory settings — never a reset — and is reported. The client's
  own saves are not treated as external changes. In-app changes persist
  immediately, so file and session only race within one refresh interval;
  last writer wins.
- `protectedContexts` and `readOnlyContexts` are read from the live settings on
  every use: a reload applies to the header at once and to a confirmation that
  is already open (Enter is re-checked). A file that does not parse AT STARTUP
  loads as defaults like any other: the lists are then not applied, and the
  only trace is the warning on stderr.
- Forward compatibility: unknown keys are preserved on rewrite where feasible, or
  dropped safely; never crash on an unexpected key.
