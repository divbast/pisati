# SPDX-License-Identifier: AGPL-3.0-only
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

set shell := ["mise", "exec", "--", "bash", "-euo", "pipefail", "-c"]

# The acceptance recipe below replaces the one pisati-platform/ci's app.just defines
set allow-duplicate-recipes := true

# The image's name, without its registry: everything below is named from it
APP := "pisati"

# What pisati-platform/ci's app recipes act on: the engine, the image the build
# writes and the acceptance suite runs, where archive writes it and scan
# reads it, and the published image scan compares it with. IMAGE is a
# plain value, so `just IMAGE=<image> acceptance` tests another image.
ENGINE := env_var_or_default("ENGINE", "docker")
IMAGE := "localhost/" + APP + ":dev"
ARCHIVE := env_var_or_default("ARCHIVE", "/tmp/" + APP + "-image.tar")
PUBLISHED := env_var_or_default("PUBLISHED", "ghcr.io/pisati-platform/" + APP + ":latest")

# build, acceptance, test, archive, scan and app-lint come from
# pisati-platform/ci's app.just, and the other lint recipes but the Go ones below from its
# common.just. Each is run from a recipe's body, never named as a
# dependency, so `just setup` still runs before .ci exists.
import? '.ci/just/common.just'
import? '.ci/just/app.just'

# Tool versions live in mise.toml

default:
    @just --list

# Fetch pisati-platform/ci at the commit the workflows pin, then install the toolchain and packages
setup: ci-checkout
    #!/usr/bin/env bash
    # Not through the mise exec shell: this is what installs what it runs
    set -euo pipefail
    mise install
    # Exactly the packages pnpm-lock.yaml records, or nothing at all
    mise exec -- pnpm install --frozen-lockfile

# Fetch pisati-platform/ci at the commit the workflows pin, into .ci, and nothing else
ci-checkout:
    #!/usr/bin/env bash
    # Not through the mise exec shell, which would first install what is missing
    set -euo pipefail
    # The one commit the workflows call pisati-platform/ci at, spelt in any case
    uses="^[[:space:]]*(-[[:space:]]+)?uses:[[:space:]]*[\"']?pisati-platform/ci/[^@[:space:]\"']+@[^[:space:]\"'#]+"
    sha=$(grep -hoiE "${uses}" .github/workflows/*.y*ml | sed 's/.*@//' | sort -u | paste -sd ' ' - || true)
    if [[ ! "${sha}" =~ ^[0-9a-f]{40}$ ]]; then
        echo "ci-checkout: the workflows must call pisati-platform/ci at one full commit SHA, not at: ${sha:-none}" >&2
        exit 1
    elif [[ "$(git -C .ci rev-parse HEAD 2>/dev/null || true)" == "${sha}" ]]; then
        echo "ci-checkout: .ci is already at ${sha}"
        exit 0
    fi
    changed=$([[ ! -e .ci/.git ]] || git -C .ci status --porcelain)
    if [[ -n "${changed}" ]]; then
        printf 'ci-checkout: moving .ci to %s would carry its own changes across, or stop on them; save or discard them first:\n%s\n' "${sha}" "${changed}" >&2
        exit 1
    fi
    git init -q .ci
    git -C .ci fetch -q --depth 1 https://github.com/pisati-platform/ci "${sha}"
    git -C .ci checkout -q FETCH_HEAD && rm -rf .ci/bin

# As pisati-platform/ci's recipe of the same name, but from inside test/acceptance,
# which is a module of its own. ci-tools runs first every time, so the tool
# is the one this checkout of ci builds. It runs from the body, and .ci is
# named as a path rather than by ci's ci_dir, so that the justfile still
# parses before .ci exists. pipefail keeps go test's exit status through
# pisati-testcount.

# Run the acceptance suite against the image
acceptance:
    {{ just_executable() }} ci-tools
    set -o pipefail; ENGINE={{ ENGINE }} IMAGE={{ IMAGE }} go -C test/acceptance test -json -count=1 -timeout 90m ./... | .ci/bin/pisati-testcount

# The Go gates run under .golangci.yml, in place of ci's go-lint and
# go-test. Each runs in the root module, the acceptance module and the
# interop module, which are modules of their own; tools/ holds only tool
# directives, so it has nothing to build or lint, and only its go.mod and
# go.sum are checked, for tidiness and for the module's hashes. The
# interop module requires nothing of this one's, and replaces nothing, so
# Renovate updates it as it does the root module. golangci-lint run reports formatting too, so there is no
# separate format gate.

# Every Go gate but the tests: nothing to change, and nothing reported
go-gates: _justfile-alone _acceptance-follows-root _one-suppression
    {{ just_executable() }} ci-checkout-copy
    go build ./...
    go fix -diff -testingcontext=false ./...
    go mod tidy -diff
    go mod verify
    golangci-lint run ./...
    go -C tools mod tidy -diff
    go -C tools mod verify
    go -C test/acceptance build ./...
    go -C test/acceptance fix -diff -testingcontext=false ./...
    go -C test/acceptance mod tidy -diff
    go -C test/acceptance mod verify
    cd test/acceptance && golangci-lint run ./...
    go -C test/interop build ./...
    go -C test/interop fix -diff -testingcontext=false ./...
    go -C test/interop mod tidy -diff
    go -C test/interop mod verify
    cd test/interop && golangci-lint run ./...

# just refuses a whole justfile when a recipe names one it does not know,
# so a recipe of .ci's may be called in a body alone: with one among the
# dependencies, a fresh clone could not run just setup, which makes .ci.

# Fail when the justfile does not load without .ci
_justfile-alone:
    #!/usr/bin/env bash
    set -euo pipefail
    alone=$(mktemp -d)
    trap 'rm -r "${alone}"' EXIT
    cp justfile "${alone}/"
    {{ just_executable() }} --justfile "${alone}/justfile" --summary >/dev/null

# Renovate leaves test/acceptance alone, since its replace of
# github.com/pisati-platform/ci points at the checkout just setup makes, which
# Renovate's clone lacks. After each Go update of the root module,
# Renovate runs cmd/pisati-ci-checkout, which makes that checkout, and then
# go mod tidy in test/acceptance, which takes the root's version of each
# module it shares with the root. One the root does not name would never
# move, so there may be none.

# Fail when test/acceptance requires directly a module the root's go.mod does not name: Renovate would never update it
_acceptance-follows-root:
    #!/usr/bin/env bash
    set -euo pipefail
    direct=$(go -C test/acceptance mod edit -json | jq -r '.Require[] | select(.Indirect != true) | .Path')
    root=$(go mod edit -json | jq -r '.Require[].Path')
    alone=$(comm -23 <(sort <<<"${direct}") \
        <(sort <<<"${root}"$'\n'github.com/pisati-platform/ci$'\n'github.com/pisati-platform/pisati))
    if [[ -n "${alone}" ]]; then
        printf 'test/acceptance requires directly a module the root go.mod does not name, so Renovate would never update it:\n%s\n' "${alone}" >&2
        exit 1
    fi

# //nolint is the one way to suppress a finding, and nolintlint holds it to
# a named linter and a reason. This refuses, in any tracked file, every
# other suppression comment the linters and betterleaks would honour, and
# each file of betterleaks or gitleaks that could pass over a finding,
# tracked anywhere or present at the root: an ignore file
# (.betterleaksignore, .gitleaksignore), or a configuration file of rules
# and allowlists (.betterleaks.toml, .gitleaks.toml). betterleaks 2 reads
# neither unless it is named, and the secrets recipe names neither, so
# one here has no use but to be named some day. Each pattern
# brackets one character, so that this recipe never matches itself, and
# names match in any case, as macOS's file system does. Only
# grep's "no match" may end a search without failing the recipe: the file
# list is read on its own, so that a git that fails fails the gate.

# Fail on any suppression but //nolint
[script("mise", "exec", "--", "bash", "-euo", "pipefail")]
_one-suppression:
    rule="suppress only with //nolint, with a specific linter and a reason"
    hits=$(git grep -n -o -i -I -E -e 'exhaustive[:]ignore' -e 'revive[:](disable|enable)' \
        -e '#[n]osec' -e 'gitleaks[:]allow' -e 'betterleaks[:]allow' || [[ $? -eq 1 ]])
    files=$(git ls-files)
    files+=$'\n'$(ls -A)
    ignores=$(grep -i -E '(^|/)[.](git|better)leaks([.]toml|ignore)$' <<<"${files}" | sort -u || [[ $? -eq 1 ]])
    status=0
    if [[ -n "${hits}" ]]; then
        while IFS=: read -r file line what; do
            echo "${file}:${line}: ${what}: ${rule}" >&2
        done <<<"${hits}"
        status=1
    fi
    if [[ -n "${ignores}" ]]; then
        while read -r file; do
            echo "${file}: a file betterleaks or gitleaks reads, which could pass over a finding: ${rule}" >&2
        done <<<"${ignores}"
        status=1
    fi
    exit "${status}"

# Vet is off because golangci-lint's govet runs every check it would.
# ./... never reaches the acceptance suite, a module of its own, which
# needs an image.
# The timeout is 20 minutes, about twice what the slowest package takes
# on CI under the race detector, so that it stops a test that hangs
# rather than one on a slow runner.
# lint runs go-unit with SHORT set to -short, so that it skips the tests
# marked testtier.Slow: under the race detector, their time bounds are
# ones a CI runner, slower and running packages side by side, can miss.
# just slow runs go-unit with every test, before every push. coverage
# runs every test, without the race detector: the module's floor needs
# the slow tests.

# Whether go-unit skips the tests marked slow: lint sets -short
SHORT := ""

# The unit tests, under the race detector and in random order
go-unit:
    go test {{ SHORT }} -race -shuffle=on -vet=off -count=1 -timeout 20m ./...

# Lagrange, the Gopher browser, where the Mac installs it. No CI job runs this.
LAGRANGE := "/Applications/Lagrange.app/Contents/MacOS/Lagrange"

# Read the site's Gopher pages with Lagrange, which must be installed on this Mac
[script("mise", "exec", "--", "bash", "-euo", "pipefail")]
lagrange:
    if [[ ! -x "{{ LAGRANGE }}" ]]; then
        echo "lagrange: Lagrange is not installed at {{ LAGRANGE }}. Install it, then run this again." >&2
        exit 1
    fi
    LAGRANGE="{{ LAGRANGE }}" go test -count=1 -run '^TestLagrange$' ./cmd/pisati/

# Each package's statements count as covered by its own tests alone, as
# go test -cover counts them, and a package with no tests counts with
# none covered. The floors compare whole numbers of statements, so no
# rounding lets a package through. The code templ generates, each
# *_templ.go file, counts for no floor: most of its statements are
# its checks of each write, which no page's test can make fail, and the
# pages' own tests cover what the templates say.
# The code ogen generates, under internal/api/apigen, counts for no
# floor either: it is the document's server, held by generate-check.
# The library packages are those written to stand alone, each with a
# depguard rule of its own. They have a floor because the module's total
# would not show one of them losing its tests.

# Fail unless each internal/core package covers 95%, each library package 85% and the module 80%
[script("mise", "exec", "--", "bash", "-euo", "pipefail")]
coverage:
    profile=$(mktemp)
    trap 'rm -f -- "${profile}"' EXIT
    go test -vet=off -count=1 -coverprofile="${profile}" ./...
    module=$(go list -m)
    libraries='activitypub|gopher|indieauth|mailkit|maths|micropub|outbound|throttle|tokenizer'
    awk -v core="${module}/internal/core/" -v library="^${module}/internal/(${libraries})(/|$)" -v module="${module}" '
        NR == 1 { next }
        $1 ~ /_templ\.go:/ || $1 ~ /\/internal\/api\/apigen\// { next }
        {
            block = $1
            package = substr(block, 1, index(block, ":") - 1)
            sub(/\/[^\/]*$/, "", package)
            statements[block] = $2
            packages[block] = package
            if ($3 > 0) covered[block] = 1
        }
        END {
            for (block in statements) {
                n = statements[block]
                total += n
                all[packages[block]] += n
                if (block in covered) {
                    hit += n
                    hits[packages[block]] += n
                }
            }
            status = 0
            for (package in all) {
                if (index(package, core) == 1) floor = 95
                else if (package ~ library) floor = 85
                else continue
                printf "coverage: %s: %.1f%% of %d statements, at least %d%% wanted\n", package, 100 * hits[package] / all[package], all[package], floor
                if (100 * hits[package] < floor * all[package]) status = 1
            }
            printf "coverage: %s: %.1f%% of %d statements, at least 80%% wanted\n", module, total ? 100 * hit / total : 0, total
            if (total == 0 || 100 * hit < 80 * total) status = 1
            fflush()
            if (status) print "coverage: a floor is not met: test what is not covered, rather than lower the floor" > "/dev/stderr"
            exit status
        }
    ' "${profile}"

# The fast group: the Go tests that are not marked testtier.Slow, run with
# -short, and the front end's unit tests. cmd/testtimes prints go test's
# own lines, the output of each test that failed, and at the end each test
# that took a second or more, so that it can be marked. It exits 1 when
# anything failed, which pipefail passes on. Vet is off as in go-unit.

# Run the fast group: Go tests marked slow are skipped, and any that should be are listed
fast:
    set -o pipefail; go test -short -race -shuffle=on -vet=off -count=1 -json ./... | go run ./cmd/testtimes
    pnpm exec vp test

# The checks that run no test: the compiler, Go lint and the front end's
# checks, the document's lint, then reuse lint. reuse-lint comes from
# pisati-platform/ci, so it is called from the body, never as a dependency, and
# the justfile still parses before .ci exists.

# Lint the OpenAPI document with vacuum's recommended rules, none turned off;
# vacuum is the prebuilt binary mise.toml pins
api-lint:
    vacuum lint -r api/vacuum.yaml --fail-severity warn --no-update-check --no-banner api/openapi.yaml

# Run the compiler, Go lint, the front end's checks, the document's lint and reuse lint
static: go-gates fe-static api-lint
    {{ just_executable() }} reuse-lint

# The acceptance and interop modules are all tests, so govulncheck sees
# their code only with -test.

# Fail when the code reaches a known Go advisory
vuln:
    go tool -modfile=tools/go.mod govulncheck ./...
    go -C test/acceptance tool -modfile=../../tools/go.mod govulncheck -test ./...
    go -C test/interop tool -modfile=../../tools/go.mod govulncheck -test ./...

# A shallow clone has only its last commit to scan, so CI needs a full one.
# betterleaks prints each finding's rule, file, line and commit, and
# --redact keeps the value itself out of the log. Each flag closes one way
# past the scan:
# - --no-allow-signatures reports a secret whatever comment sits beside
#   it, so no comment can wave one through;
# - --ignore-file=/dev/null reads no list of values to pass over, which
#   BETTERLEAKS_IGNORE_FILE in the environment could otherwise name;
# - --include=merges scans what a merge commit itself adds, which
#   betterleaks leaves out unless asked;
# - --validate=false and --analyze=false keep it from asking a provider
#   about a credential it found, which sends the credential there,
#   whatever BETTERLEAKS_VALIDATE or BETTERLEAKS_ANALYZE say.
# --confidence=medium leaves out the findings betterleaks itself grades
# low: its three generic rules where the text around a value says little,
# such as a value named only password. At low, the Fedify test vectors
# and the configuration tests' made-up passwords, which are in the
# history for good, fail it, and only a list of values to pass over
# would clear them. So a hard-coded password with a plain name is not
# caught here; a provider's token, a Pisati API token and a generic
# token with a telling name are. --config takes build/betterleaks.toml:
# betterleaks' own rules, and one more for an API token, which none of
# its own rules knows.

# Fail on a secret anywhere in the history of every ref
secrets:
    betterleaks git . --config build/betterleaks.toml --no-allow-signatures --ignore-file=/dev/null --include=merges --confidence=medium --validate=false --analyze=false --redact --no-color --no-banner

# A front-end finding is fixed, or its rule switched off by name, with the
# reason, in vite.config.ts or stylelint.config.mjs: neither a comment nor
# an ignore file may suppress one. This refuses, in every file git tracks
# or would track, each comment Oxlint, ESLint, Stylelint, TypeScript and
# Oxfmt honour as a suppression, in each of its forms (-line, -next-line
# and the rest); and each ignore file these tools read, or templ, whose
# ignore files would keep a template from generate-check, tracked anywhere
# or present at the root, where they read one. Each pattern brackets one
# character, so that this recipe never matches itself, and names match in
# any case, as macOS's file system does. As in _one-suppression, only
# grep's "no match" may end a search without failing the recipe. The
# repository needs .gitignore, so this cannot refuse it, though Oxlint and
# Oxfmt skip what it lists too: review covers its entries, as it does the
# configs' own ignore lists. internal/maths/temml.cjs alone is not
# searched: it is Temml's build, copied byte for byte by cmd/gentemml, and
# its own comments are Temml's.

# Fail on any suppression comment or ignore file
[script("mise", "exec", "--", "bash", "-euo", "pipefail")]
_fe-no-suppression:
    rule="the front end takes no suppression comment or ignore file: fix the finding, or switch its rule off by name in the config, with the reason"
    hits=$(git grep --untracked -n -o -i -I -E -e '(oxlint|eslint|stylelint)[-]disable[a-z-]*' \
        -e '@ts[-](ignore|expect-error|nocheck)' -e '(prettier|oxfmt)[-]ignore[a-z-]*' \
        -- . ':!internal/maths/temml.cjs' || [[ $? -eq 1 ]])
    files=$(git ls-files)
    files+=$'\n'$(ls -A)
    ignores=$(grep -i -E '(^|/)[.]((stylelint|prettier|oxlint|eslint|oxfmt)ignore|templignore_(generate|fmt))$' <<<"${files}" |
        sort -u || [[ $? -eq 1 ]])
    status=0
    if [[ -n "${hits}" ]]; then
        while IFS=: read -r file line what; do
            echo "${file}:${line}: ${what}: ${rule}" >&2
        done <<<"${hits}"
        status=1
    fi
    if [[ -n "${ignores}" ]]; then
        while read -r file; do
            echo "${file}: an ignore file the front end's tools or templ read: ${rule}" >&2
        done <<<"${ignores}"
        status=1
    fi
    exit "${status}"

# The front end's gates. vp check runs Oxfmt, Oxlint and the TypeScript
# type checks, and vp test the scripts' tests. pnpm audit reads only the
# packages whose code a page ships, the dependencies; the tools that build
# it are devDependencies. The audit asks the npm registry. fe-static holds
# the checks, which test nothing and need no network.

# The front end's checks: no suppression, Oxfmt, Oxlint, TypeScript and Stylelint
fe-static: _fe-no-suppression
    pnpm exec vp check
    pnpm exec stylelint "web/**/*.css"

# Every gate of the stylesheets and scripts under web/
fe-check: fe-static
    pnpm exec vp test
    pnpm audit --prod

# vp build writes internal/web/dist, which go:embed compiles into the
# binary. Everything there but PLACEHOLDER is build output, cleared first
# so no earlier build's file lingers: vite.config.ts leaves Vite's own
# emptying off, which would delete the placeholder too.

# Build the stylesheets and scripts into internal/web/dist
fe-build:
    find internal/web/dist -mindepth 1 ! -name PLACEHOLDER -delete
    pnpm exec vp build

# The generated code is committed: templ's pages from each .templ file,
# sqlc's queries from internal/store, the icons from lucide-static, and
# Temml's files from temml, both of which just setup installs, and the
# stylesheet of highlighted code from chroma's styles. The templ and sqlc
# commands are exactly those Renovate may run to regenerate them.

# Regenerate every generated file from its source
generate:
    go tool -modfile=tools/go.mod templ generate
    go tool -modfile=tools/go.mod sqlc generate
    go tool -modfile=tools/go.mod ogen -config api/ogen.yml -clean -package apigen -target internal/api/apigen api/openapi.yaml
    go run ./cmd/genicons
    go run ./cmd/gentemml
    go run ./cmd/genchroma

# git diff sees only tracked files, so a generated file never added is
# looked for apart, under the paths generators write to. Any change to a
# tracked file fails it, so it runs on a tree with nothing unstaged.

# Fail when any generated file differs from what its source generates
[script("mise", "exec", "--", "bash", "-euo", "pipefail")]
generate-check:
    {{ just_executable() }} generate
    go tool -modfile=tools/go.mod sqlc diff
    if ! git diff --exit-code; then
        echo "generate-check: the generated files above differ from their sources; run just generate and commit what it writes" >&2
        exit 1
    fi
    untracked=$(git ls-files --others --exclude-standard -- '*_templ.go' internal/web/icons internal/store/storedb internal/api/apigen internal/maths web/css/code.css internal/mailview/code-light.css internal/mailview/code-dark.css)
    if [[ -n "${untracked}" ]]; then
        printf 'generate-check: generated, but not committed:\n%s\n' "${untracked}" >&2
        exit 1
    fi

# Vite serves the front end's sources on PISATI_DEV_VITE_URL, which
# Pisati's dev mode points its pages at. templ regenerates the pages as
# they change, rebuilds and restarts Pisati as Go files change, and serves
# it through its proxy, on port 7331, which reloads the browser. The proxy
# opens no browser itself: open the base URL Pisati is set to, as
# http://localhost:7331, so that the page's origin is the site's. Stopping
# either stops both.
#
# templ stops the command it runs, on each restart and at the end, with
# SIGINT and then SIGTERM to the command's process group, and a second
# signal stops Pisati at once, without its drain. So templ runs serve, a
# wrapper, with bash (SHELL is bash for templ alone, so that its command
# is the wrapper itself). The wrapper builds Pisati and runs it in a
# process group of its own, which neither templ's signals nor Ctrl-C
# reach, and sets its trap before Pisati starts, so that no stop finds
# Pisati running without it. Pisati gets one SIGTERM, from whichever stops
# it first: the wrapper, on templ's first signal, or this recipe as it
# exits, since templ kills the wrapper outright when it stops itself.
# Only the one that moves Pisati's pid file away sends it. A second
# Ctrl-C, while Pisati stops, has the recipe send it a second SIGTERM, so
# that it stops at once; the recipe still stops Vite and removes its run
# directory before it returns. templ runs in the background, and the
# recipe waits for it, as for the stop it sends: bash runs a trap at once
# while it waits that way, whereas a command in the foreground holds every
# trap until it exits, and a second Ctrl-C while templ itself stopped was
# lost, or cut the recipe's own stop short.

# Run Pisati in dev mode: Vite's dev server, and Pisati rebuilt as it changes
[script("mise", "exec", "--", "bash", "-euo", "pipefail")]
dev:
    run=$(mktemp -d)
    export DEV_SERVE_RUN="${run}"
    cat >"${run}/stop" <<'EOF'
    if mv "${DEV_SERVE_RUN}/pid" "${DEV_SERVE_RUN}/stopping" 2>/dev/null; then
        kill -TERM -- "-$(cat "${DEV_SERVE_RUN}/stopping")" 2>/dev/null || true
    fi
    EOF
    cat >"${run}/halt" <<'EOF'
    if pid=$(cat "${DEV_SERVE_RUN}/stopping" 2>/dev/null); then
        kill -TERM -- "-${pid}" 2>/dev/null || true
    fi
    EOF
    templ=
    # waitfor waits for the child pid to end. A signal ends a wait early,
    # once its trap has run, so it waits again until the child is gone.
    waitfor() {
        while kill -0 "$1" 2>/dev/null; do wait "$1" 2>/dev/null || true; done
    }
    finish() {
        # A command run in the background ignores Ctrl-C, so the stop runs
        # to its end; a second Ctrl-C meanwhile is held until it has.
        halt=no
        trap 'halt=yes' INT TERM
        bash "${run}/stop" &
        waitfor "$!"
        trap 'bash "${run}/halt"' INT TERM
        if [[ "${halt}" == yes ]]; then
            bash "${run}/halt"
        fi
        # templ stops on the same Ctrl-C.
        if [[ -n "${templ}" ]]; then
            waitfor "${templ}"
        fi
        # The prompt comes back once Pisati has stopped, after its last record.
        if pid=$(cat "${run}/stopping" 2>/dev/null); then
            while kill -0 "${pid}" 2>/dev/null; do sleep 0.1 || true; done
        fi
        # Pisati has stopped: the stop below is Vite's and templ's alone.
        trap '' INT TERM
        rm -rf -- "${run}"
        kill 0
    }
    trap finish EXIT
    trap 'exit 130' INT TERM
    pnpm exec vp dev &
    serve=$(cat <<'EOF'
    set -m
    stop=no
    trap 'trap "" INT TERM; stop=yes; bash "${DEV_SERVE_RUN}/stop"' INT TERM
    go build -o "${DEV_SERVE_RUN}/pisati" ./cmd/pisati || exit
    if [[ "${stop}" == yes ]]; then
        exit 0
    fi
    "${DEV_SERVE_RUN}/pisati" serve &
    pid=$!
    echo "${pid}" >"${DEV_SERVE_RUN}/pid"
    # A stop that came before the pid file did found nothing to stop.
    if [[ "${stop}" == yes ]]; then
        bash "${DEV_SERVE_RUN}/stop"
    fi
    status=0
    wait "${pid}" || status=$?
    # A signal ends the first wait early: wait for Pisati to stop.
    if kill -0 "${pid}" 2>/dev/null; then
        status=0
        wait "${pid}" || status=$?
    fi
    rm -f -- "${DEV_SERVE_RUN}/pid"
    stopped=$(cat "${DEV_SERVE_RUN}/stopping" 2>/dev/null || true)
    if [[ "${stopped}" == "${pid}" ]]; then
        rm -f -- "${DEV_SERVE_RUN}/stopping"
    fi
    echo "pisati serve exited with status ${status}" >&2
    exit "${status}"
    EOF
    )
    SHELL=bash go tool -modfile=tools/go.mod templ generate --watch --proxy=http://localhost:8080 --open-browser=false \
        --cmd="${serve}" --watch-pattern='(.+\.go$)|(.+\.templ$)' &
    templ=$!
    wait "${templ}"

# The slow suites, which the dispatch-only workflows browser.yml and
# fuzz.yml run too, and slow, below, before every push.

# The browser suite runs in Chromium, Firefox and WebKit, natively, each
# against this platform's baselines under test/browser/baselines. Each
# test starts its own Pisati, as test/browser/fixtures.ts says: pisati
# serve, built here from the tree, serving the production build of the
# front end that go:embed compiles in, so no Vite runs, beside
# cmd/browserseed, built here too, which hashes the test accounts'
# passwords as Pisati does, and makes the authority of a test's mail relay.
# A test that sends mail starts a Mailpit under ENGINE, docker unless it
# says podman, as test/browser/mailpit.ts says. Playwright fetches
# the browsers its release drives the first time; on Linux their system
# libraries come first, from playwright install-deps, as root. ARGS go to
# playwright test: --update-snapshots writes this platform's baselines
# afresh. BROWSERS names the browsers it fetches and runs, so
# `just BROWSERS=webkit browser` runs WebKit alone, as each job of
# browser.yml runs one browser. A failed run leaves each
# failed test's screenshots, diffs, trace and Pisati's log where it says,
# in a directory of its own unless BROWSER_RESULTS names one. Every
# other way out, a failed build among them, leaves nothing: the run
# directory goes, and so does any Pisati still running from it, as one a
# killed test worker leaves.

# Which browsers browser fetches and runs: just BROWSERS=webkit browser
BROWSERS := "chromium firefox webkit"

# Run the browser suite: Chromium, Firefox and WebKit, with axe-core and screenshots
[positional-arguments]
[script("mise", "exec", "--", "bash", "-euo", "pipefail")]
browser *ARGS:
    run=$(mktemp -d)
    keep=no
    finish() {
        pkill -KILL -f -- "${run}/pisati" || true
        if [[ "${keep}" == yes ]]; then
            rm -f -- "${run}/pisati" "${run}/browserseed"
        else
            rm -rf -- "${run}"
        fi
    }
    trap finish EXIT
    {{ just_executable() }} fe-build
    results="${BROWSER_RESULTS:-${run}/results}"
    go build -o "${run}/pisati" ./cmd/pisati
    go build -o "${run}/browserseed" ./cmd/browserseed
    read -ra browsers <<< '{{ BROWSERS }}'
    projects=()
    for b in "${browsers[@]}"; do
        projects+=("--project=${b}")
    done
    pnpm exec playwright install "${browsers[@]}"
    status=0
    ENGINE='{{ ENGINE }}' BROWSER_PISATI="${run}/pisati" BROWSER_SEED="${run}/browserseed" pnpm exec playwright test \
        --config test/browser/playwright.config.ts \
        --output "${results}" "${projects[@]}" "$@" || status=$?
    if [[ "${status}" -ne 0 ]]; then
        if [[ -z "${BROWSER_RESULTS:-}" ]]; then
            keep=yes
        fi
        echo "browser: the run's screenshots, diffs, traces and logs are in ${results}" >&2
    fi
    exit "${status}"

# How long fuzz gives each fuzz target: just FUZZTIME=30s fuzz
FUZZTIME := "10m"

# Which share of the fuzz targets fuzz takes, as i/N: just SHARD=2/5 fuzz
SHARD := "1/1"

# Go fuzzes one target of one package at a time, so these go through each
# in turn. They carry on past a failure, and name every target that failed
# at the end. -fuzzminimizetime=1s keeps the minimiser, which goes over
# each new input the fuzzer keeps, from taking the target's time as its
# corpus grows. A failing input lands under its package's testdata/fuzz,
# where plain go test runs it from then on: commit it with the fix.
#
# Every target at 10 minutes takes longer than one fuzz.yml job may run,
# so fuzz.yml splits them into shards, one job each: shard i of N takes
# every N-th target, from the i-th, of the targets sorted by package, then
# by name. So the N shards of one tree take each target exactly once, and
# `just _fuzz-targets 2/5 ./...` lists the ones shard 2 of 5 takes. The
# default, 1/1, is every target.

# Fuzz every target in every package, or SHARD's share of them, for FUZZTIME each
fuzz:
    {{ just_executable() }} _fuzz '{{ FUZZTIME }}' '{{ SHARD }}' ./...

# The packages that differ from main are those with a Go file, or a fuzz
# corpus under testdata/fuzz, that differs from main's, committed on this
# branch or not: added, changed or removed. A moved file counts in both
# its old and its new package, so renames are not followed. The
# acceptance module, a module of its own, and tools/ hold no fuzz target.

# Fuzz the targets in every package that differs from main, for 30 s each
[script("mise", "exec", "--", "bash", "-euo", "pipefail")]
fuzz-changed:
    if ! base=$(git merge-base main HEAD 2>/dev/null); then
        echo "fuzz-changed: there is no branch main to compare with; fetch it first" >&2
        exit 1
    fi
    changed=$({ git diff --name-only --no-renames "${base}" --; git ls-files --others --exclude-standard; } |
        awk '/(^|\/)testdata\/fuzz\// { sub(/(^|\/)testdata\/fuzz\/.*/, ""); print ($0 == "" ? "." : $0); next }
            /\.go$/ { print (sub(/\/[^\/]*$/, "") ? $0 : ".") }' | sort -u)
    root=$(go list -m -f '{{{{.Dir}}')
    packages=()
    while read -r path dir; do
        relative="${dir#"${root}"}"
        relative="${relative#/}"
        if grep -qxF -- "${relative:-.}" <<<"${changed}"; then
            packages+=("${path}")
        fi
    done < <(go list -f '{{{{.ImportPath}} {{{{.Dir}}' ./...)
    if [[ "${#packages[@]}" -eq 0 ]]; then
        echo "fuzz-changed: no package differs from main"
        exit 0
    fi
    {{ just_executable() }} _fuzz 30s 1/1 "${packages[@]}"

# List the fuzz targets in PACKAGES that shard SHARD (i/N) takes, as package and name
[positional-arguments]
[script("mise", "exec", "--", "bash", "-euo", "pipefail")]
_fuzz-targets SHARD *PACKAGES:
    shard="$1"
    shift
    if [[ ! "${shard}" =~ ^([1-9][0-9]*)/([1-9][0-9]*)$ ]] || ((BASH_REMATCH[1] > BASH_REMATCH[2])); then
        echo "fuzz: SHARD must be i/N, with i from 1 to N, not ${shard}" >&2
        exit 1
    fi
    go test -list '^Fuzz' "$@" |
        awk '/^Fuzz/ { names[++n] = $1; next } /^ok / { for (i = 1; i <= n; i++) print $2, names[i]; n = 0 }' |
        LC_ALL=C sort -k1,1 -k2,2 |
        awk -v i="${BASH_REMATCH[1]}" -v n="${BASH_REMATCH[2]}" '(NR - 1) % n == i - 1'

# Fuzz each target in PACKAGES that shard SHARD (i/N) takes for TIME, one at a time
[positional-arguments]
[script("mise", "exec", "--", "bash", "-euo", "pipefail")]
_fuzz TIME SHARD *PACKAGES:
    time="$1"
    shard="$2"
    shift 2
    targets=$({{ just_executable() }} _fuzz-targets "${shard}" "$@")
    if [[ -z "${targets}" ]]; then
        echo "fuzz: no fuzz target in $* for shard ${shard}"
        exit 0
    fi
    echo "fuzz: shard ${shard}: $(wc -l <<<"${targets}") targets"
    failed=()
    while read -r package target; do
        echo "fuzz: ${target} in ${package}, for ${time}"
        if ! go test -run='^$' -fuzz="^${target}\$" -fuzztime="${time}" -fuzzminimizetime=1s "${package}" </dev/null; then
            failed+=("${target} in ${package}")
        fi
    done <<<"${targets}"
    if [[ "${#failed[@]}" -gt 0 ]]; then
        printf 'fuzz: failed: %s\n' "${failed[@]}" >&2
        exit 1
    fi

# Which servers interop starts Pisati beside, one after the other: mastodon,
# gotosocial or all. Name it before the recipe: just TARGET=mastodon interop
TARGET := "all"

# The interop lab, which test/interop's own module holds: Pisati's image
# beside Mastodon 5.0 or GoToSocial 0.22, each behind one TLS proxy with a
# certificate authority made for the run, on a Docker network with no route
# out. Docker with Compose is the engine, whatever ENGINE says. The image
# is IMAGE, which just build writes. The run starts and removes its own
# containers, networks and volumes, and the first run pulls the servers'
# images. A target's tests are the subtests named for it, so TARGET
# selects them, and `just TARGET=gotosocial interop` runs one target's.
# INTEROP_REPORT names a file the time every service took to be healthy,
# and the memory each used, is appended to as a table, as interop.yml
# gives the job's summary. INTEROP_CAPTURE names a directory the signed
# requests the lab captures from each target are written to, as the
# fixtures of internal/activitypub/httpsig's TestCapturedRequestsVerify.
# Dispatched as interop.yml, one job per target.

# Run the interop lab's tests, for TARGET, against IMAGE
[script("mise", "exec", "--", "bash", "-euo", "pipefail")]
interop:
    case '{{ TARGET }}' in
        all) filter=() ;;
        mastodon | gotosocial) filter=(-run '/^{{ TARGET }}$') ;;
        *) echo 'interop: TARGET must be mastodon, gotosocial or all, not {{ TARGET }}' >&2; exit 1 ;;
    esac
    IMAGE='{{ IMAGE }}' go -C test/interop test -count=1 -timeout 60m -v ${filter[@]+"${filter[@]}"} ./...

# Mutation testing, run by hand and never a gate: gremlins changes the
# code under PATH one small way at a time (a condition negated, an
# arithmetic operator swapped) and runs that package's tests against each
# change. It reports each change the tests caught (killed) and each they
# missed (lived), and the share they caught. The whole module, the
# default, has some 17,000 changes, so give the package you are working
# on: `just mutation ./internal/core/mail`.

# Mutation-test the package at PATH and report the changes its tests miss
mutation PATH=".":
    go tool -modfile=tools/go.mod gremlins unleash '{{ PATH }}'

# What runs before every push, with just ci: the slow group, whole, in
# this order. Every Go test, which runs the tests the fast group skips;
# the acceptance suite; the browser suite; then every fuzz target for
# TIME, 30 s unless given, as `just slow 10m` gives the 10 minutes of
# just fuzz and fuzz.yml; and the interop lab, last.

# Before every push: every Go test, the acceptance and browser suites, every fuzz target for TIME, then the interop lab
slow TIME="30s":
    {{ just_executable() }} go-unit
    {{ just_executable() }} test
    {{ just_executable() }} browser
    {{ just_executable() }} FUZZTIME='{{ TIME }}' fuzz
    {{ just_executable() }} interop

# Every lint gate. Needs a running Docker daemon, for docker build --check
lint:
    {{ just_executable() }} SHORT=-short ci-fresh actions-check workflow-audit actionlint shell-lint generate-check go-gates api-lint go-unit coverage vuln secrets fe-check reuse-lint app-lint

# Every gate. Run before pushing
ci:
    {{ just_executable() }} lint test archive scan

# Rebuild the two editor proofs in dependency order, then read back in Go
# what the editor writes. Read the diff: pad.txt lists the posts the rich
# editor does not open, and this never adds a line to it
editor-fixtures:
    go run ./cmd/editorfixtures
