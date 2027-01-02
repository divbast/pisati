<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<!-- SPDX-FileCopyrightText: 2027 Aryan Ameri <github@aryan.ameri.coffee> -->

# Keys and secrets

This page is for an operator. It says what the main key is, how to give
it to Pisati, what happens if it is lost, and how to change it.

## What the main key protects

Pisati encrypts some of what it keeps in its database: the secrets of
authenticator apps, the secret that password hashes are made with, the
keys blogs use on the fediverse, and the email addresses of accounts and
subscribers. Posts are not encrypted.

The data is encrypted with data keys, which are in the database too. The
data keys are encrypted with one key that is not in the database: the
**main key**. Without the main key, Pisati cannot read its own database,
and does not start.

## Two ways to have a main key

- **You give it.** You make the key, and give it to Pisati as a file:
  see [Settings](settings.md#secrets) for the two ways, and
  [`keys.main_key_file`](settings.md#keys) for what the file holds. Both
  install pages do this.
- **Pisati makes it.** With no key given, Pisati makes one at its first
  start, keeps it in the file `keys/main.key` in the state folder, and
  writes this warning to its log:

  ```text
  main key generated on the data volume
  ```

## Give the main key as a secret

Give the key yourself, and keep it apart from the state folder.

When Pisati makes the key, the key and the database lie in the same
folder. Anyone who gets a copy of that folder, such as a copy of the
whole volume, has both. They can then read everything Pisati encrypted,
and can test guessed passwords against the password hashes.

When the key is kept apart, someone who has only a copy of the state
folder or of the database can do neither of the two.

To move from a key that Pisati made to one that you give, follow
[Change the main key](#change-the-main-key).

## If you lose the main key

**Nothing can get the encrypted data back without the main key.** No
command of Pisati repairs this. Keep a copy of the key in a safe place
that is not the server, and not beside the backups of the database.

A backup made by `pisati backup` does not hold the main key. A restored
database needs the key that was in use when the backup was made: see
[Backups and upgrades](backup-and-upgrade.md#restore).

When Pisati has a main key that does not fit its database, it does not
start. It prints a line that names where the key came from and where to
put the right one. For a key from a file that a setting names, the line
begins like this:

```text
pisati: the main key in /run/secrets/pisati-main-key cannot decrypt the data keys in this database.
```

## Secret files

These rules hold for every secret file: the main key, the setup token,
the OpenID Connect client secret and the mail relay's password.

- It must be a regular file.
- Neither its group nor other users may be able to change it. Pisati
  refuses such a file.
- If other users can read it, Pisati uses it, and writes a warning to
  its log.
- Pisati does not check who owns the file. But Pisati's user, 65532,
  must be able to read it.
- The setup token, the client secret and the password are each one line
  of at most 1 KiB.

Pisati is stricter with the key that it makes itself. Neither the file
`keys/main.key` nor its folder `keys` may be a symbolic link, and other
users may have no access to them at all.

So give a secret file mode `0400` and the owner 65532. Or give it mode
`0440` and the group 65532, to let that group read it.

## A state folder shared with a group

Pisati takes a key that it made itself also when the key's file and the
`keys` folder can be read and written by their group. Some systems set
the state folder up in this way.

Then every user in that group can replace the main key. This is one more
reason to give the key as a secret.

## Kubernetes

The project has not tested Pisati on Kubernetes. These are the values
that follow from the rules above:

- `fsGroup: 65532` in the pod's security context, so that Pisati's group
  owns the state volume;
- the main key in a Secret, mounted as a file with
  `defaultMode: 0440`, and `keys.main_key_file` set to that file.

## Commands need the same key

The commands that work with accounts or with the site's settings need
the same main key as the running site: `pisati user`, `pisati invite`,
`pisati signup`, `pisati settings` and `pisati federation`. Run in the
site's own container, they have it: both install pages show how, under
"Run a Pisati command".

When such a command is run in another way, with no main key, on a
database that a main key already protects, it does nothing and prints:

```text
pisati: the database holds data keys that a main key encrypts, but this command was given no main key, and Pisati makes a main key only for a database that holds none. Give this command the same main key that pisati serve has: set keys.main_key_file (PISATI_KEYS_MAIN_KEY_FILE) to the file that holds it, or give it the credential pisati-main-key.
```

## Do not run commands as root

Run every Pisati command as Pisati's own user, 65532. The install pages
show commands that do so.

Every file that Pisati makes can be read and written only by the user
that made it. So a command that is run as root can leave files in the
state folder that belong to root. The site, which runs as user 65532,
then cannot open them.

## Change the main key

`pisati keys rewrap` encrypts the data keys with a new main key. The
data itself is not encrypted again, so the command is quick.

1. Make the new key file, as
   [`keys.main_key_file`](settings.md#keys) describes, with the mode and
   owner that [Secret files](#secret-files) names. **Copy the new key to
   a safe place that is not the server, now.** After step 4, only the
   new key opens the database.
2. Check that you have a copy of the old key in a safe place too. Every
   backup that was made before this change needs the old key. Step 5
   removes the old key from the server.
3. Stop Pisati.
4. Run the command in a container that has both keys: the usual
   settings, which give it the key in use, and the new key's file. Each
   install page shows how to run a command while Pisati is stopped. With
   Docker Compose, for a new key in
   `/etc/pisati/secrets/new-main-key`:

   ```bash
   docker compose run --rm \
     -v /etc/pisati/secrets/new-main-key:/run/secrets/new-main-key:ro \
     --entrypoint /usr/local/bin/pisati pisati \
     keys rewrap --new-main-key-file=/run/secrets/new-main-key
   ```

   With Podman, make a second secret from the new file, for example
   `pisati-new-main-key`. Then take the command of the Podman page, add
   a second `--secret` line for it, and end the command with
   `keys rewrap --new-main-key-file=/run/secrets/pisati-new-main-key`.
   The project has not run this with Podman.

5. Give Pisati the new key in place of the old one. In the Docker
   example, move the new file over `/etc/pisati/secrets/main-key`. With
   Podman, remove the secret `pisati-main-key` and make it again from
   the new file.
6. Start Pisati.

From step 4 on, the old key no longer opens this database. It still
opens every backup and every copy of the database that was made before
step 4. Keep the old key for as long as you keep such a backup.

**If someone else may know the old key**, the change of the main key is
not enough. The command does not change the data keys. Someone who has
the old key and an older copy of the database has those data keys, and
can read what that copy holds. To protect what is written from now on:

1. Change the main key, as above.
2. Make a new data key, as the next section shows.
3. Make a new backup, and destroy the older backups and copies.

If Pisati made the old key, its file `keys/main.key` stays in the state
folder. Pisati no longer uses it once `keys.main_key_file` is set.

## Make a new data key

`pisati keys rotate` makes a new data key, and uses it from then on.
Stop Pisati first, and run the command as the install pages show for a
stopped Pisati. When Pisati starts again, it encrypts the existing data
again with the new key, in the background.
