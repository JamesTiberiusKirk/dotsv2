---
name: delete-comments
description: Audit every code comment in the repo (or the section the user names), sort each into Tautology, Stale, Excuse, Decision Record or Unsure, then delete, file the hack, or move it into an ADR. First run in a repo also sets up a "no new comments" lint ratchet and a notes file; later runs reuse them and tighten the ratchet. Use when the user asks to delete comments, clean up comments, audit comments, ban comments, or invokes /delete-comments.
---

# Delete comments

Adapted from Matt Pocock's "take a look at every code comment" prompt.
Comments rot, and "excuse" comments let hacks spread. Code should say what it does; decisions live in ADRs; hacks live in the issue tracker.

## 1. Mode

Look for `.claude/delete-comments.md` in the repo root (the notes file).

- Missing: **init run**. Do sections 2 to 7.
- Present: **repeat run**. Read it, do sections 2 to 5, then 7. Never re-ask what it already answers.

## 2. Scope

- Default: the whole repo. If the user names a section, only that.
- Skip generated, vendored and third-party code: `*_templ.go`, `*.pb.go`, `*_gen.go`, files with a `Code generated ... DO NOT EDIT` header, `vendor/`, `node_modules/`, `*.min.*`, built bundles, lockfiles, anything the repo's CLAUDE.md calls generated.
- Keep comments that tools read. They are not part of the audit:
  - license headers, shebangs
  - compiler and build directives (`//go:build`, `//go:embed`, `//go:generate`, `/// <reference>`)
  - lint and type directives (`//nolint`, `eslint-disable`, `@ts-expect-error`, `# noqa`)
  - doc comments on a published API (exported Go identifiers in a library other repos import, JSDoc that feeds generated docs or types)
- Doc comments on internal code are ordinary comments. Audit them.

## 3. Sort every comment

Read the code around each comment before sorting it. One bucket each:

| Bucket | What it is | Action |
|---|---|---|
| Tautology | repeats what the code already shows | delete |
| Stale | describes code or behaviour that is no longer there | delete |
| Excuse | covers for a hack: "temporary", "workaround", "TODO fix", "not ideal but" | delete, file one issue per hack |
| Decision Record | an important, non-obvious decision and its reason | move into an ADR |
| Unsure | cannot tell Excuse from Decision Record, or the reason is unclear | leave it, list it |

- Never guess between Excuse and Decision Record. That is what Unsure is for.
- A commented-out block of code is Stale.
- If deleting a comment would lose a fact the code cannot show (a unit, an external constraint, a link to a spec), it is a Decision Record, not a Tautology.

## 4. Show the plan, then wait

Change nothing yet. Report:

- a small table: count per bucket, and files touched
- **Hacks to file**: one line each, file path plus the hack in plain words
- **ADRs to write**: one line each. Group comments about the same decision into one ADR
- **Unsure**: file path plus the comment, one line each
- on a repeat run: where issues will be filed, from the notes file

Then wait for an explicit "go". Filing issues can be public and hard to take back.

## 5. Apply

- Tautology and Stale: delete the comment. Remove the blank line it leaves behind if that leaves a double gap.
- Excuse: delete the comment and file the hack at the destination in the notes file. Each issue says: file and function, what the hack is, what it should be instead if that is clear. Do not fix the hack in this change.
- Decision Record: write the ADR, then delete the comment. Use the repo's ADR folder and format if it has one, else `docs/adr/NNNN-slug.md` with Context, Decision, Consequences. ADRs are append-only: a changed decision gets a new ADR that supersedes the old one.
- Unsure: leave untouched.
- Only comments change. If code behaviour would change, stop.
- Run the repo's build, lint and tests. Report failures with the output.
- Never stage or commit. Leave everything for the user to review.

## 6. Init only

### Issue destination

Ask once: where do hack issues go in this repo?

- a local file in the repo (ask which, e.g. `todo.md`)
- a Fraedi board (ask which board, file through the fraedi MCP)
- GitHub issues (`gh issue create`)

Ask this before section 4, so the plan can name the destination.

### Lint rule and ratchet

Goal: no new comments can land, and the allowed leftovers can only shrink.

- Look at what the repo already runs (Makefile lint target, golangci-lint, ESLint, pre-commit, CI) and extend that. Do not add a new tool or dependency without asking.
- If the linter has a comment-ban rule and a native baseline or suppression file, use both. Check the linter's current docs before writing config, do not write it from memory.
- If not: commit a baseline file with the comment count per file, and a small check script that fails when any file's count rises or a new file has comments. The keep-list from section 2 does not count.
- Wire the check into the existing lint entry point. If there is none, leave the script and say how to run it.
- Prove it works: add a comment, see the check fail, remove it.

### Lines shed

Estimate how many lines the repo loses if every audited comment goes: comment-only lines, plus the blank lines that only exist to separate them. Give the number deleted this run and the number still left.

### Notes file

Write `.claude/delete-comments.md`:

```
# delete-comments

- Issues: <local file path | Fraedi board name | GitHub>
- ADRs: <folder>
- Ratchet: <how it works here, which files hold the rule and the baseline>
- Check: <command that runs it>
- Scope notes: <extra paths skipped or kept in this repo, if any>
```

## 7. Report

Repeat run: after applying, tighten the ratchet to the new lower counts using the method in the notes file. Update the notes file only if something in it changed.

Then, short:

```
**Deleted:** <N> comments (<tautology> tautology, <stale> stale, <excuse> excuse)
**Issues filed:** <N> at <destination>
**ADRs written:** <N> in <folder>
**Unsure, left in place:** <N>
**Ratchet:** <old total> -> <new total> comments allowed
**Lines shed:** <this run>, <still possible>
```

List the Unsure items under it, one line each. No essays.
