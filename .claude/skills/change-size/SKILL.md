---
name: change-size
description: Size up the current uncommitted change (or a branch/commit range) - lines split into code, tests, generated and docs, a 1-10 "how much should I review this" score, and whether merging straight to master is advised against. Use when the user asks for change size, diff size, review importance, "should I review this", "can this go straight to master", or invokes /change-size.
---

# Change size

Report in a short table plus a few one-line points. No preamble.

## 1. Scope

- Default: everything unstaged, staged and untracked (excluding gitignored files).
- If the user names a branch, PR or range, use `git diff <base>...<head>` instead.
- Read-only: never stage, commit or reset.

## 2. Measure

```bash
git diff HEAD --numstat          # tracked: staged + unstaged
git ls-files --others --exclude-standard | xargs -r wc -l   # new files
```

Sort every file into one bucket:

| Bucket | How to tell |
|---|---|
| Generated | header `Code generated ... DO NOT EDIT`, `*_templ.go`, `*.pb.go`, `*_gen.go`, `*.min.*`, lockfiles, built CSS/JS bundles, or a file the project's CLAUDE.md / memory calls generated or a tracked bundle |
| Tests | `*_test.go`, `*.test.ts`, `*.spec.*`, `test/`, `tests/`, `__tests__/` |
| Docs | `*.md`, `docs/` |
| Code | everything else |

Count added + removed lines for tracked files and full line count for new files.
**Review surface** = code + tests. Generated does not count.

## 3. Review score (1-10)

Start at 1, add for size, then add for risk. Cap at 10, floor at 1.
Size alone never drives the score: AI-era work packages are routinely 1-3k lines.

Size (code lines only):
- < 1000 → +0 · 1000-3000 → +1 · 3000-8000 → +2 · > 8000 → +3

Add for each that the diff changes (read the diff to check, don't guess from file names). Calling an existing check unchanged (e.g. the usual authorize call in a new handler) doesn't count; changing it, bypassing it, or adding a new one does:
- +2 a migration rated **risky** or **destructive** in the migration check below (additive and backfill add nothing)
- +2 auth, permissions, access checks, sessions, secrets
- +2 payments, billing, quotas, plans
- +1 public API / MCP tools / webhooks / anything external callers depend on
- +1 deletes or overwrites user data, or bulk/background jobs over all records
- +1 shared core code many features route through
- +1 concurrency, goroutines, locks, transactions
- −1 tests cover the risky paths (check the test names against the risk items)
- −1 behind a feature flag that is off for everyone else

Bands:
- 1-3 skim is fine
- 4-6 read the risky files
- 7-8 review properly, file by file
- 9-10 review properly and test it yourself before it ships

## 4. Migration check

Only if the diff has a migration (schema change, AutoMigrate model change, raw SQL in a migration path). Read the actual SQL. Rate each migration:

| Rating | What it is |
|---|---|
| Additive | new table, nullable column, index, new enum value / wider CHECK |
| Backfill | rewrites existing rows (UPDATE over a table). Note how many rows roughly and whether it locks a large table on boot |
| Tightening | NOT NULL, new or narrower CHECK, unique, FK. Confirm every existing row already passes: grep the code paths that write that column and the values the check allows |
| Destructive | drops or renames a column/table, narrows a type, deletes data |

Then:
- **Risky** = tightening that existing rows could fail (a value the check misses, a NULL the backfill doesn't cover), or a backfill that locks a big table for long. A failing migration on boot means prod doesn't start.
- Runs in a transaction? Runs once (guarded by a has-column / version check)? Tested?
- How to undo it, in one line (e.g. "drop the column").

Report it as one block:
```
**Migration:** <name>: Additive / Backfill / Tightening / Destructive · safe / risky
- what it does, plain words
- tx: yes/no · once: yes/no · test: yes/no · undo: <one line>
```

## 5. Straight to master?

- **Fine**: score ≤ 5 and no risky or destructive migration.
- **Advised against, open a PR**: score 6-7, or a public API change external callers can't adapt to instantly.
- **Don't**: score ≥ 8, or a migration rated risky or destructive.

Also check `git log origin/<default>..<default>` (master or main): if it is already ahead of the remote, say so.

## 6. Output

```
**<N> files** (<changed> changed, <new> new) · review surface ~<code+tests> lines

| Part | Lines |
| Code | … |
| Tests | … |
| Generated | … |
| Docs | … |

**Review score: X/10**: <band>
- one line per risk item that scored, naming the file(s)

<migration block, if any>

**Straight to master:** Fine / Advised against / Don't: <one-line reason>

**Key files** (most important first, 4-8 of them)
1. `path/to/file`: what it does in this change, in plain words. Why it matters (risk or size).
2. …
```

Key files: pick them by risk first, size second, skip generated files and tests unless a test is the only cover for a risky path. Say what each file does in the change itself, not what the file is in general. Group files that belong together on one line (a handler and its template).

Keep it to that. No JSON, no essays.
