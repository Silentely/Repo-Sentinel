# RepoSentinel Design System Contract (`DESIGN.md`)

> Project-local visual identity and design engineering contract for **RepoSentinel** (self-hosted GitHub repository watchtower & operations console).

## 1. Product Identity & Context

- **Product**: RepoSentinel — self-hosted GitHub repository watchtower platform (Go single-binary + embedded React 19 management console).
- **Target Users**: Solo open-source maintainers, small engineering teams, and self-hosted infrastructure operators.
- **Primary Jobs**:
  1. **Triage at a glance**: Verify system health (DB, storage, Outbox queue, GitHub API quota, AI budget, Jev decision engine) and answer *"Is everything healthy right now, and what happened today?"*.
  2. **Operational inspection**: Scan and act on Issues, Pull Requests (with AI review reports), Actions CI failures, Security Alerts (Dependabot / Code Scanning / Secret Scanning), Webhook deliveries, and Star Releases.
  3. **Pipeline & channel ops**: Configure GitHub App onboarding, multi-channel notification routing (Telegram, Slack, Feishu, WeCom, DingTalk, Bark, Webhook), quiet hours, and retry dead-letter Outbox deliveries.
- **Usage Context**: High-frequency desktop operations (1024px–1440px+) plus quick mobile / Telegram Mini App incident checks (390px). Requires both crisp **Daylight Watch** (light mode) and eye-friendly **Night Watch** (dark mode).

## 2. Visual Personality & Non-Goals

### Desired Attributes
1. **Calm Watchtower Precision (沉静哨塔的精密感)**: Quiet, neutral architectural surfaces when healthy; unmistakable semantic signals when degraded, lagging, or alerted.
2. **Tabular Ledger Clarity (台账级可读性)**: 1px structural hairlines, tabular monospace telemetry (`tabular-nums`), and scannable row rhythms over nested boxes.
3. **Mineral Slate & Signal Verdigris (矿物青石与信号铜绿)**: An authentic, restrained watchtower palette anchored in cool mineral slate and deep verdigris teal (`#0F766E` light / `#2DD4BF` dark) — distinct from generic SaaS indigo/violet and playful retro themes.
4. **Instrument-Grade Tactility (器物级交互反馈)**: Crisp 1px borders, subtle elevation shifts, and fast purposeful transitions (`140ms–200ms`) that respect `prefers-reduced-motion`.

### Explicit Non-Goals (Patterns to Avoid)
- **No retro neo-brutalism or cartoon decor**: Eliminate thick `2.5px` black ink outlines, hard `6px 6px 0` offset shadows, cream paper dot-grids, and decorative pixel-art sheep/flowers/houses that compete with operational telemetry.
- **No generic AI/cyber-SaaS clichés**: No purple-pink hero gradients, no glassmorphism blur cards everywhere, no decorative glowing neon badges.
- **No hollow bento dashboards**: Do not waste above-the-fold space on oversized decorative hero banners or marketing-style stat boxes; preserve operational density.
- **No zebra-striped noise**: Use 1px hairline row dividers and subtle row hover tint instead of heavy alternating stripes.

## 3. Chosen Direction & Rejected Alternatives

- **Chosen — Direction A: Watchtower Ledger (哨塔台账 / 矿物青石)**
  - Retains the proven 228px grouped left rail (5 operational groups + live semantic count badges) paired with a slim 56px top telemetry bar (`⌘K` command palette, readiness status beacon, theme switch, admin session) and a hairline-structured main workspace.
  - Introduces a unified **Telemetry Ribbon** in the dashboard header, a **two-tier Metric Ledger** (primary actionable incident/work-item counters with left semantic signal bar + compact secondary infrastructure strip), and crisp hairline-divided event/outbox ledgers.
  - **Rationale**: Best fit for 12 operational routes with live badges, high information density, dual light/dark parity, and zero breakage of existing TanStack Router routes and accessibility/E2E contracts.
- **Rejected — Direction B: Horizontal Top-Tab Command Deck (Pure Monochrome)**
  - Rejected because 12 routes with live counters wrap and overflow at 1024px–1280px and degrade mobile drawer ergonomics.
- **Rejected — Direction C: Editorial Swiss Report (Single-Column Serif)**
  - Rejected because 64–96px editorial whitespace and oversized display serifs starve above-the-fold operational visibility during incident triage.

## 4. External References, Roles & Boundaries

All references were inspected via installed design skills (`ui-ux-pro-max`, `emblematic`) and live MCP servers (`inspo`, `emblematic`). Only underlying structural and token principles were adapted; no third-party brand assets or complete templates were copied.

| Reference | Source / ID | Role | Adopted Principle | Explicitly Not Copied |
|---|---|---|---|---|
| **Tailscale** | `emblematic: tailscale.com` (`https://tailscale.com/`) | Light-mode infrastructure surface discipline | Calm off-white canvas (`~97% L`), crisp `#FFFFFF` elevated cards, 1px hairline borders, high-contrast charcoal ink (`>12:1`), monochrome-first restraint with functional signals | Warm pinkish-stone tint, marketing hero gradients, 16px rounded pill cards |
| **Axiom** | `emblematic: axiom.co` (`https://axiom.co/`) | Dark-mode observability & telemetry geometry | Deep low-glare dark surfaces, compact `6px` control radius, 1px structural borders, pairing crisp sans UI with monospace telemetry labels (`13px` mono) | Pure `#090909` pitch-black background, orange `#DA5C2B` brand accent |
| **n8n** | `emblematic: n8n.io` (`https://n8n.io/`) | Mono uppercase section/telemetry labeling | Uppercase mono micro-labels (`letter-spacing: 0.06em`) separating structural sections from dense content | `24px` bubble corners, pastel pink CTA `#FFBCCA` |
| **Inspo Table Archetype & Deno/Biome** | `inspo: recommend` (`table` reference component; `deno.com`, `biomejs.dev`) | Operational list & table readability | Tabular spec-sheet rhythm: thin 1px horizontal rules, mono metadata tags, no zebra striping, subtle row hover highlight for horizontal eye-tracking | Marketing landing layout, bright cyan/electric-blue accents |
| **UI/UX Pro Max** | Local `ui-ux-pro-max` (`--design-system --density 8 --motion 3`) | Operations density, motion & a11y rules | Dense dashboard spacing scale, honest live-telemetry freshness labeling, `150–200ms` transitions, WCAG 2.2 AA contrast & `prefers-reduced-motion` | Neon green `#16A34A` primary / red `#DC2626` CTA combination |

## 5. Information Architecture & Page Archetypes

- **App Shell (`web/src/app/root-layout.tsx`)**:
  - **Left Rail (`232px` desktop, slide-over drawer `≤640px`)**: Brand header with geometric Watchtower Radar/Shield mark (`RS`) + 5 grouped navigation sections (`概览` / `工作区` / `通知` / `追踪` / `系统`) with active left accent rail and right-aligned tabular count pills.
  - **Top Telemetry Bar (`56px` sticky)**: Contextual breadcrumb/title on the left; `⌘K` command palette trigger, GitHub repo link, live service readiness indicator (`health-pill`), theme switcher, admin identity pill, and logout action on the right.
  - **Clean Footer**: Minimalist single-line technical colophon (`RepoSentinel · 自托管 GitHub 仓库值守平台`), no decorative scenery.
- **Page Archetypes**:
  1. **Watchtower Overview (`/`)**: Telemetry header (eyebrow + freshness beacon + subsystem diagnostic badges + manual refresh) → Conditional onboarding checklist → Two-tier Metric Ledger → Collapsible operational panels (Star Trend chart, Recent Events ledger, Outbox Delivery ledger).
  2. **Operational List Views (`/issues`, `/pull-requests`, `/actions`, `/security`, `/repos`, `/notifications/outbox`, `/webhooks`, `/starred-releases`)**: `ListShell` header + unified filter/search toolbar + hairline-divided ledger rows with semantic status/severity pills and right-aligned contextual actions.
  3. **Configuration & Integration Views (`/notifications`, `/github`, `/settings`, `/about`)**: Structured settings cards with clear section headers, monospace secret/webhook readouts, and explicit save/test feedback.
  4. **Authentication Views (`/login`, `/setup`)**: Centered architectural auth panel on a subtle coordinate-grid canvas, paired with top-right GitHub + Theme controls and compact build-version colophon.

## 6. Design Tokens (`web/src/styles/tokens.css`)

### Color System

| Role | Light (`Daylight Watch`) | Dark (`Night Watch`) | Usage |
|---|---|---|---|
| `--bg-canvas` | `#f4f6f5` | `#0c1012` | App canvas & page background |
| `--bg-surface` | `#ffffff` | `#12181b` | Cards, panels, sidebar, topbar |
| `--bg-muted` | `#ebf0ee` | `#192126` | Secondary wells, input fills, hover states |
| `--bg-elevated` | `#ffffff` | `#171f24` | Popovers, tooltips, command palette, dialogs |
| `--border-subtle` | `#dce3e0` | `#243036` | Primary 1px structural hairlines |
| `--border-strong` | `#c2cdc8` | `#34444d` | Interactive control borders & focus hover |
| `--text-primary` | `#141b19` | `#e9f0ee` | Primary headings & data values |
| `--text-secondary` | `#475752` | `#9db0aa` | Secondary labels & descriptions |
| `--text-muted` | `#667872` | `#748882` | Timestamps, hints, uppercase group labels |
| `--accent` | `#0f766e` | `#2dd4bf` | Brand accent, active nav rail, primary CTA, links |
| `--accent-hover` | `#115e59` | `#5eead4` | Hover state for primary actions |
| `--accent-fg` | `#ffffff` | `#042422` | Foreground text on `--accent` |
| `--accent-soft` | `rgba(15, 118, 110, 0.10)` | `rgba(45, 212, 191, 0.14)` | Active nav fill & subtle brand highlight |
| `--success` / `--success-bg` / `--success-fg` | `#15803d` / `#e6f6ec` / `#14532d` | `#4ade80` / `#112e1d` / `#bbf7d0` | Healthy / ready / delivered / closed |
| `--warning` / `--warning-bg` / `--warning-fg` | `#b45309` / `#fef3db` / `#78350f` | `#fbbf24` / `#2f230b` / `#fde68a` | Lagging / degraded / shadow mode / pending |
| `--danger` / `--danger-bg` / `--danger-fg` | `#be123c` / `#fde8ec` / `#881337` | `#fb7185` / `#34131a` / `#fecdd3` | Critical / failed / dead-letter / circuit open |
| `--info` / `--info-bg` / `--info-fg` | `#0369a1` / `#e5f3fb` / `#0c4a6e` | `#38bdf8` / `#0d2536` / `#bae6fd` | Informational status & issue counters |

### Typography & Numeric Discipline
- **UI Sans (`--font-sans`)**: `"Inter", -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", sans-serif`
- **Telemetry Mono (`--font-mono`)**: `"JetBrains Mono", ui-monospace, SFMono-Regular, "SF Mono", Menlo, Consolas, monospace`
- **Base scale**: `14px` UI body (dense operational legibility) with `1.55` line-height; page `h1` at `1.45rem` (`~20–22px`, `-0.025em` tracking); section `h2` at `0.95rem` (`600` weight); eyebrow/group labels at `0.72rem` mono uppercase (`0.08em` tracking).
- **Tabular numbers**: All KPI counters, badges, timestamps, rate limits, and storage figures enforce `font-variant-numeric: tabular-nums`.

### Geometry, Spacing & Elevation
- **Radii**: `--radius-control: 6px`, `--radius-card: 10px`, `--radius-dialog: 12px`, pills `9999px` (reserved strictly for status dots/beacons and count badges).
- **Borders**: Uniform `1px solid var(--border-subtle)` across cards, inputs, tables, and chrome.
- **Shadows**: Restrained architectural elevation (`--shadow-sm: 0 1px 2px rgba(15, 23, 20, 0.05)`, `--shadow-md: 0 8px 24px -6px rgba(15, 23, 20, 0.10)`); in dark mode rely primarily on surface lightness steps and crisp 1px borders.
- **Z-Index Hierarchy**: Standardized overlay ladder in `tokens.css` — `--z-sticky: 20`, `--z-mobile-nav-scrim: 55`, `--z-mobile-nav: 60`, `--z-tooltip: 80`, `--z-drawer: 100`, `--z-dialog: 110`, `--z-palette: 120`, `--z-toast: 140`.

### Overlays, Drawers & Feedback Patterns
- **LIFO Modal Stack & Portals**: `SlideOverDrawer`, `ConfirmDialog`, `CommandPalette`, and `ShortcutsDialog` render into `document.body` via `createPortal` and register in the global LIFO stack (`useModalLayer`), handling ref-counted scroll locks with scrollbar compensation, `Escape` dismissal for the topmost layer only, focus restoration, and nested modal safety. Global single-key shortcuts (`/`, `?`, `G ...`) automatically yield whenever `hasOpenModalLayer()` is active.
- **Slide-Over Drawers (`SlideOverDrawer` / `DetailDrawer`)**: Standardized `sm` / `md` / `lg` width tokens, sticky header actions, optional previous/next record navigation (`Alt + ↑ / ↓`), sticky action `footer`, pending `busy` lock, and unsaved `dirty` form guard confirmation (`ConfirmDialog` on overlay click, `×`, or `Escape`, while explicit Cancel buttons discard immediately).
- **Confirmation & Non-Blocking Feedback**: Destructive or batch actions route through async `ConfirmDialog` (locking dismissal while pending, surfacing inline `ErrorAlert` on rejection, optional text-confirmation input, and focusing Cancel by default on danger variants). Completed mutations emit global `ToastViewport` (`role="status"`, `MAX_TOASTS = 4`, hover/focus timer pause, optional async Undo actions), while page-scoped inline form validations remain next to their triggering inputs.

## 7. Signature Product Traits (Workflow-Derived)

1. **Watchtower Signal Rail**: Active navigation links and elevated-severity KPI cells use a crisp `3px` semantic vertical indicator bar (`--accent`, `--warning`, or `--danger`) rather than loud full-surface fills, enabling instant peripheral scanning.
2. **Unified Telemetry Strip**: The dashboard header combines live sync freshness (`FreshnessBadge`) and subsystem diagnostics (`DB`, `存储`, `Outbox`, `GH`, `AI`, `Jev`) into a single monospace-aligned instrument row with structured hover/focus inspection tooltips (`StatusTooltip`).
3. **Hairline Metric Ledger**: Key operational counts are arranged in a crisp hairline-divided grid (`status-grid`) with large tabular monospace numerals and subtle hover lift, paired with a compact secondary infrastructure band (`活跃仓库` / `基线中` / `已启用渠道`).
4. **Precision Technical Empty States**: Empty states use clean monochrome architectural Lucide icons inside a subtle hairline emblem well (replacing cartoon pixel scenery), keeping empty panels calm and consistent with populated views.

## 8. Responsive, Accessibility & Motion Rules

- **Breakpoints**: Desktop (`≥1024px`), compact desktop/tablet (`641px–1023px`), mobile (`≤640px`, off-canvas modal navigation drawer with focus trap and Escape dismissal).
- **Accessibility**: WCAG 2.2 AA contrast on all text/surface pairs in both light and dark themes; `2px solid var(--accent)` visible `:focus-visible` ring with `2px` offset; non-color status cues (icons, dots, text labels alongside color); preserved ARIA roles and live regions.
- **Motion**: Fast, restrained Watchtower Ledger motion choreography governed by shared Bezier easing curves (`web/src/lib/motion.ts` & `tokens.css`: `--ease-enter: cubic-bezier(0.16, 1, 0.3, 1)`, `--ease-snap: cubic-bezier(0.22, 1, 0.36, 1)`, `--ease-exit: cubic-bezier(0.4, 0, 1, 1)`, `--ease-tactile: cubic-bezier(0.34, 1.56, 0.64, 1)`) and high-damping springs (`snappy`, `panel`, `gentle`). Wrapped globally in `<MotionConfig reducedMotion="user">`; uses `NumberFlow` for tabular rolling telemetry, `dnd-kit` for sortable dashboard panels, Motion layout pills for sidebar/tab/view indicators, Animate UI / Magic UI primitives for switches, action buttons, copy buttons, progress bars/rings, React Bits-inspired restrained `RevealText` and auth ambient grid, and `LiquidGlassSurface` strictly limited to sticky topbar and floating `⌘K` Command Palette (Chromium SVG edge displacement with crisp frosted fallback). Full `@media (prefers-reduced-motion: reduce)` downgrade throughout.
