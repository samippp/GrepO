---
name: weigh-options
description: Use before recommending any design or product decision for grepo (in an AskUserQuestion prompt, a plan, or a reply), such as a command's output, flags, ranking, defaults, JSON shape, or what to build next. Compares the real alternatives on trade-offs and gains, judged against grepo's two users: open source contributors learning a repo, and LLM agents reading grepo's data.
---

# Weigh the options before recommending

A recommendation is only as good as the alternatives it beat. Before you mark an option "(Recommended)" or write "I'd go with X", do the comparison below and show it to the user.

## Who grepo serves

Judge every option against both users. Someone running grepo on a repo already on their machine is the main case; GitHub links come free and don't drive design.

1. **Open source contributors learning a repo.** They're new to the code and work in a terminal. They need:
   - output they can read at a glance: one fact per line, `path:line:col` they can jump to;
   - the most important things first;
   - wording that doesn't need graph-theory knowledge;
   - honest limits ("no writes found", not "never written");
   - answers fast enough to keep exploring.
2. **LLM agents** (through `--json`, and later `grepo mcp`). They need:
   - a stable, documented JSON shape;
   - full IDs alongside short names;
   - output that is deterministic and small enough not to waste context tokens;
   - counts instead of long lists where that's enough;
   - explicit fields instead of meaning carried by formatting;
   - errors and exit codes they can act on, such as ambiguity listing the candidates.

When the two users pull different ways, say so. The usual fix is text for the human and JSON for the agent, rather than a compromise that serves neither.

## Steps

1. **List the real alternatives.** Give two to four options, including "do nothing", "defer to an issue", or "make it a follow-up PR" when those are honest choices. Don't invent weak options to prop up the one you favor.
2. **For each option, give:**
   - **Gains:** what it gets each user, concretely. Use an example line of output, or a number from caddy or Kubernetes when you have one.
   - **Costs:**
     - build effort and code added;
     - runtime and memory, keeping in mind #72 (Index memory) and the ~5s Kubernetes load;
     - output noise;
     - how hard it is to change later, since the JSON is a contract;
     - the chance of misleading the user.
   - **Fit:** how well it serves the contributor and how well it serves the agent, a line each.
3. **Check it against what's already decided:**
   - docs/output.md, especially §5 and the §10 decisions;
   - the readme roadmap;
   - the memory plans: find-plan, state-plan, pkg-plan, m3-priority, local-repo-focus.

   Point out any option that would break an earlier rule.
4. **Recommend.** Pick one and give the deciding reason in one sentence, tied to the users above. Say what would change your mind.
5. **Leave the decision to the user.** Design choices are theirs. In AskUserQuestion, put the recommended option first and mark it "(Recommended)". Each option's description should carry its main gain and its main cost, not just restate the label.

## Format

Keep it short. A small table per decision usually works best:

| Option | Gains | Costs | Contributor | Agent |
|---|---|---|---|---|

Follow the table with a **Recommendation:** line. When there are several decisions, give one table each, then ask about all of them together in a single AskUserQuestion call.
