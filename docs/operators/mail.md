<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<!-- SPDX-FileCopyrightText: 2027 Aryan Ameri <github@aryan.ameri.coffee> -->

# Mail

This page is for an operator. It says how to let Pisati send mail, how
to test it, and what to set up outside Pisati so that the mail arrives.

Pisati is not a mail server. It sends every message through one mail
relay that you name: your mail provider's server, or a mail server of
your own. It receives no mail. Without a relay, Pisati sends no mail,
and the features that need mail are off.

Pisati sends these kinds of mail:

- to an account: security notices, such as a sign-in from a new browser
  or a changed password, and links to reset a password or confirm an
  email address;
- to a writer: a post's newsletter as a test, a notice when an admin
  hides or suspends one of their blogs, and the message that asks a
  blog's reply-to address to confirm;
- to a blog's subscribers: a post as a newsletter, and the message that
  asks a new subscriber to confirm;
- to the owner and the admins: at most once a day, how many sign-ups and
  reports are waiting, and a notice when an account reports a change of
  its email address;
- to the site's accounts: the service messages that admins write.

## Set up the relay

Set these settings together. [Settings](settings.md#smtp) has the full
table.

| Setting | What to give |
|---|---|
| `smtp.host` | The relay's host name. Setting it turns mail on. |
| `smtp.security` | `tls` or `starttls`: see below. |
| `smtp.port` | Only if the relay does not use the usual port. |
| `smtp.username` | The user name the relay asks for. |
| `smtp.password_file` | The file that holds the relay's password. The password is a secret: see [Settings](settings.md#secrets). |
| `smtp.sender` | The address the site's mail comes from, such as `you@example.org`. |

As variables, for a relay at `smtp.example.net`:

```text
PISATI_SMTP_HOST=smtp.example.net
PISATI_SMTP_USERNAME=pisati
PISATI_SMTP_PASSWORD_FILE=/run/secrets/pisati-smtp-password
PISATI_SMTP_SENDER=you@example.org
```

- **Every connection is encrypted.** With `tls`, which is the default,
  the connection is encrypted from its start, on port 465. With
  `starttls`, it starts plain and must become encrypted before anything
  else is sent, on port 587. Pisati has no mode that sends mail or a
  password over a plain connection. It takes TLS 1.2 or newer.
- **Pisati always signs in**, with the user name and the password. A
  relay that takes mail without a sign-in cannot be used. The relay must
  offer the sign-in method PLAIN or LOGIN.
- `smtp.ca_file` names a file of certificates to trust besides the
  system's, for a relay whose certificate comes from a private
  authority.
- `smtp.rate` is the most messages Pisati sends in a minute, 60 by
  default. Set it to what your relay allows.

## Test it

```bash
pisati mail test you@example.org
```

The command sends one test message through the relay. It prints each
step as it passes. When a step fails, it prints why and ends with status
1. It needs no database, so you can run it while Pisati runs. The
project's tests run this command against a test relay. It was not run
against a real mail provider.

## SPF, DKIM and DMARC

Other mail servers decide whether to take your mail. Most look at three
things, and none of them is set up in Pisati.

What Pisati does:

- Every message is sent from `smtp.sender`. That address is both the
  sender the relay sees (the envelope sender) and the `From` address a
  reader sees. The name beside it is the site's name, or the blog's
  title for a blog's mail.
- Pisati signs no message. If your mail is to carry a DKIM signature,
  the relay must add it.
- Newsletters carry the headers for one-click unsubscribe.

What you set up, at your relay and in the DNS of the sender's domain.
This is general advice about mail, not a fact about Pisati:

- **SPF**: a DNS record of the sender's domain that names your relay as
  allowed to send for it.
- **DKIM**: the relay signs each message with a key of the sender's
  domain, and the public key is in the domain's DNS. Your relay's
  documentation says how.
- **DMARC**: a DNS record of the sender's domain that says what other
  servers do with mail that fails both checks.

Use a sender address in a domain whose DNS you control. Large mail
providers refuse or hide mail to many people from a domain that lacks
these records.

## Bounces are not read

A bounce is a message that another mail server sends back when it could
not deliver your mail. Bounces go to `smtp.sender`. **Pisati does not
read them.** Someone must read that mailbox, or the bounces are lost.

Pisati learns that an address is bad only when the relay itself refuses
the address while Pisati sends. When the relay has refused a
subscriber's newsletter for good on 3 different days, with no accepted
message between, Pisati removes that subscriber.

So an address that your relay accepts and that bounces later stays on
the list, and each newsletter to it bounces again. To stop that, the
blog's writer removes the subscriber by hand.

## When the relay is down

When Pisati cannot reach the relay, it waits and tries again, with
longer waits each time, and writes each failure to its log.

Mail does not wait for ever:

- A newsletter that could not be sent within 24 hours is dropped. Mail
  about a post that arrives a day late is worse than none.
- A security notice or a service message is dropped after 24 hours too.
- A message that asks someone to reset or to confirm is dropped when
  its link ends: 30 minutes for a password reset, 24 hours for a new
  account address, 72 hours for a subscription or a blog's reply-to
  address.

## Write to your users

Admins write service messages in the admin panel. An operator can send
one with a command:

```bash
pisati mail users --subject "Maintenance on Sunday" \
  --file /var/lib/pisati/message.txt
pisati mail users --subject "About your account" --to bob \
  --file /var/lib/pisati/message.txt
```

- The message goes to every active account that has a confirmed email
  address, or to one account with `--to`.
- The subject has at most 200 characters.
- The text is plain UTF-8, at most 64 KiB. It comes from the file, or
  from standard input when there is no `--file`. The file must be where
  the command can read it: in the examples, that is the state folder.
- The running Pisati sends the messages in the background.
- Use it only for notices the accounts need, never for marketing.
