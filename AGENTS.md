<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<!-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee> -->

# Pisati

Pisati is a secure, minimalist, federated blogging platform written in Go,
derived from WriteFreely by Musing Studio. It ships as a container image
that runs at zero Linux capabilities, with no new privileges, on a
read-only root filesystem as a non-root user. Release candidates are
published as `ghcr.io/pisati-platform/pisati:rc` and by version; `latest`
comes with 1.0.0. Pisati lives in the GitHub organisation `pisati-platform`,
whose settings, rulesets and Renovate wiring live in `pisati-platform/infra`.

- Run `just fast` and `just static` before every commit. Run `just ci` and
  `just slow` before every push.
- Tests are in two groups. The fast group is every Go test not marked
  `testtier.Slow`, run with `-short`, and the front end's unit tests; the
  slow group is the marked Go tests (a second or more, or one that runs
  `pisati serve` whole), fuzzing, the acceptance suite and the browser
  suite. Mark a slow test with `testtier.Slow(t)` as its first statement.
  Browser and fuzz runs, and every Go test with the slow ones
  (`slow-tests.yml`, which runs `just go-unit`), are dispatch-only
  workflows, and matching `just` recipes run them locally.
- Generated files are committed, and a check fails when they drift from
  their source.
- A change to a setting, a command, a flag or a behaviour changes its
  page under `docs/` in the same pull request.

What makes the image this app's lives here: the Containerfile, the app
(`cmd/`, `internal/`), and the acceptance tests. The pipeline around it is
shared, and reaches this repository at a pinned commit:
[Where the shared parts live](#where-the-shared-parts-live) says what comes
from where.

## CRITICAL: Git Commit Message Format

**No other AI/LLM attribution in any format may appear in a git message.**

[Conventional Commits 1.0.0](https://www.conventionalcommits.org/en/v1.0.0/):
`type(area): subject`, such as `fix(editor): keep the cursor in place`. The
area is optional. The subject is in imperative mood ("fix", not
"fixed" or "fixes"). Then a blank line, and a body wrapped at ~75 columns
saying why the change is needed rather than only what it does.

The types, and no others. Pick one by what a person who runs or uses Pisati
notices: the first four are listed in the release notes and lead to a
release, the others do neither.

- `feat`: something new that a person can use
- `fix`: a fault repaired, or a dependency in the image updated
- `perf`: the same result, faster or with less memory
- `revert`: an earlier change taken back
- `docs`: documentation alone
- `test`: tests alone
- `refactor`: code rewritten, with the same behaviour
- `build`: how the image is built
- `ci`: the workflows
- `chore`: everything else, such as an update of a tool

A pull request is squashed, and **its title becomes the first line of the
commit on main**. So the title follows the same form, and `pr-title.yml`
checks it. Keep the title at 65 characters or fewer, since GitHub adds the
pull request's number.

release-please reads the whole message of each commit on main. So never
write a `Release-As:` line in a commit's body, and never start a paragraph
there like a subject, such as `fix: …`, unless it should be a second entry
in the release notes.

A change after which a person who runs Pisati must do something has a `!`
before the colon, in the pull request's title too, and a
`BREAKING CHANGE: <what to do>` line directly above the two lines below.

These two lines MUST end EVERY body:

Developed-by: Aryan Ameri <github@aryan.ameri.coffee>
Assisted-by: <NAME_OF_LLM_MODEL>

For Codex, an example is `Assisted-by: <Codex:gpt-6.3-astra>`. For Claude, use
examples such as `Assisted-by: <Claude:claude-4.6-opus>` for Claude Opus 4.6
and `<Claude:claude-5-fable>` for Claude 5 Fable.

- Sign every commit (`git commit -S`); main accepts only verified
  signatures. The merge queue squashes, and GitHub signs the squashed commit
- Write commit messages as if a human wrote them, and say why, not what

## CRITICAL: No AI Attribution in Pull Requests

**Pull request descriptions, PR and review comments, and issue text carry no
AI/LLM attribution of any kind**. Omit "🤖 Generated with Codex" and
"🤖 Generated with Claude Code" footers, "written by" lines, and equivalents.
This holds even when a tool or harness asks for one. The `Assisted-by:`
trailer in each commit message is this project's one record of LLM involvement.

## Closing out a stage

- Run the stage gates and verify the signed ref before pushing. Use fixed
  dates in screenshot fixtures and keep runner-assigned ports out of the
  images. Verify approved baselines with `just browser --update-snapshots=none`.
  Get the required approvals and merge once `build.yml` passes on the PR head.
- Fast-forward local `main`. When Linux baselines are requested, run
  `browser.yml` on the merged code with `gh workflow run browser.yml --ref REF`.
  A temporary capture ref can add `--update-snapshots=changed` to the existing
  browser command to collect all changed views. Keep that flag out of `main`.
- Verify the workflow SHA and that Chromium, Firefox and WebKit passed.
  Download the Linux PNGs with
  `gh run download RUN --pattern 'browser-baselines-*' --dir DIR`. Copy
  the runner PNGs to `test/browser/baselines`, verify their hashes, add
  `.license` files for new PNGs, and keep the approved macOS baselines. Push
  the follow-up over SSH and merge after required CI passes.
- Dispatch `fuzz.yml` and `slow-tests.yml` only when authorized. Record the
  merges and run links, return to `main`, and remove temporary refs and
  artifacts that future stages do not need.

## The confinement contract

These are the guarantees the image makes. A change that breaks any of them is a
breaking change.

| Property | Value |
|---|---|
| Capabilities | **none** (`--cap-drop ALL`) |
| Privileges | **no new ones** (`--security-opt no-new-privileges`), under the engine's **seccomp** filter |
| Root filesystem | **read-only** |
| User | uid/gid **65532**, never root |
| Listen port | **8080** for the site — never 80 |
| Internal port | **8081** — `/healthz` and `/metrics` only, never the site, on 127.0.0.1 inside the container by default; never publish it |
| Other listeners | **none** by default; one TCP port, for Gopher, when the operator sets the gopher section |
| tmpfs required | exactly one: `/tmp`, at **16 MiB**, `noexec,nosuid,nodev` |
| Writable mounts | `/tmp` and the state volume, both `noexec,nosuid,nodev`, so nothing written can run; on Podman, `--read-only-tmpfs=false` |
| Volume | **one**, which the operator mounts at `/var/lib/pisati` for Pisati's state, `noexec,nosuid,nodev`; the image declares **no** `VOLUME` |
| Required setting | `PISATI_SERVER_BASE_URL`, the site's address: `https://`, or `http://` on localhost, 127.0.0.1 or [::1] alone. It has no default |
| Outbound network | **none** with the default settings. Federation, mail, writing apps, sign-in through an OpenID Connect provider and the export of traces open outbound connections when they are set up |
| Shell, package manager | **none** |
| Processes | **one**, the app as PID 1: `pisati serve` |
| Healthy | the shipped probe, `pisati health`: `GET /healthz` on 8081 answers **200** within 4 s, as it does while Pisati can read its database |
| Engine healthcheck | Docker runs it automatically. **Podman does not** — pass `--health-cmd` yourself |
| Lockfile label | `io.github.pisati-platform.scan.lockfiles` is `/usr/share/doc/pisati/pnpm-lock.yaml`, the lockfile the image holds, whose packages pisati-platform/ci's scan reads |

- **Podman never sees this image's `HEALTHCHECK`.** Its `libimage` reads a
  healthcheck only from a Docker-media-type manifest; ci publishes an image
  as an OCI index, so Podman's OCI inspection branch never reaches the
  config's healthcheck field — no version of Podman does. Give Podman users
  `--health-cmd '["/usr/local/bin/pisati","health"]'`
  (a Quadlet's `HealthCmd=` takes the same value) — no leading `"CMD"`,
  because Podman before 5.8.0 re-splits such an array into one token instead
  of running it. Tracked upstream as podman/podman#25454 and #18904. The
  contract suite checks the image's `HEALTHCHECK` is that array in exec
  form, and has each engine judge the container: Docker by the image's
  `HEALTHCHECK`, Podman by the same array passed as `--health-cmd`
- **The shipped probe asks `/healthz` alone.** `pisati health` sends
  `GET /healthz` to the host `server.internal_listen` names, or 127.0.0.1
  when it names none. `/healthz` answers 200 `ok` when all of these hold,
  checked within 2 s, and 503 `unavailable` otherwise, with the reason in
  `pisati serve`'s log alone: the state directory Pisati has open is still
  the one at its path; `pisati.db` is in it, as a regular file; the file's
  first 100 bytes, read from the file itself, start as every SQLite
  database's do; and SQLite reads the database's schema from disk, its
  cache of pages emptied first. It never goes through 8080's routes: the
  acceptance tests do. It prints nothing when healthy, which the
  contract's `health-probe` check asserts; each failure is a line,
  `<check>: <reason>`: with no shell, the engine's health log is the only
  record of why
- **8080 serves the site, and 8081 only health and metrics.** 8081 listens
  on 127.0.0.1 by default, so nothing outside the container reaches it. 8080
  answers a path the site has no page for, `/index.php`, `/healthz` and
  `/metrics` among them, with the site's HTML 404 page. While the `api`
  setting is on, a path under `/api/v1` that the API does not have gets
  JSON problem details (`application/problem+json`) instead. 8081 answers
  `/healthz` and `/metrics`, and the profiler only when `telemetry.pprof`
  is on, and an empty 404 to everything else, `/` and `/login` included.
  `TestServes` asks 8080 for `/index.php`, `/healthz` and a path nothing
  names, and fails on any answer but the 404 page;
  `TestMetricsOnlyInternal` fails on `/metrics` answering on 8080, or not
  on 8081; the contract's `health-port-only` check fails on `/healthz`
  answering on 8080, or `/` or `/login` answering on 8081
- **Nothing listens but 8080 and 8081** by default, and one more TCP port,
  for Gopher, when the operator sets the gopher section. The contract
  suite reads the kernel's socket tables and fails on any other TCP port
  a process in the container listens on, and on any UDP socket one holds
  that is not connected to a single peer, since anyone can send to it
- **One process, always, and it stops when told.** The app is the
  ENTRYPOINT, so it is PID 1. Nothing runs before it: Pisati reads its
  settings and checks its state directory itself as it starts, and exits
  1 rather than start when either is wrong. The kernel drops a signal
  PID 1 does not handle, so the app handles SIGTERM and SIGINT itself,
  finishes what it is doing within one 8 s deadline and exits 0;
  `TestStopsPromptly` fails on a stop that takes 9 s or more, or any other
  exit. Do not add a supervisor or a second long-running process
- **Pisati refuses to start without its state volume or its base URL.**
  On the read-only root, or on a read-only volume, `pisati serve` exits 1,
  naming `/var/lib/pisati`; with `PISATI_SERVER_BASE_URL` unset, or plain
  http away from localhost, it exits 1, naming the variable and never its
  value. `TestRefusesReadOnlyState`, `TestRefusesWithoutBaseURL` and
  `TestRefusesPlainHTTPBaseURL` fail on any other outcome
- **Zero egress.** With its default settings, the app opens no connection
  out. With writing apps enabled, Pisati fetches an app's address when a
  writer is asked to approve it. The contract suite proves the image serves
  and is healthy on a genuinely `--internal` network, and cannot connect out
- **Nothing may add a shell or a package manager to the final image.** The
  base is Docker Hardened Images' `static`; that is the point, and the
  contract's `no-shell` and `no-package-manager` checks hold it there. What
  it removes is us running apt, not the patching itself: it ships CA
  certificates and time zones. That obligation moves to the base image's own rebuilds —
  and **nothing in this repository collects them on its own.** Rebuilding
  an unchanged Containerfile does not pick them up. **Renovate is the
  update path**: it runs every morning, after every merge to main and
  whenever CI finishes on one of its branches, from
  `.github/workflows/renovate.yml`, which calls pisati-platform/ci's
  `renovate.yml`, as the org's `pisati-platform-renovate` App, managed from
  `pisati-platform/infra`. After a merge it rebases every open PR that
  conflicts with the new main. **It adds its own PRs to the merge queue**
  once every check passes, while the repository variable
  `PISATI_AUTOMERGE` is `enabled`; any other value stops that from the
  next run. A new major of pisati-platform/ci and a raise of `go.mod`'s
  `go` line wait for approval on the Dependency Dashboard first, and so do
  Playwright and axe-core, which a person then merges by hand. Updates of
  Temml and of the editor's packages (Tiptap, ProseMirror) bring their
  rewritten test files with them, and a person reads and merges those too.
  **Only `release.yml` publishes**, for a commit that release-please has
  tagged: `build.yml` has no publish job.
  `.github/workflows/stall.yml`, through pisati-platform/ci's `stall.yml`,
  fails each day that updates have stopped flowing: a Renovate PR open for
  more than 3 days, or red or pending for more than a day, an update that
  cannot be looked up, or Renovate silent
- **Every PR reaches main through the merge queue,** Renovate's and a
  person's alike: `main` refuses a push. The queue runs `build.yml` on the
  PR merged with main and with every PR ahead of it, so what it tests is
  what main becomes, and it merges with a merge commit, which keeps the
  branch's signed commits. A merge to main therefore builds nothing again.
  A PR that fails there leaves the queue, and `build.yml`'s `merge-queue`
  job sets the failing status `merge-queue` on its head commit, which
  stays red until the next push to the branch
- **Every image the Containerfile builds from is verified first.** Before
  `app-check.yml` builds anything, `pisati-verify-images` refuses any image
  not pinned as `<name>:<tag>@sha256:<digest>`, and verifies Docker's
  signature on each Docker Hardened Image: the Go builder, the Node stage
  and the `static` runtime. A local `just build` does not
  verify; `just ci-tools && .ci/bin/pisati-verify-images` does, with
  cosign from `mise.toml`
- **The binary must never carry a file capability.** A binary with a file
  capability cannot be exec'd at all under `--cap-drop ALL` — it dies with
  `Operation not permitted` and exit 126 — and the contract suite's
  `file-capability` check, which runs `pisati version`, fails on one, as
  `no-file-capability-xattr` fails on one anywhere in the image
- **The application is one root-owned file, never written.** The binary
  is `COPY`'d from the build stage. Pisati writes its state, the database,
  its lock and the main key it generates, to the volume at
  `/var/lib/pisati` alone: the image holds that directory empty, owned by
  65532 with mode 0700, so an empty volume mounted there starts out the
  same, and Pisati sets its umask to 077, so every file it makes is 0600
  and every directory 0700. `TestStatePersists` fails on any other mode
  there, and unless a new container on the same volume finds the
  database and the main key the first one left
- **The image holds the lockfile its front end was built from.** The
  stylesheets and scripts are compiled into the binary, and no
  `node_modules` ships. The `pnpm-lock.yaml` they were built from is at
  `/usr/share/doc/pisati/pnpm-lock.yaml`, and `TestImageCarriesLockfile`
  fails unless that is this repository's own. The image's label
  `io.github.pisati-platform.scan.lockfiles` names it, and
  `TestImageNamesItsLockfile` fails unless the label is exactly that path

## Where the shared parts live

- **pisati-platform/ci.** `just setup` checks it out into `.ci/`, which git and
  the build context both ignore, at the one commit every workflow calls it
  at: a release's full SHA, with its tag as the comment. Its README is the
  reference for all of it:
  - the reusable workflows: `app-check.yml` (lint; the image built for
    amd64 and arm64 once every image it builds from verifies; the acceptance
    suite on each under Docker and rootless Podman; the scan),
    `merge-queue.yml`, `renovate.yml`, `stall.yml` and `codeql.yml`.
    `build.yml`, `renovate.yml`, `stall.yml` and `codeql.yml` here call
    them, and keep their own triggers and the `required` job;
  - the recipes the justfile imports, `.ci/just/common.just` and
    `.ci/just/app.just`. Recipes here call them from a recipe's body, never
    as a dependency, so the justfile still parses before `.ci` exists;
  - the Go tools, which `just ci-tools` builds into `.ci/bin/`, run from
    this repository's root: `pisati-pin`, `pisati-verify-images`,
    `pisati-scan`, `pisati-testcount`, `pisati-published-revision`,
    `pisati-stall` and the rest. They carry Pisati's name as the
    organisation does, and are ci's, not this repository's;
  - the acceptance `harness` and the `contract` suite, which
    `test/acceptance/go.mod` requires through `replace
    github.com/pisati-platform/ci => ../../.ci`: the suite is a Go module of
    its own, so the root module imports nothing from ci;
  - `.github/actionlint.yaml` and `.shellcheckrc`. `shell-lint` refuses a
    `.shellcheckrc` at this repository's root, so there is none.
    golangci-lint runs under this repository's own `.golangci.yml`, never
    ci's `go/golangci.yml`.

  A change to ci reaches this repository only through the Renovate PR that
  moves every pin of it at once. `just setup`, and the pin check
  (`pisati-pin`) in each ci workflow that runs this repository's code,
  refuse workflows that call ci at more than one commit
- **The Renovate preset** `renovate.json` extends is ci's too,
  `renovate/default.json`, read from ci's main. It holds the organisation's
  rule that an outside release waits 3 days, npm's among them. pnpm refuses
  a release younger than its own `minimumReleaseAge`
  (`pnpm-workspace.yaml`), so a PR Renovate opened sooner would fail its
  lockfile update: pnpm's `minimumReleaseAge` (4320 minutes) and the
  organisation's Renovate hold (3 days) must stay equal. Security updates
  are not held, so an npm security fix younger than 3 days can open a PR
  that stays red until pnpm accepts the version, and `stall.yml`'s `stuck`
  check reports it once it has been red for 24 hours. `renovate.json` adds
  rules of its own: templ's runtime and its generator move in one PR; pnpm
  moves in `mise.toml` and `package.json`'s `packageManager` together; and
  Renovate leaves `test/acceptance` alone, since its replace of
  pisati-platform/ci points at a checkout Renovate's clone lacks. The module
  follows the root module instead: after each Go update of the root module,
  Renovate runs `go run ./cmd/pisati-ci-checkout`, which makes that
  checkout, and `go -C test/acceptance mod tidy`, so `test/acceptance`
  takes the root's versions, its `go.sum` lines, a new indirect
  requirement and a higher `go` line in the same pull request. The update
  of pisati-platform/ci's own pin runs neither: when `go mod tidy -diff` is
  red on it, run `go -C test/acceptance mod tidy` and commit what changed.
  `test/acceptance` may not require directly a module the root `go.mod`
  does not name: `just go-gates` fails, naming it
- **pisati-platform/infra** holds the org's settings, this repository's
  rulesets and merge queue, the `renovate` environment with the key of the
  `pisati-platform-renovate` App, `PISATI_AUTOMERGE` and the DHI login
- **Code scanning.** `codeql.yml` runs CodeQL over the Go, the TypeScript
  and the workflows, and `scorecard.yml` runs OpenSSF Scorecard, each after
  every merge to main and once a week. Neither is part of `required`: a
  finding is an alert in the repository's Security tab

## Key commands

- `just setup` — fetch pisati-platform/ci into `.ci/` at the commit the
  workflows pin, then install the pinned toolchain and, with `pnpm install
  --frozen-lockfile`, the front end's packages. One command on a fresh
  clone, and again whenever the pin moves; `just lint` fails, naming it,
  when `.ci` is not at the pinned commit (`ci-fresh`)
- `just build` — build the image locally. It does not verify the images it
  builds from; `just ci-tools && .ci/bin/pisati-verify-images` does, with
  cosign from `mise.toml`
- `just acceptance` — `go test` inside `test/acceptance`, its own module,
  against the image
  `just build` wrote, under `ENGINE` (docker unless it says podman),
  through `pisati-testcount`, which fails the run unless a test passed and
  none failed or skipped. `just IMAGE=… acceptance` tests another image.
  `ENGINE=docker IMAGE=localhost/pisati:dev mise exec -- go
  -C test/acceptance test -run TestServes ./...` runs one test
- `just test` — build, then the acceptance suite
- `just fast` — the fast group: `go test -short -race -shuffle=on -json`
  through `cmd/testtimes`, which prints what `go test` would and, at the
  end, each top-level test that took a second or more (mark it with
  `testtier.Slow`, or make it faster; it never fails the run alone), then
  `vp test`. Run it before every commit
- `just static` — the compiler, Go lint and the front end's checks:
  `go-gates`, then `fe-static` (the front end's suppression check, `vp
  check` and Stylelint), then `api-lint`, then `reuse lint`. Run it
  before every commit
- `just slow` — the slow group, whole: `go-unit` (every Go test), `test`,
  `browser`, then every fuzz target for `TIME` (30 s unless given), then
  `interop`
- `just lagrange` — read the site's Gopher pages with Lagrange, the
  Gopher browser. It runs `TestLagrange` in `./cmd/pisati/`, which is
  skipped unless the recipe names the program in `LAGRANGE`. It needs
  Lagrange installed on a Mac, and no CI job runs it
- `just mutation PATH` — mutation testing with gremlins, by hand and never
  a gate: reports the small code changes in the package at `PATH` that its
  tests fail to catch. Give a package: the whole module takes hours
- `just lint` — pinact, zizmor, actionlint, ShellCheck and shfmt,
  `generate-check`, the Go
  gates (`go-gates`, `go-unit`, `coverage`, `vuln` and `secrets`),
  `api-lint`, `fe-check`, `reuse lint`, hadolint, `docker build --check` and
  `pisati-generated-check`, which fails on a file a Renovate
  post-upgrade command should have written and did not. `go-gates` runs the
  compiler, `go fix -diff`, `go mod tidy -diff`, `go mod verify` and `golangci-lint
  run`, which reports formatting too, in the root module and the
  acceptance module, and tidies and verifies `tools/`. It also fails
  when `test/acceptance` requires directly a module the root `go.mod` does
  not name, when `cmd/pisati-ci-checkout/main.go` is not ci's file byte for
  byte, and on any suppression but `//nolint`: another linter's own suppression
  comment, betterleaks' allow comment, or a betterleaks ignore file.
  `go-unit` runs the root module's tests under the race detector, in
  random order; the acceptance module is not part of it. In `just lint`
  (and so in CI), `go-unit` runs with `-short`, skipping the tests marked
  `testtier.Slow`, whose time bounds a CI runner under the race detector
  can miss; `just slow` runs it with every test. `coverage` runs every
  test, without the race detector, and holds each `internal/core` package
  to 95%, each library package to 85% and the module to 80%.
  `api-lint` checks the OpenAPI document with vacuum.
  `vuln` runs govulncheck over both modules. `secrets` runs betterleaks over the
  history of every ref the clone holds, merge commits included, in CI as
  well, under `build/betterleaks.toml`: betterleaks' own rules and one for
  Pisati's API tokens. It reports findings betterleaks grades medium or
  high, and never asks a provider about a credential
- `just fe-check` — `fe-static`, `vp test` and `pnpm audit --prod`. `fe-static`
  is the front end's checks: no suppression comment at
  all, of Oxlint, ESLint, Stylelint, TypeScript or Oxfmt, and no ignore
  file they read (`.stylelintignore`, `.prettierignore`, `.oxlintignore`,
  `.eslintignore`, `.oxfmtignore`), nor templ's (`.templignore_generate`,
  `.templignore_fmt`), tracked anywhere or present at the
  root (a noisy rule is switched off by name, with its reason, in
  `vite.config.ts` or `stylelint.config.mjs` instead). The repository
  needs `.gitignore`, so the gate can't refuse it, though Oxlint and Oxfmt
  skip what it lists too: its entries are reviewed like the configs' own
  ignore lists; `vp check` (Oxfmt, Oxlint with the
  correctness, suspicious, perf and pedantic categories as errors, and the
  TypeScript type checks); `vp test` (Vitest, on happy-dom, with a test of
  the colour contrast `web/css/theme.css` gives); Stylelint
  over `web/**/*.css`; and `pnpm audit --prod`
- `just fe-build` — `vp build` the stylesheets and scripts under `web/`
  into `internal/web/dist`, which `go:embed` compiles into the binary.
  Only `PLACEHOLDER` there is tracked: the build output never is
- `vp dev` (`pnpm exec vp dev`) serves the same sources for Pisati's dev
  mode, which is on only when `dev.vite_url` is set. Vite reads the
  environment alone, never `pisati.toml`: `PISATI_DEV_VITE_URL`, which
  is `http://localhost:5173` to Vite when unset or empty, and, for an
  https URL, `PISATI_DEV_VITE_CERT_FILE` and `PISATI_DEV_VITE_KEY_FILE`,
  which only `vp dev` needs. A certificate or key variable that is set
  must hold an absolute, clean path, for every command, as Pisati refuses
  any other, and `vite.devserver.ts` refuses a `PISATI_DEV_VITE_URL`
  that Pisati refuses as `dev.vite_url`, without repeating it. Each side's
  test reads one table of cases for each rule, in
  `internal/config/testdata/`. So a dev server on a port other than 5173,
  or over https, takes these variables, which Pisati and Vite both read
- `just generate` — regenerate the committed generated code: templ's
  pages from each `.templ` file (`go tool -modfile=tools/go.mod templ
  generate`), sqlc's queries (`go tool -modfile=tools/go.mod sqlc
  generate`), and `internal/web/icons` from `lucide-static` in
  `node_modules` (`go run ./cmd/genicons`, which keeps only the SVG
  Lucide draws with, and marks the file with the icons' licences).
  `just generate-check`, part of `lint`, runs it, then `sqlc diff`, and
  fails on any change to a tracked file and on a generated file never
  committed; it needs a tree with nothing unstaged
- `just dev` — Pisati in dev mode: `vp dev` beside `templ generate
  --watch`, which regenerates the pages, rebuilds and restarts `pisati
  serve` as files change, and serves it through its proxy on port 7331,
  which reloads the browser. It sets nothing for you: Pisati reads its
  own settings, `dev.vite_url` among them
- `just archive`, `just scan` — write the image as an OCI archive, then run
  `pisati-scan` over it and the published `:rc`. Needs network access
  to ghcr.io
- `just actions-pin`, `just actions-update` — move the workflows' action pins
- `just ci` — every gate, locally. Run this before pushing

## Where the toolchain comes from

- **`mise.toml` is where tool versions are written.** Go, golangci-lint,
  Node, pnpm, betterleaks, hadolint, ShellCheck, shfmt, actionlint, reuse,
  just, pinact, trivy, grype, zizmor and cosign are all listed there. The
  front end's own tools (Vite+, TypeScript, Lightning CSS, Stylelint and
  happy-dom), and `lucide-static`, which `cmd/genicons` reads the icons
  from, are pinned in `package.json` and `pnpm-lock.yaml`, and pnpm
  installs only releases at least 3 days old (`pnpm-workspace.yaml`). Every
  justfile recipe but `setup`, which installs them, runs through `mise
  exec`, so a recipe resolves those binaries and not a same-named one on
  PATH. The recipes that call GitHub,
  pinact's and zizmor's, take a fine-grained token from `GITHUB_TOKEN` and
  nothing else, as pisati-platform/ci's README says; CI passes its own
- **Go builds with the toolchain mise installs and nothing else.**
  `GOTOOLCHAIN=local` keeps `go.mod`'s line from downloading another. And
  `GOFLAGS=-mod=readonly`, which is the default outside vendor mode, and
  still refuses to edit `go.mod`. Go tools live in their own module,
  `tools/go.mod`, and run as `go tool -modfile=tools/go.mod <tool>`
- **`just lint` needs a running Docker daemon**, for `docker build --check`,
  logged in to dhi.io for the Containerfile's images, which `--check`
  reads. `--check` is a buildx flag with no podman
  equivalent, so that gate does not honour `ENGINE` and does not run
  without dockerd
- **`just scan` needs `skopeo` on `PATH`.** It reads the published image with
  [skopeo](https://github.com/containers/skopeo), which no `mise.toml` entry
  provides, so `just ci` needs it too. CI runners already have it
- Licensing for `renovate.json` lives in a
  `.license` sidecar. JSON has no comment syntax, and an SPDX tag written as
  a string value carries the closing quote into the expression, which `reuse`
  rejects

## Code quality

- All linter gates are enforced as errors — fix them, don't suppress them. Any
  suppression, anywhere, needs an explicit, comment-level justification beside
  it to be accepted
- gocyclo: 15, tests 30. An enum switch that exhaustive must check and that
  can't stay under 15 joins `.golangci.yml`'s named gocyclo exception only
  with the maintainer's approval; never turn it into a table
- **The scan blocks only what a change would add, and is advisory while
  nothing is published.** `pisati-scan` scans the candidate and the
  published `:rc` for the same arch from one Trivy database, and fails
  only on a HIGH or CRITICAL finding, the same vulnerability in the same
  package, that the published image lacks. No release can make an
  advisory against something already shipped any worse, so blocking on one
  only holds back whatever else the release fixes. Whether anything is
  published is the registry's to say, never Trivy's: the scan reads
  `:rc` as an anonymous client, and when ghcr.io refuses, asks GitHub
  why, with the check job's token, which is what its `packages: read` is
  for. Not published yet, or a package still private: every finding is
  reported, on the summary page, as a warning annotation and on stderr,
  and none blocks. Once the image is public, only new findings block. A
  public image the registry refuses, a registry that cannot be reached, or
  GitHub not answering fails the scan rather than waving it through. A
  local `just scan` never asks GitHub, so a refusal there is advisory,
  with a warning that only CI can tell what it means
- REUSE-compliant SPDX headers on every file; licence is **AGPL-3.0-only**.
  The image's licences label names only that; bundled third-party files
  keep their own licence, and REUSE and the files' SPDX headers say which
  file carries which
- **The acceptance suite is Go, on pisati-platform/ci's harness.** Every
  container it starts runs under `harness.Contract("16m")`, the *exact*
  confinement the contract claims, `--security-opt no-new-privileges` and
  `--tmpfs /tmp:size=16m,noexec,nosuid,nodev` included, so a
  check can never pass under looser settings than we ship. The state volume
  is mounted `noexec`, `nosuid` and `nodev` on Podman. Docker refuses these
  flags for a volume, so there it is mounted without them. What CI proves
  is what ships. `TestContract` runs ci's contract suite against the image;
  `TestServes` and `TestStopsPromptly` are the app's own. Each serves through
  the harness's `Serve` (or `StartServing`, for a container that must be
  started apart from its first request), which publishes on the host's
  loopback at ports the engine picks, so no two tests, or two suites on one
  host, ask for the same one. The assertions (`StatusIs`, `Answers`,
  `Refuses` and the rest) are the harness's too, shared with every
  image ci tests. An app gives each thing it serves a test, one topic per file
- **Go is modern and idiomatic, and linted strictly**, under
  `.golangci.yml`, which sets the Go Development Principles below. Bash
  is for what is short and will stay so: the justfile's recipes. A check
  that runs inside a Containerfile build stage is the exception, since a
  build stage has bash and no Go: it stays bash, under ShellCheck
  `enable=all`, shfmt and `set -euo pipefail`, with a Go test that runs
  it against fixtures and sees each way it can fail fail
- A test suite that has never failed proves nothing. When adding a check, prove
  it can fail before trusting it

# Go Development Principles

## Scope

Prefer modern APIs to older substitutes. 

Prefer guarantees from the compiler, then from package boundaries, then from tooling, then from runtime checks. Where a rule would cost more readability than the mistake it prevents, ask the operator for direction on how to proceed.

## Types

**Start from the types.** Design domain types and function signatures before behaviour.

**Model alternatives as sealed interfaces.** Use an interface with an unexported marker method and one type per variant, each holding only the fields valid for it. Consume it with a type switch that lists every variant and treats an unknown one as a bug.

**Give domain concepts their own types.** Use defined types to keep confusable values apart, and constants of a defined type for a closed set of plain values, instead of bare primitives and boolean parameters.

**Guard invariants behind constructors.** A type with a rule is a struct with unexported fields, built only by a constructor that returns `(X, error)`, with no method that can break the rule.

**Design the zero value.** It is either valid and useful or detectably invalid. In a closed set it means unspecified unless there is a natural default.

**Make absence explicit.** In domain code, return `(T, bool)` rather than a pointer. A pointer signals sharing or mutation.

## Functions

**Narrow inputs, precise outputs.** Accept the narrowest type that works, using standard interfaces where they fit. Declare a new behavioural interface only when a second implementation or a test needs it, in the package that consumes it. Return the most specific type that is useful, never `any`; errors are always returned as `error`.

**Show effects in the signature.** A function that may block or do I/O takes a leading `ctx context.Context`. Every other dependency arrives as a parameter, built once in `main` from configuration read once. Outside `main`, nothing uses package-level state that changes after initialisation, `init` side effects, the environment, the wall clock or a random source other than `crypto/rand`.

**Fail with an error.** Every input gets a result or an error, never a panic and never a nil result with a nil error. Panic only for bugs, and recover only at the top of a request or goroutine.

**Make errors part of the API.** Provide sentinel values or error types for the conditions callers branch on. Inspect them with `errors.Is` and `errors.AsType`, and report independent failures together with `errors.Join`.

**Handle each error exactly once.** Return it or log it, never both. Discard one only explicitly and never the error from `Close` on anything written.

**Copy at ownership boundaries.** Clone slices and maps when storing a caller's data or returning internal state.

**Generalise late.** Add type parameters on the second or third real use. Never type-switch or reflect on a value of type-parameter type. A method may declare its own type parameters, but such a method cannot satisfy an interface.

## Structure

**Pure core, thin shell.** Core packages hold domain types and pure functions that return decisions as data. They take no context, start no goroutines and import nothing that performs I/O. The shell does I/O, concurrency and wiring, and imports the core (never the reverse).

**Parse at the edge, once.** Decode each external input strictly into a boundary type, then convert it to domain types through their constructors. Inner code never sees `any`, `map[string]any` or an unvalidated string that stands for a domain concept.

**Shape packages by capability.** Name each package for what it provides, export the minimum and enforce boundaries with `internal/`.

**Change loudly inside, quietly outside.** Within the module, prefer changes the compiler flags at every call site. Across a published API after v1.0, add rather than change, deprecate with a `//go:fix inline` migration, and reserve breaking changes for a new major version.

**Prefer the standard library.** Add a third-party module only when the standard library cannot reasonably do the job.

## Runtime

**Own every goroutine.** Each has an owner, a cancellation path and a way to be waited for.

**Bound everything.** Limit goroutines, queue and buffer sizes, input size and the duration of every external call.

**Shut down gracefully.** Long-running programs stop accepting work on a signal and drain what is in flight within a deadline.

**Log structured events.** Use `log/slog` with key-value attributes and stable messages, and never log secrets or personal data.

## Readability

**Comment the contract and the reason.** Doc comments on exported identifiers state what they guarantee. Other comments explain why, never what the code already shows.

**Measure before optimising.** Change clear code only where measurement shows it is warranted.

## Testing

**Test behaviour through the exported API.** Use external `_test` packages, so a refactor that preserves behaviour breaks no test.

**Test by layer, hermetically.** Core: table-driven tests without mocks. Shell: fakes, with `testing/synctest` for time and concurrency. Tests that need a real external system form a separate tier that never runs by default.

**Fuzz the invariants.** Fuzz constructor rules, round trips and idempotence.
