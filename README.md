# LLM Tutor

A personal programming tutor for Neovim and Zed built on the Agent Client Protocol (ACP).

Instead of handing over copy-pasteable code or turning unfamiliar topics into a blind quiz, `llm-tutor` guides you to the **eureka moment** where you connect the final dot yourself. When a concept is new, it explains the mental model clearly with a small toy example; when you already have the pieces, it points your attention to the tension in your own code and asks one focused bridge question.

Sessions adapt dynamically to what you need in the moment, moving smoothly between structured curriculum tracks and real-world project debugging with minimal cognitive load.

## Architecture

`llm-tutor` is designed around a **hybrid push/pull context model** ([docs/design.md](docs/design.md)). This is a proposed architecture; several parts are not yet implemented.

```text
Editor (Zed Agent Panel | Neovim ACP client)
  |  JSON-RPC 2.0 over stdio (ACP: workspace cwd, @file context, slash commands)
  v
knumble-acp  (thin stdio adapter)
  |  streams turns over /tmp/llm-tutor.sock
  v
knumble-tutor  (persistent Go daemon)
  |-- Hot-path push: attaches learner snapshot, active concept, and bounded git diff
  |-- Teaching contract: MENTOR.md + role-specific souls/ + lesson-plans/
  |-- Learner memory: ~/Documents/llm-tutor/ (progress, profile, scratchpad, events)
  |-- Harness runner: provider-specific integrations (Antigravity, Codex, Claude Code, Pi targeted)
  +-- Local MCP server (127.0.0.1:7890)
        |-- Read-only workspace tools jailed to the session's project directory
        |-- Curriculum & soul lookup tools (get_concept, set_lesson_track, get_soul)
        +-- State persistence tools (progress, profile, scratchpad, event log)
```

- **Hot-path push:** Every turn automatically includes a compact learner snapshot and a bounded workspace `git diff` so ordinary back-and-forth needs zero extra tool calls and zero manual copy-pasting.
- **Cold-path pull:** When a turn touches unmodified project files, switches curriculum tracks, or shifts teaching posture (for example, from concept learning to forensic debugging), the harness pulls deeper context through read-only MCP tools while remaining structurally unable to edit your files.

The current implementation has a Claude Code harness and an unimplemented Codex query scaffold. Antigravity and Pi integrations are intended but have not yet been designed or implemented; their available interfaces and ability to enforce the read-only boundary need investigation. OpenCode and Hermes are also existing scaffolds.

## Setup

1. Build both the daemon and the ACP bridge:

```bash
make build
```

2. Run `knumble-tutor` once to seed `~/Documents/llm-tutor/config.json` (or set `LLM_TUTOR_DATA` to choose another data directory), verify `"harness": "claude-code"`, and start the daemon:

```bash
./bin/knumble-tutor
```

3. Register `./bin/knumble-acp` as an ACP agent server in Zed (`agent_servers` in `settings.json`) or your Neovim ACP client (such as `codecompanion.nvim`).

## Shared learner memory

Run the memory service without starting any AI provider:

```bash
make build
./bin/knumble-tutor --memory-only
```

Connect an MCP-capable agent to `http://127.0.0.1:7890/mcp` (streamable HTTP) or `http://127.0.0.1:7890/sse` (legacy SSE), using the transport supported by that agent. The normal tutor daemon also serves these endpoints, so run either the daemon or memory-only mode, not both on the same address. Existing configurations can override the address with `mcp_addr`; check it if the URLs differ. The service has no authentication, so keep it bound to localhost.

Agents share the same learner profile, concept progress, session summaries, and learning-event log. They can call `get_learner_context` to read the profile and progress, and the update tools to record what they learn. Session scratchpad notes are isolated by `session_id`: pass a stable, unique session identifier to `get_learner_context`, `write_scratchpad`, and `end_session`. Calls without an identifier use a shared legacy scratchpad. Previously stored scratchpads are preserved under their existing session ID (or the legacy empty ID).

Connecting a provider and instructing it to use these tools is a separate setup step; support for each target's MCP configuration has not yet been verified. The service does not automatically import an agent's conversation history, and the event log is append-only rather than included in `get_learner_context`.

## Embedded Lesson Plans

- [Programming Fundamentals](internal/app/content/lesson-plans/programming-fundamentals.md): 10 concepts, language-agnostic entry track (complete)
- [Algorithms and Data Structures](internal/app/content/lesson-plans/algorithms-and-data-structures.md): outline stub
- [Backend Engineering](internal/app/content/lesson-plans/backend-engineering.md): outline stub
- [Systems and Concurrency](internal/app/content/lesson-plans/systems-and-concurrency.md): outline stub
- [Architecture](internal/app/content/lesson-plans/architecture.md): outline stub
- [DevOps and Infrastructure](internal/app/content/lesson-plans/devops-and-infrastructure.md): outline stub

## Documentation

- [System Design & Architecture](docs/design.md): Full specification for the hybrid push/pull architecture and Eureka scaffolding contract
- [Decision Notes](notes.md): Chronological architecture and research notes
