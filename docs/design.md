# LLM Tutor Design: Hybrid Context and Eureka Scaffolding

**Date:** 2026-12-10  
**Status:** Draft for review

## 1. Intent and Why

`llm-tutor` is a personal programming tutor that lives inside the user's code editor (Neovim and Zed) via the Agent Client Protocol (ACP).

Most AI coding tools fail learners in one of two opposite ways:
1. **Coding assistants** hand over finished, copy-pasteable solution code, which bypasses the struggle where real understanding forms.
2. **Strict Socratic quiz bots** withhold concepts the learner has never seen, turning unfamiliar topics into a frustrating guessing game with high cognitive load.

`llm-tutor` acts like a skilled human teacher instead. It guides the learner toward a **eureka moment** where they connect the final dot themselves. When a mental model is missing, the tutor explains the underlying concept clearly with a small toy example or diagram; when the learner has the pieces, it directs their attention to the specific tension in their own code and asks one focused bridge question.

Sessions adapt dynamically to what the learner needs in the moment, moving fluidly between **guided curriculum lessons** and **in-the-flow coaching on a real project**, with near-zero bookkeeping or cognitive load for the user.

---

## 2. Goals, Non-Goals, and Anti-Goals

### Goals
- **Zero-friction workspace awareness:** Automatically see the project directory, git changes, and editor-attached files/selections over ACP without requiring manual copy-pasting.
- **Dynamic session posture:** Shift smoothly within a single conversation between concept explanation, forensic debugging, code review, and architecture discussion without requiring manual mode switches.
- **Seamless curriculum and project support:** Support both structured lesson plans (`lesson-plans/*.md`) and ad-hoc questions on real codebases in the same chat interface.
- **Persistent learner memory:** Maintain cross-session state (`progress.json`, `learner-profile.json`, `scratchpad.json`, `learning-events.jsonl`) across projects and editor restarts.
- **Responsive streaming UX:** Stream tutor replies token-by-token to the editor panel instead of blocking silently until a full turn completes.
- **Hard read-only boundary on user code:** Allow the tutor to read files inside the active editor workspace while making it structurally impossible for the tutor to edit user code or run arbitrary commands.

### Harness targets

Google Antigravity (Agy), Codex, Claude Code, and Pi are all intended integration targets. The teaching contract, learner state, workspace context, and editor experience belong to the tutor rather than any one provider. Each integration must be investigated for its actual headless or agent interface, instruction loading, tool access, streaming, cancellation, and session support; the Claude CLI flags below are Claude-specific examples, not a universal integration contract. Feasibility and the mechanism for integrating Google Antigravity and Pi remain to be established.

The existing code has a working Claude Code harness and a Codex scaffold whose query method is not implemented; it has no Antigravity or Pi harness. OpenCode and Hermes are existing scaffolds, not replacements for the four intended targets.

### Non-Goals
- **Custom editor UI rendering:** Editor chat rendering belongs to ACP clients (Zed's Agent Panel and Neovim ACP plugins such as `codecompanion.nvim`). The bespoke Neovim floating window is deprecated once ACP reaches parity.
- **Multi-tenant or cloud deployment:** The daemon runs locally for a single developer.
- **Identical integration mechanics:** The four targets need not expose the same CLI flags or protocols. Support is subject to verifying each product's available interfaces and ability to enforce the tutor's read-only boundary.

### Anti-Goals (Failure Modes)
- Writing or supplying exact solution code for the learner's active bug, diff, or exercise (unless the learner explicitly invokes the escape hatch).
- Interrogating the learner about terminology or mechanics they have not been introduced to yet.
- Forcing the learner to run bookkeeping commands (`set-soul`, `set-concept`, pasting diffs) just to have a productive session.
- Mutating global user configuration files outside `llm-tutor`'s own data directory (such as `~/.claude.json`).

---

## 3. Constraints

- **Transport split:** ACP (JSON-RPC 2.0 over stdio) faces the editor; MCP faces inward to the child AI CLI harness.
- **Lifecycle split:** Editors spawn one ACP adapter process per workspace window and terminate it when the window closes. Learner memory and harness coordination live in the persistent `knumble-tutor` daemon fronted by the thin `knumble-acp` stdio binary over a Unix domain socket (`/tmp/llm-tutor.sock`).
- **Preserve the tutor contract:** Tutoring turns must always flow through `knumble-tutor` rather than the editor's built-in default assistant so `MENTOR.md`, soul playbooks, and workspace write restrictions remain intact.

---

## 4. Approaches Considered

The central architectural question is how workspace code, lesson plans, learner memory, and teaching postures ("souls") reach the LLM on each turn.

### Approach A: Pure Pull (Agent-Driven via MCP)
`CLAUDE.md` holds only `MENTOR.md`. Every other piece of context (learner profile, git diff, workspace files, active soul, lesson concept) is fetched by the LLM on demand through read-only MCP tools.
- **Pros:** Maximum flexibility across mid-session pivots and multi-window setups; harness-agnostic.
- **Cons:** Almost every turn pays 2 to 3 sequential MCP tool-call round-trips before the tutor emits its first word, making ordinary conversation feel sluggish.

### Approach B: Pure Push (Daemon Pre-Assembles Everything)
On every turn, Go runs `git diff HEAD` in the workspace, picks a soul and concept using Go heuristics, and injects all context into the prompt stdin. MCP is used only to persist state updates.
- **Pros:** Fast per-turn response with no pre-reply tool calls; deterministic prompt contents.
- **Cons:** Go keyword heuristics are brittle at detecting subtle conversational shifts (for example, moving from a syntax question to an architectural tradeoff), and the tutor is blind to unmodified workspace files outside `git diff` unless the user manually attaches them.

### Approach C: Hybrid (Push the Hot Path, Pull the Cold Path) *(Selected)*
Push small, high-frequency essentials automatically on every turn; expose deeper workspace inspection, curriculum switching, and specialized soul playbooks as read-only MCP tools pulled on demand.
- **Why selected:** Normal turns answer immediately with zero extra tool-call overhead and zero user effort, while the tutor still has full read-only reach into untouched project files, lesson plans, and soul playbooks whenever a turn requires deeper context.

---

## 5. Detailed Design (Option C)

### 5.1 End-to-End Topology

```text
Editor (Zed Agent Panel | Neovim ACP client)
  |  spawns per workspace; JSON-RPC 2.0 over stdio (ACP)
  |  provides session Cwd, @file resources, slash commands
  v
knumble-acp (thin stdio bridge)
  |  forwards WorkspaceDir + attachments + cancel signals
  |  streams response chunks over /tmp/llm-tutor.sock
  v
knumble-tutor (persistent Go daemon)
  |-- Hot-path context builder (learner snapshot + bounded git diff + active concept)
  |-- Content manager (MENTOR.md, souls/, lesson-plans/)
  |-- Learner state stores (progress, profile, scratchpad, events, sessions)
  |-- Harness supervisor (provider-specific adapters; common tutoring contract)
  +-- Local MCP server (127.0.0.1:7890) <-- child AI CLI calls read/state tools
```

### 5.2 The Teaching Contract (`MENTOR.md` and `souls/`)

`MENTOR.md` defines the universal **Eureka Scaffolding Protocol**:

1. **Distinguish missing concepts from application gaps:**
   - If the learner lacks an underlying concept or syntax rule, explain the mental model concisely first using a small standalone toy example or ASCII/Mermaid diagram (never solving their actual code), then ask one check/bridge question applying it back to their task.
   - If the learner already has the pieces (or is debugging unexpected behavior), skip the lecture: anchor on observable evidence in their code/output and ask one question that spotlights the contradiction or state transition.
2. **One bridge question per turn:** Never stack multiple questions in one reply. Ask the single question most likely to trigger recognition.
3. **Graduated hint ladder (Levels 0 to 3):**
   - *Level 0 (Orient):* Point to a region or behavior and ask what the learner predicts or observes.
   - *Level 1 (Narrow):* Supply the relevant mental model or narrow focus to a specific line/invariant, then ask what happens under a concrete input.
   - *Level 2 (Analogy / Toy Example):* Show a 3-to-6 line toy snippet demonstrating the exact mechanism in isolation, then ask how their code differs.
   - *Level 3 (Direct Walkthrough + Teach-Back):* Triggered after 3 consecutive stalled turns on the same step or when the learner uses the escape hatch (for example, *"just show me"* or *"give me the answer"*). Walk through the concrete fix clearly, then ask the learner to explain why it works in their own words or apply a small variation before marking the concept demonstrated.
4. **Hard answer boundary:** Writing finished replacement code for the learner's active file/exercise before Level 3 is prohibited. No empty filler praise (*"Great question!"*).

**Role postures (`souls/`):**
- `CLAUDE.md` embeds `MENTOR.md` plus a brief routing table describing each soul (`concepts-tutor`, `debugging-coach`, `code-review`, `algorithms-tutor`, `architecture-tutor`, `backend-engineer`, `systems-tutor`).
- Complete playbooks are written first for the three primary postures (`concepts-tutor.md`, `debugging-coach.md`, `code-review.md`). When a turn enters specialized territory (or a curriculum concept maps to a specific soul), the tutor pulls the full playbook via `get_soul` (or receives it automatically when a mapped curriculum concept is active).

**Content sync rule *(Design call)*:**
- Currently `setup.Run` copies embedded markdown files into `DataDir` once and never updates them, which leaves old placeholder files active forever after repo updates.
- Change content loading so embedded `MENTOR.md`, `souls/`, and `lesson-plans/` serve as the authoritative built-in defaults, while `DataDir` holds an optional `overrides/` directory (or tracks content hashes so unmodified seeded files upgrade cleanly when the binary updates, while user-edited files are preserved).

### 5.3 ACP Bridge (`knumble-acp` and `internal/app/acp`)

1. **Capability advertisement (`Initialize`):**
   - Advertise `AgentCapabilities{PromptCapabilities: PromptCapabilities{EmbeddedContext: true}}` so ACP clients send inline `Resource` blocks when the learner attaches `@file` references or editor selections.
2. **Per-session workspace tracking (`NewSession`):**
   - Record `SessionId -> SessionMeta{Cwd: params.Cwd, AdditionalDirs: params.AdditionalDirectories}` in memory on `Agent`.
   - Emit an initial `AvailableCommandsUpdate` notification advertising optional convenience slash commands:
     - `/help`: Show what commands and study modes exist.
     - `/progress`: Show active track, demonstrated concepts, and review queue.
     - `/track`: List lesson plans, switch active track (`/track programming-fundamentals`), or clear the active track (`/track off`) for pure ad-hoc project sessions.
     - `/next`: Advance to or inspect the next concept in the active track.
     - `/end`: Summarize and close the current study session.
3. **Rich prompt extraction and cancellation (`Prompt` & `Cancel`):**
   - Extract `Text` blocks, inline `Resource` blocks (URI + text), and `ResourceLink` URIs from `PromptRequest.Prompt`.
   - Forward `SessionID`, `WorkspaceDir` (`Cwd`), `AdditionalDirs`, `Message`, and `Attachments` to the daemon.
   - Track active `context.CancelFunc` per `SessionId` in `Agent.Prompt`; when `Agent.Cancel` arrives from the editor, invoke that session's cancel function so the Unix socket request aborts and `exec.CommandContext` terminates the in-flight `claude` process.

### 5.4 Hot-Path Push (Daemon Turn Context Builder)

Expand `request.Request` to carry `WorkspaceDir`, `AdditionalDirs`, and `Attachments`.

On every normal tutoring turn, `Tutor.Handle` registers the session's allowed workspace roots and builds a compact **Turn Context Header** prepended to the user prompt:
1. **Learner snapshot (from in-memory stores):** Learner goal/experience (if recorded), active `CurrentTrack` + parsed active concept spec (including its mapped soul playbook excerpt if a concept is currently in progress), and current session scratchpad notes. Because this comes straight from in-memory `Repo` structs, it costs <1ms and removes the mandatory `get_learner_context` tool call on turn 1.
2. **Workspace snapshot (from `WorkspaceDir`, when present):**
   - Detected primary language(s) in the workspace or modified files.
   - `git status --short` and `git diff HEAD` executed in `WorkspaceDir` with a short timeout and a bounded byte cap (for example, 12 KB). If the diff exceeds the cap, include `--stat` plus the first budget slice and note that `get_workspace_diff` / `read_workspace_file` can inspect specific files.
3. **Explicit editor attachments:** Any `@file` or selection blocks sent by ACP.

**Fast-path slash commands *(Design call)*:**
- Read-only status commands (`/help` and `/progress`) are handled directly in Go by `Tutor.Handle` and returned immediately (<5ms) without spawning an LLM turn.
- State/coaching commands (`/track`, `/next`, `/end`) update or inspect state and run through the tutor (or deterministic handler + tutor prompt) so the tutor immediately greets the new concept or writes its end-of-session summary.

### 5.5 Cold-Path Pull (Expanded MCP Server on `127.0.0.1`)

**Network binding *(Design call)*:** Change the default `MCPAddr` from `:7890` (all interfaces) to `127.0.0.1:7890` so learner state and workspace file-reading tools are reachable only from localhost.

Add the following read-only and curriculum MCP tools alongside the existing learner-memory tools in `internal/app/mcp/server.go`:

#### Workspace Read-Only Tools (Jailed to Session Roots)
Every workspace tool requires `session_id`. The daemon looks up the allowed root directory (`WorkspaceDir` + `AdditionalDirs`) registered for that `session_id`, resolves symlinks via `filepath.EvalSymlinks`, and rejects any path escaping those roots.
- `list_workspace_files(session_id, subdir?)`: Lists files/directories inside the workspace (respecting `.gitignore` / skipping `.git`, `node_modules`, `vendor`, binaries).
- `read_workspace_file(session_id, path, start_line?, end_line?)`: Reads a line range from a workspace file with a safe line/byte ceiling.
- `search_workspace(session_id, query, subdir?)`: Performs a fast read-only text/regex search across workspace source files and returns matching `file:line: snippet` hits.
- `get_workspace_diff(session_id, path?)`: Returns the full diff for a specific file when the hot-path diff summary was truncated.

#### Curriculum & Soul Tools
- `list_lesson_plans()`: Parses frontmatter (`id`, `title`, `language`, `status`) and concept counts from all available lesson plans so stub tracks are clearly distinguished from ready tracks.
- `set_lesson_track(track_id, concept_id?)`: Sets `CurrentTrack` and `TrackPosition` in `progress.json` (or clears `CurrentTrack` when `track_id` is `"off"` / `"none"` so an old lesson track never hijacks an unrelated real-project session). If a learner selects a track whose frontmatter marks it as a stub, returns its learning goal and topic areas while explaining that structured concept exercises are not authored for that track yet.
- `get_concept(concept_id?)`: Parses the markdown lesson plan and returns the full structured entry (`Objective`, `Diagnostic`, `Exercise`, `Misconception`, `Evidence`, `Transfer`, `Soul`) for either the requested `concept_id` or the learner's next undemonstrated concept in `CurrentTrack`.
- `get_soul(name)`: Returns the full markdown playbook for any named soul (`concepts-tutor`, `debugging-coach`, `code-review`, etc.).

#### Existing State Mutation Tools (Retained & Tightened)
- `get_learner_context` (kept available if the model wants a fresh full dump mid-turn)
- `update_concept_state` (updated so setting `LastSeen` timestamp works and marking the active concept `demonstrated` advances `TrackPosition` cleanly)
- `update_learner_identity`, `update_working_context`, `update_working_style`
- `write_scratchpad`, `append_learning_event`, `end_session` (scratchpad entries are scoped by `session_id` so ending one editor window session does not wipe notes for another open window)

### 5.6 Streaming, Subprocess Isolation, and Session Recovery (`internal/app/harness`)

The following Claude-specific steps illustrate one adapter. Equivalent behavior must be designed and verified separately for Google Antigravity, Codex, and Pi. Do not assume each supports MCP, subprocess execution, tool restrictions, or session resumption in the same way. If a target cannot enforce the read-only boundary, its integration must not claim that guarantee.

1. **Subprocess-scoped MCP registration and built-in tool lockdown:**
   - Remove `registerClaudeMCP` (which mutates `~/.claude.json`).
   - Instead, write `<DataDir>/mcp-config.json` pointing to `http://127.0.0.1:7890/sse` and pass `--mcp-config <DataDir>/mcp-config.json --strict-mcp-config --tools ""` alongside `--allowedTools` to `claude`. Passing `--tools ""` disables all built-in host tools (`Bash`, `Edit`, `Write`, `Read`) so the subprocess can act only through `llm-tutor`'s MCP surface, and normal `claude` runs outside `llm-tutor` remain untouched.
2. **Token streaming without JSON-schema head-of-line blocking *(Design call)*:**
   - Currently `--json-schema` wraps the entire tutor answer inside a JSON object (`{message, response_type, hint_level}`), preventing progressive markdown streaming while `knumble-acp` discards everything except `message` anyway.
   - Drop `--json-schema` on conversational turns so `claude` emits natural markdown text deltas via `--output-format stream-json` (while still recording structured `hint_level`, `tutor_response_type`, and `concept_id` via `append_learning_event`).
   - Add `QueryStream(ctx context.Context, req request.Request, onDelta func(text string) error) (response.Response, error)` to `Harness` and a streaming endpoint (`POST /tutor/stream` returning NDJSON chunks over the Unix socket; keep `POST /tutor` buffered wrapper until the legacy Lua plugin is retired). `knumble-acp` calls `conn.SessionUpdate` as each chunk arrives.
3. **Persistent session mapping & `decideResumeRecovery`:**
   - Persist `editorSessionID -> claudeUUID` in `<DataDir>/sessions.json` so daemon restarts preserve multi-turn continuity.
   - Implement `decideResumeRecovery` in `internal/app/harness/resume_recovery.go`:
     - If stderr indicates an unknown/missing/expired session conversation, return `recoveryStartFreshAndNotify` (and because the hot-path header includes `progress`, `profile`, and `scratchpad`, even a restarted conversation retains pedagogical context!).
     - For rate limits, network failures, context cancellation (`ctx.Err() != nil`), or invalid CLI flags, return `recoveryFail` so valid conversation state is never thrown away on a transient blip.

---

## 6. What Is Left to the Builder

- Exact byte/line caps for hot-path `git diff` truncation (recommended ~12 KB) and `read_workspace_file` windowing (recommended ~300 lines per call).
- Markdown parser implementation details for `lesson-plans/*.md` (frontmatter + `### <CONCEPT-ID>:` section splitter).
- Exact NDJSON event envelope between `POST /tutor/stream` on the daemon socket and `knumble-acp`.
- Verification of exact `claude` CLI streaming flags (`--output-format stream-json --verbose --include-partial-messages`) against the locally installed Claude Code version during implementation.
