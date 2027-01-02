<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<!-- SPDX-FileCopyrightText: 2027 Aryan Ameri <github@aryan.ameri.coffee> -->

# Gopher

This page is for an operator. It says how to turn on Pisati's Gopher
service, and what it serves.

Gopher is an old, simple protocol for reading text over the network.
With the service on, people can read the site's public blogs with a
Gopher client: menus of blogs and posts, each post as plain text, and
search. Nothing can be written over Gopher, and nobody can sign in.

The service is off on a new site.

## Turn it on

Set all four settings, or none. With only some of them set, Pisati does
not start, and names the ones that are missing.

| Setting | What to give |
|---|---|
| `gopher.listen` | The address and port Pisati listens on, such as `:7070`. |
| `gopher.host` | The host name readers connect to, such as `blog.example.org`. |
| `gopher.port` | The port readers connect to. The usual Gopher port is `70`. |
| `gopher.contact` | An email address for questions about the server. Gopher shows it to everyone. |

```text
PISATI_GOPHER_LISTEN=:7070
PISATI_GOPHER_HOST=blog.example.org
PISATI_GOPHER_PORT=70
PISATI_GOPHER_CONTACT=you@example.org
```

`gopher.host` and `gopher.port` are the address readers use from
outside. Pisati writes them into every menu, so a wrong value gives
readers links that do not work. `gopher.listen` is the port inside the
container. The two ports can differ.

**Publish the port.** Gopher does not go through the reverse proxy. The
container engine must pass the readers' port to the port Pisati listens
on:

- Docker example: add `ports: ["70:7070"]` to the `pisati` service in
  `compose.yaml`.
- Podman example: add `PublishPort=70:7070` to `pisati.container`. The
  project has not tested this line. A Podman that runs without root
  cannot take port 70 on the host unless the host is set up to allow
  it.

Open the port in the server's firewall too.

When the service is on, Pisati says so at start, in its log:

```text
gopher is on
```

## What is served

Every Gopher request is answered as the website answers a visitor who is
not signed in. Gopher never shows more than that:

- the top menu has the site's name and description, and a link to the
  site on the web; while the reader is on, it also has site search and
  a list of blogs. On a site for one writer (`site.mode` is `single`),
  the top menu is the blog's own menu;
- each blog has a menu of its posts, with its archive, its tags and a
  search;
- each post is plain text, in lines of at most 70 columns. Only a line
  of code, and a word that cannot be broken, such as a long address, can
  be longer.

Only public blogs are served. A blog's writer can take the blog off
Gopher in the blog's settings; a new blog is on. Gopher is not
encrypted, and the blog's settings tell the writer so.

On a site with `members-only` on, every request gets the same answer:

```text
This site is for members only. It is not available over Gopher.
```

Only `caps.txt`, which tells a client about the server, and the links
that lead to the web are still answered.

## Text is UTF-8

Pisati sends all Gopher text as UTF-8. The documents that define Gopher
name older character sets, ASCII and ISO Latin-1. An old Gopher client
that expects those can show letters outside English as wrong characters.
Current clients read UTF-8.

## Limits

| Limit | Value |
|---|---|
| Connections open at once | 32 |
| Searches running at once | 2. One more is refused at once, and does not wait. |
| Results of one search | 50, best first |
| Length of a request | 4096 bytes |
| Time to send a request | 10 seconds |
| Time for one search | 2 seconds |
| Time for a whole exchange | 60 seconds |
| Width of text | 70 columns, but for code and for words that cannot be broken |
