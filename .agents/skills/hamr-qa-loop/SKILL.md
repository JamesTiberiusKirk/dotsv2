---
name: hamr-qa-loop
description: Run browser QA and fix verified findings in HAMR apps using the existing hamr dev server. Use for HAMR feature or branch QA, live UI acceptance, and verification after panel changes where the project requires it.
---

# HAMR QA loop

## Set up

- Read the project's AGENTS.md and any project QA guidance. Review the diff or supplied acceptance checks. Map affected entry points, roles, and the feature lifecycle. Use a short checklist with expected results and anything needed for realistic test data.
- Discover the HAMR MCP tools, then call `dev.info` to find the existing server and its actual ports. Use `make.run` for one-off Makefile targets, `rule.run` for a watch rule, and the HAMR log, HTTP, console, and Docker tools for diagnosis. Follow the repository's instructions for restarting or rebuilding. When the gateway reports that dev is down, report it and mark browser checks blocked. Avoid starting a second server.
- Use the available interactive browser with access to that server. Prefer the project's configured Playwright MCP when present. If the browser runs on another host, use the URL reported by the dev environment or the existing approved tunnel. Use the project's Playwright launch configuration when it specifies one. Record the browser, viewport, roles, and test environment used. Keep one QA owner on shared state unless each worker has separate test data.

## Walk the changed flows

- Use the feature as its intended user. Check first-time and repeat use, required inputs, errors and retries, and role-specific behavior where applicable. Exercise relevant empty, one-item, and many-item states with realistic data.
- For live UI, click each new server action and watch it finish. Check that pending feedback appears immediately, reflects the server job, survives a mid-job reload, and resolves to the new state or a recoverable error. Verify updates across open tabs when the feature shares live state. Include double submit or retry when duplicate effects are possible.
- Check the actual result visually. Use desktop and mobile viewports for responsive changes, and tablet if the layout has a distinct breakpoint. Check clarity, overflow, keyboard focus, reduced motion where relevant, and what the UI says during loading and errors. Capture screenshots of important states and failures.
- Inspect console, HTTP and app logs for unexpected errors during the walk. For mail, SMS, or payment flows, inspect the project's test inbox or configured mock and verify the resulting UI. Keep test actions within the environment and accounts authorized for QA.

## Fix and retest

- For each issue, record the role, page, actions, expected and actual result, and evidence. Trace it to the owning code before editing, check shared callers, and re-walk the exact failure after a fix. In review-only work report findings and evidence.
- For a substantial feature, ask a separate QA agent to run the acceptance checks with minimal implementation context when delegation is authorized and available. Integrate its findings and recheck fixes. Run the repository's relevant automated checks alongside the live walk.
- End with a short result for each acceptance check, including evidence or why it could not be verified. List fixes, remaining issues, and any limits such as browser coverage. Follow the repository's instructions for where QA artifacts belong.
