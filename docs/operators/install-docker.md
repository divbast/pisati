<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<!-- SPDX-FileCopyrightText: 2027 Aryan Ameri <github@aryan.ameri.coffee> -->

# Install Pisati with Docker Compose

This page is for an operator who runs Pisati on a Linux server with
Docker Compose, behind [Caddy](https://caddyserver.com/). It explains
the two example files, [`compose.yaml`](../examples/compose.yaml) and
[`Caddyfile`](../examples/Caddyfile), and takes you from nothing to a
running site with its first owner.

The Compose file alone does not start Pisati. The folder for Pisati's
state and two secret files must exist first. Do the steps of this page
in order.

## Why the state folder needs preparing

Pisati keeps its state, which holds its database, in `/var/lib/pisati`.
That folder must be on a mount with three options: `noexec`, so that no
file on it can run as a program, and `nosuid` and `nodev`, so that
set-user-ID bits and device files on it are ignored.

Docker refuses these options on an ordinary named volume. So the
example stores the state in a folder of the host, and that folder lies
on a filesystem that the host itself mounts with the three options.

## Prepare the host

Run these commands as root.

The steps are for Docker as it is usually installed: its daemon runs as
root and does not map user IDs to other ones. The project has not tested
rootless Docker or `userns-remap`. There, user 65532 in the container is
another user on the host, so the owner of the folders and files below is
not the right one.

**1. Make a filesystem for the state, and mount it with the three
options.** This example keeps the filesystem in one file. Choose the
size you need: it is the most the state can grow to.

```bash
truncate -s 10G /var/lib/pisati-state.img
mkfs.ext4 /var/lib/pisati-state.img
mkdir -p /srv/pisati
mount -o loop,noexec,nosuid,nodev /var/lib/pisati-state.img /srv/pisati
```

A disk partition or a logical volume works in the same way: name the
device in place of the file, and leave out `loop`.

The mount must come back each time the server starts. On most systems
that is one line in `/etc/fstab`. The project has not tested this line:

```text
/var/lib/pisati-state.img /srv/pisati ext4 loop,noexec,nosuid,nodev 0 2
```

**2. Make the state folder, for Pisati's user alone.** Pisati runs as
user 65532 and group 65532.

```bash
mkdir /srv/pisati/state
chown 65532:65532 /srv/pisati/state
chmod 0700 /srv/pisati/state
```

**3. Check the options.** The line this prints must hold `noexec`,
`nosuid` and `nodev`:

```bash
grep ' /srv/pisati ' /proc/self/mountinfo
```

**4. Make the two secret files.**

```bash
mkdir -p /etc/pisati/secrets
openssl rand -base64 32 > /etc/pisati/secrets/main-key
openssl rand -base64 32 > /etc/pisati/secrets/setup-token
chown 65532:65532 /etc/pisati/secrets/main-key /etc/pisati/secrets/setup-token
chmod 0400 /etc/pisati/secrets/main-key /etc/pisati/secrets/setup-token
```

- **The main key** protects what Pisati keeps encrypted in its database.
  Copy `main-key` to a safe place that is not this server. If the key is
  lost, nothing can read that data again: see
  [Keys and secrets](keys-and-secrets.md).
- **The setup token** is what you type on the setup page to make the
  site's first owner.

If you give Pisati no main key, it makes one and keeps it in the state
folder, beside the database. Giving the key as a secret keeps the two
apart.

## Another way: a block device

Docker's `local` volume driver can mount a block device with the three
options. First make the filesystem, and give its top folder to Pisati's
user:

```bash
mkfs.ext4 /dev/DEVICE
mount /dev/DEVICE /mnt
chown 65532:65532 /mnt
chmod 0700 /mnt
umount /mnt
```

Then, in `compose.yaml`, replace the `volumes:` entry of the `pisati`
service, and add the volume to the `volumes:` section at the end of the
file:

```yaml
services:
  pisati:
    volumes:
      - type: volume
        source: pisati-state
        target: /var/lib/pisati

volumes:
  pisati-state:
    driver: local
    driver_opts:
      type: ext4
      device: /dev/DEVICE
      o: noexec,nosuid,nodev
```

## A recipe that does not work

You may find this recipe elsewhere. Do not use it:

```yaml
volumes:
  pisati-state:
    driver: local
    driver_opts:
      type: none
      device: /srv/pisati/state
      o: bind,noexec,nosuid,nodev
```

Docker accepts it and Pisati starts, but the mount has none of the three
options. Docker drops them, and nothing tells you.

## The Compose file

Put [`compose.yaml`](../examples/compose.yaml) and
[`Caddyfile`](../examples/Caddyfile) in one folder. These are the lines
of the `pisati` service:

| Lines | What they do |
|---|---|
| `image:` | The image to run. |
| `restart: unless-stopped` | Docker starts Pisati again when it stops by itself, and when the server starts. |
| `user: "65532:65532"` | Pisati runs as this user and group, never as root. |
| `read_only: true` | The image's files cannot be changed. |
| `cap_drop: [ALL]` | Pisati needs no Linux capability, so it gets none. |
| `security_opt: ["no-new-privileges:true"]` | Nothing in the container can gain more privileges than it started with. |
| `tmpfs:` | The one temporary folder, `/tmp`: 16 MiB, and nothing in it can run. |
| `volumes:` | The state folder you prepared, at `/var/lib/pisati`. |
| `PISATI_SERVER_BASE_URL` | The address visitors use for the site. Pisati does not start without it. |
| `PISATI_SERVER_TRUSTED_PROXIES` | Caddy's address on the network below. From this address alone, Pisati believes what the proxy says about the visitor: see [The reverse proxy](reverse-proxy.md#trusted-proxies). |
| `PISATI_KEYS_MAIN_KEY_FILE`, `PISATI_SETUP_TOKEN_FILE` | Where Pisati finds the two secret files. |
| `secrets:` | Compose mounts each secret file at `/run/secrets/`, as it is on the host. So the file's owner and mode on the host are what Pisati sees. That is why step 4 gives the files to user 65532. |
| `networks:` | A fixed address for Pisati. |

The file says nothing about two things, on purpose:

- **No `ports:` for Pisati.** Only Caddy reaches Pisati's port 8080, over
  the network of the two containers. Port 8081 serves Pisati's health
  and metrics pages, and by default nothing outside the container can
  reach it. Never publish it, also when you open it for a
  [metrics collector](logs-and-metrics.md#metrics).
- **No `healthcheck:`.** The image has a health check of its own, and
  Docker runs it.

The `caddy` service is Caddy's own example, with the `Caddyfile` beside
the Compose file. Caddy ends TLS and gets the site's certificate by
itself. For that, your site's name must point at this server, and ports
80 and 443 must be open to the internet. In the `Caddyfile`,
`encode zstd gzip` compresses the pages, which Pisati does not do, and
`reverse_proxy pisati:8080` sends the requests on to Pisati.

The network at the end of the file has a fixed range, and each container
has a fixed address in it. `PISATI_SERVER_TRUSTED_PROXIES` takes
addresses, not names, so Caddy's address must not change.

## Values to change

Change these values before the first start:

- `latest` in the `image` line of the `pisati` service: write `rc`, or a
  version such as `1.0.0-rc.1`. The tag `latest` comes with version 1.0.0.
- `blog.example.org`, in two places: `PISATI_SERVER_BASE_URL` in
  `compose.yaml`, and the first line of the `Caddyfile`. With no
  address, Pisati does not start, and prints:

  ```text
  pisati: server.base_url (PISATI_SERVER_BASE_URL) is not set, or is empty, and it has no default. Set it to the address the blog is served at: an https URL with no path, such as https://blog.example.org, or, for use on this machine alone, an http URL on localhost, 127.0.0.1 or [::1].
  ```

- `172.30.77.0/29`, only if your server already uses this range. Then
  change the range, the two `ipv4_address` lines and
  `PISATI_SERVER_TRUSTED_PROXIES` together.

## Check the image

Every published image is signed. To check it before the first start, see
[Check the image](install-podman.md#check-the-image). With Docker, write
`docker manifest inspect` for `podman manifest inspect`. The other commands
are the same.

## Start it

In the folder that holds the two files:

```bash
docker compose up -d
docker compose ps
```

After a few seconds, `docker compose ps` shows `(healthy)` beside the
`pisati` container. Pisati's log is in:

```bash
docker compose logs pisati
```

To see the options of the state's mount as Pisati has it, run this. The
line it prints must hold `noexec`, `nosuid` and `nodev`:

```bash
docker run --rm --pid "container:$(docker compose ps -q pisati)" \
  --cap-add SYS_PTRACE alpine grep ' /var/lib/pisati ' /proc/1/mountinfo
```

## If it does not start

When Pisati cannot write to its state folder, it stops at once, and its
log says:

```text
pisati: Pisati cannot write to the state directory /var/lib/pisati, because the user that runs Pisati does not have permission to. Give that user permission to write to /var/lib/pisati, or set storage.state_dir (PISATI_STORAGE_STATE_DIR) to a directory it can write to.
```

The usual cause is that `/srv/pisati/state` belongs to root. Do step 2
of "Prepare the host" again.

On a host that runs SELinux, Docker may also need a label on the state
folder before a container can write to it. Docker's manual describes
this for bind mounts. The project has not tested it.

## The first owner

Open `https://blog.example.org/setup`, with your own address. Type the
setup token, which is the content of `/etc/pisati/secrets/setup-token`,
and choose the owner's username. Pisati then asks how the owner signs
in: with a passkey, or with a password and an authenticator app.
[Accounts](accounts.md#the-first-owner) has the details, and another way
that needs no setup token.

After that, the setup page is gone: `/setup` answers "not found", and
the token has no further use. To remove it:

1. In `compose.yaml`, delete the line `PISATI_SETUP_TOKEN_FILE`, the
   name `pisati-setup-token` in the service's `secrets:` list, and the
   `pisati-setup-token` entry in the `secrets:` section at the end.
   Delete all three: Pisati does not start when the setting names a file
   that is missing.
2. Run `docker compose up -d`.
3. Delete the file `/etc/pisati/secrets/setup-token`.

## Run a Pisati command

Pisati's commands run inside the container, as Pisati's own user:

```bash
docker compose exec pisati /usr/local/bin/pisati user list
```

Run this way, a command has the same settings and the same main key as
the site. [Keys and secrets](keys-and-secrets.md#commands-need-the-same-key)
says why that matters.

A few commands need Pisati stopped first: `restore`, `migrate`,
`keys rewrap` and `keys rotate`. Stop Pisati, run the command in a
container of its own, which gets the same settings, and start Pisati
again:

```bash
docker compose stop pisati
docker compose run --rm --entrypoint /usr/local/bin/pisati pisati keys rotate
docker compose start pisati
```

## Docker Swarm

The project has not tested Pisati under Docker Swarm. A Swarm secret is
not a file of the host, so its owner and mode are set where the service
uses it: user 65532, group 65532, mode 0400.

```yaml
secrets:
  - source: pisati-main-key
    uid: "65532"
    gid: "65532"
    mode: 0400
```

## Next

- [The reverse proxy](reverse-proxy.md): TLS, trusted proxies and
  compression.
- [Settings](settings.md): every setting Pisati has.
- [Backups and upgrades](backup-and-upgrade.md): do this before you have
  posts to lose.
- [Accounts](accounts.md): more accounts, invitations and sign-up.
