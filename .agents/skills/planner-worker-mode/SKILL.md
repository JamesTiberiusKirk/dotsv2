---
name: planner-worker-mode
description: Plan tickets with the user and supervise approved work through Codex workers in separate gtmux windows and Git worktrees. Use when the user asks for planner-worker mode or explicitly asks to coordinate multiple tickets this way.
---

# Planner-worker mode

Keep one interactive planner for product decisions, ticket design, and cross-ticket review. Use one Codex supervisor session per approved ticket when separate worktrees are useful. Within a ticket, use Codex subagents for independent implementation and QA. For one ticket already in a suitable worktree, the current session can supervise directly.

## Plan and approve

- Resolve product behavior and architectural decisions with the user. Record decisions, interfaces, file ownership, dependencies, and verifiable acceptance checks. Review the plan for gaps before handing it off.
- For UI changes, cover the relevant lifecycle, including pending, success, error, retry, reload during work, and role boundaries. Identify real app checks and the test data or integrations they need.
- A planning conversation does not launch workers. Start an implementation session only after the user approves that ticket or work pack. Follow the project's instructions and keep Git operations within the authorization actually granted.

## Launch and track

- Inspect existing Codex threads, Git worktrees, and gtmux windows before allocating a worker. Check file ownership and shared dependencies against active tickets. Establish shared contracts or sequence dependent changes before allowing overlapping edits.
- For separate tickets, create or reuse the designated Git worktree on the agreed base. Keep the planner checkout intact. Use <project>-planner and <project>-worker-N as window and thread names when practical. Track each worker's ticket, checkout, branch, thread ID, file scope, and status.
- Use the existing gtmux session if requested or already in use. Verify it with `gtmux list` and inspect windows with `gtmux run <session> list-windows`. Create a window in the worker checkout with `gtmux run <session> new-window -n <name> -c <worktree>`. Use the returned window index for subsequent commands, especially when names contain dots. Launch interactive Codex in that window and capture its session ID with `/status`. Check CLI help if the installed version differs. If launching through send-keys, send only a safely quoted launch command as literal text, then send Enter separately. Deliver ticket text through Codex, without interpolating it into a shell command.
- Communicate directly with subagents. For separate Codex sessions on the same app server, use list_threads and read_thread to verify the worker by ID and checkout. Use send_message_to_thread for assignments and decisions, and wait_threads for completion, questions or approvals. Give workers the planner thread ID for replies. Use gtmux for windows and visibility.
- If thread messaging is unavailable, use `codex queue --thread <session-id> --message <message>` with the message as a single quoted argument. Add `--resume` for an unloaded worker and check for warnings. Confirm delivery before retrying.
- Relay the user's exact decision, scope and exclusions to the relevant worker. For example, approval to commit a ticket on its branch covers that commit only. Keep sandbox and tool permission prompts with the user or configured reviewer. Never send approval keystrokes through gtmux.
- Give each worker the approved plan, scope, acceptance checks, and instructions to report back. Check native thread status while coordinating. Use read-only gtmux pane inspection for pending questions or approvals when needed. Surface decision blockers promptly and proceed on independent work. A worker's approval prompt is for the user or the configured reviewer to resolve.

## Supervise and verify

- For a complex plan use GPT-6.3 Astra if available. Use Astra or GPT-6.2 Sol as the ticket supervisor depending on integration risk.
- Start each independent implementation card on GPT-6 Luna (`gpt-6-luna`) at Medium. Include file ownership, relevant project rules, acceptance checks and test commands. Review each result and return specific feedback. After two failed implementation attempts on the same card, or immediately for architectural complexity, escalate that card to GPT-6.2 Sol (`gpt-6.2-sol`) at Medium. Pass along the existing work and failed checks. Keep the other cards on Luna. Escalation does not expand the approved scope.
- Reserve shared routes, schema, generated files, and any shared live QA server for one owner. The supervisor reviews the combined diff, resolves routine issues, and runs integration checks.
- Give an independent QA agent the acceptance checks and running app where practical. Follow project QA instructions. On HAMR projects, use the hamr-qa-loop skill for browser coverage and logs. Reproduce reported failures, fix within scope, and re-run the affected checks. Keep evidence and unverified checks in the handoff.
- Report worker status concisely when asked, and surface blockers that need a user decision. Keep temporary worktrees and windows available for review until the user authorizes cleanup. Preserve dirty worktrees and inspect their state before removal.
