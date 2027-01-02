<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<!-- SPDX-FileCopyrightText: 2027 Aryan Ameri <github@aryan.ameri.coffee> -->

# Logs and metrics

This page is for an operator. It says what Pisati writes to its log and
what it leaves out, what each account's security log records, how long
Pisati keeps things, and how to read its metrics and traces.

## Where logs go

- `pisati serve` writes its log to standard output, one JSON object on
  each line. The container engine collects it: read it with
  `docker compose logs pisati` or `journalctl --user -u pisati`.
- Every other command prints its answer to standard output and its log
  to standard error.
- `log.level` says how much is written: `debug`, `info`, `warn` or
  `error`. The default is `info`.
- `log.format` is `json` or `text`. The default is `json`.

Each line has the time, the level, a message in `msg`, and fields that
belong to the message:

```json
{"time":"2027-01-02T07:24:02.275262311Z","level":"WARN","msg":"a site setting was changed","setting":"members-only","old":"on","new":"off"}
```

## What the log holds

The table shows the kinds of lines, with one example message for each.
It is not a full list of messages.

| Kind | Example of `msg` | Fields |
|---|---|---|
| Start and stop | `serving started`, `stopping`, `stopped` | At the start, the addresses Pisati listens on, and its version. |
| Settings at start | `the site's settings at start` | Each setting kept in the database, with its value. |
| Warnings about the set-up | `no trusted proxy is set`, `site not set up` | How to fix it and, for most, the setting and its effect. |
| Requests | `request answered` | See below. |
| Changes by admins and commands | `admin change`, `a site setting was changed` | The kind of change, who made it (an account's ID, or `command-line`), and what it changed. |
| Sign-ins that were refused | `sign-in refused, and counted as a failed try for its name or its browser` | The account's ID, or a fixed word when no account has the name. Never the name or the password that was typed. |
| Background jobs | `job will be tried again`, `job marked as failed: it will not be tried again` | The kind of job, its number, which try it was, and the error. |
| Mail | `the relay failed`, `a message was refused by the relay and dropped` | The step that failed. When the relay itself failed, also its host and port. |
| Federation | `a server that failed on 7 different days lost its followers` | The server's host name, and how many followers were removed. |
| Browser reports | `csp violation` | What a browser refused to load on a page, with the addresses cut short. |

**The request line.** Pisati writes one line for each request it has
answered:

| Field | Holds |
|---|---|
| `method` | The HTTP method, such as `GET`. |
| `path` | The path, without the part after `?`. For a path that holds a secret, such as a one-time link, the pattern of the route, such as `/link/{token}`. |
| `status` | The status code sent. |
| `bytes` | The size of the body sent. |
| `duration` | How long the answer took, such as `1.5ms`. |
| `request_id` | An ID for the request. |

Requests for `/healthz` and `/metrics` on the internal port are written
at `debug` level only, so they do not fill the log.

## What never appears

The project's tests check that the log holds none of these:

- a password, a one-time code, a recovery code, or the value of a
  cookie;
- the secret part of a one-time link or an invitation;
- the part of an address after `?`, so no search words;
- the username that was typed at a sign-in.

A line names an account by its ID, a string of 26 letters and digits,
and not by its username. The request line holds no visitor's address
and no header. A setting that holds a secret is written as `[redacted]`.

The `path` field does hold the addresses of pages. So it holds the names
of blogs and the addresses of posts that were read, and a username where
an address has one: the admin panel's pages about one account do. Treat
the log as personal data.

## Where to send logs

This section is general advice, not a fact about Pisati.

- Collect the container's output with your engine's log driver, and
  send it to a store on another machine than the server.
- The container must not be able to change or delete that store.
- Let only the people who need the log read it.
- Decide how long you keep it, and delete older lines.

## An account's security log

Apart from the operator's log, each account has a security log of its
own. The account's owner reads it on the account's "Sign-in and
security" page, which shows the newest 200 entries, and gets all of it
in the account's export. An entry holds the time, the kind, and the
browser and system it came from. It holds no IP address.

| Kind | Records |
|---|---|
| `account-created` | The account was made. |
| `signed-in` | A sign-in, with the method used. |
| `method-added` | A way to sign in was set up: a password, an authenticator app or a passkey. |
| `method-removed` | A way to sign in was removed. |
| `password-changed` | The password was replaced by another. |
| `password-reset` | The password was replaced through a reset link sent by email. |
| `recovery-codes-made` | A new set of recovery codes was made. |
| `recovery-code-used` | A sign-in with a recovery code. |
| `recovery-completed` | A new second step was set up after a sign-in with a recovery code. |
| `provider-linked` | An account at the sign-in provider was linked. |
| `provider-unlinked` | An account at the sign-in provider was unlinked. |
| `provider-replaced` | The link to a sign-in provider was deleted, because the operator gave the site another provider. |
| `session-revoked` | One session was signed out. |
| `other-sessions-revoked` | Every session but the current one was signed out. |
| `signed-out-everywhere` | Every session was signed out. |
| `exported` | The account's data was exported. |
| `role-changed` | The account got a new role. |
| `disabled` | The account was turned off. |
| `enabled` | The account was turned on again. |
| `reset` | The operator removed the password, or every way to sign in, so that the account sets them up again. |
| `became-owner` | The account became the site's owner. |
| `gave-ownership` | The site's ownership moved from the account to another. |
| `approved` | The account's application was approved. |
| `new-blogs-allowed` | The account may make new blogs again, after one of its blogs was deleted while suspended. |
| `share-made` | A share link was made for one of the account's drafts. |
| `share-withdrawn` | A share link was withdrawn. |
| `address-added` | An email address was confirmed for an account that had none. |
| `address-changed` | A new email address was confirmed in place of the old one. |
| `address-removed` | The account's email address was removed. |
| `address-reported` | A change of the email address was reported as not the account's own, and undone. |
| `token-made` | A personal token was made. |
| `token-revoked` | The account revoked a token, its own or an app's. |
| `tokens-ended` | Every token of the account ended, as a recovery or a reset does. |
| `token-refused` | A token was used after it had ended. |
| `token-code-reused` | An app's token was ended, because its sign-in code was used twice. |
| `app-approved` | The account approved a writing app, which got a token. |
| `app-signed-in` | The account let an app know that it owns a blog. The app got no token. |
| `log-acknowledged` | The operator accepted that the log was changed outside Pisati. Entries before this one are not proven. |

Pisati checks every account's security log once a day. When a log was
changed outside Pisati, it writes a warning to the operator's log each
day, until you run `pisati user acknowledge-log`: see
[Accounts](accounts.md#the-security-log-and-acknowledge-log).

## How long things are kept

Pisati deletes these by itself, while it serves:

| What | Kept for |
|---|---|
| A session | 1 hour without use, and 24 hours at most. |
| An account that was made by sign-up, by an invitation, through the sign-in provider or on the setup page, and never set up how it signs in | 30 minutes. An account made with `pisati user create` is kept. |
| An entry of an account's security log | 90 days |
| An entry of the admin panel's history | 365 days |
| A closed report | 90 days |
| An invitation that has ended | 30 days after its end |
| A token that has ended | 30 days after its end |
| A one-time link, a share link or a password-reset link | Until it expires |
| A subscription that was never confirmed | 72 hours |
| A blog's reply-to address that was never confirmed | 72 hours |
| The record of a changed email address, with the old and the new address | 7 days, while its report link works |
| A notice that an account sees about a change to it | 14 days |
| The record that a reader typed a blog's password | 30 days |
| The record of a browser that signed in | 365 days after its last sign-in |
| A writing app's one-time code | 1 day |
| The counts that limit failed sign-ins and mail | Until they no longer count |
| Mail that could not be sent | See [Mail](mail.md#when-the-relay-is-down) |
| A finished background job | 7 days |
| A background job that failed or was cancelled | 30 days |
| A remote account of the fediverse that nothing uses | 30 days |
| A message to another server that could not be delivered | Until Pisati gives the delivery up: see [Federation](federation.md#servers-that-stop-answering). One that is left for another reason goes after 30 days. |

Accounts, blogs and posts are kept until someone deletes them.

## Metrics

Pisati serves metrics in the Prometheus text format at `/metrics` on the
internal port, 8081. By default nothing outside the container reaches
that port.

To let a metrics collector in another container read `/metrics`, set
`PISATI_SERVER_INTERNAL_LISTEN=:8081`, and put the two containers on a
network that only they share. The port has no sign-in, so never publish
it.

The metrics cover the requests Pisati answered and how long they took,
sign-in tries, and the Gopher service. No metric holds an account, an
address of a visitor, or a path that a visitor typed: requests are
counted by the pattern of their route.

The health check is `/healthz` on the same port. `pisati health` asks
it. The image names that command as its health check for Docker, and the
Podman example names it in `pisati.container`.

## Traces

Set `telemetry.otlp_endpoint` to the address of an OpenTelemetry
collector, and Pisati sends traces to it over OTLP/HTTP. Metrics are
not sent there: they are only served at `/metrics`. For the setting,
see [Settings](settings.md#telemetry). Without the setting, Pisati sends
nothing.

Pisati traces every request. It continues a trace that the request's
`traceparent` header names only when the request comes from a trusted
proxy, and then follows that header's sampling decision: a request from
a trusted proxy whose header says "not sampled" makes no spans. A
visitor's own trace headers are ignored.

## The profiler

`telemetry.pprof` turns on Go's profiler under `/debug/pprof/` on the
internal port, 8081. It is off by default. Turn it on only while you
look for a performance problem: the profiler shows details of the
running program to anyone who can reach that port. By default nothing
outside the container can: [Metrics](#metrics) says how to open the port
to one other container.

## Exports stop after 30 minutes

An account can download all of its data as one file, and a writer can
download the list of a blog's subscribers. Pisati gives each such
download 30 minutes. A download that is not complete by then is cut
off, and Pisati shows no message about it: the person sees only a
download that failed, or a file that is too short.

If someone reports this, tell them to start the export again on a
faster connection. A proxy in front of Pisati with a shorter time limit
cuts the download off earlier.

The site serves at most 8 exports at once, and 2 for one account. One
more is answered with status 429.
