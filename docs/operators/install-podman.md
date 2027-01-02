<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<!-- SPDX-FileCopyrightText: 2027 Aryan Ameri <github@aryan.ameri.coffee> -->

# Install Pisati with Podman

This page is for an operator who runs Pisati on a Linux server with
Podman and systemd. It explains the example unit
[`pisati.container`](../examples/pisati.container) line by line, and
takes you from nothing to a running site with its first owner.

The unit needs Podman 4.8.0 or newer. Pisati serves plain HTTP, so you
also need a reverse proxy in front of it that ends TLS: see
[The reverse proxy](reverse-proxy.md).

The project's tests run the image under rootless Podman with the same
confinement options as this unit. They do not start this unit file, and
they do not use Podman's secrets, so the unit's two `Secret=` lines are
not tested.

## Before you start

Make two secrets. Run these commands as the user that runs the service:

```bash
umask 077
openssl rand -base64 32 > main-key
openssl rand -base64 32 > setup-token
podman secret create pisati-main-key main-key
podman secret create pisati-setup-token setup-token
```

- **The main key** protects what Pisati keeps encrypted in its database.
  Copy the file `main-key` to a safe place that is not this server, then
  delete it here. If the key is lost, nothing can read that data again:
  see [Keys and secrets](keys-and-secrets.md).
- **The setup token** is what you type on the setup page to make the
  site's first owner. Keep the file `setup-token` until you have done
  that, then delete it.

If you give Pisati no main key, it makes one and keeps it on the state
volume, beside the database. Giving the key as a secret keeps the two
apart.

## The unit

Copy [`pisati.container`](../examples/pisati.container) to one of these
places:

- `~/.config/containers/systemd/pisati.container`, for a service of your
  own user (rootless);
- `/etc/containers/systemd/pisati.container`, for a service of root.

These are the lines of its `[Container]` section:

| Line | What it does |
|---|---|
| `Image=` | The image to run. |
| `User=65532`, `Group=65532` | Pisati runs as this user and group, never as root. |
| `DropCapability=all` | Pisati needs no Linux capability, so it gets none. |
| `NoNewPrivileges=true` | Nothing in the container can gain more privileges than it started with. |
| `ReadOnly=true` | The image's files cannot be changed. |
| `ReadOnlyTmpfs=false` | Without this line, Podman adds writable tmpfs mounts of its own to a read-only container: `/dev`, `/dev/shm`, `/run`, `/tmp` and `/var/tmp`. Pisati needs only the one the next line names. |
| `Tmpfs=/tmp:size=16m,noexec,nosuid,nodev` | The one temporary folder: 16 MiB, and nothing in it can run. |
| `Volume=pisati-state:/var/lib/pisati:noexec,nosuid,nodev` | Pisati's state, which holds its database. Podman makes the volume `pisati-state` at the first start. The three options mean that no file on the volume can run as a program, and that set-user-ID bits and device files on it are ignored. |
| `PublishPort=127.0.0.1:8080:8080` | The site's port, open to this host only, for a reverse proxy on the same host. |
| `Secret=pisati-main-key,…` and `Secret=pisati-setup-token,…` | Each secret becomes a file under `/run/secrets` that belongs to Pisati's user, and that only this user can read. |
| `Environment=PISATI_SERVER_BASE_URL=…` | The address visitors use for the site. Pisati does not start without it. |
| `Environment=PISATI_KEYS_MAIN_KEY_FILE=…` and `Environment=PISATI_SETUP_TOKEN_FILE=…` | Where Pisati finds the two secret files. |
| `#Environment=PISATI_SERVER_TRUSTED_PROXIES=` | Your reverse proxy's address. It is a comment until you fill it in: see [The reverse proxy](reverse-proxy.md#trusted-proxies). |
| `HealthCmd=["/usr/local/bin/pisati","health"]` | The health check. See below. |
| `HealthInterval=`, `HealthTimeout=`, `HealthStartPeriod=`, `HealthRetries=` | The same times as the image's own health check has. |

Port 8081 serves Pisati's health and metrics pages, which are not for
visitors. By default nothing outside the container can reach it. Never
publish it, also when you open it for a
[metrics collector](logs-and-metrics.md#metrics).

**The health check.** The image has a health check of its own, and
Docker runs it. Podman does not: it reads no health check from an image
that is published as an OCI index
([podman#25454](https://github.com/podman-container-tools/podman/issues/25454),
[podman#18904](https://github.com/podman-container-tools/podman/issues/18904)). So
the unit gives Podman the same command. Keep it exactly as it is:

- The image has no shell, so a health command written as a plain string
  can never pass. It must be an array.
- The array must not start with `"CMD"`. Podman before 5.8.0 splits such
  an array in the wrong way and never runs the check.

**The other sections.** `Restart=always` makes systemd start Pisati again
when it stops. `WantedBy=default.target` starts it when the server
starts. For a rootless service, also run `loginctl enable-linger` once
for your user, or the service stops when you log out.

When the service is stopped, Pisati finishes its work within 8 seconds.
Podman waits 10 seconds by default before it kills a container, so the
unit sets no stop time.

## Values to change

Change these values in the unit before the first start:

- `latest` in the `Image` line: write `rc`, or a version such as
  `1.0.0-rc.1`. The tag `latest` comes with version 1.0.0.
- `https://blog.example.org` in `PISATI_SERVER_BASE_URL`: your site's
  address. With no address, Pisati does not start, and prints:

  ```text
  pisati: server.base_url (PISATI_SERVER_BASE_URL) is not set, or is empty, and it has no default. Set it to the address the blog is served at: an https URL with no path, such as https://blog.example.org, or, for use on this machine alone, an http URL on localhost, 127.0.0.1 or [::1].
  ```

- `127.0.0.1:8080` in `PublishPort`, if port 8080 is in use on the host,
  or if your reverse proxy runs on another machine.
- The line `#Environment=PISATI_SERVER_TRUSTED_PROXIES=`: remove the `#`
  and add your reverse proxy's address.

## Check the image

Every published image is signed. Before the first start you can check who
built the image, from which commit and how it was built, and what is in
it. You need [cosign](https://docs.sigstore.dev/cosign/system_config/installation/)
3 or newer, on any machine. You need no account.

Set the version you want to check, and the four options that say who must
have signed it:

```bash
image=ghcr.io/pisati-platform/pisati:1.0.0-rc.1
signer=(
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
  --certificate-identity-regexp '^https://github\.com/pisati-platform/ci/\.github/workflows/app-publish\.yml@'
  --certificate-github-workflow-repository pisati-platform/pisati
  --certificate-github-workflow-ref refs/heads/main
)
```

**The signature** shows that the image was built by Pisati's own release
workflow on GitHub, and that nobody changed it after that:

```bash
cosign verify "${signer[@]}" "$image"
```

**The build record** names the commit the image was built from, and the run
that built it:

```bash
cosign verify-attestation --type slsaprovenance1 "${signer[@]}" "$image"
```

**The list of contents** (the SBOM, in the SPDX format) names every package
in the image. Each architecture has its own, signed for that
architecture's digest. This prints the digests:

```bash
podman manifest inspect "$image"
```

Copy the `digest` that stands beside your `architecture`, `amd64` or
`arm64`, and put it in the place of the one here:

```bash
cosign verify-attestation --type https://spdx.dev/Document/v2.3 "${signer[@]}" \
  ghcr.io/pisati-platform/pisati@sha256:9d7043363ff3541cec63f5ee9be63858a71faa8cd01eba64b1b760ae63ad819c
```

Each command ends with an error when the check fails. Then do not start the
image.

## Start it

For a rootless service:

```bash
systemctl --user daemon-reload
systemctl --user start pisati.service
systemctl --user status pisati.service
```

For a service of root, leave out `--user`.

The container's name is `systemd-pisati`. To see that Pisati is healthy:

```bash
podman healthcheck run systemd-pisati && echo healthy
```

Pisati writes its log to standard output. Where Podman keeps it depends
on Podman's log driver. One of these two commands shows it:

```bash
journalctl --user -u pisati.service
podman logs systemd-pisati
```

For a service of root, leave out `--user` here too. When Pisati did not
start, read the journal: the unit removes its container when it stops,
and `podman logs` then finds nothing.

## The first owner

Open `https://blog.example.org/setup`, with your own address. Type the
setup token, which is the content of the file `setup-token`, and choose
the owner's username. Pisati then asks how the owner signs in: with a
passkey, or with a password and an authenticator app.
[Accounts](accounts.md#the-first-owner) has the details, and another way
that needs no setup token.

After that, the setup page is gone: `/setup` answers "not found", and
the token has no further use. To remove it:

1. Delete the two lines `Secret=pisati-setup-token,…` and
   `Environment=PISATI_SETUP_TOKEN_FILE=…` from the unit. Delete both:
   Pisati does not start when the setting names a file that is missing.
2. Run `systemctl --user daemon-reload` and
   `systemctl --user restart pisati.service`.
3. Run `podman secret rm pisati-setup-token`.

## Run a Pisati command

Pisati's commands run inside the container, as Pisati's own user:

```bash
podman exec systemd-pisati /usr/local/bin/pisati user list
```

Run this way, a command has the same settings and the same main key as
the site. [Keys and secrets](keys-and-secrets.md#commands-need-the-same-key)
says why that matters.

A few commands need Pisati stopped first: `restore`, `migrate`,
`keys rewrap` and `keys rotate`. Stop Pisati, run the command in a
container of its own with the same options as the unit, and start
Pisati again. The project has not run this command with Podman:

```bash
systemctl --user stop pisati.service
podman run --rm \
  --user 65532:65532 --cap-drop all --security-opt no-new-privileges \
  --read-only --read-only-tmpfs=false \
  --tmpfs /tmp:size=16m,noexec,nosuid,nodev \
  -v pisati-state:/var/lib/pisati:noexec,nosuid,nodev \
  --secret pisati-main-key,uid=65532,gid=65532,mode=0400 \
  -e PISATI_SERVER_BASE_URL=https://blog.example.org \
  -e PISATI_KEYS_MAIN_KEY_FILE=/run/secrets/pisati-main-key \
  --entrypoint /usr/local/bin/pisati \
  ghcr.io/pisati-platform/pisati:latest keys rotate
systemctl --user start pisati.service
```

## Next

- [The reverse proxy](reverse-proxy.md): TLS, trusted proxies and
  compression.
- [Settings](settings.md): every setting Pisati has.
- [Backups and upgrades](backup-and-upgrade.md): do this before you have
  posts to lose.
- [Accounts](accounts.md): more accounts, invitations and sign-up.
