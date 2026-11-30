## Project Task Tracking (ptm)

This repository uses `ptm` (project `LOW`, replacing the legacy `TODO.md`) as its task & dependency source of truth.
- Run `ptm guide` for the full CLI manual and `ptm next --json` at the start of each session.
- Always load `ptm context <KEY> --json` before working on a task.
- Never execute or close `for: user` tasks yourself: present them clearly to the user and record answers via `ptm resolve <KEY> --by-user --resolution "..."`. This includes author-owned work such as `std/json/json.ll` and the hand-written `std/collections` files (`ptm user-queue` lists them).
- When code changes invalidate planned tasks, run `ptm flag-update <KEY> --reason "..."` (recursively flags all subtasks).
