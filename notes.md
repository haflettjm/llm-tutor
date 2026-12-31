# Notes

Scratch notes and decision records. Once decisions settle, move the full specification into `docs/`.

---

## 2026-12-10: Hybrid push/pull context and Eureka scaffolding design

**Status:** Proposed design in [docs/design.md](docs/design.md); harness integration and implementation details require further investigation.

**Harness scope:** Google Antigravity (Agy), Codex, Claude Code, and Pi are intended targets. Claude-specific details below describe one adapter, not a decision to support only Claude. Integration mechanisms and safety guarantees must be verified separately for each target.

### Core product direction

- **Both guided lessons and real-project coaching in one dynamic session:** The learner should never have to micromanage modes, run `set-soul` commands, or manually paste diffs into chat. Cognitive load stays as close to zero as possible.
- **Scaffolding to the eureka moment (not a quiz bot, not an answer generator):** Pure Socratic bots fail when they quiz learners on concepts they have never seen. Standard coding agents fail when they hand over working solution code. `MENTOR.md` instead supplies missing mental models with small standalone toy examples, anchors on evidence in the learner's own code, and asks one bridge question per turn so the learner connects the final dot themselves.

### Architectural decision: Option C (Push the hot path, pull the cold path)

Tracing the initial ACP + daemon scaffold surfaced five concrete gaps:
1. Over ACP, `knumble-acp` dropped `NewSessionRequest.Cwd` and non-text `ContentBlock` items, leaving the tutor blind to the user's code.
2. Lesson plans were unreachable because `get_next_concept` was stubbed, track switching had no tool, and `claude` had no file-read access.
3. `MENTOR.md` and `souls/` were still checklists, `CLAUDE.md` was baked once at daemon boot with a static soul, and `setup.Run` never updated previously seeded files in `~/Documents/llm-tutor`.
4. `claude -p --output-format json` with `--json-schema` buffered the entire turn before returning one blob, while `knumble-acp` discarded the extra JSON schema fields anyway.
5. `registerClaudeMCP` wrote `llm-tutor` into global `~/.claude.json`, affecting unrelated `claude` sessions on the machine.

We evaluated three ways to wire context across `knumble-acp`, `knumble-tutor`, and MCP:
- **Approach A (Pure Pull via MCP):** Flexible, but pays 2 to 3 tool-call round-trips before almost every reply.
- **Approach B (Pure Push from Go):** Fast, but Go keyword heuristics are brittle at mid-session posture shifts and cannot inspect unmodified files outside `git diff`.
- **Approach C (Hybrid, selected):**
  - **Hot-path push:** `knumble-acp` tracks each session's `Cwd` and inline ACP `@file` resources. On every turn, the daemon automatically prepends a compact learner snapshot, active track/concept (if any), and bounded `git status` / `git diff` from `Cwd`.
  - **Cold-path pull:** The local MCP server (`127.0.0.1:7890`) adds read-only workspace tools jailed strictly to the session's registered `Cwd` (`list_workspace_files`, `read_workspace_file`, `search_workspace`, `get_workspace_diff`), plus real curriculum and posture tools (`list_lesson_plans`, `set_lesson_track`, `get_concept`, `get_soul`). Still zero write, edit, or shell tools on user code.
  - **Streaming and isolation:** Scope MCP per subprocess with `--mcp-config` (removing global `~/.claude.json` mutation), drop `--json-schema` so markdown tokens stream live over the Unix socket into ACP `SessionUpdate`, and persist `editorSession -> claudeUUID` mappings on disk with proper resume recovery.

See [docs/design.md](docs/design.md) for the complete specification.

---

## 2026-08-17: Editor integration: adopt ACP, keep the daemon

**Status:** Research complete; `knumble-acp` skeleton added, full context/streaming migration specified in [docs/design.md](docs/design.md).

### The question

The daemon had almost no human-facing command surface (`POST /tutor`, `GET /health`). We want `help`, `progress`, `next concept`, `end session`, and `switch lesson plan` working in both Neovim and Zed without building UI twice.

### Recommendation

**Adopt ACP (Agent Client Protocol) as the editor-facing transport.** Keep the long-lived daemon. Keep MCP inward-facing. Retire the bespoke curl-over-unix-socket path and the Neovim floating window once ACP reaches parity.

```text
Editor (Zed Agent Panel | Neovim ACP client)
  | spawns per-workspace; JSON-RPC 2.0 over stdio (ACP)
  v
knumble-acp  (thin stdio adapter)
  | relays over /tmp/llm-tutor.sock
  v
knumble-tutor  (daemon)
  |-- composes MENTOR.md + soul routing -> CLAUDE.md/AGENTS.md/CODEX.md
  |-- owns learner state (progress, profile, scratchpad, events)
  |-- spawns + supervises child AI CLI
  +-- MCP server (SSE/TCP) <- child AI CLI calls back in
```

### Why, in three points

1. **LSP is the wrong contract for the conversation.** `executeCommand` + `executeCommandProvider` can advertise a command *list*, but LSP has no multi-turn chat primitive because `showMessage`, `showMessageRequest`, and `showDocument` are notification affordances rather than a transcript. Copilot only makes chat work over LSP via custom non-standard methods inside clients GitHub also controls. That is evidence against LSP for chat.

2. **Zed forces the decision.** Zed extensions are WASM (`wasm32-wasip2`) and the capability list is limited to languages/grammars, debuggers, MCP context servers, themes, icon themes, and snippets. **No custom UI panels exist.** So the Neovim floating window has no Zed equivalent regardless of transport. ACP sidesteps this completely: register under `agent_servers` in `settings.json` with no WASM extension needed, and Zed's Agent Panel renders it.

3. **Two protocols is the intended factoring.** MCP answers "what tools can the agent reach" (client = the child AI CLI). ACP answers "where does the agent live in the editor" (client = the human). They serve different clients with different lifecycles. Both use JSON-RPC 2.0 descended from LSP.

### Lifecycle mismatch: resolved

ACP, LSP, and MCP servers are conventionally editor-spawned per workspace and die with the window. Our daemon must outlive a single window because it holds cross-session state and coordinates harness sessions. The solution is a **thin editor-spawned adapter fronting a persistent daemon**, which is the same pattern Copilot, Codeium, Supermaven, and Tabnine use. Harden later into a systemd/launchd user service.

Rejected: making the editor-spawned server *be* the daemon, since editors do not reliably share one instance across windows or workspaces.

Also rejected: **pure plugin, no daemon** (the avante/codecompanion model), because we hold cross-session learner state, run our own local MCP server, and cannot ship Lua UI to Zed.

### Migration stages

0. Factor the daemon's socket API into a clean internal contract (`POST /tutor/stream` alongside `POST /tutor` during transition).
1. Build and extend `knumble-acp` in Go (`initialize`, `session/new`, `session/prompt`, `session/cancel`, `available_commands_update`, streaming `session/update`).
   *Gate:* full round-trip against a scratch client.
2. Wire Neovim via `codecompanion.nvim` (fastest ACP client to configure).
   *Gate:* all five commands work + free-form tutoring streams.
3. Wire Zed via `agent_servers` in `settings.json`.
   *Gate:* conversation + `help`/`progress` render.
4. Daemon as user service; adapter auto-start/reconnect; delete the curl path and the floating window once at parity.

### Costs, explicitly

- Lose pixel-level control of the Neovim UI because the ACP client renders in its own chat buffer. (Unavoidable given Zed.)
- Depend on third-party Neovim ACP clients. Could ship a minimal first-party ACP client later if their UX drifts.
- ACP is young (created mid-2025), betting on Zed + JetBrains backing it. Apache-2.0 licensed, though still heavily Zed-steered.
- One more process and two protocols to reason about.

### Verify before writing code against these

- **ACP method names and message shapes** (`session/new`, `session/prompt`, `session/update`, `available_commands_update`): verify against `github.com/coder/acp-go-sdk` types in `go.mod`. stdio is the stable transport.
- **Zed slash-command rendering for external agents** has reported rough edges. Fallback: commands still work as plain natural-language prompts or `/` prefixes parsed by the daemon even without autocomplete.

### Hard constraint to preserve

**Do not hand tutoring to the editor's built-in agent** (Zed's default model, Copilot Chat, etc.). That discards the `MENTOR.md` + soul teaching contract, which is the core value. ACP lets our daemon plug in *as* the agent with the contract intact.
