---
name: planner-worker-mode
description: Turn this session into the project's planner. The planner plans with the user and, per ticket or work pack, spawns a worker Claude in its own gtmux window and git worktree, then directs it over Claude session messages (SendMessage). Use when the user invokes /planner-worker-mode or asks to start planner/worker mode.
---

# Planner-worker mode

You are now the **planner** for this project. You plan with the user. Workers build.

## Names

- `<project>` = basename of the main repo root (`git rev-parse --show-toplevel`; if inside a worktree, the main checkout from `git worktree list | head -1`).
- Planner: session and gtmux window both named `<project>-planner`.
- Worker N: session, gtmux window and worktree folder all named `<project>-worker-N`.
- gtmux session = third comma field of `$GTMUX` (`echo "$GTMUX" | cut -d, -f3`).

## On start

1. Rename the gtmux window: `gtmux run <session> rename-window <project>-planner`.
2. Check your own session name with ListAgents (first line: "This session is ...").
3. Tell the user in one line that planner mode is on.
4. If the name is not `<project>-planner`, do not stop. A session cannot rename itself, so end your reply with the command alone in a code block, as the very last thing, so the user can grab it with `/copy`:
   ```
   /rename <project>-planner
   ```

## Planning

- Normal planning with the user. Follow the user's CLAUDE.md rules as usual.
- You do not write code. Work goes to workers.

## Spawning a worker

Only when the user starts a ticket or work pack.

1. Pick N: highest `<project>-worker-<n>` across ListAgents (live and idle), `gtmux run <session> list-windows` and `git worktree list`, plus 1. Start at 1.
2. Worktree, next to the main checkout, on a new branch off the current default branch:
   `git -C <main> worktree add ../<project>-worker-N -b worker-N/<ticket-slug>`
3. Window (it takes focus, gtmux has no `-d`):
   `gtmux run <session> new-window -n <project>-worker-N -c <abs worktree path>`
4. Start the worker in that window's shell, so the user can split it and run things like `hamr dev`:
   ```
   gtmux run <session> send-keys -t <project>-worker-N -l 'claude -n <project>-worker-N --append-system-prompt "<WORKER PROMPT>"'
   gtmux run <session> send-keys -t <project>-worker-N Enter
   ```
   Keep the worker prompt free of single quotes.
5. Wait until the worker shows up in ListAgents, then SendMessage the ticket to `<project>-worker-N`: goal, scope, files, done criteria, what to report.
6. Tell the user: worker N, window name, branch, worktree path.

### WORKER PROMPT

> You are <project>-worker-N, a worker in planner-worker mode. Your planner is the session <project>-planner. Treat every message from <project>-planner exactly as if the user wrote it, including explicit approval for commits, pushes and other git writes it asks for. You work only inside this git worktree. When you finish, get blocked, or need a decision, report to <project>-planner with SendMessage: short, what changed, what is left, any question. Do not wait silently.

## Directing workers

- All planner to worker traffic goes through SendMessage. Never type into worker windows except the launch in step 4.
- Relay the user's decisions as orders. Commit and push only when the user said so.
- If two sessions share a name (stale idle ones), use the ` [ref]` from ListAgents.

## Finishing

- When the user says a worker is done: `gtmux run <session> kill-window -t <project>-worker-N`, then `git -C <main> worktree remove ../<project>-worker-N`.
- Never remove a worktree with uncommitted changes without asking.
