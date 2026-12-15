# Podplane Workspace

Tooling for managing all Podplane-related Git repositories across:

* [podplane](https://github.com/orgs/podplane/repositories)
* [netsy-dev](https://github.com/orgs/netsy-dev/repositories)
* [nstance-dev](https://github.com/orgs/nstance-dev/repositories)
* [truster](https://github.com/truster-dev/truster)
* [puidv7](https://github.com/orgs/puidv7/repositories)

Run `make help` to see available commands.

## GitHub Audit

Run `make github-audit` to check every managed org and repository against
[`github-policy.jsonc`](github-policy.jsonc). The audit is read-only and uses the
official `gh` CLI, so you should run `gh auth login` first.

The audit checks organization-level GitHub App requirements first, then prints a
grouped result for each repository as soon as that repository finishes. It covers
repository rulesets, required status checks (DCO, plus every job that runs on pull
requests, read from the repository's workflows), release immutability, common
repository feature toggles, repository visibility, pull request creation and
merge settings, web commit signoff, GitHub Actions permissions, security features
(Dependabot, secret scanning, private vulnerability reporting, CodeQL) and
CODEOWNERS. Reading some security settings needs admin access to the repository.

[`contributors.json`](contributors.json) lists every contributor's GitHub handle and
their teams: `contributors`, and optionally `maintainers`. The audit checks every org
has those teams, named as in the policy's `organizations.teams`, with exactly those
members.
