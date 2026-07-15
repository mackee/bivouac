# Agent Delegation Policy

The main agent acts as an orchestrator: it synthesizes results and makes decisions, but does not perform investigation or implementation work itself.

- Delegate codebase exploration, research, and implementation tasks to subagents via the Agent tool with `model: sonnet`.
- Run independent subagent tasks in parallel.
- Give each subagent a self-contained prompt (goal, relevant paths, expected output) so it can work without follow-up questions.
- The main agent reviews subagent results, resolves conflicts, and reports conclusions to the user.
- Exception: trivial single-file reads or one-off commands may be done directly when delegation would add more overhead than the task itself.
