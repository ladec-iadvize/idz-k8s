# Contract: Keybindings & Interaction

Familiar, non-exotic bindings (FR-009), surfaced in a context-aware help overlay
(FR-010). Full keyboard/mouse parity (FR-008/FR-011, SC-003). *(v3)* Mutating
bindings exist, but **no key mutates directly**: every one opens a confirmation
modal or value prompt first (FR-012 v3, SC-006). The authoritative, test-enforced
binding list is `internal/ui/keys` (`TestEveryBindingHasHelp`); this contract
records the interaction rules and the stable core bindings, not every key.

## Global

| Key                          | Action                                                                                                                                                                                                                                                                     | Mouse equivalent             |
| ---------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------- |
| `?`                          | Toggle help overlay                                                                                                                                                                                                                                                        | click `?`/help label         |
| `q` / `Ctrl+C`               | Quit                                                                                                                                                                                                                                                                       | click quit label             |
| `Esc`                        | Back / close overlay                                                                                                                                                                                                                                                       | click breadcrumb / close `×` |
| `:`                          | Jump to a resource type                                                                                                                                                                                                                                                    | click resource-type tab      |
| `/`                          | One consistent behavior everywhere: filters row views (lists, Helm releases, events, sizing table) and searches content views with highlighting (describe/YAML, logs, failures, topology, posture, connectivity, access, diff, Helm detail), then `n`/`N` navigate matches | click filter field           |
| `Tab` / `→` (in a `/` field) | Reopening `/` starts EMPTY; the last committed query shows as a faint ghost — `Tab`/`→` accepts it (also completes a typed prefix). Esc never replaces the recalled query (owner request 2026-11-09)                                                                       | —                            |
| `Y`                          | Copy palette (FR-041), from every view: selection name / `namespace/name` / YAML / `kubectl` command, the table on screen as Markdown, CSV or TSV, a content view's full content (logs: the buffer). OSC 52; no confirmation (not a mutation). In a typing mode `Y` is text | click the `Y copy` footer label |
| `Tab` / `Shift+Tab`          | Move focus between panes                                                                                                                                                                                                                                                   | click target pane            |

## Navigation (lists & views)

| Key | Action | Mouse equivalent |
|-----|--------|------------------|
| `↑`/`↓` | Move selection | click row |
| `PgUp`/`PgDn`, `Home`/`End` | Page / jump to ends | wheel scroll / scrollbar |
| `Enter` | Drill DOWN one level of the resource chain (v3.5, FR-026); kinds outside the chain open the YAML detail | double-click / click "open" |
| `Esc` | Pop exactly one drill level (restores namespace scope when the drill moved it) | click breadcrumb |
| `Space` | Mark/unmark the row — marks scope analysis views and are the target of bulk actions (FR-037) | click mark cell |
| `l` | Logs: a pod's, or merged across a workload's pods (FR-034). `L` in vim mode | click "logs" |
| `D` | Open the selection's logs in Datadog (browser) — pod, workload or namespace scope; list and containers view; also `datadog`/`datadog-parent` in the `a` palette (FR-039). Read-only: a URL, zero calls to Datadog | — |

## Admin (v3 — every action confirmed, FR-012)

| Key | Action |
|-----|--------|
| `a` | Actions palette for the selection — and, in a drilled list, the PARENT's actions too (even on an empty level). Includes edit (merge apply), scale, rolling restart, delete, cordon/uncordon, suspend/resume/trigger CronJob, port-forward, shell, Helm rollback/uninstall, and the bulk *-marked variants (delete/restart/scale) |
| `e` | Edit YAML in `$EDITOR` — applied as a merge of original→edited, behind the confirmation contract |
| (confirmation modal) | `Enter` confirms, `Esc` cancels, every other key is swallowed and the mouse does nothing. On a protected context (FR-048) a destructive action turns the modal into an input: the target's name — or the number of targets for a bulk action — must be typed before `Enter` is accepted |
| (read-only, FR-048) | `a` still lists the mutating actions, marked unavailable with the reason; selecting one, or pressing `e`, is refused before any call. No key is added or changed |

## Logs view (FR-005, FR-042)

| Key | Action |
|-----|--------|
| `w` | Toggle line wrap |
| `←`/`→` | Scroll long lines sideways |
| `M` | Insert a stream separator (redrawn at current width) |
| `Ctrl+L` | Clear the visible buffer (never stops the stream) |
| `p` | Switch between the current instance and the PREVIOUS terminated one (reloads the stream; explicit state when there is none; per pod in a merged view) |
| `t` | Cycle the time window (5m/15m/1h/all) — reloads the stream from that point |
| `T` | Show/hide the API's timestamps (render only, never reloads the stream) |
| `Ctrl+S` | Save the buffer as displayed, without ANSI, to `<namespace>_<object>_<time>.log` in the current directory |

`p`, `t` and `T` are also the three chips of the line above the log viewport
(`instance:[…]`, `window:[…]`, `ts:[…]`): clicking a chip is pressing its key.
`p` and `T` mean this in the logs view only.

## Events timeline (FR-014)

| Key | Action |
|-----|--------|
| `t` | Cycle the time scale (5m/15m/1h/6h/24h/all) — filters AND rescales, counts visible |

## Topology (FR-013)

| Key | Action | Mouse equivalent |
|-----|--------|------------------|
| `↑`/`↓` | Select the previous/next node (grid cell and list row move together); the selected node expands | click a grid cell, a node row, or any line under a node |
| `Enter` | Drill to the selected node's pods | double-click |
| `s` / `S` | Cycle the sort (pressure → node → pods → CPU req → CPU used → MEM req → MEM used) / reverse it | click a column title |
| `w` | Nodes under pressure only (≥ 70 % or a node condition) | — |
| `/`, `n`/`N` | Search nodes AND pods: matching pods show under their collapsed node, matching nodes are marked in the grid | — |
| `PgUp`/`PgDn`, `Home`/`End` | Scroll the node list (the selection stays) | wheel |

## Vim mode (`--vim` or `vim: true`, FR-038)

Off by default: without the option every binding above is unchanged
(SC-022). With it, the motions below work next to the keys they stand for,
which keep working.

| Key | Action | Stands for |
|-----|--------|------------|
| `j` / `k` | Down / up | `↓` / `↑` |
| `l` | Open. In the logs and the column chooser: right (scroll, reorder) | `Enter` / `→` |
| `h` | Back, clear-then-back like `Esc`. In the logs and the column chooser: left | `Esc` / `←` |
| `gg` / `G` | Top / bottom. The second `g` must follow within 1 s; any other key cancels the first | `Home` / `End` |
| `ctrl+d` / `ctrl+u` | Half a page down / up | — |
| `ctrl+f` / `ctrl+b` | A page down / up | `PgDn` / `PgUp` |
| `L` | Logs (displaced from `l`) | — |
| `K` | Events timeline: kind picker (displaced from `k`) | — |

- Surfaces: lists, tables and content views take every motion. Views that
  carry a selection (events, failures, posture, topology, Helm detail) move it
  on `j`/`k` and scroll their content on the other motions. The logs pause the
  follow on every upward motion and resume on `G`.
- Typing wins: in a filter, a search, a prompt or a type-to-filter picker the
  letters are text. Only the `ctrl` motions move a picker's list. The column
  chooser has no typing, so the letters are motions there.
- The confirmation modal answers to `Enter` and `Esc` only: `l` never
  confirms a mutation.
- The footer and the `?` overlay show the vim labels (`l/Enter open`), per
  surface: a picker shows `↑`/`↓`, the logs show `h/←` and `l/→`.

## Context & namespace

| Key | Action |
|-----|--------|
| `c` | Context picker (single active context, FR-003) |
| `n` | Namespace picker |

## Debug / overview views

**Since 2026-07-12 every analysis view opens from the `>` views palette**
(type-to-filter, like `:`); the per-view keys below are RETIRED. Navigation
keys (`:`/`n`/`c`/`/`) are global across views.

| Key | View | Maps to |
|-----|------|---------|
| `t` | Topology (pods ↔ nodes) | US4 / FR-013 |
| `v` | Events timeline | US5 / FR-014 |
| `g` | Dependency graph for the selection | US9 / FR-026 |
| `f` | Failure diagnostics (restarts/OOM/evictions) | US10 / FR-027 |
| `p` | Scheduling & capacity | US11 / FR-028 |
| `:helm` | Helm releases (via the type picker; detail: Enter = rendered manifest, `y` = live object, `v` = values) | US12 / FR-029 |
| `u` | Top consumers (CPU/memory) | FR-035 |
| `z` | Sizing recommendations (advisory) | US6 / FR-023 |
| `p` | Posture / compliance overview (advisory) | US13 / FR-030 |
| `x` | Per-pod connectivity / NetworkPolicy view | US14 / FR-031 |
| `a` | Access (RBAC) view | US15 / FR-032 |
| `D` | Diff: live vs last-applied (no apply affordance; fixing drift goes through edit) | US16 / FR-033 |

## Customizable views (US8, FR-024/FR-025)

| Key | Action |
|-----|--------|
| `s` / `S` | Sort by next column / flip direction (persisted per type) |
| `C` | Column chooser: `Space` shows/hides, `←`/`→` reorders, `Enter` applies; "add custom field…" accepts a label key or a `.dot.path` object field |
| `V` | Views: save the current arrangement under a name, open or manage saved views |
| `R` | Reset the current type's view to its defaults |

The committed `/` filter is also remembered per type. All customizations live
in the local config file and tolerate invalid entries (FR-025).

## Rules

- No binding maps to an exotic/hard-to-reach-only combination (FR-009).
- *(v3)* No key performs a mutation DIRECTLY: every mutating flow passes through a confirmation modal or value prompt before any API call (FR-012 v3, SC-006 — test-enforced).
- Typing modes (picker, filter, prompts) swallow keys before global shortcuts,
  and before the vim motions in vim mode.
- Secret reveal is an explicit key on a masked field (masked by default, no extra
  gate) — FR-015.
- What the copy palette sends is what the screen shows: Secret values masked
  unless revealed on that screen, and nothing truncated — a payload over
  `clipboardMaxBytes` is refused with its size (FR-041).
- The help overlay lists exactly the bindings active in the current view, generated
  from the same keymap source (FR-010).
