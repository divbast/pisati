<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<!-- SPDX-FileCopyrightText: 2027 Aryan Ameri <github@aryan.ameri.coffee> -->

# Accounts

This page is for an operator, and for a site's admins. It says how the
site gets its first owner, and how to make, change and remove accounts,
with the commands and in the admin panel.

The install pages show how to run a Pisati command: for
[Podman](install-podman.md#run-a-pisati-command) and for
[Docker](install-docker.md#run-a-pisati-command). The examples below
show only the command itself.

## The first owner

A new site has no accounts. Its first account is its owner. There are
two ways to make it.

**With a setup token.** Give Pisati a setup token, as the install pages
do. Then open `/setup` on the site, type the token, and choose the
owner's username. Pisati signs you in and asks how the owner signs in: a
passkey, or a password with an authenticator app. When that is done, the
setup page is gone, and the token has no further use.

Finish this within 30 minutes. Until then, a second try with the token,
from another browser for example, is answered with "This site is
already set up." After 30 minutes Pisati deletes an owner that has not
set up how it signs in, and the setup page takes the token again.

**With a command.** With no setup token, every page of a new site
answers "This site isn't set up yet". Make the owner with:

```bash
pisati user create alice --role owner
```

The command prints a link. Open it in a browser and set up how the owner
signs in. The link works once, for 24 hours. Anyone who has the link can
become the owner, so do not keep it where others can read it.

A username has 2 to 30 characters: lowercase letters `a` to `z`, digits,
and single hyphens, not at the start or the end. Pisati keeps some names
for itself, `owner` and `admin` among them.

## Roles

| Role | What it may do |
|---|---|
| `user` | Write its own blogs. |
| `trusted` | The same, and its posts may hold more kinds of HTML: inline styles, and frames and media from any `https` address. |
| `admin` | The same as `trusted`, and it runs the site with the owner: it can use the admin panel. |
| `owner` | The one account that owns the site. It may do all that an admin may. |

In the admin panel, only the owner can make an account an admin, take
that role away, turn an admin off, sign an admin out or delete an admin,
and move the ownership. No one can do any of this to their own account
there, and no one but the owner acts on the owner's account.

## Make, change and remove accounts

| To do this | Run |
|---|---|
| Make an account. The command prints a one-time link for its user. | `pisati user create bob` |
| Make an account with another role. | `pisati user create bob --role admin` |
| List every account. | `pisati user list` |
| Show one account and how it signs in. | `pisati user show bob` |
| Change an account's role to `user`, `trusted` or `admin`. | `pisati user role bob trusted` |
| Make another account the owner. The old owner becomes an admin. | `pisati user transfer-owner bob` |
| Turn an account off. It cannot sign in, and its sessions end. | `pisati user disable bob` |
| Turn it on again. | `pisati user enable bob` |
| Reset an account's password. The command prints a one-time link. | `pisati user reset bob` |
| Reset every way the account signs in. | `pisati user reset bob --methods` |
| Do the reset at once, when someone else may be able to sign in. | `pisati user reset bob --methods --now` |
| Sign an account out everywhere. | `pisati user sign-out bob` |
| Sign every account out. | `pisati user sign-out --all` |
| Delete an account, with everything it holds. This cannot be undone. | `pisati user delete bob` |

- Without `--now`, a reset changes nothing until its link is used.
- `pisati user reset bob` resets the password alone. The command refuses
  when a new password alone would not let the account sign in: for
  example, when the account is not set up yet or has no password. Its
  message then names the command to run:
  `pisati user reset bob --methods`.
- An account that is turned off cannot be reset. Turn it on first.
- The owner cannot be turned off or deleted. Make another account the
  owner first. The new owner must be an account that is turned on and
  has set up how it signs in.
- An account that waits for approval cannot be turned off or on:
  approve or decline it, as [Sign-up](#sign-up) shows.
- A deleted account's username stays reserved. No new account can take
  it.

Some of these commands need Pisati to have run once on the database.
Before that, they change nothing and say:

```text
pisati: nothing was changed. Start pisati serve once first: it makes the site's secrets.
```

## When `user delete` is refused

After an upgrade, `pisati user delete` can answer:

```text
pisati: the search index was made by another version of Pisati, so no account can be deleted yet. Start pisati serve once, so that it rebuilds the index, then try again.
```

Start the site once with the new version, as the message says. Pisati
then builds the search index again, and the command works.

## Invitations

An invitation is a link. Each use of it makes one account, whatever the
sign-up mode is.

| To do this | Run |
|---|---|
| Make an invitation for one account, which works for 7 days. | `pisati invite create` |
| Make one for up to 100 accounts, for `1d`, `7d` or `30d`. | `pisati invite create --uses 5 --expires 30d` |
| List every invitation, with its ID. | `pisati invite list` |
| Withdraw an invitation. The accounts it made are kept. | `pisati invite revoke ID` |

The setting `invites` says who else can make invitations on the site:
only admins, or every account. See
[Settings](settings.md#settings-in-the-database).

## Sign-up

The setting `signup-mode` says who can sign up at `/signup`:

| Mode | Who can sign up |
|---|---|
| `closed` | No one. Accounts come only from invitations and from `pisati user create`. This is the default. |
| `approval` | Anyone can apply. The account waits until an admin approves it. |
| `open` | Anyone, at once. |

```bash
pisati settings set signup-mode approval
```

In `approval` mode, admins see the waiting applications in the admin
panel. The commands are:

| To do this | Run |
|---|---|
| List the applications that wait. | `pisati signup list` |
| Approve one. The account can then sign in. | `pisati signup approve bob` |
| Decline one. The account is deleted, and its username is free again. | `pisati signup decline bob` |

An applicant who has not finished setting up how they sign in is not on
the list yet.

Whoever makes an account for themselves, at `/signup`, with an
invitation or through the sign-in provider, has the same 30 minutes as
the first owner to set up how they sign in. After that Pisati deletes
the unfinished account, and its username is free again. An account made
with `pisati user create` is never deleted this way.
[Logs and metrics](logs-and-metrics.md#how-long-things-are-kept) lists
everything that Pisati deletes by age.

### What a waiting applicant sees

Tell your applicants this, because the site does not:

- After applying, the applicant sets up how they sign in. Then they see
  a page that says the application is waiting, and that they can sign in
  again later to see whether it was approved.
- But until an admin approves the application, signing in gives the same
  answer as a wrong password. The applicant cannot tell "still waiting"
  from "wrong password". Pisati sends no message when an application is
  approved or declined.

## A site for one writer

With `site.mode` set to `single`, the site has one account, its owner.
`pisati user create` refuses a second account, and `pisati invite
create` refuses to make an invitation. The admin panel then has no
Sign-ups, Accounts, Invites, Blogs and Site pages areas.

## The security log and `acknowledge-log`

Each account has a security log of its own: sign-ins, changes to how it
signs in, and the like. [Logs and metrics](logs-and-metrics.md#an-accounts-security-log)
lists what it records.

Pisati can tell when an account's log was changed outside Pisati, for
example by a change made straight in the database. It then writes a
warning to its own log once a day. When you know why the log was
changed, accept it:

```bash
pisati user acknowledge-log bob
pisati user acknowledge-log --all
```

The entries up to then stay, marked as not proven, and the warning
stops.

## The admin panel

The owner and the admins find the admin panel at `/admin`. It has these
areas:

- **Overview**: how many sign-ups and reports wait for an admin.
- **Sign-ups**: approve or decline the applications that wait.
- **Accounts**: change a role, turn an account off or on, sign it out,
  delete it. **Ownership** moves the site to another owner.
- **Invites**: every invitation, and a way to withdraw one.
- **Blogs**: every blog and its posts, and a blog's standing.
- **Reports**: the reports the site received, to close or open again.
- **Search**: find an account, a blog or a post.
- **Federation**: blocked and allowed servers.
- **Settings**: the settings kept in the database, and the hosts posts
  may embed.
- **Messages**: write to the site's accounts by email. Sending works
  only when [mail](mail.md) is set up.
- **Site pages**: the site's "about" and "privacy" pages.
- **History**: who changed what in the panel and with the commands.
  Entries are kept for 365 days: see
  [Logs and metrics](logs-and-metrics.md#how-long-things-are-kept).
