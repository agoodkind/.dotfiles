---
name: verification-before-completion
description: Use before claiming that requested work is complete, fixed, passing, rendered, deployed, or otherwise verified.
---

# Verification Before Completion

Match evidence to the claim.

1. Identify the observable result that the completion claim requires.
2. Run the smallest current command or inspection that proves that result.
3. Read the exit status and relevant output.
4. State the verified result. State any unverified part separately.

Tests prove only the behavior they exercise. A build proves compilation, not deployment. A deployment proves rollout, not live acceptance. Generated source changes require inspection of rendered output.

For user-visible behavior, interactive terminal or GUI flows, and external integrations (such as MCP servers, live model calls, or system tools), exercise the real built binary and real services end to end. Unit tests, mock fixtures, replay harnesses, and standalone test clients do not prove end-to-end user-facing behavior and cannot replace a live run. When a technical blocker prevents live verification, state the exact blocker and what remains unverified instead of substituting a simulated run.

Run tests when the testing rule makes them relevant to the claim. Do not add or run unrelated suites merely because work is ending. Verify delegated work from the resulting diff and relevant behavior instead of relying only on the delegate's report.

## Examples

**Bad (test client instead of the real interface):**

> A helper script called the local MCP server directly and all 120 unit tests passed. The desktop integration works.

**Good (real built binary and live services):**

> The built `examplectl` terminal app ran a live model turn that invoked the desktop MCP tool and returned the active browser window text and screenshot. All 120 unit tests also passed.
