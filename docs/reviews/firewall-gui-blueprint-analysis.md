# Firewall GUI Blueprint Analysis

> Source: external brief on six firewall GUI anti-patterns and a five-layer reference blueprint, supplied 2026-12-15 and stored verbatim in [`../reference/firewall-gui-blueprint-brief.md`](../reference/firewall-gui-blueprint-brief.md). The brief targets interfaces that edit firewall policy. vyview only reads it: the web UI has no mutations ([non-goals](../architecture/overview.md#2-goals--non-goals), [safety boundary](../ui/information-architecture.md#4-configuration-and-safety-boundary)). This note keeps the brief's reading and comprehension principles and drops its editing workflow.

> **Disposition:** This is review evidence, not the authority for page behavior. The adopted principles are incorporated as **Policy-reading guardrails** in [Firewall & NAT](../ui/pages/06-firewall-nat.md#policy-reading-guardrails) and as rule-move labelling in the [Configuration](../ui/pages/12-configuration.md) diff. It complements [Firewall Dashboard Principles Analysis](firewall-dashboard-principles-analysis.md), which covers dashboard layout rather than rulebase comprehension.

## 1. Brief in one paragraph

Firewall misconfigurations come from interfaces that hide what the device actually evaluates. The brief names six anti-patterns: hidden implicit rules and defaults; visual grouping that contradicts first-match order; opaque nested objects and incomplete where-used scans; NAT and filter policy split across pages with no packet-order cue; modal navigation that destroys context; and unscoped commits with diffs that omit rule moves and deletions. Its blueprint has five layers: an adaptive zone matrix with an explicit self-zone; resolvable objects with complete where-used; an order-honest rulebase with an effective-policy view and shadowing analysis; NAT with packet-flow and pre/post-NAT cues; and diagnostics with log-to-rule jumps, a policy simulator, scoped commits, full diffs and automatic rollback.

## 2. Anti-patterns against the current specs

| Anti-pattern | Current spec | Verdict |
| --- | --- | --- |
| 1. Hiding implicit rules, defaults or context | Default-policy counters on the zone matrix and rule groups ([Firewall & NAT](../ui/pages/06-firewall-nat.md)); capability-gated views. Rules VyOS generates (`global-options state-policy`, zone jump rules, chain default actions) were not called out | **Gap → adopted.** Generated rules appear inline, labelled, in evaluation position |
| 2. Grouping that falsifies execution order | Strict numeric order by default; groups by chain or zone pair | Mostly covered: a VyOS chain is one contiguous sequence. **Adopted** a rule that any other grouping or sort splits or flags non-contiguous runs |
| 3. Opaque nested objects, incomplete where-used | Groups with where-used links | **Gap → adopted.** Nested `include` resolution, live members of dynamic and domain groups, and where-used that covers every consumer, or says it doesn't |
| 4. NAT and filter split without packet order | Separate `nat` view; NAT rules only from supported sources; explain-this-drop | **Gap → adopted.** Packet-order cue and pre/post-NAT labels where filter and NAT rules are shown together |
| 5. Context-destroying modal navigation | Drawers addressed by `?sel=`; zone cells filter in place (`?zone=`); no editing forms exist | Covered. Adopted that log-to-rule jumps keep table scroll and filters |
| 6. Unscoped commits, incomplete diffs | No web commits. MCP writes use `set → commit-confirm → save`, audit-logged ([Security & MCP](../architecture/security-and-mcp.md)). Two-revision diff in [Configuration](../ui/pages/12-configuration.md) | Commits out of scope. **Diff gap → adopted:** a renumbered rule is labelled as a move, and a deleted group lists what referenced it |

## 3. Blueprint layers

| Layer | Brief | vyview |
| --- | --- | --- |
| 1. Zones | 2D zone matrix with explicit self-zone; zone-pair sections above ~12–15 zones; cell click pre-fills zones; color-coded default posture; block an interface in two zones | **Adopt** the explicit `local-zone` row and column, labelled as the router itself, and default posture per cell as symbol plus text, never color alone. **Adapt:** above 12 zones the matrix becomes a filterable zone-pair list using the same `?zone=` state. Cell click already filters. **Reject** preventing assignment: that is configuration validation, done by VyOS at commit |
| 2. Objects | Slide-out picker with `+ Create`; hover expansion of nested members; color tags; dynamic objects; real-time where-used and global replace | **Adopt** nested resolution (in the drawer, with a hover summary), dynamic- and domain-group members read from the nftables sets, and complete where-used. **Reject** picker, create, color tags (no such VyOS object attribute) and global replace |
| 3. Rulebase | By sequence, zone pair, or order-honest tree; inspect/effective-policy toggle; plain-English summaries; real-time shadowing and redundancy analysis before save | **Adopt** sequence as default, order-honest grouping, generated rules inline, a plain-language summary per rule, and an advisory shadowed/redundant marker. **Adapt:** analysis runs on the running ruleset, not "before save", and is marked undecidable when a match depends on runtime state |
| 4. NAT and profiles | Packet-flow breadcrumb; pre/post-NAT badges; linked DNAT wizard; profile icons; warn on shadowed NAT and allow rules without log or threat profiles | **Adopt** the packet-order cue (DNAT in prerouting before the filter, SNAT in postrouting after it) and pre/post-NAT labels, plus shadowed NAT rule markers. **Reject** wizards. **Out of scope:** threat profiles; VyOS has none. An allow-without-log warning is not adopted, because logging every accept is not a sound default on a home router |
| 5. Diagnostics and change safety | Logs and history split-pane; log → rule; create exception from flow; packet simulator; scoped commit and full diff; automatic rollback; paused rules; CLI/API parity | **Adopt** log → rule (extends explain-this-drop), recent log lines for a rule in its drawer, and disabled rules shown in place. **Covered:** automatic rollback is VyOS `commit-confirm`, which the MCP path requires; CLI parity is the source chip and copyable `set` block. **Reject** create-exception and scoped commits. **Defer** the packet simulator (§4) |

## 4. Adopt, adapt, reject

**Adopted into [Firewall & NAT](../ui/pages/06-firewall-nat.md#policy-reading-guardrails):**

1. Effective policy by default: generated rules and default actions are labelled rows in evaluation position, never a hidden toggle.
2. Order honesty: no view hides first-match order; non-contiguous groups repeat their header and any non-order sort is flagged.
3. Explicit local zone and default posture with symbol and text.
4. Group resolution: nested includes flattened with their path, live dynamic/domain members with a timestamp, and complete where-used that never reports "unused" from a partial scan.
5. NAT packet-order cue and pre/post-NAT labels.
6. Advisory shadowed and redundant markers with a plain-language reason, or "cannot tell".
7. A plain-language summary per rule; disabled rules stay in place, dimmed with the word *disabled*.
8. Log → rule jumps keep the table's scroll, filters and selection.

**Adopted into [Configuration](../ui/pages/12-configuration.md):** a rule whose body is unchanged but whose number changed is shown as *moved N → M*, and a removed group is flagged with the paths that referenced it in the older revision.

**Rejected or out of scope:** every create, edit, replace, wizard or commit workflow, including scoped commits and create-exception-from-flow; color tags; threat profiles; enforcing zone assignment.

**Deferred:** a packet/policy simulator. VyOS has no packet tracer, and `nftrace` needs a rule to be inserted, which the read-only boundary forbids. An offline evaluator would have to reproduce nftables matching exactly, including sets, conntrack state and interface groups; a wrong "winning row" is worse than none. Revisit only with a verified evaluator and a test corpus drawn from real VyOS rulesets.

## 5. Evidence limits

- The brief cites no sources. Its vendor claims were not individually checked, except the following:
  - The OPNsense firewall manual confirms that the category tree view's "group folders ... always honor the sort order and sequence" and that the "inspect" button "will reveal all system defined (automatic) firewall rules". The OPNsense 26.1 changelog confirms the new rules GUI, though not when the tree view was introduced.
- "Nearly three-quarters of administrators ... four hours or less per week" could not be traced to a study and is unverified.
- "Raja et al." most likely refers to Raja, Hawkey and Beznosov's SOUPS studies of personal-firewall mental models. Those concern desktop personal firewalls, not network firewall GUIs.
- The brief describes enterprise, multi-admin firewalls. vyview's personas (P1–P6) read one VyOS router, so its scaling thresholds (12–15 zones) are adapted, not measured for VyOS.
