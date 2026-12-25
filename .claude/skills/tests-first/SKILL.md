---
name: tests-first
description: Use whenever you build or change behavior in grepo (a new command, flag, query, output line, JSON field, or bug fix). Write the tests first from the agreed design, see them fail, then write the implementation until they pass. Tests stay fixed during implementation; change one only when the structure it tests changes, and tell the user every time you do.
---

# Tests first, then implementation

The tests say what the agreed design is. The implementation's job is to meet them, not to rewrite them.

## Steps

1. **Start from the agreed design.** Use the plan the user approved (the memory plans, docs/output.md §5 and §10). If something the tests need isn't decided, ask before writing them; don't settle it by guessing in a test.
2. **Write the tests before any implementation code.**
   - Query tests in `internal/query/*_test.go` on a small hand-built index; CLI tests in `internal/cli/*_test.go` on the fixture, with exact expected lines.
   - Cover the edge cases the design names: not found, ambiguous, empty results (exit 1), bad flags (exit 2), `--json` shape, limits and `--all`.
   - Work out expected values by hand from the fixture or index, not by running code.
3. **Add only the stubs the tests need to compile** (types, signatures, a command that returns nothing), then run the tests and confirm they **fail for the right reason**. A test that passes before the implementation exists isn't testing it.
4. **Commit or note the test set as the baseline.** From here on, it's fixed.
5. **Implement until the tests pass.** If a test fails, fix the implementation. Don't loosen an expectation, swap in the actual output, or delete a case to get to green.
6. **Then do the usual checks:** mutation tests, output against main on ~/testrepos, jq against `grepo analyze`. A mutation that survives means a test is missing: adding a new test is fine and doesn't count as a change, but say which mutation it catches.

## When a test may change

Only when the **structure** it tests changes:

- a function, type, field or file it calls is renamed, moved, or gets a new signature;
- the user changes the design (new output wording, a different JSON shape, a different rule);
- the fixture changes in a way the user agreed to.

These are **not** structure changes, and the test stays as it is:

- the implementation prints something different from what the test expects;
- the expected value is "hard" to produce;
- a test is slow or flaky (find the cause instead).

If you believe the expectation itself is wrong, for example you misread the fixture, that's still a test change: show the evidence (the fixture lines, a jq check) and notify the user as below before changing it.

## Notify the user

Every time a test changes after step 4, tell the user in your next message, in a section of its own headed **Test changes**, before anything else. For each one give:

- the test and file (`internal/cli/pkg_test.go:42`, `TestPkgJSON`);
- what changed, old versus new expectation;
- why, naming the structural change or the user decision behind it.

Put the same list in the PR body. If no tests changed after the baseline, say "Test changes: none" in the PR body.
