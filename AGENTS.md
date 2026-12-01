## Project Task Tracking (ptm)

This repository uses `ptm` (project `LOW`, replacing the legacy `TODO.md`) as its task & dependency source of truth.
- **Always use the `ptm` MCP server (`ptm_*` tools)** with `project: "LOW"` (or `cwd: "/Users/thekingoflimbs/Developer/Lowlight"`) instead of running `ptm` in the shell (workspace sandboxes block direct CLI access to `~/.local/share/ptm/ptm.db`). Fall back to the `ptm` CLI (`--json`) only if no MCP server is configured.
- Call `ptm_guide` for the full manual and `ptm_next` (`project: "LOW"`) at the start of each session.
- Always load `ptm_context` before working on a task, call `ptm_start` when starting, and `ptm_done` when finished.
- Never execute or close `for: user` tasks yourself: present them clearly to the user and record answers via `ptm_resolve` (`by_user: true`, `resolution: "..."`). This includes author-owned work such as `std/json/json.ll` and the hand-written `std/collections` files (`ptm_user_queue` lists them).
- When code changes invalidate planned tasks, call `ptm_flag_update` with `reason` (recursively flags all subtasks).
