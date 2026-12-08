# CLAUDE.md — working on idz-k8s

Kubernetes overview & admin TUI (Go + Bubble Tea). This file captures the
non-negotiable invariants and the traps we already fell into. Read it before
changing anything.

## Non-negotiable invariants

0. **Consistency is a core product value** (owner directive 2026-07-09).
   Every view must offer the same interactions the same way: '/' filters row
   views and searches content views, tables sort with s/S + header click,
   gauges/verdicts/rule() headers share one visual language, marks (Space)
   scope the analysis views, Esc means clear-then-back. When adding a view,
   reuse the established patterns — and when you SPOT an inconsistency,
   report it to the owner instead of leaving it. Analysis views open ONLY
   from the '>' palette (no dedicated shortcuts); navigation keys
   (':'/'n'/'c'/'/') are global across views (owner decision 2026-07-12).

1. **No mutation without confirmation** (FR-012 v3, SC-006 v3 — the read-only
   rule was reversed by owner decision 2026-07-24). Admin actions (edit YAML,
   scale, rolling restart, delete, cordon/uncordon, suspend/resume,
   port-forward, Helm rollback/uninstall) live in `internal/kube/admin.go`,
   `portforward.go` and `internal/helm`. EVERY mutating flow must pass through
   the confirmation modal (`requestConfirm`) or a value prompt before any API
   call — never wire a mutation to a bare keypress. New admin verbs ship with
   an operation test (fakes, `tests/integration/admin_test.go`) AND a UI
   confirmation-gate test (`internal/ui/admin_test.go`). Mutations carry the
   `idz-k8s` field manager. Exec-into-pod shipped in v3.4 (owner request
   2026-07-31: 'shell' in the actions palette, native SPDY + TTY) along
   with CronJob triggering; node drain is still out of scope (a future
   spec change, not a patch).
2. **Never fabricate data** (FR-021 + project constitution). When Prometheus
   or any source is unreachable, show an explicit "unavailable" state — never
   estimate, never render an empty chart as if it were data.
3. **Secrets masked by default** (FR-015); nothing sensitive is ever written
   to the config file (`TestConfigFileNeverContainsSecrets`) or to logs.
4. **Spec-first**: scope changes go through `specs/001-k8s-tui-client/`
   (spec.md, tasks.md, checklists). Deviations from the constitution
   (`.specify/memory/constitution.md`) must be recorded in plan.md's
   Complexity Tracking.

## Workflow (v2+, owner decision 2026-07-06)

One branch per user story (`feat/us6-sizing`-style), one PR, **squash-merge
to main only after the CI run is green** — never merge red, never push a
story directly to main. Small doc/bookkeeping commits may go straight to
main. The merge is done by whoever runs the story (including Claude) once
CI passes.

Releases (owner reminder 2026-08-21: releasing IS part of shipping — once
user-visible changes land on main, cut the release; don't leave them
sitting unreleased):

1. CI picks the version from the commit subjects since the last tag
   (`.github/scripts/next-version.sh`): any `feat` → bump minor, `fix`/`perf`
   only → patch, anything else (`docs`, `ci`, `chore`…) → no release. The
   subject of a squash-merge is the PR title, so the PR title carries the
   conventional prefix.
2. Once the CI run on main is green, its `release` job tags that exact
   commit `vX.Y.Z` and dispatches the Release workflow — nobody tags by
   hand. The exception is a major: a breaking change (`feat!:`,
   `BREAKING CHANGE:`) releases nothing and leaves a warning on the run;
   the owner pushes the `vX.0.0` tag, which triggers the same workflow.
3. The Release workflow (goreleaser) builds the binaries, publishes the
   GitHub release, and commits the updated Homebrew formula
   (`Formula/idz-k8s.rb`, `docs(brew): formula vX.Y.Z` authored by
   goreleaserbot) back to main. NEVER edit the formula by hand and never
   create the GitHub release manually — the workflow owns both.
4. Wait for the workflow to complete, then `git pull` main (the formula
   commit landed there; the next branch must not fork behind it) and check
   the release page lists the archives + checksums.
5. Update the local install too (`brew update && brew upgrade idz-k8s`,
   then `idz-k8s --version` must print the new version) — the owner's
   machine runs the brew build, not a local `go build`, so a release
   isn't done until the local binary is on it.

Users install/update via `brew` (see README) — never tell them to
`go build`.

## Definition of done (every change)

```bash
go build ./... && go vet ./... && golangci-lint run ./... && go test ./...
```

All four green locally before commit — CI (`.github/workflows/ci.yml`) runs
the same gate and a red gate blocks merge. New behavior ships with a test;
bug fixes ship with the regression test that would have caught them.

## Architecture (layering is load-bearing)

```
internal/kube     client-go (discovery incl. CRDs, lists via shared-informer cache
                  with direct-LIST fallback, logs, topology, diagnostics,
                  admin ops + port-forward — see invariant 1)
internal/metrics  Prometheus — the ONLY metrics source (instant + 1h range, API-proxy autodiscovery)
internal/helm     Helm release storage reader + rollback/uninstall actions (UI-confirmed)
internal/datadog  Datadog Logs deep-link URL builder — pure, NEVER imports net/http
internal/clip     copy-palette builders (table encoders, kubectl command lines, OSC 52 limit) — pure
internal/model    toolkit-agnostic domain types — no client-go, no Bubble Tea imports
internal/ui       Bubble Tea (app.go state machine, listview.go type-aware lists, theme/, keys/)
tests/            unit + integration (fakes only) + tui (teatest) — NEVER require a live cluster
```

The UI never talks to a data source directly; data layers never import UI.
Keep it that way — it is what makes everything testable with fakes.

## UI traps (all were real bugs — do not reintroduce)

- **Geometry is sacred.** Mouse click→row mapping assumes exact line positions
  (list rows start at y=3; picker modal rows via `pickerModal()` geometry).
  Any line added/removed in header/footer/rules shifts offsets in
  `handleMouse` — update them AND the tests together.
- **Column widths are content-driven and fill the terminal** (fitColumns in
  tablewidths.go, owner requests 2026-07-24 + 2026-07-28): every column gets
  at least its widest visible cell, leftover width is spread proportionally
  across ALL columns (never one giant gap — owner report 2026-07-10), and a
  narrow terminal shrinks them proportionally down to colMin. Never
  reintroduce fixed per-column widths, and never hard-code x offsets in
  geometry tests — compute them from listWidths/houseWidths/helmColWidths.
- **Nothing may wrap.** Header, status line and footer are truncated to the
  terminal width (`xansi.Truncate`); a wrapped line silently shifts all mouse
  coordinates.
- **Widths are counted in RUNES, never bytes** (`truncate`/`padTo`). Glyphs
  like `—`, `✓`, `●` are multi-byte; byte-counting produced phantom `…`.
- **Log rendering goes through `renderLogs()`** (logsview.go): the buffer is
  re-rendered on every new line, resize and toggle so the wrap ('w'), the
  horizontal offset (←/→) and the separators ('M') always apply — never
  append a raw line to the viewport. A separator is stored as a SENTINEL
  line (`logSepPrefix`), never as a pre-drawn rule, so it is redrawn at the
  current width after a resize and stays full-width when the view is
  scrolled sideways. `ctrl+l` clears the buffer only — never the stream. Slicing/folding log lines MUST use `xansi` (Wrap/TruncateLeft):
  merged lines carry a colored pod prefix and rune slicing cuts escape
  sequences, bleeding color across the screen.
- **Input boxes use the REAL terminal cursor** (Bubble Tea v2, owner
  request 2026-11-09): `inputModal`/`pickerModal` draw no caret, `render()`
  returns the caret cell and `View()` sets `tea.View.Cursor` (a bar — v2
  always sends a shape and resets the terminal's own on hide/exit). Never
  draw a `▏`/block caret again: it takes a column and shifts the text. A new
  input box goes through `input(...)` in `render()` so its cursor is placed.
- **Bubble Tea v2 is declarative**: alt screen, mouse mode and cursor live in
  `View()` — never return `tea.EnableMouseCellMotion`-style commands. Keys are
  `tea.KeyPressMsg` (`msg.Code`, `msg.Text`; printable = `isTextKey`), space
  is `"space"` in bindings. Content viewports come from `newViewport()`
  (bubbles v2's own ←/→ side-scroll is disabled: logs handle it).
- **Never accumulate content in a viewport's `View()`** — it is windowed and
  padded. Use a real buffer (see `logBuf`).
- **Typing modes must swallow keys BEFORE global shortcuts** (see the picker
  and events-filter blocks at the top of `handleKey`), or typing "q"/"m"
  quits the app / toggles the mouse.
- **All styling lives in `internal/ui/theme/`** (plus per-view render funcs).
  No hardcoded colors in views; everything must degrade under `NO_COLOR`
  (symbols ✓/!/✗ carry meaning without color).
- Keybindings live ONLY in `internal/ui/keys/` with help text —
  `TestEveryBindingHasHelp` fails on an undiscoverable binding. Per-screen
  visibility is `screenKeymap()`.

## Drill chain (Enter) — owner request 2026-07-31

`Enter` walks DOWN one level; `Esc` pops exactly one (`drillStack` in
`internal/ui/drill.go`). The chain table (`drillChain`) maps a kind to its
child type and HOW children are selected: `bySelector` (workloads/Service →
Pods), `byOwner` (CronJob → Jobs, via ownerReferences UID), `byNode`,
`byNamespace` (the only drill that moves the user's ns scope — Esc restores
it), `byNames` (Ingress → its backend Services). Pods are the leaf: they
open the containers view (`internal/ui/containers.go`). Adding a level is
one `drillChain` entry + a cells test. Kinds absent from the table keep
opening the YAML detail.

## Kubernetes specifics

- Use `discovery.k8s.io/v1 EndpointSlice`, not `v1 Endpoints` (deprecated
  K8s ≥1.33) — legacy fallback exists. Server deprecation warnings are
  silenced via `rest.NoWarnings{}` (they corrupt the TUI otherwise).
- Cross-namespace label selectors collide (every `*-back` namespace has
  `app=back`): always scope selector queries to the owning namespace
  (see `drillNamespace`).
- Type-aware list columns live in `internal/ui/listview.go`
  (`columnsForType`) — adding a type is ~15 lines + a cells test in
  `drill_test.go` (`TestDedicatedColumnsPerType`). Default-VISIBLE columns
  mirror `kubectl get -o wide` (owner decision 2026-07-12); anything extra
  (usage, karpenter, images…) carries `off: true` — available in the 'C'
  chooser, never default. User-specific columns belong in the user's
  viewPrefs, not in code.

## CRD printer columns (FR-047)

A custom resource lists with its CRD's `additionalPrinterColumns`
(`internal/ui/printercols.go`, `internal/kube/printcols.go`); the built-in
kinds without a `columnsBase` case get theirs from `wideColumns`
(`internal/ui/widecols.go`). Traps:

- **Never read the CRD from the render path.** `kube.Client.PrinterColumns`
  costs one GET per type and per client, cached. It runs inside
  `listObjects`, the single choke point every type switch goes through, and
  the columns reach the model with the objects (`objectsMsg.printer`).
  `columnsBase` runs on every frame: it only reads `m.printerCols`.
- **A forbidden or absent CRD is an answer, a timeout is not.** 403 and 404
  are cached as "no columns" (generic layout); any other error is returned
  uncached so the next list retries. Do not cache errors wholesale.
- **Columns arrive after the type switch**, so `applyViewPref` cannot
  resolve a sort saved on a printer column. `applyPrinterColumns` re-resolves
  the sort BY TITLE when the column set changes; an index kept as is would
  point at another column.
- **Titles are the identity in the prefs.** A printer column whose name
  collides gets a number (`NAME 2`); a CRD's own `Status`/`Age` column takes
  the title instead of the tool's. Curated CRD kinds (`curatedCRDKinds`:
  NodeClaim) keep their hand-written defaults and get the printer columns
  chooser-only. A CRD type wins over a built-in case of the same kind
  (Knative `Service`).
- **Cells are free text from the cluster**: every printer cell goes through
  `cleanCell` (newlines, tabs and escape sequences become spaces). A raw
  newline wraps the row and shifts the mouse geometry.
- **JSONPath stays client-go's.** It parses every path; plain field chains
  (`.status.sync.status`) are then walked directly because the engine costs
  ~2 µs per cell and a sort evaluates two cells per comparison.
  `TestPlainPathWalkMatchesJSONPath` pins the two to the same results; the
  scale guard is `TestCRDColumnsScaleGuard` (5,000 objects).
- Printer values are printed as the cluster gives them; a `date` that is not
  a timestamp shows its text, a missing value shows "-". Never a default.

## Why a container stopped (owner request 2026-08-05)

The current `state` says nothing about an OOM once the container is running
again — the reason lives in `status.lastState.terminated`
(`kube.PodLastTermination`, `Container.LastTerminated`). It surfaces in three
places: inline in the pods list's RESTARTS cell (`4 (OOMKilled (exit 137))`,
sorting stays numeric via the column's own `less`), as a LAST TERMINATION
column in the containers view, and as an off-by-default column in the 'C'
chooser. Never infer a reason the API did not give.

## Events timeline scale (owner request 2026-08-05)

`'t'` (keys.Scale) cycles `eventsWindows` (5m/15m/1h/6h/24h/all, default
all): it filters the events AND rescales the axis, with a clickable
`scale:[…]` chip FOLLOWED BY THE COUNTS — on a busy cluster the top lanes
look alike between two windows, so the numbers are the only visible proof
the scale changed (owner report 2026-08-05). Lanes take at most bodyH/3 and
the detail rows get the rest, computed from the ACTUAL lane count. The
timeline also annotates why a pod last stopped (eventsPodTerm, fed by one
extra pods LIST on open): ⚠OOM on the row, the full reason under the
selected event.

## Topology heat grid (FR-013 vNext)

The topology body is a BAND (rule, legend, heat grid, column header,
rendered at View time by `topologyBody`) above the `m.topo` viewport that
holds the node list. `topoGeometry()` (internal/ui/topology.go) is the only
source of the band's geometry: the renderer, the viewport height
(`layoutTopology`) and `handleTopologyMouse` all read it, so a line added to
the band goes there and nowhere else. Grid cell i and list row i are the same
node (`m.topoNodes`, filtered and sorted); the grid windows around the
selection past a third of the body.

- A node's "used" is the SUM of the Prometheus samples of the pods listed on
  it (`metrics.ObserveTopology`), so it covers the same pods as its reserved
  requests, namespace and marks included. It deliberately avoids node-level
  metrics: mapping an exporter's `instance` label to a node name depends on
  each cluster's relabeling.
- A used value only counts with its `Has*` flag. `TopologyNode.Pressure()`
  skips what was not observed: without Prometheus the heat is reserved
  requests plus node conditions, and the legend says so. Never read
  `UsedCPU`/`UsedMem` directly to color something.
- When only some of a node's pods have a sample, its sum is a lower bound
  and every place that shows it says so (`≥` in the row, "only N of M pods
  have a sample" in the block, a count in the title). A failed fetch keeps
  what was on screen and says "could not be fetched": an error must never
  read as an empty cluster.
- The glyph carries the pressure without color (`topoGlyph`); the selected
  cell is `[x]`, a search match `(x)`: brackets, because a style alone
  disappears under `NO_COLOR`.
- `/` stays the generic viewport search, but the RENDERER depends on the
  query: matching pods of collapsed nodes are listed under their row (capped
  at `topoRevealMax`). `topoSyncSearch` (called from `applySearch` and
  `clearSearch`) re-renders when the query changed; a new code path that
  changes the search must go through one of them.
- `topoState`'s zero value is the default view (pressure sort, hottest
  first): it has no initializer in `New`.

## Helm release detail (owner request 2026-08-05)

`helm.ReleaseDetail` carries everything Helm stores per revision: each
resource's OWN rendered document (`HelmResource.Manifest` — what Enter
shows), the per-revision chart/app versions (the history answers "what
shipped at revision N"), NOTES.txt, the hooks with their last run, and the
chart metadata. The detail view keeps its payload in `m.helmDetail` and
re-renders on selection moves; `helmResLines` maps resources to content
lines for ↑/↓ and clicks (same pattern as the findings views). `Enter` =
chart-rendered definition, `y` = live object (fetched, errors shown never
faked), `v` = values-only.

## Edit flow ('e') — owner report 2026-08-04

The edit is applied as a MERGE PATCH of original→edited
(`kube.ApplyEditedYAML`), never a whole-object Update: an Update carries the
resourceVersion captured when the editor opened, so any churn during the
session 409s, and it clobbers concurrent changes to other fields. Known GUI
editors get their wait flag forced (`code` → `code --wait`) because a
non-blocking editor hands the file back untouched; when an editor returns in
under 1.5 s with no change, say so and KEEP the temp file instead of
reporting "unchanged". `editorProcess` prints what idz-k8s is waiting for
before suspending the TUI (a frozen frame with no explanation is what made
"I saved and nothing happened" look like a bug — VSCode's
`files.autoSave: onFocusChange` writes on focus loss, so the apply can also
land without an explicit save).

## Drilled levels act on their parent (owner report 2026-08-03)

Inside a drilled list, `'a'` offers the SELECTION's actions AND the parent's
(`parentActions()` in admin.go, ids suffixed `-parent`) — triggering the
CronJob whose Jobs you are looking at, restarting the Deployment whose Pods
you are looking at. It works on an EMPTY child level too (that is where it
matters most). The drill frame carries the parent object + its type; any new
`drillChain` entry gets parent actions for free once its kind is listed in
`parentActions`.

A manually triggered Job carries an ownerReference to its CronJob with
`controller: false` — without it the Job never appeared under its CronJob
(kubectl leaves manual Jobs ownerless), and WITH `controller: true` the
CronJob controller would adopt it and skew concurrencyPolicy/history limits.

## Empty states must explain themselves (owner report 2026-08-03)

A blank table reads as a broken tool. `emptyListNote()`
(internal/ui/emptystate.go) is rendered in the list body whenever there are
no rows and says WHY: an unmatched filter, an empty scope, a lost
connection, or — per drill mode — a legitimately empty child level. Only
selector/name drills (workload/Service → Pods, Ingress → Services) may say
"broken link?"; a CronJob between two runs has no Job by design (history
limits), so its note explains that and points at 'a' → trigger. Keep the
status-line half SHORT (shortDrillWarning) so it never truncates.

## Filtering ('/') — owner request 2026-08-03

Every filterable table matches the query against the row's IDENTITY plus
EVERY visible column's rendered cell, via the shared helpers in
`internal/ui/rowfilter.go` (`filterTerms`/`rowHaystack`/`matchesTerms`,
`houseHaystack` for the generic house tables). A space in the query means
AND. Cells are rendered BEFORE the keep/drop decision — guarded by
`TestFilterScaleGuard` (5,000 pods, ~7 ms per pass). Always strip ANSI
before matching (styled cells would otherwise swallow a match). The events
timeline is the deliberate exception: it matches object identity only, so
typing "back" finds pods named *back* instead of every BackOff event.

Reopening '/' starts with an EMPTY field and shows the last committed
query of that field as a faint ghost; Tab/→ accepts it (`recall.go`, owner
request 2026-11-09). Never pre-fill the field with the previous term — it
forced erasing before typing a new one. Any new '/' input gets a
`recallSlot` and passes its ghost to `inputModal`.

A paste (`tea.PasteMsg`, owner request 2026-12-08) goes to the open typing
mode through `handlePaste` (internal/ui/paste.go), flattened to one line
(`pasteText`). It never goes through `handleKey`, so a pasted "q" is text,
and it is ignored with no input open and in the typed confirmation. A new
typing mode gets a case in `handlePaste` too.

## Logs: previous instance, timestamps, window, severity, save (FR-042)

`internal/ui/logsplus.go` holds the state (`m.logx`) and `internal/kube/logs.go`
the options. Traps:

- **A stream is described by `logTarget` and reloaded in place.** `p` and `t`
  cancel it and start another (`restartLogs`). Every read (`nextLogLine`)
  carries the stream's generation and `onLogBatch` drops a batch of another
  generation: without it, lines of the old stream land in the new buffer and
  two readers end up on one channel. Never read `m.logCh` outside
  `nextLogLine`.
- **Timestamps are always asked for** and parsed out of the text by the kube
  layer (`LogLine.Time`). `T` only changes what `logLineView` draws. Never
  make it restart the stream, and never put the stamp back into `logBuf`.
- **`logBuf` stays a `[]string`; what the view knows about a line lives in
  the parallel `m.logx.meta`** (time, level, pod-prefix length, note). Append
  through `appendLog` so both are trimmed together; `ctrl+l` clears both.
- **Lines are read in batches** (up to 500, 20 ms): one render per batch. A
  render per line made loading a 5,000-line window quadratic.
- **No previous instance is a state, not an error.** The kube layer reads
  `status.lastState.terminated` first (`PodPreviousInstance`): a known "none"
  sends `NoPrevious` and makes no log request, so the running instance's
  lines can never be shown in its place. When the status cannot tell (no
  container named on a multi-container pod), the log request goes out and the
  API's answer is shown. In a merged view each pod answers for itself and
  gets a note line (`meta.note`), which is not counted as a log line.
- **Severity is declared, never guessed** (`model.DetectLogLevel`): a JSON or
  logfmt level field, the klog header, the Go crash header, or a level token
  in the preamble before the message. The first level wins, so an INFO line
  quoting an ERROR stays plain. A new format goes in with table cases in
  `tests/unit/loglevel_test.go`, including the lines it must NOT color.
- **Color goes on the text only, after the pod prefix** (`theme.LogLine`), and
  the text is never changed (no marker glyph): it reads the same without
  color. A line the application colored itself is left alone. A folded line
  goes through `reopenSGR` so each fragment opens and closes its own style.
- **The chip line above the viewport is one body row** (`logsHeaderH`): the
  viewport is `bodyH-1` high and the chips sit at `viewportTopY`. Chips come
  first on the line so a narrow terminal cuts the counts, not the controls.
- **A time window is bounded by the buffer**: the API is asked for the last
  5,000 lines of a pod, 500 per pod in a merged view. The header dates the
  oldest line loaded ("since 10:42:07") so the real reach of the view is
  visible, and says "oldest dropped" once live lines push older ones out.
  Never present a window as complete when it is not.
- **Saving writes the lines as displayed, whole**: the fold and the sideways
  shift are not applied. The file is created with `O_EXCL` and mode 0600 and
  never replaces another.

## Datadog logs link ('D') — owner request 2026-09-04 (FR-039)

`D` (list + containers view) and `datadog`/`datadog-parent` in the 'a'
palette open the browser on Datadog Logs scoped to the selection. The tool
only builds a URL (`internal/datadog`, guarded by `TestNoNetworkImports`);
no link → `errMsg` says why and nothing launches; a failed launch shows the
URL full-screen to copy. The defaults follow the iAdvize pipeline as
observed on 2026-10-05: logs arrive via Alloy/OTLP, so there are NO
`kube_*` agent tags. Use `@namespace`, `@cluster_name`, `@pod_owner`
(`ReplicaSet/<rs>`), and `@container_name`, which holds the POD name.
kube-system logs carry no `@cluster_name`, which is why the pod query omits
it. Deployment/CronJob owners are prefix-matched (`ReplicaSet/<name>-*`),
so same-prefix siblings (prod: `back` vs `back-traceability-kafka-connect`)
are excluded explicitly. The drill frame snapshots them (`parentSiblings`)
for `datadog-parent`.

Owner decisions 2026-10-06, after a check on prod: the link opens live on
the last **1h** (`datadog.window`). Datadog's default 15 minutes showed a
blank page for `back` at night. The link also searches **all indexes**:
indexes are `main` (prod) and `dev`, but about 1.6 % of prod logs (k8s
events, some batch services) sit in another index, so `index:main` would
hide them.

## Protected and read-only contexts (FR-048)

`protectedContexts` / `readOnlyContexts` (globs on the context name,
`config.ContextGlobs`) and `--read-only`. All the logic is in
`internal/ui/guard.go`; the shared files only carry hook lines.

- **Every `actionEntry` id has a class** in `actionClasses` (read, mutating,
  destructive; `-parent`/`-marked` variants inherit). An id missing there is
  handled as destructive and refused in read-only, and
  `TestEveryAdminActionIsClassified` fails with what to add. The test reads
  the source: write the id as a string literal (or a local variable assigned
  literals), never a computed string.
- **The gate is where mutations already pass**: `guardActions` wraps the 'a'
  palette, then `requestConfirm`, the value prompts (`guardPromptAction`) and
  the edit flow re-check on their own. A new mutating flow goes through one
  of them. Wiring a kube call anywhere else bypasses read-only.
- The typed confirmation asks for the target captured when the palette
  OPENED (`guardTarget`), not the row under the cursor at Enter: the list
  refreshes under the modal. For the same reason the mouse does nothing while
  a confirmation or a value prompt is open.
- The guard state is recomputed from `m.cfg` on every use (`ctxGuard()`), so
  the lists hot-reload for free. Do not cache it. `m.posture` is the posture
  VIEW's viewport, unrelated.
- A refusal goes to `statusMsg` (`showRefusal`), not `errMsg`: every
  successful list refresh clears `errMsg`.
- The typed-confirmation box is an input box: it goes through `input(...)`
  in `render()` and keeps its field on row `inputCaretRow`. The context line
  of the modals is added ABOVE the hint line, never above the input.
- Scale to 0 is destructive only once the value is known: the prompt commit
  escalates the class, then asks for the typed confirmation.
- Shell is `classMutating` (anything can be changed from inside), port-forward
  is `classRead` (the tunnel is local).

## Vim mode (`--vim`, `vim: true`) — FR-038, owner request 2026-09-04

Off by default, and the default keymap must not move because of it
(`TestDefaultKeymapUntouchedByVim`, `TestDefaultKeymapUnchangedWithoutVim`).

- **The motions are NOT `KeyMap` bindings.** `keys.Motions` (hjkl, gg/G,
  ctrl+d/u/f/b) live apart, and `vimKey` (internal/ui/vim.go) turns a motion
  into the canonical key the handlers already know (`j` → ↓, `l` → Enter,
  `h` → Esc, `G` → End). Never add a letter to a binding in `keys.Vim()`:
  the pickers match `keys.Open` while typing, so `l` there would commit the
  picker on the first "l" typed (`TestVimBindingsMatchCanonicalKeysOnly`).
- **`vimKey` runs after every typing mode** (one hook in `handleKey`, right
  before the global shortcuts; one in the column chooser, which types
  nothing). A new typing mode goes ABOVE that hook and gets a line in
  `TestVimTypingModesTypeText`. The confirmation modal sits above it too:
  `l` must never confirm a mutation.
- **A default binding on a motion key needs a vim-mode key.** Binding `g`,
  `h`, `G`… in `keys.Default()` fails `TestVimLosesNoCapability`: the motion
  would shadow it. Give it another key in `keys.Vim()`, as logs (`l` → `L`)
  and the events kind picker (`k` → `K`) got.
- **Surfaces** (`vimSurface`): browse (h back, l open), sideways (logs and
  column chooser: h/l go left/right, back is Esc), typing (type-to-filter
  pickers: only the ctrl motions). `keys.Vim(surface)` only relabels the help;
  matching is the same on all three.
- **Per-screen help**: add a screen's bindings in `defaultScreenKeymap()`;
  `screenKeymap()` wraps it and, in vim mode, swaps the navigation column.
  The `?` overlay has room for `helpRows` (7) rows: a taller column pushes a
  line off the screen.
- `gg` is a chord: a lone `g` is remembered for `vimChordTimeout` and any
  other key cancels it. Tests drive the clock through `vimClock`.

## Copy palette ('Y') — owner request 2026-12-03 (FR-041)

`Y` opens a palette (`pickCopy`, same modal as '>' and 'a') whose entries
depend on the screen (`copyEntries` in `internal/ui/copy.go`); the table
exports live in `copytable.go`, the encoders and command lines in the pure
`internal/clip` (`TestPackageStaysPure`). Rules that are easy to break:

- **Copy what is displayed, never more.** Tables come from the rows the view
  already rendered (`m.win.rows`, the house tables' rows), so filter, sort,
  column choice and marks apply for free. Content views come from `vpRaw`,
  logs from `logBuf` — never from a viewport's `View()`, which is windowed,
  folded by 'w' and shifted by ←/→ (`visible` is the one entry that wants
  exactly that).
- **Secrets**: masked unless `x` revealed it on the Secret's own YAML view.
  `copyRevealed` asks the SCREEN (renderDetail's "REVEALED" banner), not the
  `revealSecret` flag alone: the flag outlives its view (a describe opened
  from an analysis view keeps it and shows no value). Any new entry that reads an
  object must go through `copyYAML` or the displayed content;
  `TestMaskedSecretNeverReachesTheClipboard` builds EVERY entry of the
  palette and fails on a leak. Table cells equal to a Secret value are masked
  too (a custom `.data.<key>` column shows it in the list).
- **All or nothing.** `copyOut` refuses a payload over the limit
  (`clipboardMaxBytes`, default `clip.DefaultMaxBytes`) and says its size.
  Never trim to fit: a silently shortened table in a ticket is worse than no
  copy. The one partial entry is the logs' `tail`, offered next to the
  refused `content` and labeled with its line count. OSC 52 has no
  acknowledgement — the status line reports what was SENT, and there is
  nothing to read back.
- The transport is `tea.SetClipboard`; tests swap it with `WithClipboard` /
  `m.cp.write`, and `tests/tui/copy_test.go` reads the real sequence.
- A new screen gets `Y` in its footer and help for free (`withCopyKey`
  wraps `defaultScreenKeymap`, so both keymaps get it); a new table gets
  exports by calling `copyTableEntries` from `copyEntries`. `Y` never pushes
  a footer that fits past the terminal's edge: on the logs at 120 columns it
  is in the help only (`TestLogsFooterFitsAndSaves`).
- Logs: the copied text is line for line what `ctrl+s` saves (`logLineView`,
  timestamps when shown), and the kubectl command is built from `m.logx`
  (target, previous instance, window, timestamps). A new stream option goes
  into `copyKubectlLogs` and `clip.LogStream` too.
- House-table exports drop bar-only columns and prefix repeated titles with
  their group (`CPU AVG`); the events export carries absolute UTC times and
  full messages, because an age or a cut message means nothing once pasted.

## Testing conventions

- Fakes only: `tests/integration/harness.go` (fake dynamic/clientset —
  register new list kinds there), stub Prometheus HTTP server, Helm
  in-memory storage driver (beware: `Memory.Create` pins the driver
  namespace — call `SetNamespace("")` AFTER seeding).
- White-box UI tests live in `internal/ui/*_test.go`; `Update` may return
  `Model` or `*Model` — use the `asModel` helper.
- Scale guard: `TestScaleListAndTopology` (5,000 pods / 100 nodes, <3s).

## Language & style

- Code, comments, commit messages, docs: **English**. Conversation with the
  owner: French.
- Commits: conventional prefixes (`feat:`, `fix:`, `ci:`, `docs:`), body
  explains the why; end with the Co-Authored-By trailer when authored with
  Claude.
