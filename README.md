<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<!-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee> -->

# Pisati

Pisati is a blogging platform for many writers or for one. It is
derived from WriteFreely by Musing Studio, and written in Go. It ships
as one container image that keeps its data in one folder, and runs with
no Linux capabilities, as a user that is not root, on a read-only root
filesystem.

## What it can do

- **Blogs.** Each account writes one or more blogs, in Markdown. A blog
  can be public, unlisted, private or behind a password, and can have
  CSS of its own.
- **Two editors.** A plain editor for Markdown as text, and a rich
  editor that shows the formatting while you write.
- **Federation.** People on Mastodon and other servers of the fediverse
  can follow a public blog.
- **Mail to subscribers.** Readers can subscribe to a blog by email and
  get each new post.
- **Gopher.** The public blogs can be read over Gopher.
- **The API and writing apps.** Programs can read and write posts with a
  token, and writing apps that speak Micropub can post to a blog.

Federation, mail, Gopher and writing apps are off until the operator or
an admin turns them on. The API is on, and an admin can turn it off.

## State

Pisati is published as release candidates, which are for trying it out. A
site's data may be lost between two candidates, and before version 1.0.0.
The [releases](https://github.com/pisati-platform/pisati/releases) say what
each one changes.

`ghcr.io/pisati-platform/pisati:rc` is always the newest candidate, and
each one also has a tag of its own, such as `1.0.0-rc.1`. The tag `latest`
comes with version 1.0.0. Until then, write `rc` wherever a page says
`latest`.

## How the image runs

| Property | Value |
|---|---|
| Capabilities | none (`--cap-drop ALL`) |
| Privileges | no new ones (`--security-opt no-new-privileges`), under the engine's seccomp filter |
| Root filesystem | read-only |
| User | uid/gid 65532, never root |
| Listen port | 8080 for the site, never 80 |
| Internal port | 8081: `/healthz` and `/metrics` only, never the site, on 127.0.0.1 inside the container by default; never publish it |
| Other listeners | none by default; one TCP port, for Gopher, when the operator sets the gopher section |
| tmpfs required | exactly one: `/tmp`, at 16 MiB, `noexec,nosuid,nodev` |
| Writable mounts | `/tmp` and the state volume, both `noexec,nosuid,nodev`, so nothing written can run; on Podman, `--read-only-tmpfs=false` |
| Volume | one, which the operator mounts at `/var/lib/pisati` for Pisati's state, `noexec,nosuid,nodev`; the image declares no `VOLUME` |
| Required setting | `PISATI_SERVER_BASE_URL`, the site's address: `https://`, or `http://` on localhost, 127.0.0.1 or [::1] alone. It has no default |
| Outbound network | none with the default settings. Federation, mail, writing apps, sign-in through an OpenID Connect provider and the export of traces open outbound connections when they are set up |
| Shell, package manager | none |
| Processes | one, the app as PID 1: `pisati serve` |
| Healthy | the shipped probe, `pisati health`: `GET /healthz` on 8081 answers 200 within 4 s, as it does while Pisati can read its database |
| Engine healthcheck | Docker runs it automatically. Podman does not: pass `--health-cmd` yourself |

## Run it

- [Install with Podman](docs/operators/install-podman.md), as a systemd
  unit.
- [Install with Docker Compose](docs/operators/install-docker.md), with
  Caddy in front.

## Documentation

- [The documents](docs/README.md), for operators and for writers.
- [Development](docs/development.md), for those who build or change
  Pisati.

## AI/LLM Disclosure

This project was developed with significant LLM involvement. Each git commit contains an `Assisted-by:` tag detailing the particular model/tool used.
