-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

-- Stage 7b's schema: the API's personal tokens. Each token, the blogs it
-- is limited to, the kinds the security log and the account mail gain,
-- and the site's switch for the API. Every table is STRICT, every
-- timestamp is an INTEGER count of milliseconds since the Unix epoch,
-- UTC, and every column that holds one of a closed set's spellings is
-- checked against the set, as in the migrations before this one.

-- +goose Up

-- A personal token of an account: public_id names it in the panel and in
-- the API's answers, never the token; digest is the SHA-256 of the token,
-- which the site never keeps, and is the only way to find a token. The
-- four may_ columns are what it may do, at least one of them; all_blogs
-- is 1 for a token of every blog its account has, now and later, and 0
-- for one limited to the blogs api_token_blogs names. It is made at
-- created_at and stops working at expires_at; last_used_at is when it was
-- last used, kept to the nearest of the interval the site chooses, NULL
-- before its first use. It ends, by its account's choice or by a reset,
-- at ended_at for the ended_why, both NULL or both set; refused_logged_at
-- is when a refused use of it was last written to the security log, so
-- that the log holds one in a day. A token goes with its account.
CREATE TABLE api_tokens (
    id INTEGER PRIMARY KEY,
    public_id TEXT NOT NULL UNIQUE,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    digest BLOB NOT NULL UNIQUE CHECK (length(digest) = 32),
    may_read INTEGER NOT NULL CHECK (may_read IN (0, 1)),
    may_create INTEGER NOT NULL CHECK (may_create IN (0, 1)),
    may_update INTEGER NOT NULL CHECK (may_update IN (0, 1)),
    may_delete INTEGER NOT NULL CHECK (may_delete IN (0, 1)),
    all_blogs INTEGER NOT NULL CHECK (all_blogs IN (0, 1)),
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL CHECK (expires_at > created_at),
    last_used_at INTEGER,
    ended_at INTEGER,
    ended_why TEXT CHECK (ended_why IN ('revoked', 'reset')),
    refused_logged_at INTEGER,
    CHECK (may_read + may_create + may_update + may_delete > 0),
    CHECK ((ended_at IS NULL) = (ended_why IS NULL))
) STRICT;

-- For an account's tokens, in the order they were made, and the deletion
-- of an account.
CREATE INDEX api_tokens_by_user ON api_tokens (user_id, created_at);

-- For the sweep, which deletes the tokens past their expiry, and the
-- tokens it ended, past their time.
CREATE INDEX api_tokens_by_expiry ON api_tokens (expires_at);
CREATE INDEX api_tokens_by_end ON api_tokens (ended_at);

-- The blogs a token limited to some blogs may reach, each once; a row
-- goes with its token and with its blog.
CREATE TABLE api_token_blogs (
    token_id INTEGER NOT NULL REFERENCES api_tokens (id) ON DELETE CASCADE,
    blog_id INTEGER NOT NULL REFERENCES blogs (id) ON DELETE CASCADE,
    PRIMARY KEY (token_id, blog_id)
) STRICT, WITHOUT ROWID;

-- For the deletion of a blog.
CREATE INDEX api_token_blogs_by_blog ON api_token_blogs (blog_id);

-- The site's switch for the API, 1 (on) until an admin turns it off.
ALTER TABLE site_settings ADD COLUMN api INTEGER NOT NULL DEFAULT 1 CHECK (api IN (0, 1));

-- The security log gains the kinds of a token made, revoked, ended by a
-- reset, and refused. The table is made again, as stage 7a's migration
-- made it, given every row as it was, ID and MAC alike, so that each
-- chain still holds. Nothing refers to security_events, so dropping it
-- moves no other row.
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
        'address-reported', 'password-reset', 'new-blogs-allowed', 'token-made', 'token-revoked', 'tokens-ended',
        'token-refused'
    )),
    method TEXT CHECK (method IN (
        'passkey', 'password+totp', 'password', 'password+recovery', 'recovered', 'provider+mfa',
        'provider+totp', 'provider', 'enrolment'
    )),
    factor TEXT CHECK (factor IN ('passkey', 'password', 'totp')),
    detail TEXT,
    actor TEXT NOT NULL CHECK (actor IN ('account', 'operator-cli', 'admin')),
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

-- The account mail gains the kind of a token made, told to its owner.
-- The table is made again, as stage 7a's migration made it, given every
-- row as it was. Nothing refers to mail_outbox, so dropping it moves no
-- other row.
CREATE TABLE mail_outbox_new (
    id INTEGER PRIMARY KEY,
    kind TEXT NOT NULL CHECK (kind IN (
        'method-changed', 'recovery-used', 'second-step-failed', 'new-browser', 'admin-reset', 'reset',
        'address-confirm', 'address-changing', 'address-removed', 'address-taken', 'address-reported',
        'subscribe-confirm', 'reply-to-confirm', 'test', 'blog-standing', 'admin-digest', 'token-made'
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

INSERT INTO mail_outbox_new (id, kind, user_id, change_id, subscriber_id, blog_id, post_id, notice_id, detail,
    created_at, cutoff_at, tries, next_at)
SELECT id, kind, user_id, change_id, subscriber_id, blog_id, post_id, notice_id, detail, created_at, cutoff_at, tries,
    next_at
FROM mail_outbox;

DROP TABLE mail_outbox;

ALTER TABLE mail_outbox_new RENAME TO mail_outbox;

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
