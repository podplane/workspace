# Project Standards

These standards apply to all Podplane project (and subproject) repositories unless the repository's purpose requires an explicit exception. Keep implementations simple and repository-specific additions justified.

## Repository baseline

Every repository must contain:

- `README.md` describing its purpose, use, development workflow, and release model.
- `LICENSE` containing the Apache License 2.0.
- `AGENTS.md` documenting repository layout, commands, generated files, and local constraints.
- `.gitignore` covering relevant OS/editor files, build output, coverage, and temporary files. Do not ignore source, lock files, or example configuration.
- A self-documenting `Makefile` with `help` as its default target.

Use these directories only for their stated purpose:

- `cmd/<binary>`: executable entrypoints.
- `internal`: implementation that must not be imported externally.
- `pkg`: intentionally supported, reusable public packages. Do not use it as a default source directory.
- `docs`: substantial documentation that does not belong in the README.
- `scripts`: repository automation, generators, and Git hooks - not application code.

Keep generated files reproducible, marked as generated, and committed only when consumers or builds require them. Provide a Make target that regenerates them and a CI check that detects stale output.

## Licensing and headers

Use yearless project ownership:

```text
<Project> <https://project.example>
Copyright The <Project> Authors
SPDX-License-Identifier: Apache-2.0
```

Add the language-appropriate comment prefix. Include the header in project-owned source, scripts, workflows, and comment-capable configuration. Generators must add it to generated output where supported. Preserve third-party headers.

## Development commands

Use conventional Make targets where applicable:

- `setup`: install or verify tools and install Git hooks.
- `fmt`: modify files into canonical format.
- `lint`: run static analysis.
- `precommit`: perform fast, read-only checks.
- `test`: run tests.
- `build`: build local artifacts under `bin/`.
- `clean`: remove generated local artifacts.

Store the pre-commit hook at `scripts/git-hooks/pre-commit`. It must call `make precommit`.

`precommit` should cover as much CI validation as possible while completing in under two seconds. Prefer formatting and fast lint checks; omit slow tests when necessary. It must not modify files.

All contributor commits must comply with the Developer Certificate of Origin and include a `Signed-off-by` trailer, normally added with `git commit -s`. Every repository must keep a copy of `podplane/podplane`'s canonical `scripts/git-hooks/commit-msg` that matches it exactly apart from the license header, which names the repository's own project. `make setup` must install both hooks as symlinks, such as `ln -sf ../../scripts/git-hooks/pre-commit .git/hooks/pre-commit`, so hook changes take effect without reinstalling. Don't copy them, and commit the hook scripts as executable. DCO validation is provided by the shared GitHub DCO integration: require its status check on protected branches because local hooks can be bypassed, but do not duplicate DCO validation in a repository's `ci.yaml`.

## GitHub Actions

Every code repository must have `.github/workflows/ci.yaml`. CI must run on pull requests and pushes to the default branch and perform all applicable formatting, linting, generation, validation, build, and test checks. Reuse Make targets rather than duplicating commands.

Name workflow jobs in kebab-case, such as `lint-and-test`, and don't set a job `name:`, so each check reports as its job ID. Treat job IDs as stable: required status checks match them by name, so renaming a job breaks the check until its ruleset is updated too.

Use `release.yaml` only for repositories that publish artifacts. Workflows must:

- Default to `permissions: contents: read`, granting more only to jobs that need it.
- Use full version tags for actions, such as `actions/checkout@v7.0.1`, locked in `actions.lock` (see below).
- Pin tools and container images to exact versions or digests. Runner labels such as `ubuntu-latest` are the exception, so runs pick up GitHub's patches.
- Set `persist-credentials: false` on `actions/checkout` unless a later step pushes.
- Set `timeout-minutes` on every job.
- Cancel superseded pull request runs with `concurrency`, but never cancel runs that publish or change state.
- Pass untrusted input, such as pull request titles, to scripts through `env:`, never by writing `${{ }}` into `run:`.
- Avoid `pull_request_target` and `workflow_run`, and never run pull request code under them.
- Use GitHub OIDC instead of long-lived credentials where supported.

Lock actions with a [workflow lockfile](https://docs.github.com/en/actions/concepts/security/workflow-dependency-lockfiles): run `gh actions-lock` (from `github/gh-actions-lock`, with `gh` pinned in `mise.toml` and the extension pinned by `make setup` to the same version as the verify action) whenever a `uses:` line changes, and commit `.github/workflows/actions.lock` with the workflow. Don't edit it by hand or pin SHAs in workflows. It doesn't cover reusable workflows, actions used inside composite actions, or Docker images, so pin those by SHA or digest. CI must run `github/gh-actions-lock@verify/<version>`.

Update dependencies with Dependabot (`.github/dependabot.yaml`) for every ecosystem the repository uses, including `gomod` for `/` and `/tools`, as one entry per ecosystem. Group all version updates, including majors, into one weekly pull request per repository. For multiple ecosystems, define a weekly schedule under `multi-ecosystem-groups.weekly` and set `multi-ecosystem-group: weekly` and `patterns: ["*"]` on each entry. For a single ecosystem, use a weekly schedule and one group named after the ecosystem with `patterns: ["*"]`. Keep security updates separate and immediate.

Set `cooldown: default-days: 7`, and wait the same 7 days before adopting any other release by hand, except Go itself (see Go repositories). If Dependabot can't update `mise.toml`, check its tools at least monthly and before each release.

Lint workflows in `make lint` with [actionlint](https://github.com/rhysd/actionlint) (in `tools/go.mod`) and [zizmor](https://docs.zizmor.sh/) (in `mise.toml`). In CI, give the lint step `GH_TOKEN: ${{ github.token }}` so zizmor runs its online checks.

Lint every shell script, including the git hooks, with [shellcheck](https://www.shellcheck.net/) in `make lint`, pinned in `mise.toml`. Run actionlint with shellcheck on its `PATH` (for example through `mise exec`), or it silently skips checking workflow `run:` steps.

Require a maintainer's approval for every change with a `.github/CODEOWNERS` of `* @<org>/maintainers`, such as `* @podplane/maintainers`. Any other rule must also include that team, because GitHub applies only the last matching rule. GitHub ignores the team unless it has write access, and only enforces its review when the branch ruleset requires code owner review (see GitHub settings).

Use `.yaml` for YAML filenames.

## GitHub settings

[`github-policy.jsonc`](github-policy.jsonc) defines the organization and repository settings every repository must have, and `make github-audit` checks them. Change GitHub to match the policy, not the reverse, and record any exception in its `repos` block with a comment saying why. Following GitHub's [secure use guidance](https://docs.github.com/en/actions/reference/security/secure-use), every repository must have:

- `Contributors` and `Maintainers` teams in its org with write access, and members matching [`contributors.json`](contributors.json).
- `main-sign` requires verified commit signatures with no human bypass. Only the five Terraform sync exceptions in the policy may temporarily push unsigned commits. `main-ci` separately requires code owner review, merge commits only and required checks, with direct pushes for the listed actors.
- Every job that runs on pull requests required as a status check, so auto-merge waits for it. Don't require a job whose workflow has path filters: when it doesn't run, the pull request waits forever.
- Only `ryan0x44` may bypass `main-protect` for force pushes and deletion or `tag-protect` for tag replacement and deletion. Neither grants a signing exception.
- `tag-push` restricts creation of all tags to `ryan0x44` and the listed Terraform sync identities. Verify the signed annotated tag and target commit before pushing. GitHub's commit signature rule does not verify tag objects.
- A read-only default `GITHUB_TOKEN`, with workflows unable to approve pull requests.
- Actions required to be pinned to commit SHAs, which lockfiles satisfy.
- Approval required before any outside contributor's pull request runs workflows, and no self-hosted runners.
- Dependabot alerts and security updates, secret scanning with push protection, private vulnerability reporting, and CodeQL default setup.

Once every workflow in an org is locked, turn on the org's **Require lockfile** policy.

## Go repositories

Pin the newest stable Go release, as listed at <https://go.dev/dl/?mode=json>, in `go.mod`, and have CI read it with `go-version-file: go.mod`. Update it as soon as a new release is published, without the 7-day wait: Go releases often fix security issues, and come from the Go team rather than a package registry. Dependabot can't do this, so check the list at least weekly.

Applications put that version on the `go` line. Libraries put it on the `toolchain` line instead, and set the `go` line to the higher of the oldest Go release still supported (`oldstable`, such as `go 1.26.0`) and the oldest release the library's code and tests need, because importers must use at least that version. Raise it when either changes. CI must also test libraries on the `go` line's exact version, such as `go-version: 1.26.0`, with `GOTOOLCHAIN: local`.

Pin Go development tools with `tool` directives in a separate `tools/go.mod` (module `<module>/tools`), never in the main `go.mod`, so tool dependencies don't take part in the module's own version selection or churn its `go.mod` and `go.sum`. Invoke them through a Makefile variable, `GOTOOL := go tool -modfile=tools/go.mod`, as `$(GOTOOL) golangci-lint run`, and have CI call the Make targets rather than tool-specific actions. Include `tools/go.sum` in `actions/setup-go`'s `cache-dependency-path`. Do not use `go install` or `go run <pkg>@<version>` for project tools.

Pin non-Go development tools to exact versions in `mise.toml` at the repository root. `make setup` runs `mise install`, and CI installs the same versions with `jdx/mise-action`. Do not pin Go itself in mise; `go.mod` is its only source of truth. Repositories with no non-Go tools do not need `mise.toml`.

Every executable must have `cmd/<binary>/main.go`. A single-binary repository may additionally provide a thin root `main.go` so users can run:

```console
go install <module>@latest
```

Entrypoints should contain only process-boundary concerns and delegate to `internal`. Command implementations belong under `internal`; use Cobra for multi-command CLIs.

Use short, descriptive package names. Every package must have a `doc.go` containing only the license header, the package comment, and the `package` clause; do not put package comments in other files. Keep tests beside their packages. `make test` should run `go test -race ./...` unless the repository has a documented platform limitation. Use `gofmt` and `golangci-lint`; do not add overlapping standalone linters without a demonstrated need.

### Dependencies

Prefer the standard library over third-party dependencies where practical. Before adding any third-party dependency - including build, test, and tool dependencies - obtain explicit approval. The request must identify the dependency and purpose and state `Pre-approved: yes` or `Pre-approved: NO`. Pre-approval means preferred for its category; it does not waive approval for adding it to a repository.

| Purpose | Preferred package |
| --- | --- |
| Logging | `log/slog` (standard library) |
| HTTP routing | `github.com/go-chi/chi/v5` |
| UUIDv7 | `github.com/google/uuid` |
| SQLite | `github.com/mattn/go-sqlite3` |
| PostgreSQL | `github.com/jackc/pgx/v5` |
| Migrations | `github.com/golang-migrate/migrate/v4` |
| Validation | `github.com/go-playground/validator/v10` |
| OAuth | `golang.org/x/oauth2` |
| OS keyring | `github.com/99designs/keyring` |
| WebSockets | `github.com/coder/websocket` |
| JWTs | `github.com/lestrrat-go/jwx/v2` |
| CLIs | `github.com/spf13/cobra` |
| TUIs | `github.com/charmbracelet/bubbles` |
| Configuration | `github.com/spf13/viper` |
| JSONC | `github.com/tailscale/hujson` |
| JSON Schema | `github.com/santhosh-tekuri/jsonschema` |
| Kubernetes TLS certificate refresh | `sigs.k8s.io/controller-runtime/pkg/certwatcher` |

For Kubernetes services built with controller-runtime, use `certwatcher` to load and refresh mounted TLS certificates. Start the watcher with the service context and use its cached `GetCertificate` callback in `tls.Config`; do not read and parse certificate files during every TLS handshake.

### Build metadata

Released binaries and operational services must expose immutable build metadata through `internal/buildvars`:

- build version
- build date
- commit hash
- commit date
- commit branch

Private variables must have safe defaults: version `dev`; unavailable values `unknown`. Expose read-only accessor functions. Inject release and Git values with linker `-X` flags from the Makefile, GoReleaser, and container builds.

The version is a release version, not `git describe` output. Non-release builds remain `dev`; verbose version output and diagnostics should expose the other fields. Use RFC 3339 UTC dates and a full commit hash in published artifacts.

### Go releases

Use GoReleaser for published Go binaries and `.goreleaser.yaml` for its configuration. Release from immutable semantic-version tags. Run the repository's validation before release.

Published releases must include:

- Platform-appropriate archives containing the binary and `LICENSE`.
- SHA-512 checksums.
- SPDX JSON SBOMs for binaries and archives, generated with Syft.
- A keyless Cosign bundle signing the checksum file.
- Build provenance or GitHub artifact attestations.

Do not replace existing release artifacts. Publish Homebrew formulae only for end-user CLI tools. Terraform providers must retain Terraform Registry-compatible ZIP packaging and manifests.

## Container images

Place each image definition at `images/<image>/Containerfile` and build with the repository root as context. Use `Containerfile`, not `Dockerfile`.

Containerfiles must:

- Use a multi-stage build and the repository's normal build path.
- Preserve `internal/buildvars` metadata.
- Pin base images and dependencies. Pin image references by digest and retain the versioned tag in the reference for readability.
- Use the smallest suitable distroless runtime image and run as a numeric non-root user.
- Contain only runtime necessities; do not include source or build tools.
- Set standard OCI source, revision, version, and license labels.

### libc and runtime base images

Standardize Linux builds and runtime dependencies on glibc. Do not use musl-based build or runtime images, including Alpine, and do not publish musl-linked artifacts. glibc is the compatibility target because it is the predominant Linux libc, supports GNU extensions used by many dependencies, and avoids musl-specific binary compatibility, package availability, memory-allocation, and multithreading tradeoffs. A binary that has no libc dependency is also acceptable; this is common for Go programs built with `CGO_ENABLED=0`.

Strongly prefer [Google Distroless](https://github.com/GoogleContainerTools/distroless) runtime images. Distroless images contain the application and its runtime dependencies without a shell, package manager, or other general-purpose distribution utilities. Select the smallest image that supplies every runtime dependency:

| Runtime image | Use when |
| --- | --- |
| `gcr.io/distroless/static-debian13:nonroot` | The executable is fully static and has no libc dependency. This is the default for pure-Go services built with `CGO_ENABLED=0`. |
| `gcr.io/distroless/base-nossl-debian13:nonroot` | The executable dynamically links glibc but does not require OpenSSL. |
| `gcr.io/distroless/base-debian13:nonroot` | The executable requires glibc and OpenSSL. This is the default for Go services that use cgo unless their linked libraries require more than the image provides. |
| `gcr.io/distroless/cc-debian13:nonroot` | The executable also requires the GCC runtime libraries, as is common for C++, Rust, or cgo code linked against them. |

Distroless does not provide a Go runtime image; compiled Go applications use `static`, `base-nossl`, `base`, or `cc`.

Use an explicitly versioned Debian variant and pin it by digest; do not rely on an unversioned image name or a mutable tag alone. Use exec-form `ENTRYPOINT` and `CMD` because production distroless images have no shell. The final image must use the `nonroot` variant, whose image config sets the numeric user `65532`; keep that user rather than overriding it. A non-distroless runtime image must declare a numeric non-root `USER` explicitly. Debug variants may be used temporarily for diagnosis but must not be published as release images.

Builder stages may use a fuller toolchain image, but it must be glibc-based and pinned. Verify the completed executable's dynamic dependencies during the build or CI rather than discovering missing libraries at runtime. A non-distroless runtime image requires a documented technical reason, must be glibc-based, and must still contain only runtime necessities.

See Chainguard's [glibc versus musl comparison](https://edu.chainguard.dev/chainguard/containers/concepts/glibc-vs-musl/) for the compatibility and performance rationale behind the glibc standard.

Publish multi-architecture images to GHCR by immutable digest. Release tags may provide convenience aliases. Generate an SPDX JSON SBOM, attest provenance, and keylessly sign the image digest with Cosign.

## Helm

Application repositories should place a bundled chart under `deploy/helm`. Charts must declare supported Kubernetes versions, document values, and provide secure defaults.

CI must run `helm lint`, render representative configurations, and validate rendered resources strictly with `kubeconform`. Generated CRDs, schemas, and documentation must be reproducible and checked for staleness. Published charts should use OCI and receive the same signing, provenance, and SBOM treatment as other release artifacts where supported.

## OpenTofu and Terraform

Refer to OpenTofu first, but maintain compatibility with both OpenTofu and Terraform. Reusable modules should use conventional `versions.tf`, `main.tf`, `variables.tf`, and `outputs.tf` files, splitting by responsibility only when that improves clarity.

Modules must:

- Declare core and provider version constraints.
- Type and describe variables and outputs; validate constrained inputs.
- Include realistic examples and document breaking changes.
- Avoid provider or backend configuration that prevents composition.
- Never commit credentials, state, plans, or local cache directories.

CI must check formatting and initialize without a backend, then validate with both OpenTofu and Terraform. Run applicable lint, security, documentation, and tests. Terraform providers must additionally follow Go standards and use GoReleaser's provider release support.
