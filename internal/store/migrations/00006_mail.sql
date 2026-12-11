-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

-- Stage 5's schema: mail. The site's switch for subscriptions and each
-- blog's newsletter settings, the key mail's lookups and unsubscribe links
-- are made under, the accounts' addresses and their changes, reset links,
-- each blog's subscribers and reply-to address, the windows that limit
-- mail to one address, the account mail waiting to be sent, and the
-- newsletters and admin messages sent in chunks. Every table is STRICT,
-- every timestamp is an INTEGER count of milliseconds since the Unix
-- epoch, UTC, and every column that holds one of a closed set's spellings
-- is checked against the set, as in the migrations before this one. Every
-- address is sealed with the keyring for its row, and found by its keyed
-- hash, a lookup of 32 bytes, never by itself; every token is kept only as
-- its SHA-256. No table holds the address of a visitor's computer.

-- +goose Up

-- The site's switch for subscriptions, 0 (off) or 1 (on), on until the
-- operator turns it off.
ALTER TABLE site_settings ADD COLUMN subscriptions INTEGER NOT NULL DEFAULT 1 CHECK (subscriptions IN (0, 1));

-- A blog's newsletter: whether its owner offers it, as HTML or plain
-- text, with each post whole or its excerpt, held for so many minutes
-- after a post goes public, with the postal address its footer shows,
-- none when empty.
ALTER TABLE blogs ADD COLUMN mail_on INTEGER NOT NULL DEFAULT 0 CHECK (mail_on IN (0, 1));
ALTER TABLE blogs ADD COLUMN mail_format TEXT NOT NULL DEFAULT 'html' CHECK (mail_format IN ('html', 'text'));
ALTER TABLE blogs ADD COLUMN mail_length TEXT NOT NULL DEFAULT 'full' CHECK (mail_length IN ('full', 'excerpt'));
ALTER TABLE blogs ADD COLUMN mail_hold_minutes INTEGER NOT NULL DEFAULT 10 CHECK (mail_hold_minutes BETWEEN 0 AND 1440);
ALTER TABLE blogs ADD COLUMN mail_postal TEXT NOT NULL DEFAULT '' CHECK (length(mail_postal) <= 300);

-- Whether a post's writer chose not to email it.
ALTER TABLE posts ADD COLUMN mail_skip INTEGER NOT NULL DEFAULT 0 CHECK (mail_skip IN (0, 1));

-- The security log gains the kinds of an address added, changed, removed
-- and reported, and of a password reset by mail. The table is made again,
-- as stage 2's migration made it, given every row as it was, ID and MAC
-- alike, so that each chain still holds. Nothing refers to
-- security_events, so dropping it moves no other row.
CREATE TABLE security_events_new (
    id INTEGER PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    seq INTEGER NOT NULL CHECK (seq > 0),
    prev_mac BLOB NOT NULL CHECK (length(prev_mac) = 32),
    mac BLOB NOT NULL CHECK (length(mac) = 32),
    kind TEXT NOT NULL CHECK (kind IN (
        'account-created', 'signed-in', 'method-added', 'method-removed', 'password-changed',
        'recovery-codes-made', 'recovery-code-used', 'recovery-completed', 'provider-linked',
        'provider-unlinked', 'session-revoked', 'other-sessions-revoked', 'signed-out-everywhere',
        'exported', 'role-changed', 'disabled', 'enabled', 'reset', 'became-owner', 'gave-ownership',
        'approved', 'share-made', 'share-withdrawn', 'address-added', 'address-changed', 'address-removed',
        'address-reported', 'password-reset'
    )),
    method TEXT CHECK (method IN (
        'passkey', 'password+totp', 'password', 'password+recovery', 'recovered', 'provider+mfa',
        'provider+totp', 'provider', 'enrolment'
    )),
    factor TEXT CHECK (factor IN ('passkey', 'password', 'totp')),
    detail TEXT,
    actor TEXT NOT NULL CHECK (actor IN ('account', 'operator-cli')),
    agent_browser TEXT CHECK (agent_browser IN ('other', 'firefox', 'chrome', 'safari', 'edge', 'opera', 'samsung')),
    agent_system TEXT CHECK (agent_system IN ('other', 'windows', 'macos', 'ios', 'android', 'linux', 'chromeos')),
    at INTEGER NOT NULL,
    UNIQUE (user_id, seq)
) STRICT;

INSERT INTO security_events_new (id, user_id, seq, prev_mac, mac, kind, method, factor, detail, actor, agent_browser,
    agent_system, at)
SELECT id, user_id, seq, prev_mac, mac, kind, method, factor, detail, actor, agent_browser, agent_system, at
FROM security_events;

DROP TABLE security_events;

ALTER TABLE security_events_new RENAME TO security_events;

-- For an account's log, newest first.
CREATE INDEX security_events_by_user ON security_events (user_id, at);

-- For the sweep, which finds the accounts with an event past its
-- retention by that event's time.
CREATE INDEX security_events_by_time ON security_events (at);

-- The notices gain the kind of an address added, changed or removed. The
-- table is made again, and so is notice_dismissals, which refers to it:
-- the store runs with foreign keys on, and inside the migration's
-- transaction they cannot be turned off, so dropping notices while a
-- table referred to it would delete every dismissal. Each new table is
-- given every row of the old, the notices first; the old dismissals go
-- before the old notices; and renaming notices_new makes the new
-- dismissals refer to notices.
CREATE TABLE notices_new (
    id INTEGER PRIMARY KEY,
    public_id TEXT NOT NULL UNIQUE,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('method-changed', 'recovery', 'second-step-failed', 'new-browser', 'address-changed')),
    agent_browser TEXT CHECK (agent_browser IN ('other', 'firefox', 'chrome', 'safari', 'edge', 'opera', 'samsung')),
    agent_system TEXT CHECK (agent_system IN ('other', 'windows', 'macos', 'ios', 'android', 'linux', 'chromeos')),
    withdrawn_by BLOB,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    CHECK ((kind IN ('second-step-failed', 'new-browser')) = (agent_browser IS NOT NULL AND agent_system IS NOT NULL)),
    CHECK ((agent_browser IS NULL) = (agent_system IS NULL)),
    CHECK (withdrawn_by IS NULL OR kind = 'second-step-failed')
) STRICT;

INSERT INTO notices_new (id, public_id, user_id, kind, agent_browser, agent_system, withdrawn_by, created_at, expires_at)
SELECT id, public_id, user_id, kind, agent_browser, agent_system, withdrawn_by, created_at, expires_at
FROM notices;

CREATE TABLE notice_dismissals_new (
    notice_id INTEGER NOT NULL REFERENCES notices_new (id) ON DELETE CASCADE,
    session_id INTEGER NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    PRIMARY KEY (notice_id, session_id)
) STRICT, WITHOUT ROWID;

INSERT INTO notice_dismissals_new (notice_id, session_id)
SELECT notice_id, session_id FROM notice_dismissals;

DROP TABLE notice_dismissals;

DROP TABLE notices;

ALTER TABLE notices_new RENAME TO notices;

ALTER TABLE notice_dismissals_new RENAME TO notice_dismissals;

CREATE INDEX notices_by_user ON notices (user_id);

-- For the notices a sign-in withdraws: withdrawn_by is the ID's hash of
-- the flow that replaced, in the same browser, the second step a notice
-- tells of, and a sign-in to the account by that flow withdraws it.
CREATE INDEX notices_by_withdrawer ON notices (withdrawn_by) WHERE withdrawn_by IS NOT NULL;

-- For the sweep, which deletes the notices that have expired.
CREATE INDEX notices_by_expiry ON notices (expires_at);

-- For the end of a session, which deletes its dismissals.
CREATE INDEX notice_dismissals_by_session ON notice_dismissals (session_id);

-- The key mail's lookups and unsubscribe links are made under: one row,
-- made when Pisati first needs it, 32 random bytes sealed with the keyring
-- for this row. Two keys are derived from it, one for the keyed hash of
-- each address, account and name a window or a table looks up, and one
-- for the MAC of each unsubscribe link.
CREATE TABLE mail_key (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    sealed BLOB NOT NULL
) STRICT;

-- Each account's confirmed address, sealed for the account's row, and its
-- keyed hash, which no two accounts share. An address waiting for its
-- confirmation is an address change, never a row here.
CREATE TABLE account_addresses (
    user_id INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    address BLOB NOT NULL,
    lookup BLOB NOT NULL UNIQUE CHECK (length(lookup) = 32),
    confirmed_at INTEGER NOT NULL
) STRICT, WITHOUT ROWID;

-- The changes of an account's address: an add, which has no old address;
-- a change, which has both; and a removal, which has no new one and takes
-- effect at once. Each address is sealed for the change's row. A change
-- waits for its confirmation until confirm_by, by the token its
-- confirmation link carries; the old address's notice carries the token
-- of its report link, which works until report_by. Each token is made
-- when its message is sent, and the confirm token goes once the change is
-- confirmed. An account has at most one change waiting. A report ends
-- the change it reports and every later change of the account, at
-- ended_at: neither of their links works again.
CREATE TABLE address_changes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    public_id TEXT NOT NULL UNIQUE,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('add', 'change', 'remove')),
    new_address BLOB,
    new_lookup BLOB CHECK (new_lookup IS NULL OR length(new_lookup) = 32),
    old_address BLOB,
    confirm_token BLOB UNIQUE CHECK (confirm_token IS NULL OR length(confirm_token) = 32),
    report_token BLOB UNIQUE CHECK (report_token IS NULL OR length(report_token) = 32),
    created_at INTEGER NOT NULL,
    confirm_by INTEGER NOT NULL,
    report_by INTEGER NOT NULL,
    confirmed_at INTEGER,
    ended_at INTEGER,
    CHECK ((new_address IS NULL) = (new_lookup IS NULL)),
    CHECK ((kind = 'remove') = (new_address IS NULL)),
    CHECK ((kind = 'add') = (old_address IS NULL)),
    CHECK (confirmed_at IS NULL OR confirm_token IS NULL),
    CHECK (ended_at IS NULL OR (confirmed_at IS NOT NULL AND confirm_token IS NULL AND report_token IS NULL))
) STRICT;

-- One change waiting an account.
CREATE UNIQUE INDEX address_changes_one_pending ON address_changes (user_id) WHERE confirmed_at IS NULL;

-- For an account's changes, and the deletion of the account.
CREATE INDEX address_changes_by_user ON address_changes (user_id);

-- For the sweep, which deletes the changes past their report links.
CREATE INDEX address_changes_by_report ON address_changes (report_by);

-- Each account's reset link, one at a time: a new one replaces it.
CREATE TABLE reset_tokens (
    user_id INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    token BLOB NOT NULL UNIQUE CHECK (length(token) = 32),
    made_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
) STRICT, WITHOUT ROWID;

-- For the sweep, which deletes the links that have expired.
CREATE INDEX reset_tokens_by_expiry ON reset_tokens (expires_at);

-- Each blog's subscribers. A subscriber is an address, sealed for its
-- row and found by its keyed hash, or, on a members-only site, a member,
-- whose mail goes to the account's confirmed address: one or the other,
-- never both, and each at most once a blog. An address waits for its
-- confirmation until expires_at, by the token its confirmation link
-- carries; once confirmed it has no token and no end, and has the nonce
-- its unsubscribe link is made from. A member is confirmed when the row
-- is made. refusal_days counts the UTC days on which the relay refused a
-- message to it, the last of them last_refusal_day.
CREATE TABLE subscribers (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    public_id TEXT NOT NULL UNIQUE,
    blog_id INTEGER NOT NULL REFERENCES blogs (id) ON DELETE CASCADE,
    user_id INTEGER REFERENCES users (id) ON DELETE CASCADE,
    address BLOB,
    lookup BLOB CHECK (lookup IS NULL OR length(lookup) = 32),
    confirm_token BLOB UNIQUE CHECK (confirm_token IS NULL OR length(confirm_token) = 32),
    nonce BLOB CHECK (nonce IS NULL OR length(nonce) = 16),
    created_at INTEGER NOT NULL,
    expires_at INTEGER,
    confirmed_at INTEGER,
    refusal_days INTEGER NOT NULL DEFAULT 0 CHECK (refusal_days >= 0),
    last_refusal_day INTEGER,
    UNIQUE (blog_id, lookup),
    CHECK ((address IS NULL) = (lookup IS NULL)),
    CHECK ((address IS NULL) != (user_id IS NULL)),
    CHECK ((confirmed_at IS NULL) = (expires_at IS NOT NULL)),
    CHECK ((confirmed_at IS NULL) = (nonce IS NULL)),
    CHECK (confirmed_at IS NULL OR confirm_token IS NULL)
) STRICT;

-- For a blog's confirmed subscribers: their count, their pages and the
-- newsletter's recipients.
CREATE INDEX subscribers_by_blog ON subscribers (blog_id, confirmed_at);

-- For the sweep, which deletes the addresses never confirmed in time.
CREATE INDEX subscribers_by_expiry ON subscribers (expires_at) WHERE expires_at IS NOT NULL;

-- One subscription for each member and blog.
CREATE UNIQUE INDEX subscribers_one_member ON subscribers (blog_id, user_id) WHERE user_id IS NOT NULL;

-- For a member's subscriptions, which go when the member's address or
-- account does.
CREATE INDEX subscribers_by_user ON subscribers (user_id);

-- Each blog's reply-to address, sealed for the blog's row. A new one
-- waits for its confirmation until expires_at, by the token its
-- confirmation link carries, made when the link is sent; once confirmed
-- it has neither.
CREATE TABLE blog_reply_to (
    blog_id INTEGER PRIMARY KEY REFERENCES blogs (id) ON DELETE CASCADE,
    address BLOB NOT NULL,
    token BLOB UNIQUE CHECK (token IS NULL OR length(token) = 32),
    expires_at INTEGER,
    confirmed_at INTEGER,
    CHECK (confirmed_at IS NULL OR (token IS NULL AND expires_at IS NULL)),
    CHECK (token IS NULL OR expires_at IS NOT NULL)
) STRICT, WITHOUT ROWID;

-- For the sweep, which deletes the addresses never confirmed in time.
CREATE INDEX blog_reply_to_by_expiry ON blog_reply_to (expires_at) WHERE expires_at IS NOT NULL;

-- The windows that limit mail of one purpose to one address, account or
-- name, by its keyed hash: count messages since window_start, the last
-- request at last_at. Every request of the purpose writes its row,
-- whether or not a message goes.
CREATE TABLE mail_windows (
    lookup BLOB NOT NULL CHECK (length(lookup) = 32),
    purpose TEXT NOT NULL CHECK (purpose IN ('subscribe', 'reset', 'taken', 'change', 'test', 'reply-to')),
    count INTEGER NOT NULL CHECK (count >= 0),
    window_start INTEGER NOT NULL,
    last_at INTEGER NOT NULL,
    PRIMARY KEY (lookup, purpose)
) STRICT, WITHOUT ROWID;

-- For the sweep, which deletes the windows long past.
CREATE INDEX mail_windows_by_last ON mail_windows (last_at);

-- The text of an admin message, until its mailing ends.
CREATE TABLE admin_messages (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    subject TEXT NOT NULL CHECK (length(subject) BETWEEN 1 AND 200),
    body BLOB CHECK (body IS NULL OR length(body) <= 65536),
    created_at INTEGER NOT NULL
) STRICT;

-- The mail sent in chunks: a post's newsletter, at most one a post, or an
-- admin message. It waits until due_at, is sent, and ends sent, partly
-- sent or dropped, with the reason when not all went; past cutoff_at what
-- is left is dropped. Its subject and parts are rendered once, when it
-- starts sending, with placeholder, made for it alone, where each
-- recipient's unsubscribe link goes. It keeps only counts of what went,
-- never who got it.
CREATE TABLE mailings (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    public_id TEXT NOT NULL UNIQUE,
    kind TEXT NOT NULL CHECK (kind IN ('newsletter', 'admin')),
    post_id INTEGER UNIQUE REFERENCES posts (id) ON DELETE CASCADE,
    blog_id INTEGER REFERENCES blogs (id) ON DELETE CASCADE,
    message_id INTEGER REFERENCES admin_messages (id) ON DELETE CASCADE,
    state TEXT NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'sending', 'sent', 'partly', 'dropped')),
    reason TEXT NOT NULL DEFAULT '' CHECK (reason IN (
        '', 'mail-off', 'site-off', 'blog-off', 'not-public', 'writer-off', 'skipped', 'relay-failing', 'no-smtputf8'
    )),
    due_at INTEGER NOT NULL,
    cutoff_at INTEGER NOT NULL,
    subject TEXT,
    html BLOB,
    text BLOB,
    placeholder TEXT,
    total INTEGER NOT NULL DEFAULT 0 CHECK (total >= 0),
    sent INTEGER NOT NULL DEFAULT 0 CHECK (sent >= 0),
    refused INTEGER NOT NULL DEFAULT 0 CHECK (refused >= 0),
    dropped INTEGER NOT NULL DEFAULT 0 CHECK (dropped >= 0),
    finished_at INTEGER,
    CHECK (kind <> 'newsletter' OR (post_id IS NOT NULL AND blog_id IS NOT NULL AND message_id IS NULL)),
    CHECK (kind <> 'admin' OR (message_id IS NOT NULL AND post_id IS NULL AND blog_id IS NULL)),
    CHECK ((state IN ('sent', 'partly', 'dropped')) = (finished_at IS NOT NULL))
) STRICT;

-- For the deletion of a blog, and of an admin message.
CREATE INDEX mailings_by_blog ON mailings (blog_id);
CREATE INDEX mailings_by_message ON mailings (message_id);

-- For the sweep, which ends the mailings left unfinished past their
-- cut-off.
CREATE INDEX mailings_open ON mailings (cutoff_at) WHERE finished_at IS NULL;

-- Who a mailing is still to reach, a chunk at a time: a subscriber of a
-- newsletter, or an account of an admin message, each once. A row goes as
-- soon as the relay accepts or refuses its message; tries counts the
-- relay's temporary refusals and failures while it waits.
CREATE TABLE mailing_recipients (
    id INTEGER PRIMARY KEY,
    mailing_id INTEGER NOT NULL REFERENCES mailings (id) ON DELETE CASCADE,
    chunk INTEGER NOT NULL CHECK (chunk >= 0),
    subscriber_id INTEGER REFERENCES subscribers (id) ON DELETE CASCADE,
    user_id INTEGER REFERENCES users (id) ON DELETE CASCADE,
    tries INTEGER NOT NULL DEFAULT 0 CHECK (tries >= 0),
    CHECK ((subscriber_id IS NULL) != (user_id IS NULL))
) STRICT;

-- Each subscriber, and each account, once a mailing.
CREATE UNIQUE INDEX mailing_recipients_one_subscriber ON mailing_recipients (mailing_id, subscriber_id)
    WHERE subscriber_id IS NOT NULL;
CREATE UNIQUE INDEX mailing_recipients_one_account ON mailing_recipients (mailing_id, user_id) WHERE user_id IS NOT NULL;

-- For a chunk's recipients, and whether any are left.
CREATE INDEX mailing_recipients_by_chunk ON mailing_recipients (mailing_id, chunk);

-- For the deletion of a subscriber, and of an account.
CREATE INDEX mailing_recipients_by_subscriber ON mailing_recipients (subscriber_id);
CREATE INDEX mailing_recipients_by_user ON mailing_recipients (user_id);

-- Each account and blog message waiting to be sent: its kind, and what it
-- is about, by internal ID, each row going with any of them; detail is a
-- closed value its kind reads. It is tried at next_at, and dropped past
-- cutoff_at.
CREATE TABLE mail_outbox (
    id INTEGER PRIMARY KEY,
    kind TEXT NOT NULL CHECK (kind IN (
        'method-changed', 'recovery-used', 'second-step-failed', 'new-browser', 'admin-reset', 'reset',
        'address-confirm', 'address-changing', 'address-removed', 'address-taken', 'address-reported',
        'subscribe-confirm', 'reply-to-confirm', 'test'
    )),
    user_id INTEGER REFERENCES users (id) ON DELETE CASCADE,
    change_id INTEGER REFERENCES address_changes (id) ON DELETE CASCADE,
    subscriber_id INTEGER REFERENCES subscribers (id) ON DELETE CASCADE,
    blog_id INTEGER REFERENCES blogs (id) ON DELETE CASCADE,
    post_id INTEGER REFERENCES posts (id) ON DELETE CASCADE,
    notice_id INTEGER REFERENCES notices (id) ON DELETE CASCADE,
    detail TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    cutoff_at INTEGER NOT NULL,
    tries INTEGER NOT NULL DEFAULT 0 CHECK (tries >= 0),
    next_at INTEGER NOT NULL
) STRICT;

-- For the messages due, oldest first.
CREATE INDEX mail_outbox_by_next ON mail_outbox (next_at);

-- For the sweep, which deletes the messages past their cut-off while mail
-- is off.
CREATE INDEX mail_outbox_by_cutoff ON mail_outbox (cutoff_at);

-- For the deletion of each thing a message is about.
CREATE INDEX mail_outbox_by_user ON mail_outbox (user_id);
CREATE INDEX mail_outbox_by_change ON mail_outbox (change_id);
CREATE INDEX mail_outbox_by_subscriber ON mail_outbox (subscriber_id);
CREATE INDEX mail_outbox_by_blog ON mail_outbox (blog_id);
CREATE INDEX mail_outbox_by_post ON mail_outbox (post_id);
CREATE INDEX mail_outbox_by_notice ON mail_outbox (notice_id);
