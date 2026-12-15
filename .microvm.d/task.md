Continue building agent-proxy autonomously on this worker's current branch.
Start with git status -sb and git log -5 --oneline. Read AGENTS.md, README.md,
docs/progress.md and docs/roadmap.md. Reconcile the handoff with the checkout
and resume the first unfinished acceptance check. Run make check for a baseline.

Work through gcloud, kubectl, PostgreSQL and MCP in roadmap order. Continue
across milestones without stopping for routine decisions. Use local disposable
fixtures, stock CLIs and guest Docker. Keep the proxy usable outside a VM.
Do not access real cloud accounts, use the Codex login as a test credential,
push commits, or modify the laptop. Keep all changes on this worker branch.

For each slice, implement the feature, test its critical success and denial
paths, update docs/progress.md with evidence and the next action, verify and
commit. If blocked, document the reproducer and continue independent checks.
Before ending, leave a clean handoff including remaining risks and exact commands
for the next session. Stop after the five priority capabilities are verified
or when all remaining work requires external input.
