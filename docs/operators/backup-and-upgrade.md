<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<!-- SPDX-FileCopyrightText: 2027 Aryan Ameri <github@aryan.ameri.coffee> -->

# Backups and upgrades

This page is for an operator. It says how to back up Pisati's database,
how to restore it, and what happens when you move to a newer Pisati.

Everything a site holds is in one database, the file `pisati.db` in the
state folder: accounts, blogs, posts, settings. A backup is a copy of
that database.

**A backup does not hold the main key.** A restored database is of no
use without the main key that was in use when the backup was made. Keep
a copy of the main key too, in another place: see
[Keys and secrets](keys-and-secrets.md#if-you-lose-the-main-key).

## Make a backup

```bash
pisati backup /var/lib/pisati/backup-new.db
```

- Pisati can keep running while the command works.
- Give the full path of the new file. The command refuses a path where
  a file already exists.
- When the backup is complete, the command prints nothing and ends with
  status 0. Any other end means there is no good backup.

The install pages show how to run a Pisati command in the container. In
the examples, the state folder is the only place in the container that
can hold a backup: the rest cannot be written, except a `/tmp` of 16 MiB
that is lost when the container stops. So write the backup to the state
folder, as above, and then move it out of the state folder, from the
host:

- With the Docker example, the file appears on the host as
  `/srv/pisati/state/backup-new.db`.
- With the Podman example, it is in the volume's folder, which
  `podman volume inspect pisati-state --format '{{.Mountpoint}}'`
  prints. With rootless Podman, that folder and the file belong to a
  user ID that Podman maps, so your own user cannot read them directly.
  `podman unshare` runs a command that can, for example
  `podman unshare cp`. **The project has not tested a backup's way out
  of the volume, or a restore, with Podman.** Try both on your own
  system before you rely on them.

With Docker Compose, all steps together. Run them as root: no other user
of the host can enter the state folder.

```bash
docker compose exec pisati /usr/local/bin/pisati backup /var/lib/pisati/backup-new.db \
  && mv /srv/pisati/state/backup-new.db /var/backups/pisati-new.db \
  && mv /var/backups/pisati-new.db "/var/backups/pisati-$(date +%F-%H%M%S).db"
```

The state folder is a filesystem of its own, so the first `mv` copies
the file to the other disk. The second `mv` gives the copy its final
name, and runs only when the copy is complete.

Keep backups on another machine than the server.

## A backup that was cut off

Pisati writes a backup straight into the file you name. If the server
loses power, or the command is killed, before the backup is complete,
a file with that name can stay behind. Its name and its size do not
tell you that it is not complete. When the command is stopped in the
normal way, it removes the file itself.

Pisati has no command that checks a backup without restoring it. So:

- **Count a backup as good only when `pisati backup` ended with status
  0.** The commands above do this: the file gets its final name only
  after the backup succeeded and the copy out of the state folder is
  complete. A file that still has one of the two temporary names is not
  a backup. Delete it.
- `pisati restore` checks a file before it changes anything, and leaves
  the database as it was when it refuses the file. It refuses a file
  that was cut short:

  ```text
  pisati: Pisati cannot restore the database from /var/lib/pisati/cut.db: SQLite cannot copy it into /var/lib/pisati/pisati.db.restore: sqlite3: database disk image is malformed.
  ```

## Restore

`pisati restore` replaces the database with a backup. **Stop Pisati
first.** Then run the command in a container of its own, as the install
pages show for a stopped Pisati, and start Pisati again.

With the Docker example, as root on the host:

```bash
cp /var/backups/pisati-2027-01-02-031500.db /srv/pisati/state/restore.db
chown 65532:65532 /srv/pisati/state/restore.db
docker compose stop pisati
docker compose run --rm --entrypoint /usr/local/bin/pisati pisati \
  restore /var/lib/pisati/restore.db
docker compose start pisati
rm /srv/pisati/state/restore.db
```

With the Podman example, put the file into the volume's folder, and use
the command for a stopped Pisati from the
[Podman page](install-podman.md#run-a-pisati-command), with
`restore /var/lib/pisati/restore.db` as its last words. The project has
not tested this.

Before it changes anything, `restore` checks that the file is a whole
database that Pisati made, and that this Pisati knows its layout. It
refuses a backup that a newer Pisati made: restore such a backup with
that newer Pisati.

The restored database needs its own main key. If Pisati has another
key, it does not start, and says that the main key cannot decrypt the
data keys in this database:
[Keys and secrets](keys-and-secrets.md#if-you-lose-the-main-key) shows
the message.

## Never run backup and restore at the same time

Do not start `pisati backup` while `pisati restore` runs, or the other
way round. `restore` replaces the database file, and a backup that reads
it at that moment is not to be trusted.

## Upgrade

1. Make a backup, and move it out of the state folder.
2. Start the new image in place of the old one.

When a newer Pisati starts, it updates the layout of the database by
itself, before it serves anything.

**The backup is the only way back.** An older Pisati does not start
on a database that a newer one has updated, and changes nothing in it.
To go back to the older version, restore the backup you made in step 1
with the older Pisati.

`pisati migrate` does the same update without serving the site. It needs
Pisati stopped, as the install pages show. It prints the number of the
layout before and after. On a new database, for example:

```text
schema 0 -> 12
```
