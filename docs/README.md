<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<!-- SPDX-FileCopyrightText: 2027 Aryan Ameri <github@aryan.ameri.coffee> -->

# Pisati's documents

## For operators

An operator installs Pisati and keeps it running.

| Page | What it holds |
|---|---|
| [Install with Podman](operators/install-podman.md) | Pisati as a systemd unit, with an example file. |
| [Install with Docker Compose](operators/install-docker.md) | Pisati with Caddy in front, with example files. |
| [Settings](operators/settings.md) | Every setting, where settings are read from, and the settings kept in the database. |
| [Keys and secrets](operators/keys-and-secrets.md) | The main key: what it protects, how to give it, and how to change it. |
| [Backups and upgrades](operators/backup-and-upgrade.md) | How to back up and restore, and what an upgrade does. |
| [Accounts](operators/accounts.md) | The first owner, accounts, invitations, sign-up and the admin panel. |
| [The reverse proxy](operators/reverse-proxy.md) | What Pisati needs from the proxy in front of it. |
| [Mail](operators/mail.md) | The mail relay, and what to set up so that mail arrives. |
| [Federation](operators/federation.md) | Turning federation on, and blocking or allowing servers. |
| [Gopher](operators/gopher.md) | The Gopher service. |
| [Logs and metrics](operators/logs-and-metrics.md) | What the log holds, how long data is kept, metrics and traces. |

## For writers

| Page | What it holds |
|---|---|
| [The two editors](writers/editors.md) | How to choose an editor, and why a post opens in the other. |
| [Custom CSS for a blog](writers/blog-css.md) | Class names you can rely on, and what Pisati removes from your CSS. |
| [Blogs on the fediverse](writers/federation.md) | What followers on other servers receive, and what they do not. |
| [Apps and the API](writers/apps.md) | Tokens, writing apps, and the API for your own programs. |

## For developers

| Page | What it holds |
|---|---|
| [Development](development.md) | Setting up, the dev server, the test suites and dependency updates. |
| [`AGENTS.md`](../AGENTS.md) | The rules of the project. |

The example files are in [`examples/`](examples/).
