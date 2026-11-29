-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

-- Accounts, the ways they sign in, their sessions, the site's settings,
-- each account's security log, and the keyset that holds the data keys.
-- Every table is STRICT, every timestamp is an INTEGER count of
-- milliseconds since the Unix epoch, UTC, and every column that holds one
-- of a closed set's spellings is checked against the set. A row that
-- belongs to an account goes with it: its foreign key deletes it with the
-- account (ON DELETE CASCADE) unless it says otherwise, and each such key
-- leads an index, so that the deletion, and each account's lists, find
-- the rows without reading the whole table. Only a deleted account's
-- username stays, as its tombstone.

-- +goose Up

-- One row an account. Its username is held in lower case, and is never
-- given to another account once this one is gone (username_tombstones).
-- AUTOINCREMENT keeps a deleted account's ID from ever going to a new
-- one, so that an ID names one account for as long as the database lives.
-- origin is how the account was made; invite_id the invite that made it,
-- while that invite is kept. webauthn_handle is the random user handle its
-- passkeys carry, which names no one. password_hash, totp_secret and
-- totp_last_step are NULL until the account has a password or a TOTP key;
-- enrolled_at is NULL until the account has set up how it signs in.
-- totp_drift is how far the code last accepted was from the step it was
-- checked in: 0 for that step's code, -1 for the step before's. It is a
-- record alone, and never moves which codes are taken. totp_recovered_at
-- is when a recovery set the TOTP key up, NULL for a key set up any other
-- way: such a key confirms who its user is, as a step-up does, only a day
-- after. first_signed_in_at
-- is when the account first finished a sign-in, NULL until then: a new
-- account's first sign-in tells of no new browser. The log_ columns are
-- the head of the account's security log's chain: the number of its
-- newest entry and that entry's MAC, NULL before the first; the highest
-- number the retention's sweep removed; and the head's own MAC over the
-- three, under the key security_log_key holds, NULL before the first
-- entry.
CREATE TABLE users (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    public_id TEXT NOT NULL UNIQUE,
    username TEXT NOT NULL UNIQUE,
    role TEXT NOT NULL CHECK (role IN ('owner', 'admin', 'trusted', 'user')),
    state TEXT NOT NULL CHECK (state IN ('pending', 'active', 'disabled')),
    origin TEXT NOT NULL CHECK (origin IN ('cli', 'setup', 'signup', 'invite', 'provider')),
    invite_id INTEGER REFERENCES invites (id) ON DELETE SET NULL,
    webauthn_handle BLOB NOT NULL UNIQUE,
    password_hash TEXT,
    totp_secret BLOB,
    totp_last_step INTEGER,
    totp_drift INTEGER NOT NULL DEFAULT 0 CHECK (totp_drift IN (-1, 0)),
    totp_recovered_at INTEGER CHECK (totp_recovered_at IS NULL OR totp_secret IS NOT NULL),
    application_note TEXT,
    created_at INTEGER NOT NULL,
    enrolled_at INTEGER,
    first_signed_in_at INTEGER,
    log_seq INTEGER NOT NULL DEFAULT 0 CHECK (log_seq >= 0),
    log_mac BLOB CHECK (length(log_mac) = 32),
    log_swept INTEGER NOT NULL DEFAULT 0 CHECK (log_swept BETWEEN 0 AND log_seq),
    log_head_mac BLOB CHECK (length(log_head_mac) = 32)
) STRICT;

-- The site has one owner at most: a transfer of ownership demotes the
-- owner before it promotes the next, in one transaction.
CREATE UNIQUE INDEX users_one_owner ON users (role) WHERE role = 'owner';

-- For the accounts of a role, whose invites a change of the site's
-- settings may withdraw.
CREATE INDEX users_by_role ON users (role);

-- For the accounts an invite made, which lose it when it is deleted, and
-- for the sweep, which gives back the use of an invite whose account it
-- deletes.
CREATE INDEX users_by_invite ON users (invite_id);

-- The usernames of deleted accounts, which no account may take again.
CREATE TABLE username_tombstones (
    username TEXT PRIMARY KEY
) STRICT, WITHOUT ROWID;

-- The site's settings that the operator changes with the CLI: one row, which
-- starts as the defaults.
CREATE TABLE site_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    signup_mode TEXT NOT NULL DEFAULT 'closed' CHECK (signup_mode IN ('closed', 'approval', 'open')),
    invite_makers TEXT NOT NULL DEFAULT 'admins' CHECK (invite_makers IN ('admins', 'everyone'))
) STRICT;

INSERT INTO site_settings (id) VALUES (1);

-- An account's recovery codes, each kept only as its hash.
CREATE TABLE recovery_codes (
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    code_hash BLOB NOT NULL,
    PRIMARY KEY (user_id, code_hash)
) STRICT, WITHOUT ROWID;

-- An account's passkeys: each WebAuthn credential, as the library stores
-- it, with the name its user gave it. recovered_at is when a recovery
-- added the passkey, NULL for one added any other way: such a passkey
-- confirms who its user is, as a step-up does, only a day after.
CREATE TABLE passkeys (
    id INTEGER PRIMARY KEY,
    public_id TEXT NOT NULL UNIQUE,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    credential_id BLOB NOT NULL UNIQUE,
    credential BLOB NOT NULL,
    name TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    last_used_at INTEGER,
    recovered_at INTEGER
) STRICT;

CREATE INDEX passkeys_by_user ON passkeys (user_id);

-- The OIDC provider accounts linked to an account: one a provider, and
-- each provider account linked to one account at most.
CREATE TABLE oidc_identities (
    id INTEGER PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    issuer TEXT NOT NULL,
    subject TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    UNIQUE (issuer, subject),
    UNIQUE (user_id, issuer)
) STRICT;

-- Invites, each kept only as its token's hash. An account made one, or the
-- operator did, with the CLI, and an invite has a maker exactly when an
-- account made it. uses counts the accounts it has made, and last_used_at
-- is when it last made one, NULL until it has: an invite used up ended
-- then, as one withdrawn ended at revoked_at, and one run out of time at
-- expires_at.
CREATE TABLE invites (
    id INTEGER PRIMARY KEY,
    public_id TEXT NOT NULL UNIQUE,
    token_hash BLOB NOT NULL UNIQUE,
    maker_id INTEGER REFERENCES users (id) ON DELETE CASCADE,
    made_by TEXT NOT NULL CHECK (made_by IN ('user', 'operator')),
    max_uses INTEGER NOT NULL CHECK (max_uses BETWEEN 1 AND 100),
    uses INTEGER NOT NULL DEFAULT 0 CHECK (uses BETWEEN 0 AND max_uses),
    expires_at INTEGER NOT NULL,
    revoked_at INTEGER,
    last_used_at INTEGER,
    created_at INTEGER NOT NULL,
    CHECK ((made_by = 'user') = (maker_id IS NOT NULL))
) STRICT;

CREATE INDEX invites_by_maker ON invites (maker_id);

-- For the sweep, which deletes the invites that ended long enough ago:
-- an invite ends when it runs out of time, is withdrawn, or has its last
-- use taken, whichever comes first, and SweepInvites asks by that end in
-- these words.
CREATE INDEX invites_by_end ON invites (min(
    expires_at,
    coalesce(revoked_at, expires_at),
    CASE WHEN uses >= max_uses THEN coalesce(last_used_at, expires_at) ELSE expires_at END
));

-- The one-time links the CLI prints, each kept only as its token's hash:
-- one that sets up a new account (enrol), or one that, once it is used,
-- resets an account's password (password) or every way it signs in
-- (methods). An account has one at most: a new link replaces the one
-- before.
CREATE TABLE one_time_links (
    id INTEGER PRIMARY KEY,
    token_hash BLOB NOT NULL UNIQUE,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    purpose TEXT NOT NULL CHECK (purpose IN ('enrol', 'password', 'methods')),
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
) STRICT;

CREATE UNIQUE INDEX one_time_links_by_user ON one_time_links (user_id);

-- For the sweep, which deletes the links past their lifetime.
CREATE INDEX one_time_links_by_expiry ON one_time_links (expires_at);

-- The steps of a sign-in or a set-up in progress, one a browser, each
-- named by its ID's hash. payload is sealed with the keyring. The browser
-- and system are a coarse reading of the User-Agent the flow was started
-- from, never the string, which a notice of a second step never finished
-- names. first_factor is what a second step's sign-in proved before it,
-- as its sealed state says too, and NULL for every other kind, so that
-- the sweep tells a password's unfinished step from the provider's.
-- prev_hash is the ID's hash of the flow this one replaced in its browser,
-- NULL for none, so that a step begun twice at once in one browser leaves
-- one step, not two.
CREATE TABLE flows (
    id INTEGER PRIMARY KEY,
    id_hash BLOB NOT NULL UNIQUE,
    kind TEXT NOT NULL CHECK (kind IN ('second-step', 'totp-setup', 'passkey', 'provider', 'new-codes', 'provider-account', 'invite')),
    user_id INTEGER REFERENCES users (id) ON DELETE CASCADE,
    payload BLOB NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    spent_at INTEGER,
    first_factor TEXT CHECK (first_factor IN ('password', 'provider')),
    agent_browser TEXT NOT NULL CHECK (agent_browser IN ('other', 'firefox', 'chrome', 'safari', 'edge', 'opera', 'samsung')),
    agent_system TEXT NOT NULL CHECK (agent_system IN ('other', 'windows', 'macos', 'ios', 'android', 'linux', 'chromeos')),
    prev_hash BLOB,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    CHECK ((kind = 'second-step') = (first_factor IS NOT NULL))
) STRICT;

CREATE INDEX flows_by_user ON flows (user_id);

-- For the second steps a browser began from the same flow, which a new
-- one replaces.
CREATE INDEX flows_by_prev ON flows (prev_hash) WHERE prev_hash IS NOT NULL;

-- For the sweep, which deletes the flows that have expired.
CREATE INDEX flows_by_expiry ON flows (expires_at);

-- The failed sign-ins the throttle counts against each name typed at
-- sign-in, whether or not an account has it, so that every name is kept,
-- judged and forgotten alike. A name is kept as its HMAC-SHA-256 under
-- the key throttle_key holds, never as itself. A row with no failures is
-- deleted rather than kept.
CREATE TABLE name_failures (
    name_hash BLOB PRIMARY KEY,
    failures INTEGER NOT NULL,
    last_failed_at INTEGER NOT NULL
) STRICT, WITHOUT ROWID;

-- For the sweep, which deletes the failures the throttle has forgotten,
-- and for the cap, which drops the names whose last failure is the
-- oldest.
CREATE INDEX name_failures_by_time ON name_failures (last_failed_at);

-- How many names name_failures holds, kept by the two triggers below, so
-- that the cap reads one row rather than counting the table.
CREATE TABLE name_failure_count (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    names INTEGER NOT NULL
) STRICT;

INSERT INTO name_failure_count (id, names) VALUES (1, 0);

-- +goose StatementBegin
CREATE TRIGGER name_failures_counted AFTER INSERT ON name_failures BEGIN
    UPDATE name_failure_count SET names = names + 1 WHERE id = 1;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER name_failures_uncounted AFTER DELETE ON name_failures BEGIN
    UPDATE name_failure_count SET names = names - 1 WHERE id = 1;
END;
-- +goose StatementEnd

-- The key the names in name_failures are kept under: one row, made at the
-- first failure the throttle counts, 32 random bytes sealed with the
-- keyring for this row.
CREATE TABLE throttle_key (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    sealed BLOB NOT NULL
) STRICT;

-- The pepper every password hash is made under: one row, made when Pisati
-- first needs it, 32 random bytes sealed with the keyring for this row, so
-- that a copy of the database without the main key holds hashes no one
-- can check a guess against. Its id is its version, which each hash names.
CREATE TABLE password_pepper (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    sealed BLOB NOT NULL
) STRICT;

-- The key each account's security log is chained under: one row, made
-- when Pisati first needs it, 32 random bytes sealed with the keyring for
-- this row, and apart from the pepper. Every entry of the log carries an
-- HMAC-SHA-256 under it, so that whoever changes the database without the
-- main key cannot change, add or remove an entry unseen.
CREATE TABLE security_log_key (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    sealed BLOB NOT NULL
) STRICT;

-- The browsers that have signed in to an account, by their device
-- cookie's hash, each with its own count of failed sign-ins.
-- last_failed_at is NULL while it has none; created_at is when the
-- browser first signed in to the account, and expires_at a lifetime
-- after its last sign-in, which renews it.
CREATE TABLE device_cookies (
    token_hash BLOB NOT NULL,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    failures INTEGER NOT NULL DEFAULT 0,
    last_failed_at INTEGER,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    PRIMARY KEY (token_hash, user_id)
) STRICT, WITHOUT ROWID;

CREATE INDEX device_cookies_by_user ON device_cookies (user_id);

-- For the sweep, which deletes the rows past their lifetime.
CREATE INDEX device_cookies_by_expiry ON device_cookies (expires_at);

-- Each account's security log: what happened to its sign-in methods and
-- its sessions, who did it, from which browser and system, and never an
-- IP address. method is the method of a sign-in, factor the factor added
-- or removed, and detail what else the kind of event names, such as the
-- role given. The browser and system are NULL for the operator's actions.
-- Each account's events form a chain: seq numbers them 1, 2, 3 and on, in
-- the order they were made; prev_mac is the MAC of the one before, 32 zero
-- bytes for the first; and mac is the event's own, an HMAC-SHA-256 under
-- the key security_log_key holds, over the account's ID, seq, prev_mac and
-- every other column. The account's row holds the chain's head.
CREATE TABLE security_events (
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
        'approved'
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

-- For an account's log, newest first.
CREATE INDEX security_events_by_user ON security_events (user_id, at);

-- For the sweep, which finds the accounts with an event past its
-- retention by that event's time.
CREATE INDEX security_events_by_time ON security_events (at);

-- The notices a change to an account's sign-in methods, a recovery, a
-- right password whose second step was never finished, or a sign-in from
-- a new browser raises, which every session of the account shows until
-- they expire. created_at is when what it tells of happened. The last two
-- kinds name the browser and system it happened from, a coarse reading of
-- the User-Agent, never the string; the first two name none.
CREATE TABLE notices (
    id INTEGER PRIMARY KEY,
    public_id TEXT NOT NULL UNIQUE,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('method-changed', 'recovery', 'second-step-failed', 'new-browser')),
    agent_browser TEXT CHECK (agent_browser IN ('other', 'firefox', 'chrome', 'safari', 'edge', 'opera', 'samsung')),
    agent_system TEXT CHECK (agent_system IN ('other', 'windows', 'macos', 'ios', 'android', 'linux', 'chromeos')),
    withdrawn_by BLOB,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    CHECK ((kind IN ('second-step-failed', 'new-browser')) = (agent_browser IS NOT NULL AND agent_system IS NOT NULL)),
    CHECK ((agent_browser IS NULL) = (agent_system IS NULL)),
    CHECK (withdrawn_by IS NULL OR kind = 'second-step-failed')
) STRICT;

CREATE INDEX notices_by_user ON notices (user_id);

-- For the notices a sign-in withdraws: withdrawn_by is the ID's hash of
-- the flow that replaced, in the same browser, the second step a notice
-- tells of, and a sign-in to the account by that flow withdraws it.
CREATE INDEX notices_by_withdrawer ON notices (withdrawn_by) WHERE withdrawn_by IS NOT NULL;

-- For the sweep, which deletes the notices that have expired.
CREATE INDEX notices_by_expiry ON notices (expires_at);


-- For the sweep, which deletes the accounts never set up, the oldest
-- first.
CREATE INDEX users_unenrolled ON users (created_at) WHERE enrolled_at IS NULL;

-- For the list of the applications waiting, the oldest first.
CREATE INDEX users_applications ON users (created_at, id) WHERE state = 'pending' AND enrolled_at IS NOT NULL;

-- The data keys become one keyset, which the main key encrypts as a
-- whole. Nothing ever sealed a value with a key of data_keys, so the
-- table goes, its index with it, and the next start makes the keyset.
DROP TABLE data_keys;

-- The data keys: the one row holds Tink's EncryptedKeyset, in its binary
-- form, as Tink writes it: the keyset, encrypted by the main key, and no
-- list of its keys in the clear.
CREATE TABLE keyset (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    encrypted BLOB NOT NULL
) STRICT;

-- The jobs move to River, whose own migrations make the job tables it
-- keeps them in. The one kind of job stage 0 queued re-sealed values under
-- a key of data_keys, which sealed none, so the queue goes, its two
-- indexes with it.
DROP TABLE jobs;

-- A session now belongs to an account, which SQLite cannot add to a
-- table as a foreign key: the table is made again. Stage 0's sessions
-- named no account, as it had none to sign in, so none is lost.
DROP TABLE sessions;

-- One row a signed-in browser, of one account. Only the SHA-256 of the
-- session's ID is kept, never the ID itself; public_id names the session
-- in pages. signed_in_at is when the session first signed in; method is
-- how it last proved who it is, at that sign-in or at its last new ID,
-- as a step-up or a recovery gives it one; step_up_at is when it last
-- stepped up, NULL if it never has. role_seen is the account's role when
-- the session got its ID: once the role is another, the session's next
-- request gives it a new ID. The browser and system are a coarse reading
-- of the User-Agent the session signed in from, never the string, and no
-- IP address is kept. from_link is 1 for a session that a one-time link
-- started, which ends once it has set its account up, so that the browser
-- signs in as any other does, and 0 for every other. link_hash is the hash
-- of the token of the one-time link that started it, NULL for every other
-- session, so that the link posted again from it is told apart from a
-- dead link.
CREATE TABLE sessions (
    id INTEGER PRIMARY KEY,
    public_id TEXT NOT NULL UNIQUE,
    id_hash BLOB NOT NULL UNIQUE,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    method TEXT NOT NULL CHECK (method IN (
        'passkey', 'password+totp', 'password', 'password+recovery', 'recovered', 'provider+mfa',
        'provider+totp', 'provider', 'enrolment'
    )),
    role_seen TEXT NOT NULL CHECK (role_seen IN ('owner', 'admin', 'trusted', 'user')),
    agent_browser TEXT NOT NULL CHECK (agent_browser IN ('other', 'firefox', 'chrome', 'safari', 'edge', 'opera', 'samsung')),
    agent_system TEXT NOT NULL CHECK (agent_system IN ('other', 'windows', 'macos', 'ios', 'android', 'linux', 'chromeos')),
    from_link INTEGER NOT NULL DEFAULT 0 CHECK (from_link IN (0, 1)),
    link_hash BLOB CHECK (link_hash IS NULL OR from_link = 1),
    signed_in_at INTEGER NOT NULL,
    step_up_at INTEGER,
    created_at INTEGER NOT NULL,
    last_seen_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
) STRICT;

-- For the sweep, which deletes the sessions that have expired.
CREATE INDEX sessions_by_expiry ON sessions (expires_at);

-- For an account's sessions: its list, its cap, and signing it out
-- everywhere.
CREATE INDEX sessions_by_user ON sessions (user_id);

-- The notices each session has dismissed: a notice shows in every session
-- of its account until that session dismisses it, or it expires.
CREATE TABLE notice_dismissals (
    notice_id INTEGER NOT NULL REFERENCES notices (id) ON DELETE CASCADE,
    session_id INTEGER NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    PRIMARY KEY (notice_id, session_id)
) STRICT, WITHOUT ROWID;

-- For the end of a session, which deletes its dismissals.
CREATE INDEX notice_dismissals_by_session ON notice_dismissals (session_id);

-- The ID hashes of sessions that have ended, whatever ended them, and of
-- IDs a new one replaced, each kept until a cookie that held it can no
-- longer be sent: the session's absolute lifetime after it was made, as
-- its cookie's Max-Age is. A cookie that names one is a session that
-- ended, not an ID Pisati never issued. The two triggers keep the table:
-- 86400000 is the absolute lifetime, 24 hours, in milliseconds, as
-- auth.AbsoluteLimit says, which a test holds them to.
CREATE TABLE ended_sessions (
    id_hash BLOB PRIMARY KEY,
    ends_at INTEGER NOT NULL
) STRICT, WITHOUT ROWID;

-- For the sweep, which deletes those past their cookies' life.
CREATE INDEX ended_sessions_by_end ON ended_sessions (ends_at);

-- +goose StatementBegin
CREATE TRIGGER sessions_ended AFTER DELETE ON sessions BEGIN
    INSERT OR REPLACE INTO ended_sessions (id_hash, ends_at) VALUES (old.id_hash, old.created_at + 86400000);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER sessions_given_new_ids AFTER UPDATE OF id_hash ON sessions WHEN old.id_hash <> new.id_hash BEGIN
    INSERT OR REPLACE INTO ended_sessions (id_hash, ends_at) VALUES (old.id_hash, old.created_at + 86400000);
END;
-- +goose StatementEnd
