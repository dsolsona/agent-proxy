Implement docs/superpowers/plans/2026-12-15-unified-daemon.md end to end
on this worker's existing task branch. The goal is one agent-proxy process,
one YAML file, all six independent listeners and shared secret resolution.

Start with git status -sb and git log -5 --oneline. Read AGENTS.md, README.md,
docs/roadmap.md, the latest handoff in docs/progress.md and the full plan.
PR #2 has merged. The older worker instructions are historical. Run make check
for a baseline and follow the repository's Go guidance before editing Go.

Work autonomously through all five tasks. Write focused regression tests,
update the handoff and commit each verified milestone locally. Use only
disposable guest services, synthetic secrets and guest Docker. Do not use
real provider accounts, worker logins in tests, the host or sibling checkouts.
Do not publish or open a PR. If a fixture is blocked, record the reproducer
and continue independent work. Finish with the verification report, commit
IDs and remaining risks. Leave the branch clean.
