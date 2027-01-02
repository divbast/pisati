<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<!-- SPDX-FileCopyrightText: 2027 Aryan Ameri <github@aryan.ameri.coffee> -->

# Federation

This page is for an operator, and for a site's admins. It says how to
turn federation on, what your server then sends to other servers, and
how to block or allow servers.

With federation on, people on Mastodon and other servers of the
fediverse can follow a public blog on your site, and get its new posts.
[Blogs on the fediverse](../writers/federation.md) says what a writer
and a follower see.

Federation is off on a new site.

## Turn it on

```bash
pisati settings set federation on
```

Admins can do the same on the Settings page of the admin panel.

Two things must hold, or federation stays off and the command says why:

- The site's address, `server.base_url`, is `https`, has a host name
  and not an IP address, and has no port. Other servers find a blog as
  `name@host`.
- The setting `members-only` is off.

Posts that were published before federation was turned on are not sent.
New ones are.

The setting `nodeinfo-usage` says whether the site tells other servers
how many accounts and posts it has. It is off by default.

## What then leaves your server

With federation on, Pisati makes `https` requests to other servers:

- it delivers each new post of a blog to the servers of the blog's
  followers, and later the post's changes and its deletion;
- it answers a follow request, and tells followers' servers when a
  blog's profile changes or the blog is deleted;
- it fetches the accounts and keys of the remote people who follow a
  blog, or like or boost a post, to check their signatures;
- when a post mentions someone as `@name@host`, it looks that account
  up at `host`, for the first 10 mentions of a post.

Pisati signs these requests with a key of the blog, or of the site.

- **Your server must be able to reach other servers over `https`.**
  Pisati uses no HTTP proxy for these requests, whatever the
  environment variables say.
- **Private addresses are refused.** Pisati does not connect to private
  or special-purpose IP addresses, such as `10.0.0.0/8`, `127.0.0.1` or
  link-local addresses. A server that can only be reached at such an
  address cannot be federated with.
- **The server's clock must be right.** Pisati refuses a signed request
  whose date is more than one hour from its own clock. Other servers
  have a rule of the same kind for the requests Pisati sends.

## Open or allow-list

The setting `federation-mode` says which servers the site federates
with:

| Mode | The site federates with |
|---|---|
| `open` | Every server that is not blocked. This is the default. |
| `allow-list` | Only the servers on the allow-list, and of those none that is blocked. |

```bash
pisati settings set federation-mode allow-list
```

## Block and allow servers

| To do this | Run |
|---|---|
| Block a server. | `pisati federation block example.social` |
| Take a server off the block list. | `pisati federation unblock example.social` |
| Put a server on the allow-list. | `pisati federation allow example.social` |
| Take a server off the allow-list. | `pisati federation disallow example.social` |
| Show both lists. | `pisati federation list` |

Admins can do the same on the Federation page of the admin panel, and
can block a server from a report about it.

- Give the server's domain alone: no `https://`, no port, no path.
- An entry covers the domain and every server under it: `example.social`
  also covers `news.example.social`.
- **A block removes things at once**: the followers your blogs have on
  that server, and its likes and boosts. Taking the block off does not
  bring them back. Pisati then refuses what the server sends, and sends
  it nothing.
- A block wins over the allow-list.
- The allow-list is used only while `federation-mode` is `allow-list`.
- The two lists together hold at most 10,000 domains.

## Servers that stop answering

When a delivery to a server fails, Pisati tries again later, with longer
waits each time: 16 tries over about 2 days. Then it gives that delivery
up.

A server whose deliveries failed on 7 different days, with no delivery
arriving between, is taken as gone: Pisati removes the followers your
blogs have on it, and the deliveries still waiting for it. The days are
counted in UTC, and many failures on one day count as one.

Pisati writes one warning to its log when this happens, with the
server's name and the number of followers removed:

```text
a server that failed on 7 different days lost its followers
```

## Status

```bash
pisati federation status
```

prints, for example:

```text
federation: on
federation-mode: open
nodeinfo-usage: off
blogs on the fediverse: 0
followers: 0
follower servers: 0
blocked domains: 1
allowed domains: 1
servers failing: 0
```

When deliveries to some servers are failing, the command lists those
servers too, each with how long it has been failing.

## New keys

Each blog on the fediverse has a key that signs what it sends, and the
site has one of its own.

```bash
pisati federation rotate-key myblog
pisati federation rotate-key site
```

The first gives the blog `myblog` a new key, and tells its followers'
servers. The second gives the site a new key, which other servers fetch
when they next check a signature. Do this when you think a key is known
to someone else. Both need Pisati to have run once on the database.

## Changing `site.mode`

Do not change `site.mode` on a site that federates: the change gives
every blog a new identity on the fediverse. See
[Settings](settings.md#site).
