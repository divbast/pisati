-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

-- +goose Up

CREATE TABLE api_tokens_new (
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
    may_draft INTEGER NOT NULL DEFAULT 0 CHECK (may_draft IN (0, 1)),
    app_client_id TEXT,
    app_name TEXT,
    CHECK ((app_client_id IS NULL) = (app_name IS NULL)),
    CHECK (may_read + may_create + may_update + may_delete + may_draft > 0),
    CHECK ((ended_at IS NULL) = (ended_why IS NULL))
) STRICT;

INSERT INTO api_tokens_new (id, public_id, user_id, name, digest, may_read, may_create, may_update, may_delete, all_blogs, created_at, expires_at, last_used_at, ended_at, ended_why, refused_logged_at)
SELECT id, public_id, user_id, name, digest, may_read, may_create, may_update, may_delete, all_blogs, created_at, expires_at, last_used_at, ended_at, ended_why, refused_logged_at FROM api_tokens;

-- Save the child rows before dropping their parent with foreign keys enabled.
CREATE TABLE saved_token_blogs (token_id INTEGER NOT NULL, blog_id INTEGER NOT NULL) STRICT;
INSERT INTO saved_token_blogs SELECT token_id, blog_id FROM api_token_blogs;
DROP TABLE api_token_blogs;
DROP TABLE api_tokens;
ALTER TABLE api_tokens_new RENAME TO api_tokens;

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

INSERT INTO api_token_blogs SELECT token_id, blog_id FROM saved_token_blogs;
DROP TABLE saved_token_blogs;

ALTER TABLE site_settings ADD COLUMN apps INTEGER NOT NULL DEFAULT 0 CHECK (apps IN (0, 1));

CREATE TABLE app_codes (
    id INTEGER PRIMARY KEY,
    digest BLOB NOT NULL UNIQUE CHECK (length(digest) = 32),
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    blog_id INTEGER NOT NULL REFERENCES blogs (id) ON DELETE CASCADE,
    client_id TEXT NOT NULL,
    client_name TEXT NOT NULL,
    redirect_uri TEXT NOT NULL,
    challenge TEXT NOT NULL,
    may_read INTEGER NOT NULL CHECK (may_read IN (0, 1)),
    may_create INTEGER NOT NULL CHECK (may_create IN (0, 1)),
    may_update INTEGER NOT NULL CHECK (may_update IN (0, 1)),
    may_delete INTEGER NOT NULL CHECK (may_delete IN (0, 1)),
    may_draft INTEGER NOT NULL CHECK (may_draft IN (0, 1)),
    profile INTEGER NOT NULL CHECK (profile IN (0, 1)),
    life TEXT,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL CHECK (expires_at > created_at),
    used_at INTEGER,
    token_id INTEGER REFERENCES api_tokens (id) ON DELETE SET NULL,
    CHECK ((life IS NULL) = (may_read + may_create + may_update + may_delete + may_draft = 0))
) STRICT;

-- Foreign-key checks on account and blog deletion use these indexes.
CREATE INDEX app_codes_by_user ON app_codes (user_id);
CREATE INDEX app_codes_by_blog ON app_codes (blog_id);
CREATE INDEX app_codes_by_time ON app_codes (created_at);
CREATE INDEX app_codes_by_token ON app_codes (token_id);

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
        'token-refused', 'app-approved', 'app-signed-in', 'token-code-reused'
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
