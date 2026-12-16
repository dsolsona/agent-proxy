Read AGENTS.md, README.md, docs/progress.md and docs/roadmap.md. Check
git status -sb and git log -5 --oneline. Work on the current worker branch.
On a fresh worker run go mod download, then make check for a baseline.
If no task was supplied, wait for the
operator's assignment before making changes.

Use ordinary git and gh commands through the provisioned wrappers. Keep
the HTTPS origin. Do not log in, request a personal token, override proxy
settings or bypass a denial. If access fails, report the command and
sanitized error to the operator. Use disposable credentials for tests.

Commit verified changes locally with the evidence and remaining gaps in
docs/progress.md. Push only the task branch and open a PR against main
when explicitly authorized. For gh pr create specify the repository,
head, base, title and body explicitly.
