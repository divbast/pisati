<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<!-- SPDX-FileCopyrightText: 2027 Aryan Ameri <github@aryan.ameri.coffee> -->

# Development

This page is for someone who builds or changes Pisati. It says what the
image is built from, how to set up, how to run the dev server and the
test suites, and how dependencies are updated.

The rules of the project are in [`AGENTS.md`](../AGENTS.md): the
contract the image keeps, the layout of the code, every recipe, and the
rules for commits. This page does not repeat them.

## Base

The image is one static Go binary, `/usr/local/bin/pisati`, on
[Docker Hardened Images](https://docs.docker.com/dhi/)' `static` image
for Debian 13. That image holds nothing else but CA certificates, time
zones and the nonroot user. The binary is built in their `golang` image,
and the stylesheets and scripts in their `node` image. Each of the three
is pinned by digest in the `Containerfile`, and CI checks Docker's
signature on each before it builds anything.

## Set up

Install [mise](https://mise.jdx.dev/) and
[just](https://just.systems/) first. Then:

```bash
just setup
```

This fetches `pisati-platform/ci` into `.ci/` at the commit the
workflows pin, then installs the pinned tools from `mise.toml` and the
front end's packages from `pnpm-lock.yaml`.

`just build` builds the image as `localhost/pisati:dev` with Docker, and
`ENGINE=podman just build` with Podman. The build pulls its base images
from `dhi.io`, so log the engine in there first, for example with
`docker login dhi.io`.

Some recipes call GitHub and read a fine-grained personal access token
from `GITHUB_TOKEN`. The
[README of `pisati-platform/ci`](https://github.com/pisati-platform/ci#readme)
says which token, and how to pass it for one command.

## The dev server

```bash
mkdir -p /tmp/pisati-dev
PISATI_SERVER_BASE_URL=http://localhost:7331 \
PISATI_DEV_VITE_URL=http://localhost:5173 \
PISATI_STORAGE_STATE_DIR=/tmp/pisati-dev \
  just dev
```

`just dev` runs Vite's dev server beside templ. templ writes the pages
again as their `.templ` files change, builds and starts Pisati again as
Go files change, and serves Pisati through a proxy on port 7331, which
reloads the browser.

`just dev` sets no setting for you. Pisati needs these three:

- `PISATI_SERVER_BASE_URL`: the proxy's address. See the first trap
  below.
- `PISATI_DEV_VITE_URL`: the address of Vite's dev server. With it,
  pages load their styles and scripts from Vite. Pisati takes it only
  when the base URL is on `localhost`, `127.0.0.1` or `[::1]` too. For
  a Vite server on `https`, set `PISATI_DEV_VITE_CERT_FILE` and
  `PISATI_DEV_VITE_KEY_FILE` as well, both of them.
- `PISATI_STORAGE_STATE_DIR`: a folder that exists. The default,
  `/var/lib/pisati`, is the container's.

A new state folder has no owner, and every page answers "This site
isn't set up yet". Make the owner with the same three settings, while
`just dev` runs, and open the link the command prints:

```bash
go run ./cmd/pisati user create alice --role owner
```

Two traps:

- **Set the base URL to the proxy's address, and open that address.**
  The page's origin must be the site's own. So set the base URL to
  `http://localhost:7331`, and open `http://localhost:7331` in the
  browser, not Pisati's own port.
- **Chrome sends no CSP reports over plain `http`.** In dev, a fault of
  the content security policy shows only in the browser's console, and
  never as a `csp violation` line in Pisati's log.

## The suites

| Recipe | What it runs | What it needs | When it runs |
|---|---|---|---|
| `just static` | The compiler, the Go linters, the front end's checks, the lint of the API document and the licence headers. No test. | The tools of `just setup`. | By hand. Its gates are part of `just lint`. |
| `just fast` | The Go tests that are not marked slow, and the front end's unit tests. | The same. | By hand, while you work. |
| `just lint` | Every lint gate, the Go tests under the race detector without the slow ones, then every Go test once more for the coverage floors, the advisory check and the secret scan. | A running Docker daemon that is logged in to dhi.io, and the token. | On every pull request. |
| `just ci` | `just lint`, then the image built and the acceptance suite run against it, then the scan of the image. | The same, and `skopeo`. | By hand before a push. A pull request runs the same gates. |
| `just slow` | Every Go test under the race detector, the acceptance suite, the browser suite, every fuzz target for 30 seconds, then the interop lab. | All that `just ci`, `just browser` and `just interop` need. | By hand before a push. |
| `just browser` | The browser suite: Chromium, Firefox and WebKit, with axe-core and screenshots. | The browsers, which the recipe fetches. On Linux, their system libraries, which `playwright install-deps` installs as root. Docker or Podman, for the tests that send mail. | By hand. On GitHub only when someone starts `browser.yml`. |
| `just fuzz` | Every fuzz target, 10 minutes each. | Nothing more. | By hand. On GitHub only when someone starts `fuzz.yml`. |
| `just interop` | Pisati's image beside a Mastodon and a GoToSocial server, on a Docker network with no way out. | Docker with Compose, and the image from `just build`. | By hand. On GitHub only when someone starts `interop.yml`. |
| `just lagrange` | Reads the site's Gopher pages with the Lagrange browser. | A Mac with Lagrange installed. | By hand only. No CI job runs it. |

`slow-tests.yml` runs every Go test under the race detector, the slow
ones too, and also only when someone starts it.

A pull request's checks do not run the browser suite, the fuzz targets
or the interop lab, and they run the slow Go tests only without the race
detector. Run the ones your change touches before you push.

## The pipeline

`build.yml`, `codeql.yml`, `pr-title.yml`, `release.yml`, `renovate.yml`
and `stall.yml` are short callers of a reusable workflow of
`pisati-platform/ci`, at one pinned release of it.

- `build.yml` runs on every pull request, in the merge queue and once a
  day: lint, the image built for amd64 and arm64 once every image the
  `Containerfile` builds from is verified, the acceptance suite against
  each under Docker and under Podman, and the scan. `main`'s ruleset
  requires its `required` job, and the title check of `pr-title.yml`. It
  publishes nothing.
- `release.yml` runs after every merge to `main` and makes the releases,
  as below.
- `renovate.yml` runs Renovate, as below.
- `stall.yml` runs once a day. It fails when a pull request of Renovate
  stays open, red or unfinished for too long, when Renovate itself has
  stopped succeeding or could not look a dependency up, and when a job
  both failed and passed on one commit.
- `codeql.yml` and `scorecard.yml` run CodeQL and OpenSSF Scorecard
  after every merge to `main` and once a week.
- `browser.yml`, `fuzz.yml`, `interop.yml` and `slow-tests.yml` run only
  when someone starts them.

`main` takes changes only from its merge queue, which tests each pull
request on top of `main` and of the ones ahead of it. The queue squashes
a pull request into one commit, which GitHub signs, because `main` accepts
only signed commits. The title of the pull request becomes the first line
of that commit, so `pr-title.yml` checks that it follows
[Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/).

## Releases

[release-please](https://github.com/googleapis/release-please) keeps one
pull request open, which holds the next release: its version, and the list
of changes since the last one, written from the commits on `main`. Merging
it makes the release, and nothing else does. `release-queue.yml` merges it
once a day when its checks are green, so a change that ships is released
within a day with no person in it. A commit that ships nothing, such as a
`docs` or a `test`, makes no release on its own.

The run of that merge does all the rest. It puts the tag on the commit,
makes the GitHub Release, builds the image again from that commit, tests
and scans it, signs it, and publishes it as
`ghcr.io/pisati-platform/pisati`.

Until version 1.0.0 every release is a release candidate, such as
`1.0.0-rc.1`. The image gets the tag of its version, and the tag `rc`,
which always names the newest candidate. Nothing moves the tag `latest`.

## Dependency updates

Every input is pinned: the images by digest, the tools and packages by
version and lockfile. A pin moves only through a pull request, and
[Renovate](https://docs.renovatebot.com/) opens those. It runs every
day, after every merge to `main`, whenever CI finishes on one of its
branches, and when the Dependency Dashboard issue is edited.

Renovate adds its own pull requests to the merge queue once every check
on one has passed, while the repository variable `PISATI_AUTOMERGE` is
`enabled`. Any other value stops that from the next run:

```bash
gh variable set PISATI_AUTOMERGE --body disabled
```

The Renovate App, its key, `PISATI_AUTOMERGE` and the repository's
rulesets are managed from
[pisati-platform/infra](https://github.com/pisati-platform/infra).

### Updates that wait for a person

`renovate.json` holds the rules, each with its reason. These updates do
not merge by themselves:

| Update | Why | What to do |
|---|---|---|
| A new major version of `pisati-platform/ci` | It holds a breaking change. | Approve it on the Dependency Dashboard. |
| A new Go minor or major on the `go` line of `go.mod` | It can turn on new vet checks and language changes. | Approve it on the Dependency Dashboard. |
| Playwright and axe-core | New browser builds can move pixels in the screenshot baselines, and no pull request runs the browser suite. | Approve it, run `just browser`, have new baselines approved, then merge. |
| The rich editor's packages and the CommonMark examples | The pull request writes its own expected results again, so its checks cannot judge them. | Read the diff, as below, then merge. |
| Temml, which draws maths | The pull request copies Temml's new files into `internal/maths` and writes the expected drawings under `internal/maths/testdata/golden` again. | Read the diff of the expected drawings, then merge. |

### What to read in an update

Three kinds of update can change what writers see. Read them before
they are merged.

**The rich editor's packages** (Tiptap, ProseMirror,
`prosemirror-markdown`). Look at:

- the diff of `internal/core/render/testdata/editor/`: it holds what
  the editor makes of each example. `pad.txt` there lists the examples
  that open in the plain editor. An update cannot add a line to it: the
  test fails and names the example. Add the line by hand only when you
  accept that writers lose the rich editor for such posts;
- link detection while typing: `web/ts/rich/rules.test.ts`,
  `write.test.ts` and `commands.test.ts` guard it;
- paste, and what goes to the clipboard: `paste.test.ts` and
  `pastenodes.test.ts` guard them;
- that the editor still injects no styles of its own into the page,
  which the content security policy would refuse: `schema.test.ts` and
  `commands.test.ts` guard it.

**goldmark**, the Markdown parser. A new version can change how deep a
text may nest, the source positions the editor relies on, and how it
reads a mail address beside code and a maths fence. The fixtures under
`internal/core/render/testdata/` and the tests `proof_test.go` and
`document_test.go` in `internal/core/render` fail when a text is read
differently. Read their diff when such an update is red.

**Chroma**, the code highlighter. Its update writes the colours again
(`web/css/code.css`). But the rich editor keeps its own list of
Chroma's token classes, in `web/ts/rich/runs.ts`, and no test compares
that list with Chroma's. When Chroma adds or renames a token class,
change the list by hand.
